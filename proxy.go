package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type MitmProxy struct {
	Port          int
	UpstreamProxy string // e.g. "http://127.0.0.1:7890"
	OnCapture     func(item CapturedItem)
	OnDebug       func(msg string)

	caCert     *x509.Certificate
	caKey      *rsa.PrivateKey
	caCertPath string

	leafMu sync.Mutex
	leaves map[string]*tls.Certificate

	ln     net.Listener
	server *http.Server

	upstreamClient *http.Client
}

func getCADir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(home, ".wxvideotool")
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", err
	}
	return dir, nil
}

func EnsureRootCA() (certPath string, cert *x509.Certificate, key *rsa.PrivateKey, err error) {
	dir, err := getCADir()
	if err != nil {
		return "", nil, nil, err
	}
	certPath = filepath.Join(dir, "wxvideotool-ca-cert.cer")
	keyPath := filepath.Join(dir, "wxvideotool-ca-key.pem")

	if cb, e1 := os.ReadFile(certPath); e1 == nil {
		if kb, e2 := os.ReadFile(keyPath); e2 == nil {
			if cBlock, _ := pem.Decode(cb); cBlock != nil {
				if kBlock, _ := pem.Decode(kb); kBlock != nil {
					c, ce := x509.ParseCertificate(cBlock.Bytes)
					k, ke := x509.ParsePKCS1PrivateKey(kBlock.Bytes)
					if ce == nil && ke == nil && time.Now().Before(c.NotAfter) {
						return certPath, c, k, nil
					}
				}
			}
		}
	}

	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return "", nil, nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return "", nil, nil, err
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName:   "WxVideoTool Local CA",
			Organization: []string{"WxVideoTool"},
		},
		NotBefore:             now.Add(-24 * time.Hour),
		NotAfter:              now.Add(10 * 365 * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLen:            1,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		return "", nil, nil, err
	}
	parsed, err := x509.ParseCertificate(der)
	if err != nil {
		return "", nil, nil, err
	}

	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(priv)})
	if err := os.WriteFile(certPath, certPEM, 0644); err != nil {
		return "", nil, nil, err
	}
	if err := os.WriteFile(keyPath, keyPEM, 0600); err != nil {
		return "", nil, nil, err
	}
	return certPath, parsed, priv, nil
}

func NewMitmProxy(port int, upstreamProxy string, onCapture func(CapturedItem), onDebug func(string)) (*MitmProxy, error) {
	certPath, caCert, caKey, err := EnsureRootCA()
	if err != nil {
		return nil, fmt.Errorf("生成本地根证书失败: %w", err)
	}

	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.DisableCompression = true // 自己处理 gzip，避免重复解压
	if upstreamProxy != "" {
		if pu, err := url.Parse(upstreamProxy); err == nil {
			tr.Proxy = http.ProxyURL(pu)
		}
	} else {
		tr.Proxy = nil
	}

	p := &MitmProxy{
		Port:           port,
		UpstreamProxy:  upstreamProxy,
		OnCapture:      onCapture,
		OnDebug:        onDebug,
		caCert:         caCert,
		caKey:          caKey,
		caCertPath:     certPath,
		leaves:         make(map[string]*tls.Certificate),
		upstreamClient: &http.Client{Transport: tr, Timeout: 30 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse }},
	}
	return p, nil
}

func (p *MitmProxy) debug(msg string) {
	if p.OnDebug != nil {
		p.OnDebug(msg)
	}
}

func (p *MitmProxy) Start() error {
	addr := fmt.Sprintf("127.0.0.1:%d", p.Port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("监听 %s 失败: %w", addr, err)
	}
	p.ln = ln
	p.server = &http.Server{Handler: http.HandlerFunc(p.handleHTTP)}
	go func() {
		_ = p.server.Serve(ln)
	}()
	return nil
}

