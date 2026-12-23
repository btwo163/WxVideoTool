package main

import (
	"crypto/sha1"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"unsafe"
)

var (
	modWininet  = syscall.NewLazyDLL("wininet.dll")
	modAdvapi32 = syscall.NewLazyDLL("advapi32.dll")
	modCrypt32  = syscall.NewLazyDLL("crypt32.dll")
	modKernel32 = syscall.NewLazyDLL("kernel32.dll")
	modShell32  = syscall.NewLazyDLL("shell32.dll")

	procInternetSetOptionW         = modWininet.NewProc("InternetSetOptionW")
	procRegOpenKeyExW              = modAdvapi32.NewProc("RegOpenKeyExW")
	procRegQueryValueExW           = modAdvapi32.NewProc("RegQueryValueExW")
	procRegSetValueExW             = modAdvapi32.NewProc("RegSetValueExW")
	procRegDeleteValueW            = modAdvapi32.NewProc("RegDeleteValueW")
	procRegCloseKey                = modAdvapi32.NewProc("RegCloseKey")
	procCertOpenStore              = modCrypt32.NewProc("CertOpenStore")
	procCertFindCertificateInStore = modCrypt32.NewProc("CertFindCertificateInStore")
	procCertFreeCertificateContext = modCrypt32.NewProc("CertFreeCertificateContext")
	procCertCloseStore             = modCrypt32.NewProc("CertCloseStore")
	procCreateToolhelp32Snapshot   = modKernel32.NewProc("CreateToolhelp32Snapshot")
	procProcess32FirstW            = modKernel32.NewProc("Process32FirstW")
	procProcess32NextW             = modKernel32.NewProc("Process32NextW")
	procShellExecuteW              = modShell32.NewProc("ShellExecuteW")
)

const (
	regInternetSettings = `Software\Microsoft\Windows\CurrentVersion\Internet Settings`
	hkeyCurrentUser     = uintptr(0x80000001)
	keyRead             = 0x20019
	keyWrite            = 0x20006
	regSZ               = 1
	regExpandSZ         = 2
	regDword            = 4

	internetOptionSettingsChanged = 39
	internetOptionRefresh         = 37

	certStoreProvSystemW        = 10
	certStoreReadOnlyFlag       = 0x00008000
	certSystemStoreCurrentUser  = 0x00010000
	certSystemStoreLocalMachine = 0x00020000
	certFindSHA1Hash            = 0x00010000
	x509ASNEncoding             = 0x00000001
	pkcs7ASNEncoding            = 0x00010000
	th32csSnapProcess           = 0x00000002
)

type ProxyBackup struct {
	Saved        bool
	HadEnable    bool
	OrigEnable   uint32
	HadServer    bool
	OrigServer   string
	HadOverride  bool
	OrigOverride string
}

func utf16Ptr(s string) *uint16 {
	p, _ := syscall.UTF16PtrFromString(s)
	return p
}

func openRegKey(path string, access uint32) (syscall.Handle, error) {
	var h syscall.Handle
	r, _, err := procRegOpenKeyExW.Call(hkeyCurrentUser, uintptr(unsafe.Pointer(utf16Ptr(path))), 0, uintptr(access), uintptr(unsafe.Pointer(&h)))
	if r != 0 {
		return 0, err
	}
	return h, nil
}

func regReadDword(h syscall.Handle, name string) (uint32, bool) {
	var typ, val uint32
	size := uint32(4)
	r, _, _ := procRegQueryValueExW.Call(uintptr(h), uintptr(unsafe.Pointer(utf16Ptr(name))), 0,
		uintptr(unsafe.Pointer(&typ)), uintptr(unsafe.Pointer(&val)), uintptr(unsafe.Pointer(&size)))
	return val, r == 0 && typ == regDword
}

