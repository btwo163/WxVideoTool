package main

import (
	"syscall"
	"unsafe"
)

var (
	modUser32   = syscall.NewLazyDLL("user32.dll")
	modGdi32    = syscall.NewLazyDLL("gdi32.dll")
	modComctl32 = syscall.NewLazyDLL("comctl32.dll")
	modComdlg32 = syscall.NewLazyDLL("comdlg32.dll")

	procRegisterClassExW              = modUser32.NewProc("RegisterClassExW")
	procCreateWindowExW               = modUser32.NewProc("CreateWindowExW")
	procDefWindowProcW                = modUser32.NewProc("DefWindowProcW")
	procDestroyWindow                 = modUser32.NewProc("DestroyWindow")
	procShowWindow                    = modUser32.NewProc("ShowWindow")
	procUpdateWindow                  = modUser32.NewProc("UpdateWindow")
	procGetMessageW                   = modUser32.NewProc("GetMessageW")
	procTranslateMessage              = modUser32.NewProc("TranslateMessage")
	procDispatchMessageW              = modUser32.NewProc("DispatchMessageW")
	procPostQuitMessage               = modUser32.NewProc("PostQuitMessage")
	procPostMessageW                  = modUser32.NewProc("PostMessageW")
	procSendMessageW                  = modUser32.NewProc("SendMessageW")
	procLoadCursorW                   = modUser32.NewProc("LoadCursorW")
	procLoadIconW                     = modUser32.NewProc("LoadIconW")
	procGetWindowTextLengthW          = modUser32.NewProc("GetWindowTextLengthW")
	procGetWindowTextW                = modUser32.NewProc("GetWindowTextW")
	procSetWindowTextW                = modUser32.NewProc("SetWindowTextW")
	procEnableWindow                  = modUser32.NewProc("EnableWindow")
	procMoveWindow                    = modUser32.NewProc("MoveWindow")
	procGetClientRect                 = modUser32.NewProc("GetClientRect")
	procAdjustWindowRectExForDpi      = modUser32.NewProc("AdjustWindowRectExForDpi")
	procAdjustWindowRectEx            = modUser32.NewProc("AdjustWindowRectEx")
	procMessageBoxW                   = modUser32.NewProc("MessageBoxW")
	procSetTimer                      = modUser32.NewProc("SetTimer")
	procKillTimer                     = modUser32.NewProc("KillTimer")
	procInvalidateRect                = modUser32.NewProc("InvalidateRect")
	procSetWindowPos                  = modUser32.NewProc("SetWindowPos")
	procSetProcessDpiAwarenessContext = modUser32.NewProc("SetProcessDpiAwarenessContext")
	procSetProcessDPIAware            = modUser32.NewProc("SetProcessDPIAware")
	procGetDpiForWindow               = modUser32.NewProc("GetDpiForWindow")
	procGetDpiForSystem               = modUser32.NewProc("GetDpiForSystem")
	procGetSystemMetricsForDpi        = modUser32.NewProc("GetSystemMetricsForDpi")
	procGetModuleHandleW              = modKernel32.NewProc("GetModuleHandleW")
	procCreateFontW                   = modGdi32.NewProc("CreateFontW")
	procDeleteObject                  = modGdi32.NewProc("DeleteObject")
	procInitCommonControlsEx          = modComctl32.NewProc("InitCommonControlsEx")
	procGetOpenFileNameW              = modComdlg32.NewProc("GetOpenFileNameW")
	procGetSaveFileNameW              = modComdlg32.NewProc("GetSaveFileNameW")
	procSHGetKnownFolderPath          = modShell32.NewProc("SHGetKnownFolderPath")
	modOle32                          = syscall.NewLazyDLL("ole32.dll")
	procCoTaskMemFree                 = modOle32.NewProc("CoTaskMemFree")
)