func (p *MitmProxy) Stop() {
	if p.server != nil {
		_ = p.server.Close()
	}
	if p.ln != nil {
		_ = p.ln.Close()
	}
}

func shouldInterceptHost(hostPort string) bool {
	host := hostPort
	if h, _, err := net.SplitHostPort(hostPort); err == nil {
		host = h
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	return host == "channels.weixin.qq.com" || strings.HasSuffix(host, ".channels.weixin.qq.com")
}

func (p *MitmProxy) getLeafCert(host string) (*tls.Certificate, error) {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.ToLower(host)
	p.leafMu.Lock()
	defer p.leafMu.Unlock()
	if c, ok := p.leaves[host]; ok {
		return c, nil
	}
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, err
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: host},
		DNSNames:     []string{host},
		NotBefore:    now.Add(-24 * time.Hour),
		NotAfter:     now.Add(365 * 24 * time.Hour),
		KeyUsage:     x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, p.caCert, &priv.PublicKey, p.caKey)
	if err != nil {
		return nil, err
	}
	tlsCert := &tls.Certificate{
		Certificate: [][]byte{der},
		PrivateKey:  priv,
	}
	p.leaves[host] = tlsCert
	return tlsCert, nil
}

func (p *MitmProxy) dialTarget(targetHostPort string) (net.Conn, error) {
	if p.UpstreamProxy == "" {
		return net.DialTimeout("tcp", targetHostPort, 12*time.Second)
	}
	pu, err := url.Parse(p.UpstreamProxy)
	if err != nil {
		return nil, err
	}
	proxyAddr := pu.Host
	if !strings.Contains(proxyAddr, ":") {
		proxyAddr += ":80"
	}
	conn, err := net.DialTimeout("tcp", proxyAddr, 12*time.Second)
	if err != nil {
		return nil, err
	}
	connectReq := fmt.Sprintf("CONNECT %s HTTP/1.1\r\nHost: %s\r\nProxy-Connection: Keep-Alive\r\n\r\n", targetHostPort, targetHostPort)
	if _, err := conn.Write([]byte(connectReq)); err != nil {
		conn.Close()
		return nil, err
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	if err != nil {
		conn.Close()
		return nil, err
	}
	resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		conn.Close()
		return nil, fmt.Errorf("上游代理拒绝 CONNECT: HTTP %d", resp.StatusCode)
	}
	if br.Buffered() > 0 {
		return &bufferedConn{Conn: conn, r: br}, nil
	}
	return conn, nil
}

type bufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func (bc *bufferedConn) Read(p []byte) (int, error) {
	return bc.r.Read(p)
}

func (p *MitmProxy) handleHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodConnect {
		p.handleConnect(w, r)
		return
	}
	// 普通 HTTP 代理请求：直接透传
	outReq := r.Clone(r.Context())
	outReq.RequestURI = ""
	removeHopByHop(outReq.Header)
	resp, err := p.upstreamClient.Do(outReq)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	copyHeaders(w.Header(), resp.Header)
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

