package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"
)

const (
	idBtnSniffToggle = 1001
	idEditPort       = 1002
	idBtnCert        = 1003
	idBtnWebMode     = 1004
	idBtnClearCap    = 1005
	idListCaptured   = 1006

	idEditShare  = 1010
	idChkFilter  = 1011
	idEditToken  = 1012

	idEditVideoURL  = 1020
	idEditKey       = 1021
	idEditOutput    = 1022
	idBtnBrowse     = 1023
	idBtnDownload   = 1024
	idBtnDecrypt    = 1025
	idBtnOpenDir    = 1026
	idBtnClearLog   = 1027

	idProgress    = 1030
	idLabelStatus = 1031
	idEditLog     = 1032

	wmAppDispatch    = wmApp + 1
	idtShareDebounce = 9001
)

var (
	mainHwnd uintptr
	curDPI   = 96

	fontNormal uintptr
	fontBold   uintptr

	grpSniff, grpShare, grpDownload uintptr
	btnSniffToggle, lblPort, editPort, btnCert, btnWebMode, btnClearCap, listCaptured uintptr
	lblShare, editShare, chkFilter, lblToken, editToken                                uintptr
	lblVideoURL, editVideoURL, lblKey, editKey, lblKeyHint                             uintptr
	lblOutput, editOutput, btnBrowse, btnDownload, btnDecrypt, btnOpenDir, btnClearLog uintptr
	progressBar, labelStatus, editLog                                                  uintptr

	uiQueueMu sync.Mutex
	uiQueue   []func()

	proxyInst     *MitmProxy
	proxyBackup   ProxyBackup
	snifferActive atomic.Bool
	activeUpProxy string

	busy           atomic.Bool
	parseGen       atomic.Uint64
	lastParsedURL  string
	lastParsedTok  string
	targetAuthor   string
	targetDesc     string
	filterOnly     = false
	suggestedName  = "wx_video"
	capturedItems  []CapturedItem
	displayedIndex []int
	debugShown     int
)

func postUI(fn func()) {
	if mainHwnd == 0 {
		return
	}
	uiQueueMu.Lock()
	uiQueue = append(uiQueue, fn)
	uiQueueMu.Unlock()
	_, _, _ = procPostMessageW.Call(mainHwnd, wmAppDispatch, 0, 0)
}

func drainUI() {
	for {
		uiQueueMu.Lock()
		if len(uiQueue) == 0 {
			uiQueueMu.Unlock()
			return
		}
		fn := uiQueue[0]
		uiQueue[0] = nil
		uiQueue = uiQueue[1:]
		uiQueueMu.Unlock()
		fn()
	}
}

func appendLog(msg string) {
	l, _, _ := procGetWindowTextLengthW.Call(editLog)
	_, _, _ = procSendMessageW.Call(editLog, emSetSel, l, l)
	line := msg + "\r\n"
	_, _, _ = procSendMessageW.Call(editLog, emReplaceSel, 0, uintptr(unsafe.Pointer(utf16Ptr(line))))
}

func setStatus(msg string) {
	setWndText(labelStatus, msg)
}

func setBusy(b bool) {
	busy.Store(b)
	enableWnd(btnDownload, !b)
	enableWnd(btnDecrypt, !b)
}

func sanitizeFileName(in string) string {
	var b strings.Builder
	for _, r := range in {
		switch r {
		case '\\', '/', ':', '*', '?', '"', '<', '>', '|', '\r', '\n', '\t':
			b.WriteRune('_')
		default:
			b.WriteRune(r)
		}
	}
	s := strings.TrimSpace(b.String())
	rs := []rune(s)
	if len(rs) > 48 {
		s = string(rs[:48])
	}
	s = strings.TrimRight(s, ". ")
	if s == "" {
		return "wx_video"
	}
	return s
}

func defaultOutputPath(base string) string {
	return filepath.Join(getDesktopDir(), sanitizeFileName(base)+".mp4")
}

func formatBytes(b uint64) string {
	if b == 0 {
		return "-"
	}
	switch {
	case b >= 1<<30:
		return fmt.Sprintf("%.2f GB", float64(b)/(1<<30))
	case b >= 1<<20:
		return fmt.Sprintf("%.2f MB", float64(b)/(1<<20))
	case b >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(b)/(1<<10))
	default:
		return fmt.Sprintf("%d B", b)
	}
}

func normalizeMatch(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r == ' ' || r == '\t' || r == '\r' || r == '\n' ||
			r == '\u200B' || r == '\u200C' || r == '\u200D' || r == '\uFEFF' {
			continue
		}
		b.WriteString(strings.ToLower(string(r)))
	}
	return b.String()
}

func isExactTargetMatch(item CapturedItem) bool {
	if targetDesc == "" {
		return false
	}
	nt := normalizeMatch(item.Title)
	nd := normalizeMatch(targetDesc)
	if nt == "" || nd == "" || nt != nd {
		return false
	}
	if targetAuthor != "" && item.Author != "" {
		return normalizeMatch(item.Author) == normalizeMatch(targetAuthor)
	}
	return true
}

func applyItemToInputs(item CapturedItem) {
	setWndText(editVideoURL, item.URL)
	setWndText(editKey, item.Key)
	base := "wx_video"
	switch {
	case item.Author != "" && item.Title != "":
		rs := []rune(item.Title)
		if len(rs) > 24 {
			rs = rs[:24]
		}
		base = item.Author + "_" + string(rs)
	case item.Title != "":
		rs := []rune(item.Title)
		if len(rs) > 32 {
			rs = rs[:32]
		}
		base = string(rs)
	}
	suggestedName = sanitizeFileName(base)
	setWndText(editOutput, defaultOutputPath(suggestedName))
}