func regReadString(h syscall.Handle, name string) (string, bool) {
	var typ, size uint32
	r, _, _ := procRegQueryValueExW.Call(uintptr(h), uintptr(unsafe.Pointer(utf16Ptr(name))), 0,
		uintptr(unsafe.Pointer(&typ)), 0, uintptr(unsafe.Pointer(&size)))
	if r != 0 || (typ != regSZ && typ != regExpandSZ) || size == 0 {
		return "", false
	}
	buf := make([]uint16, size/2+1)
	r, _, _ = procRegQueryValueExW.Call(uintptr(h), uintptr(unsafe.Pointer(utf16Ptr(name))), 0,
		uintptr(unsafe.Pointer(&typ)), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)))
	if r != 0 {
		return "", false
	}
	return syscall.UTF16ToString(buf), true
}

func regWriteDword(h syscall.Handle, name string, val uint32) bool {
	r, _, _ := procRegSetValueExW.Call(uintptr(h), uintptr(unsafe.Pointer(utf16Ptr(name))), 0, regDword,
		uintptr(unsafe.Pointer(&val)), 4)
	return r == 0
}

func regWriteString(h syscall.Handle, name, val string) bool {
	u, _ := syscall.UTF16FromString(val)
	r, _, _ := procRegSetValueExW.Call(uintptr(h), uintptr(unsafe.Pointer(utf16Ptr(name))), 0, regSZ,
		uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)*2))
	return r == 0
}

func regDeleteValue(h syscall.Handle, name string) {
	_, _, _ = procRegDeleteValueW.Call(uintptr(h), uintptr(unsafe.Pointer(utf16Ptr(name))))
}

func notifyProxyChanged() {
	_, _, _ = procInternetSetOptionW.Call(0, internetOptionSettingsChanged, 0, 0)
	_, _, _ = procInternetSetOptionW.Call(0, internetOptionRefresh, 0, 0)
}

func DetectUpstreamHTTPProxy(ownPort int) string {
	h, err := openRegKey(regInternetSettings, keyRead)
	if err != nil {
		return ""
	}
	defer procRegCloseKey.Call(uintptr(h))

	en, okEn := regReadDword(h, "ProxyEnable")
	sv, okSv := regReadString(h, "ProxyServer")
	if !okEn || en == 0 || !okSv || sv == "" {
		return ""
	}

	picked := sv
	if strings.Contains(sv, "=") {
		extract := func(prefix string) string {
			for _, part := range strings.Split(sv, ";") {
				if strings.HasPrefix(strings.ToLower(part), prefix) {
					return strings.TrimSpace(part[len(prefix):])
				}
			}
			return ""
		}
		picked = extract("https=")
		if picked == "" {
			picked = extract("http=")
		}
	}
	if picked == "" {
		return ""
	}
	own1 := fmt.Sprintf("127.0.0.1:%d", ownPort)
	own2 := fmt.Sprintf("localhost:%d", ownPort)
	if picked == own1 || picked == own2 {
		return ""
	}
	if !strings.Contains(picked, "://") {
		picked = "http://" + picked
	}
	return picked
}

func EnableLocalProxy(hostPort string, backup *ProxyBackup) error {
	h, err := openRegKey(regInternetSettings, keyRead|keyWrite)
	if err != nil {
		return fmt.Errorf("打开系统代理注册表失败: %w", err)
	}
	defer procRegCloseKey.Call(uintptr(h))

	if !backup.Saved {
		backup.OrigEnable, backup.HadEnable = regReadDword(h, "ProxyEnable")
		backup.OrigServer, backup.HadServer = regReadString(h, "ProxyServer")
		backup.OrigOverride, backup.HadOverride = regReadString(h, "ProxyOverride")
		backup.Saved = true
	}
	ov := "localhost;127.*;10.*;172.16.*;192.168.*;<local>"
	if !regWriteDword(h, "ProxyEnable", 1) ||
		!regWriteString(h, "ProxyServer", hostPort) ||
		!regWriteString(h, "ProxyOverride", ov) {
		return fmt.Errorf("写入系统代理设置失败")
	}
	notifyProxyChanged()
	return nil
}