const (
	wsChild            = 0x40000000
	wsVisible          = 0x10000000
	wsVScroll          = 0x00200000
	wsOverlappedWindow = 0x00CF0000
	wsExClientEdge     = 0x00000200

	bsDefPushButton = 0x00000001
	bsAutoCheckbox  = 0x00000003
	bsGroupBox      = 0x00000007

	esAutoHScroll = 0x0080
	esAutoVScroll = 0x0040
	esMultiline   = 0x0004
	esReadOnly    = 0x0800
	esNumber      = 0x2000

	ssLeftNoWordWrap = 0x0000000C
	ssCenterImage    = 0x00000200

	pbsSmooth = 0x01

	lvsReport        = 0x0001
	lvsSingleSel     = 0x0004
	lvsShowSelAlways = 0x0008
	lvsExFullRowSel  = 0x00000020
	lvsExGridLines   = 0x00000001
	lvsExDoubleBuf   = 0x00010000

	lvcfText  = 0x0004
	lvcfWidth = 0x0002
	lvifText  = 0x0001

	wmCreate        = 0x0001
	wmDestroy       = 0x0002
	wmSize          = 0x0005
	wmClose         = 0x0010
	wmGetMinMaxInfo = 0x0024
	wmSetRedraw     = 0x000B
	wmSetFont       = 0x0030
	wmNotify        = 0x004E
	wmCommand       = 0x0111
	wmTimer         = 0x0113
	wmDpiChanged    = 0x02E0
	wmApp           = 0x8000

	enChange     = 0x0300
	bmGetCheck   = 0x00F0
	bmSetCheck   = 0x00F1
	bstUnchecked = 0
	bstChecked   = 1

	emSetSel     = 0x00B1
	emReplaceSel = 0x00C2

	pbmSetRange = 0x0401
	pbmSetPos   = 0x0402

	lvmInsertItemW            = 0x104D
	lvmSetItemTextW           = 0x1074
	lvmDeleteAllItems         = 0x1009
	lvmSetExtendedListViewSty = 0x1036
	lvmInsertColumnW          = 0x1061
	lvmSetColumnWidth         = 0x101E

	nmClick  = ^uint32(1) // -2
	nmDblClk = ^uint32(2) // -3

	mbOK          = 0x00000000
	mbYesNo       = 0x00000004
	mbYesNoCancel = 0x00000003
	mbIconError   = 0x00000010
	mbIconQuest   = 0x00000020
	mbIconWarn    = 0x00000030
	mbIconInfo    = 0x00000040
	idYes         = 6
	idNo          = 7

	swShow        = 5
	cwUseDefault  = ^uintptr(0x7fffffff)
	swpNoZOrder   = 0x0004
	swpNoActivate = 0x0010

	ofnOverwritePrompt = 0x00000002
	ofnPathMustExist   = 0x00000800
	ofnFileMustExist   = 0x00001000
	ofnNoChangeDir     = 0x00000008

	idcArrow       = 32512
	idiApplication = 32512
	colorBtnFace   = 15

	fwNormal   = 400
	fwSemiBold = 600
	defaultCS  = 1
	cleartypeQ = 5

	iccProgressClass = 0x00000020
	iccListViewClass = 0x00000001
	iccStandardClass = 0x00004000
)

type point struct{ x, y int32 }
type rect struct{ left, top, right, bottom int32 }

type minMaxInfo struct {
	ptReserved     point
	ptMaxSize      point
	ptMaxPosition  point
	ptMinTrackSize point
	ptMaxTrackSize point
}

type wndClassExW struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     uintptr
	hIcon         uintptr
	hCursor       uintptr
	hbrBackground uintptr
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       uintptr
}

type winMsg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      point
}

type initCommonControlsEx struct {
	dwSize uint32
	dwICC  uint32
}

type nmHdr struct {
	hwndFrom uintptr
	idFrom   uintptr
	code     uint32
}

type nmItemActivate struct {
	hdr       nmHdr
	iItem     int32
	iSubItem  int32
	uNewState uint32
	uOldState uint32
	uChanged  uint32
	ptAction  point
	lParam    uintptr
	uKeyFlags uint32
}

type lvColumnW struct {
	mask       uint32
	fmt        int32
	cx         int32
	pszText    *uint16
	cchTextMax int32
	iSubItem   int32
	iImage     int32
	iOrder     int32
}

type lvItemW struct {
	mask       uint32
	iItem      int32
	iSubItem   int32
	state      uint32
	stateMask  uint32
	pszText    *uint16
	cchTextMax int32
	iImage     int32
	lParam     uintptr
}

