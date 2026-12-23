package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const defaultUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

type ShareMeta struct {
	Author   string
	Desc     string
	VideoURL string
}

func resolveShortURI(rawURL string, client *http.Client) (shortURI, referer string, err error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return "", "", fmt.Errorf("无效链接: %w", err)
	}
	if strings.Contains(u.Path, "finder-preview/pages/sph") {
		sid := u.Query().Get("id")
		if sid == "" {
			return "", "", fmt.Errorf("preview 链接缺少 id 参数")
		}
		return sid, rawURL, nil
	}
	if strings.HasPrefix(u.Path, "/sph/") {
		noRedir := *client
		noRedir.CheckRedirect = func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		}
		req, err := http.NewRequest("GET", rawURL, nil)
		if err != nil {
			return "", "", err
		}
		req.Header.Set("User-Agent", defaultUA)
		resp, err := noRedir.Do(req)
		if err != nil {
			return "", "", fmt.Errorf("请求分享短链失败: %w", err)
		}
		resp.Body.Close()
		if resp.StatusCode >= 300 && resp.StatusCode < 400 {
			if loc := resp.Header.Get("Location"); loc != "" {
				return resolveShortURI(loc, client)
			}
		}
		sid := strings.SplitN(strings.TrimPrefix(u.Path, "/sph/"), "/", 2)[0]
		if sid == "" {
			return "", "", fmt.Errorf("未能提取短链 ID")
		}
		return sid, "https://channels.weixin.qq.com/finder-preview/pages/sph?id=" + sid, nil
	}
	return "", "", fmt.Errorf("不支持的分享链接格式")
}

func newHTTPClient(bypassProxy bool, timeout time.Duration) *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if bypassProxy {
		tr.Proxy = nil
	} else {
		// 使用启动前检测到的系统上游代理（若嗅探运行中，避免绕回自身端口）
		tr.Proxy = http.ProxyFromEnvironment
	}
	return &http.Client{Transport: tr, Timeout: timeout}
}

func FetchShareMeta(shareURL, generalToken string, upstreamProxy string) (ShareMeta, error) {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if upstreamProxy != "" {
		if pu, err := url.Parse(upstreamProxy); err == nil {
			tr.Proxy = http.ProxyURL(pu)
		}
	} else {
		tr.Proxy = nil
	}
	client := &http.Client{Transport: tr, Timeout: 15 * time.Second}

	shortURI, referer, err := resolveShortURI(shareURL, client)
	if err != nil {
		return ShareMeta{}, err
	}

	payload, _ := json.Marshal(map[string]any{
		"baseReq":  map[string]string{"generalToken": generalToken},
		"shortUri": shortURI,
	})
	req, err := http.NewRequest("POST", "https://channels.weixin.qq.com/finder-preview/api/feed/get_feed_info", bytes.NewReader(payload))
	if err != nil {
		return ShareMeta{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "https://channels.weixin.qq.com")
	req.Header.Set("Referer", referer)
	req.Header.Set("User-Agent", defaultUA)

	resp, err := client.Do(req)
	if err != nil {
		return ShareMeta{}, fmt.Errorf("请求预览接口失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return ShareMeta{}, fmt.Errorf("预览接口返回 HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return ShareMeta{}, err
	}
	var root map[string]any
	if err := json.Unmarshal(body, &root); err != nil {
		return ShareMeta{}, fmt.Errorf("JSON 解析失败: %w", err)
	}
	if ec := asInt64(root["errCode"]); ec != 0 {
		return ShareMeta{}, fmt.Errorf("接口错误 errCode=%d errMsg=%s", ec, asString(root["errMsg"]))
	}
	data, _ := root["data"].(map[string]any)
	if data == nil {
		return ShareMeta{}, fmt.Errorf("响应缺少 data 字段")
	}
	author, _ := data["authorInfo"].(map[string]any)
	feed, _ := data["feedInfo"].(map[string]any)
	meta := ShareMeta{
		Author: asString(author["nickname"]),
		Desc:   asString(feed["description"]),
	}
	if feed != nil {
		if h264, ok := feed["h264VideoInfo"].(map[string]any); ok {
			meta.VideoURL = asString(h264["videoUrl"])
		}
		if meta.VideoURL == "" {
			if h265, ok := feed["h265VideoInfo"].(map[string]any); ok {
				meta.VideoURL = asString(h265["videoUrl"])
			}
		}
		if meta.VideoURL == "" {
			meta.VideoURL = asString(feed["videoUrl"])
		}
	}
	return meta, nil
}

func DownloadVideoToFile(rawURL, outputPath, upstreamProxy string, onProgress func(done, total int64)) (int64, error) {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if upstreamProxy != "" {
		if pu, err := url.Parse(upstreamProxy); err == nil {
			tr.Proxy = http.ProxyURL(pu)
		}
	} else {
		tr.Proxy = nil
	}
	client := &http.Client{Transport: tr, Timeout: 0}

	req, err := http.NewRequest("GET", rawURL, nil)
	if err != nil {
		return 0, err
	}
	// Go 的 http.Request 会按原样发送 req.URL.RawQuery，不会重排/重编码微信 CDN 签名参数
	req.Header.Set("User-Agent", defaultUA)
	req.Header.Set("Referer", "https://channels.weixin.qq.com/")
	req.Header.Set("Origin", "https://channels.weixin.qq.com")

	resp, err := client.Do(req)
	if err != nil {
		return 0, fmt.Errorf("下载请求失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return 0, fmt.Errorf("下载失败，服务器返回 HTTP %d", resp.StatusCode)
	}

	if err := os.MkdirAll(filepath.Dir(outputPath), 0755); err != nil {
		return 0, err
	}
	fout, err := os.OpenFile(outputPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644)
	if err != nil {
		return 0, fmt.Errorf("无法创建文件: %w", err)
	}
	defer fout.Close()

	total := resp.ContentLength
	var done int64
	buf := make([]byte, 64*1024)
	lastTick := time.Now()
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := fout.Write(buf[:n]); werr != nil {
				return done, fmt.Errorf("写入失败: %w", werr)
			}
			done += int64(n)
			if onProgress != nil && (time.Since(lastTick) >= 60*time.Millisecond || (total > 0 && done >= total)) {
				onProgress(done, total)
				lastTick = time.Now()
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return done, fmt.Errorf("读取流中断: %w", rerr)
		}
	}
	if onProgress != nil {
		onProgress(done, total)
	}
	return done, nil
}