func rebuildCapturedList() {
	_, _, _ = procSendMessageW.Call(listCaptured, wmSetRedraw, 0, 0)
	_, _, _ = procSendMessageW.Call(listCaptured, lvmDeleteAllItems, 0, 0)
	displayedIndex = displayedIndex[:0]

	var order []int
	for i, it := range capturedItems {
		if filterOnly && targetDesc != "" && !isExactTargetMatch(it) {
			continue
		}
		order = append(order, i)
	}

	sort.SliceStable(order, func(i, j int) bool {
		a := capturedItems[order[i]]
		b := capturedItems[order[j]]
		ma := isExactTargetMatch(a)
		mb := isExactTargetMatch(b)
		if ma != mb {
			return ma
		}
		if ma && mb && a.Size != b.Size {
			return a.Size > b.Size
		}
		return false
	})

	for row, idx := range order {
		it := capturedItems[idx]
		displayedIndex = append(displayedIndex, idx)
		label := it.Title
		if it.Author != "" {
			label = "[" + it.Author + "] " + label
		}
		if label == "" {
			label = it.Source
		}
		if isExactTargetMatch(it) {
			label = "★ " + label
		}
		res := it.Quality
		if it.Width > 0 && it.Height > 0 {
			res = fmt.Sprintf("%s (%dx%d)", it.Quality, it.Width, it.Height)
		}
		keySt := "无密钥/未加密"
		if it.Key != "" {
			keySt = "已抓到密钥"
		}
		lvInsertRow(listCaptured, row, strconv.Itoa(row+1), label, res, keySt, formatBytes(it.Size))
	}

	_, _, _ = procSendMessageW.Call(listCaptured, wmSetRedraw, 1, 0)
	_, _, _ = procInvalidateRect.Call(listCaptured, 0, 1)
}

func autoSelectBestTarget() {
	if targetDesc == "" {
		return
	}
	bestIdx := -1
	for i, it := range capturedItems {
		if !isExactTargetMatch(it) {
			continue
		}
		if bestIdx == -1 {
			bestIdx = i
			continue
		}
		best := capturedItems[bestIdx]
		if (it.Key != "" && best.Key == "") ||
			((it.Key != "") == (best.Key != "") && it.Size > best.Size) {
			bestIdx = i
		}
	}
	if bestIdx >= 0 {
		applyItemToInputs(capturedItems[bestIdx])
	}
}

func addCapturedItem(item CapturedItem) {
	na := normalizeMatch(item.Author)
	nt := normalizeMatch(item.Title)
	updated := false
	for i := range capturedItems {
		ex := &capturedItems[i]
		if nt != "" &&
			normalizeMatch(ex.Author) == na &&
			normalizeMatch(ex.Title) == nt &&
			ex.Width == item.Width &&
			ex.Height == item.Height &&
			ex.Size == item.Size {
			ex.URL = item.URL
			if item.Key != "" {
				ex.Key = item.Key
			}
			if item.Quality != "" {
				ex.Quality = item.Quality
			}
			updated = true
			break
		}
	}
	if !updated {
		capturedItems = append(capturedItems, item)
	}
	rebuildCapturedList()
	if targetDesc != "" {
		autoSelectBestTarget()
	} else if getWndText(editVideoURL) == "" {
		applyItemToInputs(item)
	}
	matched := isExactTargetMatch(item)
	if !updated && (!filterOnly || targetDesc == "" || matched) {
		prefix := "[已捕获] "
		if matched {
			prefix = "[★命中目标] "
		}
		keyTxt := "无"
		if item.Key != "" {
			keyTxt = item.Key
		}
		appendLog(fmt.Sprintf("%s%s | %s | 画质: %s | 密钥: %s", prefix, item.Title, formatBytes(item.Size), item.Quality, keyTxt))
	}
}

func refreshWebModeButton() {
	if btnWebMode == 0 {
		return
	}
	st := ScanEngineConfigs()
	if st.HasBackup() && !st.HasLiteAppEnabled() {
		setWndText(btnWebMode, "恢复LiteApp")
	} else {
		setWndText(btnWebMode, "切Web模式")
	}
}

func handleWebMode() {
	st := ScanEngineConfigs()
	if len(st.AllFiles) == 0 {
		msgBox(mainHwnd, "未在 %APPDATA%\\Tencent\\xwechat 中检测到 engineConfig.json。\n你可能使用的是微信 3.x（无需切换 Web 模式）。", "未检测到 LiteApp 配置", mbIconInfo)
		return
	}
	if st.HasLiteAppEnabled() {
		msg := fmt.Sprintf("检测到 %d 份微信 4.x engineConfig.json 开启了 LiteApp (handleFinder: true)。\n\nLiteApp 走原生 MMTLS 通道，HTTPS 代理抓不到视频号接口数据！\n\n是否自动备份（.wxtool.bak）并切换为 Web 兼容模式（handleFinder: false）？\n（需完全退出并重启微信生效；用完可随时点「恢复LiteApp」还原）", len(st.HandleFinderTrueFiles))
		if msgBox(mainHwnd, msg, "切换微信 4.x Web 兼容模式", mbYesNo|mbIconQuest) != idYes {
			return
		}
		changed, err := SwitchToWebMode(st)
		if err != nil {
			appendLog("[切换失败] " + err.Error())
			msgBox(mainHwnd, err.Error(), "切换失败", mbIconError)
			return
		}
		appendLog(fmt.Sprintf("[Web模式] ✅ 已备份并修改 %d 份 engineConfig.json (handleFinder -> false)。", changed))
		if IsWeixinRunning() {
			appendLog("[提示] 请完全退出微信（含托盘图标）并重新打开，修改才会生效。")
			msgBox(mainHwnd, "切换成功！原文件已备份为 .wxtool.bak。\n\n请完全退出微信并重新打开，再开启嗅探播放视频。", "需重启微信生效", mbIconInfo)
		}
		refreshWebModeButton()
		return
	}
	if st.HasBackup() {
		if msgBox(mainHwnd, "确定从 .wxtool.bak 恢复微信原始 LiteApp 配置吗？\n（恢复后需重启微信生效）", "恢复原始配置", mbYesNo|mbIconQuest) != idYes {
			return
		}
		n, err := RestoreEngineConfigs(st)
		if err != nil {
			appendLog("[恢复失败] " + err.Error())
			msgBox(mainHwnd, err.Error(), "恢复失败", mbIconError)
			return
		}
		appendLog(fmt.Sprintf("[恢复] ✅ 已恢复 %d 份原始 engineConfig.json。", n))
		refreshWebModeButton()
		return
	}
	appendLog("[Web模式] 当前已处于 Web 兼容模式（handleFinder: false）。")
	msgBox(mainHwnd, "当前微信配置已处于 Web 兼容模式（handleFinder: false）。", "提示", mbIconInfo)
}