type openFileNameW struct {
	lStructSize       uint32
	hwndOwner         uintptr
	hInstance         uintptr
	lpstrFilter       *uint16
	lpstrCustomFilter *uint16
	nMaxCustFilter    uint32
	nFilterIndex      uint32
	lpstrFile         *uint16
	nMaxFile          uint32
	lpstrFileTitle    *uint16
	nMaxFileTitle     uint32
	lpstrInitialDir   *uint16
	lpstrTitle        *uint16
	flags             uint32
	nFileOffset       uint16
	nFileExtension    uint16
	lpstrDefExt       *uint16
	lCustData         uintptr
	lpfnHook          uintptr
	lpTemplateName    *uint16
	pvReserved        uintptr
	dwReserved        uint32
	flagsEx           uint32
}

type guid struct {
	data1 uint32
	data2 uint16
	data3 uint16
	data4 [8]byte
}

var folderIDDesktop = guid{0xB4BFCC3A, 0xDB2C, 0x424C, [8]byte{0xB0, 0x29, 0x7F, 0xE9, 0x9A, 0x87, 0xC6, 0x41}}

func enablePerMonitorDpiV2() {
	// DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 = (HANDLE)-4
	if procSetProcessDpiAwarenessContext.Find() == nil {
		if r, _, _ := procSetProcessDpiAwarenessContext.Call(^uintptr(3)); r != 0 {
			return
		}
	}
	if procSetProcessDPIAware.Find() == nil {
		_, _, _ = procSetProcessDPIAware.Call()
	}
}

func getWindowDpi(hwnd uintptr) int {
	if hwnd != 0 && procGetDpiForWindow.Find() == nil {
		if d, _, _ := procGetDpiForWindow.Call(hwnd); d > 0 {
			return int(d)
		}
	}
	if procGetDpiForSystem.Find() == nil {
		if d, _, _ := procGetDpiForSystem.Call(); d > 0 {
			return int(d)
		}
	}
	return 96
}

func mulDiv(val, dpi int) int32 {
	return int32((val*dpi + 48) / 96)
}

func getWndText(h uintptr) string {
	l, _, _ := procGetWindowTextLengthW.Call(h)
	if l == 0 {
		return ""
	}
	buf := make([]uint16, l+1)
	_, _, _ = procGetWindowTextW.Call(h, uintptr(unsafe.Pointer(&buf[0])), l+1)
	return syscall.UTF16ToString(buf)
}

func setWndText(h uintptr, s string) {
	_, _, _ = procSetWindowTextW.Call(h, uintptr(unsafe.Pointer(utf16Ptr(s))))
}

func setCtrlFont(h, f uintptr) {
	_, _, _ = procSendMessageW.Call(h, wmSetFont, f, 1)
}

func enableWnd(h uintptr, en bool) {
	var v uintptr
	if en {
		v = 1
	}
	_, _, _ = procEnableWindow.Call(h, v)
}

func moveCtrl(h uintptr, x, y, w, ht int32) {
	_, _, _ = procMoveWindow.Call(h, uintptr(x), uintptr(y), uintptr(w), uintptr(ht), 1)
}

func createCtrl(exStyle uint32, cls, text string, style uint32, id int, parent uintptr) uintptr {
	h, _, _ := procCreateWindowExW.Call(
		uintptr(exStyle),
		uintptr(unsafe.Pointer(utf16Ptr(cls))),
		uintptr(unsafe.Pointer(utf16Ptr(text))),
		uintptr(style),
		0, 0, 10, 10,
		parent, uintptr(id), 0, 0,
	)
	return h
}

func createDpiFont(dpi int, bold bool) uintptr {
	weight := uintptr(fwNormal)
	if bold {
		weight = uintptr(fwSemiBold)
	}
	// 10pt 微软雅黑随 DPI 清晰缩放
	height := -((10*dpi + 36) / 72)
	h, _, _ := procCreateFontW.Call(
		uintptr(height), 0, 0, 0, weight, 0, 0, 0,
		defaultCS, 0, 0, cleartypeQ, 0,
		uintptr(unsafe.Pointer(utf16Ptr("Microsoft YaHei UI"))),
	)
	return h
}