func RestoreProxy(backup *ProxyBackup) {
	if !backup.Saved {
		return
	}
	h, err := openRegKey(regInternetSettings, keyWrite)
	if err == nil {
		if backup.HadEnable {
			regWriteDword(h, "ProxyEnable", backup.OrigEnable)
		} else {
			regDeleteValue(h, "ProxyEnable")
		}
		if backup.HadServer {
			regWriteString(h, "ProxyServer", backup.OrigServer)
		} else {
			regDeleteValue(h, "ProxyServer")
		}
		if backup.HadOverride {
			regWriteString(h, "ProxyOverride", backup.OrigOverride)
		} else {
			regDeleteValue(h, "ProxyOverride")
		}
		_, _, _ = procRegCloseKey.Call(uintptr(h))
		notifyProxyChanged()
	}
	backup.Saved = false
}

// 证书检查
type CertStatus struct {
	FileExists         bool
	InCurrentUserRoot  bool
	InLocalMachineRoot bool
	InWrongCAStore     bool
	Thumbprint         string
}

func (s CertStatus) IsTrustedRoot() bool {
	return s.InCurrentUserRoot || s.InLocalMachineRoot
}

type cryptHashBlob struct {
	cbData uint32
	pbData *byte
}

func findCertInStore(storeName string, flags uint32, thumb []byte) bool {
	hStore, _, _ := procCertOpenStore.Call(
		certStoreProvSystemW, 0, 0,
		uintptr(flags|certStoreReadOnlyFlag),
		uintptr(unsafe.Pointer(utf16Ptr(storeName))),
	)
	if hStore == 0 {
		return false
	}
	defer procCertCloseStore.Call(hStore, 0)

	blob := cryptHashBlob{cbData: uint32(len(thumb)), pbData: &thumb[0]}
	ctx, _, _ := procCertFindCertificateInStore.Call(
		hStore, x509ASNEncoding|pkcs7ASNEncoding, 0,
		certFindSHA1Hash, uintptr(unsafe.Pointer(&blob)), 0,
	)
	if ctx != 0 {
		_, _, _ = procCertFreeCertificateContext.Call(ctx)
		return true
	}
	return false
}

func CheckRootCertFile(certPath string) CertStatus {
	var st CertStatus
	data, err := os.ReadFile(certPath)
	if err != nil {
		return st
	}
	st.FileExists = true
	der := data
	if block, _ := pem.Decode(data); block != nil {
		der = block.Bytes
	}
	if _, err := x509.ParseCertificate(der); err != nil {
		return st
	}
	sum := sha1.Sum(der)
	st.Thumbprint = strings.ToUpper(hex.EncodeToString(sum[:]))
	st.InCurrentUserRoot = findCertInStore("ROOT", certSystemStoreCurrentUser, sum[:])
	st.InLocalMachineRoot = findCertInStore("ROOT", certSystemStoreLocalMachine, sum[:])
	st.InWrongCAStore = findCertInStore("CA", certSystemStoreCurrentUser, sum[:]) ||
		findCertInStore("CA", certSystemStoreLocalMachine, sum[:])
	return st
}

func PromptInstallRootCert(certPath string) error {
	// 调起 Windows 原生 certutil，弹出系统「安全警告」对话框由用户亲自点「是」确认信任
	cmd := exec.Command("certutil.exe", "-user", "-addstore", "Root", certPath)
	return cmd.Run()
}

// 微信 4.x engineConfig.json 管理
type EngineConfigStatus struct {
	AllFiles              []string
	HandleFinderTrueFiles []string
	BackupFiles           []string
}

func (e EngineConfigStatus) HasLiteAppEnabled() bool {
	return len(e.HandleFinderTrueFiles) > 0
}

func (e EngineConfigStatus) HasBackup() bool {
	return len(e.BackupFiles) > 0
}

var reHandleFinderTrue = regexp.MustCompile(`"handleFinder"\s*:\s*true`)
var reHandleFinderTrueCap = regexp.MustCompile(`("handleFinder"\s*:\s*)true`)