func handleCertCheck() {
	cerPath, _, _, err := EnsureRootCA()
	if err != nil {
		msgBox(mainHwnd, "生成根证书失败："+err.Error(), "错误", mbIconError)
		return
	}
	st := CheckRootCertFile(cerPath)
	if st.IsTrustedRoot() {
		where := "当前用户\\受信任的根证书颁发机构"
		if !st.InCurrentUserRoot {
			where = "本地计算机\\受信任的根证书颁发机构"
		}
		appendLog("[证书检查] ✅ 根证书已正确安装：" + where + "（指纹 " + st.Thumbprint + "）")
		msgBox(mainHwnd, "根证书已正确安装！\n\n位置："+where+"\n指纹："+st.Thumbprint, "证书检查通过", mbIconInfo)
		return
	}
	reason := "尚未在「受信任的根证书颁发机构 (Root)」中找到 WxVideoTool 根证书。\n\n"
	if st.InWrongCAStore {
		reason = "检测到证书误装到了「中级证书颁发机构 (CA)」，必须放到「受信任的根证书颁发机构 (Root)」微信才会信任！\n\n"
	}
	msg := reason + "证书路径：" + cerPath + "\n指纹：" + st.Thumbprint + "\n\n点击「是」将调起 Windows 系统 certutil 安装到当前用户 Root（请在弹出安全警告时点「是」确认）。\n点击「否」打开证书所在目录手动安装。"
	ret := msgBox(mainHwnd, msg, "根证书未正确安装", mbYesNoCancel|mbIconWarn)
	if ret == idYes {
		_ = PromptInstallRootCert(cerPath)
		st2 := CheckRootCertFile(cerPath)
		if st2.IsTrustedRoot() {
			appendLog("[证书安装] ✅ 根证书已成功安装（指纹 " + st2.Thumbprint + "）")
		} else {
			appendLog("[证书安装] ⚠️ 仍未在 Root 存储区检测到证书，请确认系统弹窗已点「是」。")
		}
	} else if ret == idNo {
		ShellOpen("open", "explorer.exe", `/select,"`+cerPath+`"`)
		appendLog("[证书提示] 双击 wxvideotool-ca-cert.cer → 安装证书 → 务必选择「受信任的根证书颁发机构」。")
	}
}

func stopSniffer(logMsg bool) {
	if !snifferActive.Load() && proxyInst == nil && !proxyBackup.Saved {
		return
	}
	if proxyInst != nil {
		proxyInst.Stop()
		proxyInst = nil
	}
	RestoreProxy(&proxyBackup)
	snifferActive.Store(false)
	activeUpProxy = ""
	setWndText(btnSniffToggle, "开启自动嗅探")
	enableWnd(editPort, true)
	setStatus("嗅探已停止，系统代理已恢复")
	if logMsg {
		appendLog("[嗅探] 已停止内置代理并恢复原来的 Windows 系统代理设置。")
	}
}