func msgBox(hwnd uintptr, text, title string, flags uint32) int {
	r, _, _ := procMessageBoxW.Call(hwnd, uintptr(unsafe.Pointer(utf16Ptr(text))), uintptr(unsafe.Pointer(utf16Ptr(title))), uintptr(flags))
	return int(r)
}

func makeFilter(pairs ...string) []uint16 {
	var out []uint16
	for _, s := range pairs {
		u, _ := syscall.UTF16FromString(s)
		out = append(out, u...)
	}
	out = append(out, 0)
	return out
}

func dialogSaveFile(hwnd uintptr, title, defaultName, defExt string, filterPairs ...string) (string, bool) {
	buf := make([]uint16, 1024)
	if def, err := syscall.UTF16FromString(defaultName); err == nil {
		copy(buf, def)
	}
	flt := makeFilter(filterPairs...)
	ofn := openFileNameW{
		lStructSize: uint32(unsafe.Sizeof(openFileNameW{})),
		hwndOwner:   hwnd,
		lpstrFilter: &flt[0],
		lpstrFile:   &buf[0],
		nMaxFile:    uint32(len(buf)),
		lpstrTitle:  utf16Ptr(title),
		lpstrDefExt: utf16Ptr(defExt),
		flags:       ofnOverwritePrompt | ofnPathMustExist | ofnNoChangeDir,
	}
	r, _, _ := procGetSaveFileNameW.Call(uintptr(unsafe.Pointer(&ofn)))
	if r == 0 {
		return "", false
	}
	return syscall.UTF16ToString(buf), true
}

func dialogOpenFile(hwnd uintptr, title string, filterPairs ...string) (string, bool) {
	buf := make([]uint16, 1024)
	flt := makeFilter(filterPairs...)
	ofn := openFileNameW{
		lStructSize: uint32(unsafe.Sizeof(openFileNameW{})),
		hwndOwner:   hwnd,
		lpstrFilter: &flt[0],
		lpstrFile:   &buf[0],
		nMaxFile:    uint32(len(buf)),
		lpstrTitle:  utf16Ptr(title),
		flags:       ofnFileMustExist | ofnPathMustExist | ofnNoChangeDir,
	}
	r, _, _ := procGetOpenFileNameW.Call(uintptr(unsafe.Pointer(&ofn)))
	if r == 0 {
		return "", false
	}
	return syscall.UTF16ToString(buf), true
}

func getDesktopDir() string {
	var p *uint16
	r, _, _ := procSHGetKnownFolderPath.Call(uintptr(unsafe.Pointer(&folderIDDesktop)), 0, 0, uintptr(unsafe.Pointer(&p)))
	if r == 0 && p != nil {
		defer procCoTaskMemFree.Call(uintptr(unsafe.Pointer(p)))
		slice := unsafe.Slice(p, 1024)
		return syscall.UTF16ToString(slice)
	}
	return "."
}

func lvInsertColumn(lv uintptr, idx int, text string, width int32) {
	col := lvColumnW{
		mask:    lvcfText | lvcfWidth,
		cx:      width,
		pszText: utf16Ptr(text),
	}
	_, _, _ = procSendMessageW.Call(lv, lvmInsertColumnW, uintptr(idx), uintptr(unsafe.Pointer(&col)))
}

func lvSetColumnWidth(lv uintptr, idx int, width int32) {
	_, _, _ = procSendMessageW.Call(lv, lvmSetColumnWidth, uintptr(idx), uintptr(width))
}

func lvInsertRow(lv uintptr, row int, cols ...string) {
	if len(cols) == 0 {
		return
	}
	it := lvItemW{
		mask:    lvifText,
		iItem:   int32(row),
		pszText: utf16Ptr(cols[0]),
	}
	_, _, _ = procSendMessageW.Call(lv, lvmInsertItemW, 0, uintptr(unsafe.Pointer(&it)))
	for sub := 1; sub < len(cols); sub++ {
		subIt := lvItemW{
			iSubItem: int32(sub),
			pszText:  utf16Ptr(cols[sub]),
		}
		_, _, _ = procSendMessageW.Call(lv, lvmSetItemTextW, uintptr(row), uintptr(unsafe.Pointer(&subIt)))
	}
}