func (p *MitmProxy) handleConnect(w http.ResponseWriter, r *http.Request) {
	target := r.Host
	if !strings.Contains(target, ":") {
		target += ":443"
	}

	hj, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "hijack unsupported", http.StatusInternalServerError)
		return
	}
	clientConn, _, err := hj.Hijack()
	if err != nil {
		return
	}

	if !shouldInterceptHost(target) {
		// 所有非 channels.weixin.qq.com 域名（包括 finder.video.qq.com 视频 CDN）原样 TCP 透传
		upConn, err := p.dialTarget(target)
		if err != nil {
			_, _ = clientConn.Write([]byte("HTTP/1.1 502 Bad Gateway\r\n\r\n"))
			clientConn.Close()
			return
		}
		_, _ = clientConn.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n"))
		go func() {
			defer clientConn.Close()
			defer upConn.Close()
			_, _ = io.Copy(upConn, clientConn)
		}()
		go func() {
			defer clientConn.Close()
			defer upConn.Close()
			_, _ = io.Copy(clientConn, upConn)
		}()
		return
	}

	// 只对 channels.weixin.qq.com 做 TLS MITM
	leaf, err := p.getLeafCert(target)
	if err != nil {
		_, _ = clientConn.Write([]byte("HTTP/1.1 502 Bad Gateway\r\n\r\n"))
		clientConn.Close()
		return
	}
	_, _ = clientConn.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n"))

	tlsConn := tls.Server(clientConn, &tls.Config{
		Certificates: []tls.Certificate{*leaf},
		NextProtos:   []string{"http/1.1"},
	})
	if err := tlsConn.Handshake(); err != nil {
		p.debug("[TLS] 握手失败（请确认已安装 WxVideoTool 根证书）: " + err.Error())
		tlsConn.Close()
		return
	}
	defer tlsConn.Close()

	br := bufio.NewReader(tlsConn)
	for {
		req, err := http.ReadRequest(br)
		if err != nil {
			return
		}
		if !p.serveInterceptedRequest(tlsConn, req, target) {
			return
		}
	}
}

func (p *MitmProxy) serveInterceptedRequest(conn net.Conn, req *http.Request, targetHostPort string) bool {
	defer req.Body.Close()
	host := req.Host
	if host == "" {
		host = targetHostPort
	}
	cleanPath := strings.TrimRight(req.URL.Path, "/")

	// 1. 本地虚拟上报接口（拦截 JSBridge / fetch / XHR 回传的数据，不发外网）
	if cleanPath == localCapPath && req.Method == http.MethodPost {
		body, _ := io.ReadAll(io.LimitReader(req.Body, 16*1024*1024))
		respText := "ok"
		hdr := fmt.Sprintf("HTTP/1.1 200 OK\r\nContent-Type: text/plain\r\nContent-Length: %d\r\nCache-Control: no-store\r\nConnection: keep-alive\r\n\r\n%s", len(respText), respText)
		_, _ = conn.Write([]byte(hdr))
		p.handleLocalCap(body)
		return true
	}

	reqBody, err := io.ReadAll(req.Body)
	if err != nil {
		return false
	}

	outURL := "https://" + host + req.URL.RequestURI()
	outReq, err := http.NewRequest(req.Method, outURL, bytes.NewReader(reqBody))
	if err != nil {
		return false
	}
	copyHeaders(outReq.Header, req.Header)
	removeHopByHop(outReq.Header)
	outReq.Host = host

	wantInject := isInjectPath(cleanPath)
	if wantInject {
		// 强制上游返回非 304 且不使用 br，仅用 pure Go stdlib 处理 plain/gzip
		outReq.Header.Del("If-None-Match")
		outReq.Header.Del("If-Modified-Since")
		outReq.Header.Set("Accept-Encoding", "gzip")
	}

	resp, err := p.upstreamClient.Do(outReq)
	if err != nil {
		msg := "upstream error: " + err.Error()
		_, _ = fmt.Fprintf(conn, "HTTP/1.1 502 Bad Gateway\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", len(msg), msg)
		return false
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return false
	}

	ctype := strings.ToLower(resp.Header.Get("Content-Type"))
	outHeaders := resp.Header.Clone()
	removeHopByHop(outHeaders)

	if wantInject && strings.Contains(ctype, "text/html") {
		decoded := respBody
		if strings.EqualFold(outHeaders.Get("Content-Encoding"), "gzip") {
			if gr, ge := gzip.NewReader(bytes.NewReader(respBody)); ge == nil {
				if db, re := io.ReadAll(gr); re == nil {
					decoded = db
					outHeaders.Del("Content-Encoding")
				}
				gr.Close()
			}
		}
		if outHeaders.Get("Content-Encoding") == "" {
			nonce := extractCSPNonce(outHeaders)
			newHTML := injectHookIntoHTML(string(decoded), nonce)
			respBody = []byte(newHTML)
			outHeaders.Set("Cache-Control", "no-store")
			outHeaders.Del("ETag")
			p.debug(fmt.Sprintf("[HOOK] injected %s | nonce=%v", cleanPath, nonce != ""))
		}
	} else {
		if !isStaticExt(cleanPath) {
			p.debug(fmt.Sprintf("[HTTP] %s %s%s -> %d | %s | %dB", req.Method, host, cleanPath, resp.StatusCode, ctype, len(respBody)))
		}
		// 旁路检查普通 JSON 响应
		if (strings.Contains(ctype, "json") || strings.Contains(ctype, "text/plain")) &&
			outHeaders.Get("Content-Encoding") == "" {
			parts := strings.Split(cleanPath, "/")
			src := parts[len(parts)-1]
			if src == "" {
				src = "api"
			}
			for _, item := range extractVideosFromJSONText(string(respBody), src) {
				if p.OnCapture != nil {
					p.OnCapture(item)
				}
			}
		}
	}

	outHeaders.Del("Content-Length")
	outHeaders.Set("Connection", "keep-alive")
	if err := writeHTTPResponse(conn, resp.StatusCode, resp.Status, outHeaders, respBody); err != nil {
		return false
	}
	return req.Header.Get("Connection") != "close"
}