func startSniffer() {
	port, err := strconv.Atoi(strings.TrimSpace(getWndText(editPort)))
	if err != nil || port <= 1024 || port >= 65535 {
		msgBox(mainHwnd, "请输入有效的本地代理端口（1025 ~ 65534，推荐 8899）。", "端口无效", mbIconWarn)
		return
	}
	cerPath, _, _, err := EnsureRootCA()
	if err != nil {
		msgBox(mainHwnd, "生成根证书失败："+err.Error(), "错误", mbIconError)
		return
	}
	cst := CheckRootCertFile(cerPath)
	if !cst.IsTrustedRoot() {
		warn := "尚未在「受信任的根证书颁发机构 (Root)」中检测到 WxVideoTool 根证书。\n\n是否现在调起系统安装到 Root（请在新弹窗点「是」确认）？"
		if cst.InWrongCAStore {
			warn = "检测到 WxVideoTool 证书误装到了「中级证书颁发机构 (CA)」！\n\n是否现在安装到「受信任的根证书颁发机构 (Root)」？"
		}
		if msgBox(mainHwnd, warn, "需要先安装根证书", mbYesNo|mbIconWarn) != idYes {
			appendLog("[嗅探中止] 请先点击「检查/安装证书」。")
			return
		}
		_ = PromptInstallRootCert(cerPath)
		cst = CheckRootCertFile(cerPath)
		if !cst.IsTrustedRoot() {
			appendLog("[嗅探中止] 根证书仍未进入 Root 存储区。")
			return
		}
	}
	appendLog("[证书检查] ✅ 根证书校验通过（指纹 " + cst.Thumbprint + "）")

	if est := ScanEngineConfigs(); est.HasLiteAppEnabled() {
		appendLog("[⚠️ 提醒] 检测到微信 4.x 开启了 LiteApp (handleFinder: true)，请先点击「切Web模式」并完全重启微信。")
	}

	upstream := DetectUpstreamHTTPProxy(port)
	activeUpProxy = upstream
	debugShown = 0

	inst, err := NewMitmProxy(
		port, upstream,
		func(item CapturedItem) {
			postUI(func() { addCapturedItem(item) })
		},
		func(msg string) {
			postUI(func() {
				if debugShown < 40 {
					appendLog("[流量] " + msg)
					debugShown++
				}
			})
		},
	)
	if err != nil {
		appendLog("[错误] " + err.Error())
		return
	}
	if err := inst.Start(); err != nil {
		appendLog("[错误] " + err.Error())
		return
	}

	hostPort := fmt.Sprintf("127.0.0.1:%d", port)
	if err := EnableLocalProxy(hostPort, &proxyBackup); err != nil {
		inst.Stop()
		appendLog("[错误] " + err.Error())
		return
	}

	proxyInst = inst
	snifferActive.Store(true)
	setWndText(btnSniffToggle, "停止嗅探")
	enableWnd(editPort, false)
	setStatus("正在嗅探 " + hostPort + " ...")
	appendLog("----------------------------------------")
	if upstream == "" {
		appendLog("[嗅探已启动] 内置 Go 代理: " + hostPort + "（直连模式）")
	} else {
		appendLog("[嗅探已启动] 内置 Go 代理: " + hostPort + " → 串联上游代理 " + upstream)
	}
	appendLog("[白名单] 仅解密 channels.weixin.qq.com，视频 CDN 与其它软件原生 TCP 透传。")
	appendLog("[操作] 请在微信中重新打开该视频播放。")
}

func startShareAutoParse(fromChange bool) {
	share := strings.TrimSpace(getWndText(editShare))
	tok := strings.TrimSpace(getWndText(editToken))
	if share == "" {
		targetAuthor, targetDesc, lastParsedURL, lastParsedTok = "", "", "", ""
		rebuildCapturedList()
		return
	}
	if !strings.Contains(share, "/sph/") && !strings.Contains(share, "finder-preview/pages/sph") {
		return
	}
	if fromChange && share == lastParsedURL && tok == lastParsedTok {
		return
	}
	lastParsedURL = share
	lastParsedTok = tok
	gen := parseGen.Add(1)

	filterOnly = true
	if chkFilter != 0 {
		_, _, _ = procSendMessageW.Call(chkFilter, bmSetCheck, bstChecked, 0)
	}
	rebuildCapturedList()

	upProxy := activeUpProxy
	if !snifferActive.Load() {
		upProxy = DetectUpstreamHTTPProxy(8899)
	}
	setStatus("正在自动解析分享链接...")
	appendLog("[自动匹配] 正在解析: " + share)

	go func() {
		meta, err := FetchShareMeta(share, tok, upProxy)
		postUI(func() {
			if gen != parseGen.Load() {
				return
			}
			if err != nil {
				appendLog("[匹配失败] " + err.Error())
				setStatus("分享链接解析失败")
				return
			}
			targetAuthor = meta.Author
			targetDesc = meta.Desc
			rs := []rune(meta.Desc)
			if len(rs) > 24 {
				rs = rs[:24]
			}
			suggestedName = sanitizeFileName(meta.Author + "_" + string(rs))
			setWndText(editOutput, defaultOutputPath(suggestedName))
			msg := fmt.Sprintf("[已锁定目标] [%s] %s", meta.Author, meta.Desc)
			if meta.VideoURL != "" {
				setWndText(editVideoURL, meta.VideoURL)
				msg += "（接口已返回直链，已自动填入）"
				setStatus("已自动获取视频直链")
			} else {
				setStatus("已自动锁定目标视频")
			}
			appendLog(msg)
			rebuildCapturedList()
			autoSelectBestTarget()
		})
	}()
}

func startDownload() {
	if busy.Load() {
		return
	}
	videoURL := strings.TrimSpace(getWndText(editVideoURL))
	keyStr := strings.TrimSpace(getWndText(editKey))
	outPath := strings.TrimSpace(getWndText(editOutput))
	if videoURL == "" {
		msgBox(mainHwnd, "视频直链为空。\n\n请先开启自动嗅探并在微信中播放该视频。", "缺少视频直链", mbIconInfo)
		return
	}
	var seed uint64
	needDec := keyStr != ""
	if needDec {
		var err error
		seed, err = strconv.ParseUint(keyStr, 10, 64)
		if err != nil {
			msgBox(mainHwnd, "decode_key 必须是纯十进制无符号整数（uint64）。", "密钥格式错误", mbIconWarn)
			return
		}
	}
	if outPath == "" {
		outPath = defaultOutputPath(suggestedName)
		setWndText(editOutput, outPath)
	}

	upProxy := activeUpProxy
	if !snifferActive.Load() {
		upProxy = DetectUpstreamHTTPProxy(8899)
	}

	setBusy(true)
	setStatus("正在下载视频...")
	_, _, _ = procSendMessageW.Call(progressBar, pbmSetPos, 0, 0)
	appendLog("----------------------------------------")
	appendLog("[下载] 目标文件: " + outPath)

	go func() {
		dlPath := outPath
		if needDec {
			dlPath = outPath + ".enc.tmp"
		}
		sz, err := DownloadVideoToFile(videoURL, dlPath, upProxy, func(done, total int64) {
			postUI(func() {
				if total > 0 {
					pos := int(done * 1000 / total)
					if pos > 1000 {
						pos = 1000
					}
					_, _, _ = procSendMessageW.Call(progressBar, pbmSetPos, uintptr(pos), 0)
					setStatus(fmt.Sprintf("%s / %s (%d%%)", formatBytes(uint64(done)), formatBytes(uint64(total)), pos/10))
				} else {
					setStatus("已下载 " + formatBytes(uint64(done)))
				}
			})
		})
		if err != nil {
			if needDec {
				_ = os.Remove(dlPath)
			}
			postUI(func() {
				appendLog("[错误] " + err.Error())
				setStatus("下载失败")
				setBusy(false)
			})
			return
		}
		if needDec {
			postUI(func() {
				appendLog("[下载完成] 大小: " + formatBytes(uint64(sz)))
				setStatus("正在执行 ISAAC-64 解密...")
			})
			derr := DecryptFileTo(dlPath, outPath, seed)
			_ = os.Remove(dlPath)
			if derr != nil {
				postUI(func() {
					appendLog("[解密失败] " + derr.Error())
					setStatus("解密失败")
					setBusy(false)
				})
				return
			}
			postUI(func() {
				appendLog("[成功] 原始视频已解密并校验 MP4 头通过: " + outPath)
				setStatus("保存成功（已解密）")
				setBusy(false)
			})
			return
		}
		postUI(func() {
			appendLog("[成功] 原始视频已保存: " + outPath + " (" + formatBytes(uint64(sz)) + ")")
			setStatus("保存成功")
			setBusy(false)
		})
	}()
}