func ScanEngineConfigs() EngineConfigStatus {
	var st EngineConfigStatus
	appData := os.Getenv("APPDATA")
	if appData == "" {
		return st
	}
	base := filepath.Join(appData, "Tencent", "xwechat")
	if _, err := os.Stat(base); err != nil {
		return st
	}
	_ = filepath.WalkDir(base, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if strings.EqualFold(d.Name(), "engineConfig.json") {
			st.AllFiles = append(st.AllFiles, path)
			if b, re := os.ReadFile(path); re == nil {
				if reHandleFinderTrue.Match(b) {
					st.HandleFinderTrueFiles = append(st.HandleFinderTrueFiles, path)
				}
			}
			bak := path + ".wxtool.bak"
			if _, be := os.Stat(bak); be == nil {
				st.BackupFiles = append(st.BackupFiles, bak)
			}
		}
		return nil
	})
	return st
}

func SwitchToWebMode(st EngineConfigStatus) (int, error) {
	changed := 0
	for _, p := range st.HandleFinderTrueFiles {
		b, err := os.ReadFile(p)
		if err != nil {
			return changed, fmt.Errorf("读取失败 %s: %w", p, err)
		}
		bak := p + ".wxtool.bak"
		if _, err := os.Stat(bak); err != nil {
			if err := os.WriteFile(bak, b, 0644); err != nil {
				return changed, fmt.Errorf("备份失败 %s: %w", bak, err)
			}
		}
		updated := reHandleFinderTrueCap.ReplaceAll(b, []byte("${1}false"))
		if string(updated) != string(b) {
			if err := os.WriteFile(p, updated, 0644); err != nil {
				return changed, fmt.Errorf("写入失败 %s: %w", p, err)
			}
			changed++
		}
	}
	return changed, nil
}

func RestoreEngineConfigs(st EngineConfigStatus) (int, error) {
	restored := 0
	const suffix = ".wxtool.bak"
	for _, bak := range st.BackupFiles {
		if !strings.HasSuffix(bak, suffix) {
			continue
		}
		orig := strings.TrimSuffix(bak, suffix)
		b, err := os.ReadFile(bak)
		if err != nil {
			return restored, fmt.Errorf("读取备份失败: %w", err)
		}
		if err := os.WriteFile(orig, b, 0644); err != nil {
			return restored, fmt.Errorf("恢复原文件失败: %w", err)
		}
		_ = os.Remove(bak)
		restored++
	}
	return restored, nil
}

type processEntry32W struct {
	dwSize              uint32
	cntUsage            uint32
	th32ProcessID       uint32
	th32DefaultHeapID   uintptr
	th32ModuleID        uint32
	cntThreads          uint32
	th32ParentProcessID uint32
	pcPriClassBase      int32
	dwFlags             uint32
	szExeFile           [260]uint16
}

func IsWeixinRunning() bool {
	snap, _, _ := procCreateToolhelp32Snapshot.Call(th32csSnapProcess, 0)
	if snap == uintptr(syscall.InvalidHandle) {
		return false
	}
	defer syscall.CloseHandle(syscall.Handle(snap))

	var pe processEntry32W
	pe.dwSize = uint32(unsafe.Sizeof(pe))
	r, _, _ := procProcess32FirstW.Call(snap, uintptr(unsafe.Pointer(&pe)))
	for r != 0 {
		name := strings.ToLower(syscall.UTF16ToString(pe.szExeFile[:]))
		if name == "weixin.exe" || name == "wechat.exe" {
			return true
		}
		r, _, _ = procProcess32NextW.Call(snap, uintptr(unsafe.Pointer(&pe)))
	}
	return false
}

func ShellOpen(verb, file, params string) {
	var vp, fp, pp uintptr
	if verb != "" {
		vp = uintptr(unsafe.Pointer(utf16Ptr(verb)))
	}
	if file != "" {
		fp = uintptr(unsafe.Pointer(utf16Ptr(file)))
	}
	if params != "" {
		pp = uintptr(unsafe.Pointer(utf16Ptr(params)))
	}
	_, _, _ = procShellExecuteW.Call(0, vp, fp, pp, 0, 1)
}