func (p *MitmProxy) handleLocalCap(body []byte) {
	var msg struct {
		Dbg     string `json:"__dbg"`
		Source  string `json:"__source"`
		Payload string `json:"__payload"`
	}
	if err := json.Unmarshal(body, &msg); err != nil {
		p.debug("[ERR] local_cap json: " + err.Error())
		return
	}
	if msg.Dbg != "" {
		p.debug("[JS] " + msg.Dbg)
		return
	}
	if msg.Payload != "" {
		src := msg.Source
		if src == "" {
			src = "jsbridge"
		}
		items := extractVideosFromJSONText(msg.Payload, src)
		if len(items) == 0 {
			p.debug("[MISS-JS] " + src + " had hint but 0 media extracted")
			return
		}
		for _, item := range items {
			if p.OnCapture != nil {
				p.OnCapture(item)
			}
		}
	}
}

func isStaticExt(path string) bool {
	lp := strings.ToLower(path)
	for _, ext := range []string{".js", ".css", ".png", ".jpg", ".jpeg", ".svg", ".woff2", ".ico", ".wasm"} {
		if strings.HasSuffix(lp, ext) {
			return true
		}
	}
	return false
}

func writeHTTPResponse(w io.Writer, statusCode int, statusText string, headers http.Header, body []byte) error {
	if statusText == "" {
		statusText = fmt.Sprintf("%d %s", statusCode, http.StatusText(statusCode))
	} else if !strings.HasPrefix(statusText, fmt.Sprintf("%d", statusCode)) {
		statusText = fmt.Sprintf("%d %s", statusCode, statusText)
	}
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "HTTP/1.1 %s\r\n", statusText)
	for k, vals := range headers {
		for _, v := range vals {
			fmt.Fprintf(&buf, "%s: %s\r\n", k, v)
		}
	}
	fmt.Fprintf(&buf, "Content-Length: %d\r\n\r\n", len(body))
	if _, err := w.Write(buf.Bytes()); err != nil {
		return err
	}
	if len(body) > 0 {
		if _, err := w.Write(body); err != nil {
			return err
		}
	}
	return nil
}

func copyHeaders(dst, src http.Header) {
	for k, vals := range src {
		for _, v := range vals {
			dst.Add(k, v)
		}
	}
}

func removeHopByHop(h http.Header) {
	for _, k := range []string{
		"Connection", "Keep-Alive", "Proxy-Authenticate",
		"Proxy-Authorization", "Proxy-Connection", "Te",
		"Trailers", "Transfer-Encoding", "Upgrade",
	} {
		h.Del(k)
	}
}