func startDecryptLocal() {
	if busy.Load() {
		return
	}
	keyStr := strings.TrimSpace(getWndText(editKey))
	seed, err := strconv.ParseUint(keyStr, 10, 64)
	if err != nil {
		msgBox(mainHwnd, "请先在「解密密钥」中输入十进制 uint64 decode_key。", "提示", mbIconInfo)
		return
	}
	src, ok := dialogOpenFile(mainHwnd, "选择已下载的加密视频文件", "MP4 / 视频文件 (*.mp4;*.ts;*.bin)", "*.mp4;*.ts;*.bin", "所有文件 (*.*)", "*.*")
	if !ok {
		return
	}
	ext := filepath.Ext(src)
	defDst := strings.TrimSuffix(src, ext) + "_decrypted" + ext
	dst, ok := dialogSaveFile(mainHwnd, "保存解密后的视频文件", filepath.Base(defDst), "mp4", "MP4 视频 (*.mp4)", "*.mp4", "所有文件 (*.*)", "*.*")
	if !ok {
		return
	}
	setBusy(true)
	setStatus("正在离线解密...")
	go func() {
		err := DecryptFileTo(src, dst, seed)
		postUI(func() {
			if err != nil {
				appendLog("[解密失败] " + err.Error())
				setStatus("解密失败")
			} else {
				appendLog("[成功] 离线解密并校验通过: " + dst)
				setStatus("离线解密完成")
			}
			setBusy(false)
		})
	}()
}

func updateFonts(dpi int) {
	oldN, oldB := fontNormal, fontBold
	fontNormal = createDpiFont(dpi, false)
	fontBold = createDpiFont(dpi, true)

	normals := []uintptr{
		lblPort, editPort, btnCert, btnClearCap, listCaptured,
		lblShare, editShare, chkFilter, lblToken, editToken,
		lblVideoURL, editVideoURL, lblKey, editKey, lblKeyHint,
		lblOutput, editOutput, btnBrowse, btnDecrypt, btnOpenDir, btnClearLog,
		labelStatus, editLog,
	}
	bolds := []uintptr{
		grpSniff, grpShare, grpDownload,
		btnSniffToggle, btnWebMode, btnDownload,
	}
	for _, h := range normals {
		if h != 0 {
			setCtrlFont(h, fontNormal)
		}
	}
	for _, h := range bolds {
		if h != 0 {
			setCtrlFont(h, fontBold)
		}
	}
	if oldN != 0 {
		_, _, _ = procDeleteObject.Call(oldN)
	}
	if oldB != 0 {
		_, _, _ = procDeleteObject.Call(oldB)
	}
}

func layoutControls(hwnd uintptr, dpi int) {
	var rc rect
	_, _, _ = procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
	cw := rc.right - rc.left
	ch := rc.bottom - rc.top
	if cw <= 0 || ch <= 0 {
		return
	}
	s := func(px int) int32 { return mulDiv(px, dpi) }

	pad := s(14)
	gw := cw - pad*2
	innerL := pad + s(12)
	innerR := pad + gw - s(12)
	innerW := innerR - innerL

	// Group 1: Sniffer (flex height slightly, keeps roomy table)
	g1Top := s(10)
	g1H := s(224)
	moveCtrl(grpSniff, pad, g1Top, gw, g1H)

	y := g1Top + s(24)
	bh := s(30)
	eh := s(26)
	eOff := s(2)

	moveCtrl(btnSniffToggle, innerL, y, s(124), bh)
	x := innerL + s(136)
	moveCtrl(lblPort, x, y+s(4), s(72), s(22))
	x += s(74)
	moveCtrl(editPort, x, y+eOff, s(66), eh)
	x += s(78)
	moveCtrl(btnCert, x, y, s(122), bh)
	x += s(132)
	moveCtrl(btnWebMode, x, y, s(112), bh)
	moveCtrl(btnClearCap, innerR-s(94), y, s(94), bh)

	lvTop := y + bh + s(10)
	lvH := g1Top + g1H - s(12) - lvTop
	moveCtrl(listCaptured, innerL, lvTop, innerW, lvH)

	// 按宽度动态分配 ListView 列宽（适配不同 DPI 与窗口拉伸）
	c0 := s(38)
	c2 := s(166)
	c3 := s(104)
	c4 := s(88)
	c1 := innerW - c0 - c2 - c3 - c4 - s(24)
	if c1 < s(180) {
		c1 = s(180)
	}
	lvSetColumnWidth(listCaptured, 0, c0)
	lvSetColumnWidth(listCaptured, 1, c1)
	lvSetColumnWidth(listCaptured, 2, c2)
	lvSetColumnWidth(listCaptured, 3, c3)
	lvSetColumnWidth(listCaptured, 4, c4)

	// Group 2: Share Link Auto Match
	g2Top := g1Top + g1H + s(10)
	g2H := s(96)
	moveCtrl(grpShare, pad, g2Top, gw, g2H)

	y = g2Top + s(26)
	chkW := s(142)
	moveCtrl(lblShare, innerL, y+s(4), s(76), s(22))
	moveCtrl(editShare, innerL+s(78), y+eOff, innerW-s(78)-chkW-s(10), eh)
	moveCtrl(chkFilter, innerR-chkW, y+s(4), chkW, s(22))

	y += s(36)
	moveCtrl(lblToken, innerL, y+s(4), s(100), s(22))
	moveCtrl(editToken, innerL+s(102), y+eOff, innerW-s(102), eh)

	// Group 3: Download & Decrypt
	g3Top := g2Top + g2H + s(10)
	g3H := s(168)
	moveCtrl(grpDownload, pad, g3Top, gw, g3H)

	y = g3Top + s(26)
	moveCtrl(lblVideoURL, innerL, y+s(4), s(76), s(22))
	moveCtrl(editVideoURL, innerL+s(78), y+eOff, innerW-s(78), eh)

	y += s(36)
	moveCtrl(lblKey, innerL, y+s(4), s(76), s(22))
	moveCtrl(editKey, innerL+s(78), y+eOff, s(250), eh)
	moveCtrl(lblKeyHint, innerL+s(338), y+s(4), innerW-s(338), s(22))

	y += s(36)
	moveCtrl(lblOutput, innerL, y+s(4), s(76), s(22))
	moveCtrl(editOutput, innerL+s(78), y+eOff, innerW-s(78)-s(94)-s(10), eh)
	moveCtrl(btnBrowse, innerR-s(94), y, s(94), bh)

	y += s(34)
	bx := innerL + s(78)
	moveCtrl(btnDownload, bx, y, s(170), bh)
	bx += s(180)
	moveCtrl(btnDecrypt, bx, y, s(144), bh)
	bx += s(154)
	moveCtrl(btnOpenDir, bx, y, s(116), bh)
	moveCtrl(btnClearLog, innerR-s(94), y, s(94), bh)

	// Progress & Status
	progTop := g3Top + g3H + s(10)
	statusW := s(250)
	moveCtrl(progressBar, pad, progTop, gw-statusW-s(10), s(20))
	moveCtrl(labelStatus, pad+gw-statusW, progTop, statusW, s(20))

	// Log box fills remaining height cleanly
	logTop := progTop + s(28)
	logH := ch - logTop - s(12)
	if logH < s(80) {
		logH = s(80)
	}
	moveCtrl(editLog, pad, logTop, gw, logH)
}

func createControls(hwnd uintptr) {
	grpSniff = createCtrl(0, "BUTTON", "1. 自动嗅探（仅解密 channels.weixin.qq.com；点击填入，双击直接下载）", wsChild|wsVisible|bsGroupBox, 0, hwnd)
	btnSniffToggle = createCtrl(0, "BUTTON", "开启自动嗅探", wsChild|wsVisible|bsDefPushButton, idBtnSniffToggle, hwnd)
	lblPort = createCtrl(0, "STATIC", "代理端口：", wsChild|wsVisible|ssCenterImage, 0, hwnd)
	editPort = createCtrl(wsExClientEdge, "EDIT", "8899", wsChild|wsVisible|esNumber, idEditPort, hwnd)
	btnCert = createCtrl(0, "BUTTON", "检查/安装证书", wsChild|wsVisible, idBtnCert, hwnd)
	btnWebMode = createCtrl(0, "BUTTON", "切Web模式", wsChild|wsVisible, idBtnWebMode, hwnd)
	btnClearCap = createCtrl(0, "BUTTON", "清空列表", wsChild|wsVisible, idBtnClearCap, hwnd)
	listCaptured = createCtrl(wsExClientEdge, "SysListView32", "", wsChild|wsVisible|lvsReport|lvsSingleSel|lvsShowSelAlways, idListCaptured, hwnd)
	_, _, _ = procSendMessageW.Call(listCaptured, lvmSetExtendedListViewSty, 0, lvsExFullRowSel|lvsExGridLines|lvsExDoubleBuf)
	lvInsertColumn(listCaptured, 0, "#", 38)
	lvInsertColumn(listCaptured, 1, "作者 / 标题", 360)
	lvInsertColumn(listCaptured, 2, "画质 / 分辨率", 166)
	lvInsertColumn(listCaptured, 3, "密钥状态", 104)
	lvInsertColumn(listCaptured, 4, "大小", 88)

	grpShare = createCtrl(0, "BUTTON", "2. 分享链接自动匹配（填写或修改链接后自动解析并筛选，不同大小版本全部保留）", wsChild|wsVisible|bsGroupBox, 0, hwnd)
	lblShare = createCtrl(0, "STATIC", "分享链接：", wsChild|wsVisible|ssCenterImage, 0, hwnd)
	editShare = createCtrl(wsExClientEdge, "EDIT", "", wsChild|wsVisible|esAutoHScroll, idEditShare, hwnd)
	chkFilter = createCtrl(0, "BUTTON", "仅看分享链接匹配", wsChild|wsVisible|bsAutoCheckbox, idChkFilter, hwnd)
	_, _, _ = procSendMessageW.Call(chkFilter, bmSetCheck, bstUnchecked, 0)
	lblToken = createCtrl(0, "STATIC", "generalToken：", wsChild|wsVisible|ssCenterImage, 0, hwnd)
	editToken = createCtrl(wsExClientEdge, "EDIT", "", wsChild|wsVisible|esAutoHScroll, idEditToken, hwnd)

	grpDownload = createCtrl(0, "BUTTON", "3. 原始视频下载 / ISAAC-64 解密（纯 Go 单文件，保留原始签名参数）", wsChild|wsVisible|bsGroupBox, 0, hwnd)
	lblVideoURL = createCtrl(0, "STATIC", "视频直链：", wsChild|wsVisible|ssCenterImage, 0, hwnd)
	editVideoURL = createCtrl(wsExClientEdge, "EDIT", "", wsChild|wsVisible|esAutoHScroll, idEditVideoURL, hwnd)
	lblKey = createCtrl(0, "STATIC", "解密密钥：", wsChild|wsVisible|ssCenterImage, 0, hwnd)
	editKey = createCtrl(wsExClientEdge, "EDIT", "", wsChild|wsVisible|esAutoHScroll, idEditKey, hwnd)
	lblKeyHint = createCtrl(0, "STATIC", "（可选：十进制 uint64 decode_key，加密视频必填）", wsChild|wsVisible|ssCenterImage, 0, hwnd)
	lblOutput = createCtrl(0, "STATIC", "保存路径：", wsChild|wsVisible|ssCenterImage, 0, hwnd)
	editOutput = createCtrl(wsExClientEdge, "EDIT", defaultOutputPath("wx_video"), wsChild|wsVisible|esAutoHScroll, idEditOutput, hwnd)
	btnBrowse = createCtrl(0, "BUTTON", "浏览...", wsChild|wsVisible, idBtnBrowse, hwnd)
	btnDownload = createCtrl(0, "BUTTON", "下载并保存原始视频", wsChild|wsVisible, idBtnDownload, hwnd)
	btnDecrypt = createCtrl(0, "BUTTON", "离线解密本地文件", wsChild|wsVisible, idBtnDecrypt, hwnd)
	btnOpenDir = createCtrl(0, "BUTTON", "打开所在目录", wsChild|wsVisible, idBtnOpenDir, hwnd)
	btnClearLog = createCtrl(0, "BUTTON", "清空日志", wsChild|wsVisible, idBtnClearLog, hwnd)

	progressBar = createCtrl(0, "msctls_progress32", "", wsChild|wsVisible|pbsSmooth, idProgress, hwnd)
	_, _, _ = procSendMessageW.Call(progressBar, pbmSetRange, 0, (1000 << 16))
	labelStatus = createCtrl(0, "STATIC", "就绪", wsChild|wsVisible|ssLeftNoWordWrap|ssCenterImage, idLabelStatus, hwnd)
	editLog = createCtrl(wsExClientEdge, "EDIT", "", wsChild|wsVisible|wsVScroll|esMultiline|esAutoVScroll|esReadOnly, idEditLog, hwnd)

	curDPI = getWindowDpi(hwnd)
	updateFonts(curDPI)
	refreshWebModeButton()
	layoutControls(hwnd, curDPI)

	appendLog("欢迎使用微信视频号保存工具（纯 Go 原生 Win32 单文件便携版，高分屏 Per-Monitor V2 适配）。")
	appendLog("零 Python / 零 mitmdump / 零外部依赖；直接拷贝单个 exe 到其他 Windows 电脑即可运行。")
	appendLog("步骤：① 填分享链接（自动锁定目标）→ ② 开启自动嗅探（首次安装根证书）→ ③ 微信播放 → ④ 双击匹配项保存原片。")
}

func wndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	switch msg {
	case wmCreate:
		mainHwnd = hwnd
		createControls(hwnd)
		return 0

	case wmSize:
		layoutControls(hwnd, curDPI)
		return 0

	case wmGetMinMaxInfo:
		mmi := (*minMaxInfo)(unsafe.Pointer(lParam))
		mmi.ptMinTrackSize.x = mulDiv(800, curDPI)
		mmi.ptMinTrackSize.y = mulDiv(640, curDPI)
		return 0

	case wmDpiChanged:
		newDPI := int(wParam & 0xFFFF)
		if newDPI <= 0 {
			newDPI = getWindowDpi(hwnd)
		}
		curDPI = newDPI
		updateFonts(curDPI)
		sug := (*rect)(unsafe.Pointer(lParam))
		_, _, _ = procSetWindowPos.Call(hwnd, 0,
			uintptr(sug.left), uintptr(sug.top),
			uintptr(sug.right-sug.left), uintptr(sug.bottom-sug.top),
			swpNoZOrder|swpNoActivate)
		layoutControls(hwnd, curDPI)
		return 0

	case wmAppDispatch:
		drainUI()
		return 0

	case wmTimer:
		if wParam == idtShareDebounce {
			_, _, _ = procKillTimer.Call(hwnd, idtShareDebounce)
			startShareAutoParse(true)
		}
		return 0

	case wmCommand:
		id := int(wParam & 0xFFFF)
		code := uint32((wParam >> 16) & 0xFFFF)
		if (id == idEditShare || id == idEditToken) && code == enChange {
			_, _, _ = procKillTimer.Call(hwnd, idtShareDebounce)
			if strings.TrimSpace(getWndText(editShare)) == "" {
				parseGen.Add(1)
				targetAuthor, targetDesc, lastParsedURL, lastParsedTok = "", "", "", ""
				filterOnly = false
				_, _, _ = procSendMessageW.Call(chkFilter, bmSetCheck, bstUnchecked, 0)
				rebuildCapturedList()
			} else {
				_, _, _ = procSetTimer.Call(hwnd, idtShareDebounce, 450, 0)
			}
			return 0
		}
		switch id {
		case idBtnSniffToggle:
			if snifferActive.Load() {
				stopSniffer(true)
			} else {
				startSniffer()
			}
		case idBtnCert:
			handleCertCheck()
		case idBtnWebMode:
			handleWebMode()
		case idChkFilter:
			r, _, _ := procSendMessageW.Call(chkFilter, bmGetCheck, 0, 0)
			filterOnly = (r == bstChecked)
			if filterOnly && targetDesc == "" && strings.TrimSpace(getWndText(editShare)) != "" {
				startShareAutoParse(false)
			}
			rebuildCapturedList()
		case idBtnClearCap:
			capturedItems = capturedItems[:0]
			displayedIndex = displayedIndex[:0]
			_, _, _ = procSendMessageW.Call(listCaptured, lvmDeleteAllItems, 0, 0)
		case idBtnBrowse:
			cur := strings.TrimSpace(getWndText(editOutput))
			if cur == "" {
				cur = defaultOutputPath(suggestedName)
			}
			if dst, ok := dialogSaveFile(hwnd, "保存原始视频", filepath.Base(cur), "mp4", "MP4 视频 (*.mp4)", "*.mp4", "所有文件 (*.*)", "*.*"); ok {
				setWndText(editOutput, dst)
			}
		case idBtnDownload:
			startDownload()
		case idBtnDecrypt:
			startDecryptLocal()
		case idBtnOpenDir:
			out := strings.TrimSpace(getWndText(editOutput))
			if out == "" {
				out = defaultOutputPath(suggestedName)
			}
			if _, err := os.Stat(out); err == nil {
				ShellOpen("open", "explorer.exe", `/select,"`+out+`"`)
			} else {
				dir := filepath.Dir(out)
				ShellOpen("open", dir, "")
			}
		case idBtnClearLog:
			setWndText(editLog, "")
		}
		return 0

	case wmNotify:
		hdr := (*nmHdr)(unsafe.Pointer(lParam))
		if hdr != nil && hdr.idFrom == idListCaptured {
			nmlv := (*nmItemActivate)(unsafe.Pointer(lParam))
			row := int(nmlv.iItem)
			if row >= 0 && row < len(displayedIndex) {
				realIdx := displayedIndex[row]
				if hdr.code == nmClick {
					applyItemToInputs(capturedItems[realIdx])
					appendLog(fmt.Sprintf("[已选中] #%d 已自动填入视频直链与密钥。", row+1))
				} else if hdr.code == nmDblClk {
					applyItemToInputs(capturedItems[realIdx])
					startDownload()
				}
			}
		}
		return 0

	case wmClose:
		stopSniffer(false)
		_, _, _ = procDestroyWindow.Call(hwnd)
		return 0

	case wmDestroy:
		stopSniffer(false)
		if fontNormal != 0 {
			_, _, _ = procDeleteObject.Call(fontNormal)
		}
		if fontBold != 0 {
			_, _, _ = procDeleteObject.Call(fontBold)
		}
		_, _, _ = procPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return r
}

func main() {
	runtime.LockOSThread()
	enablePerMonitorDpiV2()

	icc := initCommonControlsEx{
		dwSize: uint32(unsafe.Sizeof(initCommonControlsEx{})),
		dwICC:  iccProgressClass | iccListViewClass | iccStandardClass,
	}
	_, _, _ = procInitCommonControlsEx.Call(uintptr(unsafe.Pointer(&icc)))

	hInst, _, _ := procGetModuleHandleW.Call(0)
	clsName := utf16Ptr("WxVideoToolGoWindow")
	hCur, _, _ := procLoadCursorW.Call(0, idcArrow)
	hIco, _, _ := procLoadIconW.Call(hInst, 1)
	if hIco == 0 {
		hIco, _, _ = procLoadIconW.Call(0, idiApplication)
	}

	wc := wndClassExW{
		cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
		lpfnWndProc:   syscall.NewCallback(wndProc),
		hInstance:     hInst,
		hIcon:         hIco,
		hCursor:       hCur,
		hbrBackground: uintptr(colorBtnFace + 1),
		lpszClassName: clsName,
		hIconSm:       hIco,
	}
	_, _, _ = procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	initDPI := getWindowDpi(0)
	rc := rect{0, 0, mulDiv(900, initDPI), mulDiv(740, initDPI)}
	if procAdjustWindowRectExForDpi.Find() == nil {
		_, _, _ = procAdjustWindowRectExForDpi.Call(uintptr(unsafe.Pointer(&rc)), wsOverlappedWindow, 0, 0, uintptr(initDPI))
	} else {
		_, _, _ = procAdjustWindowRectEx.Call(uintptr(unsafe.Pointer(&rc)), wsOverlappedWindow, 0, 0)
	}

	hwnd, _, _ := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(clsName)),
		uintptr(unsafe.Pointer(utf16Ptr("微信视频号保存工具 (纯 Go 单文件便携版)"))),
		wsOverlappedWindow,
		cwUseDefault, cwUseDefault,
		uintptr(rc.right-rc.left), uintptr(rc.bottom-rc.top),
		0, 0, hInst, 0,
	)
	if hwnd == 0 {
		return
	}
	_, _, _ = procShowWindow.Call(hwnd, swShow)
	_, _, _ = procUpdateWindow.Call(hwnd)

	var m winMsg
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}
