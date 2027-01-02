//go:build windows

package nativewidget

import (
	"bytes"
	"image"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"token-monitor-turzx/internal/analytics"
)

// Renderer rasterizes SVG bytes into an RGBA buffer using the app's shared resvg context.
type Renderer interface {
	RenderSVGInto(svg []byte, width, height int, dst *image.RGBA) error
}

// Config mirrors the persisted widget settings needed by the native window.
type Config struct {
	Enabled        bool
	View           string
	X, Y           *int
	Width, Height  int
	Unpinned       bool
	DisplayOffHint string
}

// Callbacks connects user interactions on the native widget back to app settings and navigation.
type Callbacks struct {
	FetchData     func() analytics.WidgetView
	OpenDashboard func()
	OnMain        func(func()) // runs on the main window's thread and waits
	OpenSettings  func()
	SetView       func(view string)
	SetUnpinned   func(unpinned bool)
	SaveBounds    func(x, y, width, height int)
	CloseByUser   func()
}

var (
	user32                    = windows.NewLazySystemDLL("user32.dll")
	gdi32                     = windows.NewLazySystemDLL("gdi32.dll")
	dwmapi                    = windows.NewLazySystemDLL("dwmapi.dll")
	kernel32                  = windows.NewLazySystemDLL("kernel32.dll")
	procGetModuleHandleW      = kernel32.NewProc("GetModuleHandleW")
	procRegisterClassExW      = user32.NewProc("RegisterClassExW")
	procCreateWindowExW       = user32.NewProc("CreateWindowExW")
	procDestroyWindow         = user32.NewProc("DestroyWindow")
	procShowWindow            = user32.NewProc("ShowWindow")
	procUpdateWindow          = user32.NewProc("UpdateWindow")
	procDefWindowProcW        = user32.NewProc("DefWindowProcW")
	procGetMessageW           = user32.NewProc("GetMessageW")
	procTranslateMessage      = user32.NewProc("TranslateMessage")
	procDispatchMessageW      = user32.NewProc("DispatchMessageW")
	procPostMessageW          = user32.NewProc("PostMessageW")
	procPostQuitMessage       = user32.NewProc("PostQuitMessage")
	procInvalidateRect        = user32.NewProc("InvalidateRect")
	procBeginPaint            = user32.NewProc("BeginPaint")
	procEndPaint              = user32.NewProc("EndPaint")
	procGetClientRect         = user32.NewProc("GetClientRect")
	procGetWindowRect         = user32.NewProc("GetWindowRect")
	procSetWindowPos          = user32.NewProc("SetWindowPos")
	procGetDpiForWindow       = user32.NewProc("GetDpiForWindow")
	procLoadCursorW           = user32.NewProc("LoadCursorW")
	procSetCursor             = user32.NewProc("SetCursor")
	procTrackMouseEvent       = user32.NewProc("TrackMouseEvent")
	procCreatePopupMenu       = user32.NewProc("CreatePopupMenu")
	procAppendMenuW           = user32.NewProc("AppendMenuW")
	procDestroyMenu           = user32.NewProc("DestroyMenu")
	procTrackPopupMenuEx      = user32.NewProc("TrackPopupMenuEx")
	procClientToScreen        = user32.NewProc("ClientToScreen")
	procSetForegroundWindow   = user32.NewProc("SetForegroundWindow")
	procSystemParametersInfoW = user32.NewProc("SystemParametersInfoW")
	procMonitorFromPoint      = user32.NewProc("MonitorFromPoint")
	procGetMonitorInfoW       = user32.NewProc("GetMonitorInfoW")
	procCreateSolidBrush      = gdi32.NewProc("CreateSolidBrush")
	procSetDIBitsToDevice     = gdi32.NewProc("SetDIBitsToDevice")
	procDwmSetWindowAttribute = dwmapi.NewProc("DwmSetWindowAttribute")
)

const (
	wsPopup         = 0x80000000
	wsClipChildren  = 0x02000000
	wsExTopmost     = 0x00000008
	wsExToolWindow  = 0x00000080
	wsExLayered     = 0x00080000
	csDblClks       = 0x0008
	swShowNoActive  = 4
	swpNoSize       = 0x0001
	swpNoMove       = 0x0002
	swpNoActivate   = 0x0010
	hwndTopmost     = ^uintptr(0) // -1
	hwndNoTopmost   = ^uintptr(1) // -2
	idcArrow        = 32512
	idcHand         = 32649
	tmeLeave        = 0x00000002
	spiGetWorkArea  = 0x0030
	monitorDefault  = 0x00000002
	mfString        = 0x0000
	mfChecked       = 0x0008
	mfSeparator     = 0x0800
	tpmReturnCmd    = 0x0100
	tpmRightButton  = 0x0002
	dwmwaCornerPref = 33
	dwmwcpSquare    = 1
	dwmwcpRound     = 2

	wmDestroy       = 0x0002
	wmSize          = 0x0005
	wmPaint         = 0x000F
	wmClose         = 0x0010
	wmSetCursor     = 0x0020
	wmGetMinMaxInfo = 0x0024
	wmNcHitTest     = 0x0084
	wmMouseMove     = 0x0200
	wmLButtonUp     = 0x0202
	wmLButtonDblClk = 0x0203
	wmRButtonUp     = 0x0205
	wmMouseWheel    = 0x020A
	wmExitSizeMove  = 0x0232
	wmMouseLeave    = 0x02A3
	wmDpiChanged    = 0x02E0
	wmAppSync       = 0x8001
	wmAppClose      = 0x8002
	wmAppWhole      = 0x8003

	htClient      = 1
	htCaption     = 2
	htLeft        = 10
	htRight       = 11
	htTop         = 12
	htTopLeft     = 13
	htTopRight    = 14
	htBottom      = 15
	htBottomLeft  = 16
	htBottomRight = 17
)

type wndClassExW struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   uintptr
	Icon       uintptr
	Cursor     uintptr
	Background uintptr
	MenuName   *uint16
	ClassName  *uint16
	IconSm     uintptr
}

type winPoint struct{ X, Y int32 }
type winRect struct{ Left, Top, Right, Bottom int32 }
type winMsg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      winPoint
}
type paintStruct struct {
	Hdc        uintptr
	Erase      int32
	RcPaint    winRect
	Restore    int32
	IncUpdate  int32
	RgbReserve [32]byte
}
type minMaxInfo struct {
	Reserved     winPoint
	MaxSize      winPoint
	MaxPosition  winPoint
	MinTrackSize winPoint
	MaxTrackSize winPoint
}
type trackMouseEventStruct struct {
	Size      uint32
	Flags     uint32
	HwndTrack uintptr
	HoverTime uint32
}
type bitmapInfoHeader struct {
	Size          uint32
	Width         int32
	Height        int32
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPelsPerMeter int32
	YPelsPerMeter int32
	ClrUsed       uint32
	ClrImportant  uint32
}
type monitorInfo struct {
	Size    uint32
	Monitor winRect
	Work    winRect
	Flags   uint32
}

var (
	regOnce      sync.Once
	regErr       error
	classNamePtr *uint16
	wndProcCB    = syscall.NewCallback(nativeWndProc)
	activeMu     sync.Mutex
	activeByHWND = map[uintptr]*Manager{}
)

// Manager owns the lifecycle of the single native Windows widget window.
// When disabled, no window, OS thread, or WebView2 exists.
type Manager struct {
	renderer Renderer
	icons    Icons
	cb       Callbacks

	mu            sync.Mutex
	cfg           Config
	running       bool
	hwnd          uintptr
	done          chan struct{}
	closed        bool
	boundsTimer   *time.Timer
	scrollY       int
	hoverID       string
	trackingMouse bool
	layout        Layout
	// The widget thread owns this bitmap. resvg fills it as RGBA, then
	// swapRedBlue converts it in place for every subsequent GDI paint.
	bitmap     *image.RGBA
	dirtyFrame bool
	dock       dock
	dockMu     sync.Mutex // serializes expand and collapse
	shown      int        // visible height while the window grows or shrinks; 0 otherwise
}

func New(renderer Renderer, icons Icons, cb Callbacks) *Manager {
	return &Manager{renderer: renderer, icons: icons, cb: cb, dirtyFrame: true}
}

// Sync applies updated widget configuration (open, close, pin, view, hint).
func (m *Manager) Sync(cfg Config) {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	prevView := m.cfg.View
	m.cfg = cfg
	if prevView != cfg.View {
		m.scrollY = 0
	}
	m.dirtyFrame = true
	if !cfg.Enabled {
		hwnd := m.hwnd
		done := m.done
		m.mu.Unlock()
		if hwnd != 0 {
			procPostMessageW.Call(hwnd, wmAppClose, 0, 0)
		}
		if done != nil {
			<-done
		}
		return
	}
	if !m.running {
		m.running = true
		m.done = make(chan struct{})
		created := make(chan struct{}, 1)
		go m.runLoop(m.done, created)
		m.mu.Unlock()
		<-created
		return
	}
	hwnd := m.hwnd
	m.mu.Unlock()
	if hwnd != 0 {
		procPostMessageW.Call(hwnd, wmAppSync, 0, 0)
	}
}

// Refresh redraws the native widget with fresh analytics data if open.
func (m *Manager) Refresh() {
	m.mu.Lock()
	hwnd := m.hwnd
	if hwnd != 0 {
		m.dirtyFrame = true
	}
	m.mu.Unlock()
	if hwnd != 0 {
		procPostMessageW.Call(hwnd, wmAppSync, 0, 0)
	}
}

// Close shuts down the widget window permanently on application exit.
func (m *Manager) Close() {
	m.mu.Lock()
	m.closed = true
	if m.boundsTimer != nil {
		m.boundsTimer.Stop()
		m.boundsTimer = nil
	}
	hwnd := m.hwnd
	done := m.done
	m.mu.Unlock()
	if hwnd != 0 {
		procPostMessageW.Call(hwnd, wmAppClose, 0, 0)
	}
	if done != nil {
		<-done
	}
}

func ensureWindowClass() error {
	regOnce.Do(func() {
		name, err := windows.UTF16PtrFromString("TokenDashboardNativeWidget")
		if err != nil {
			regErr = err
			return
		}
		classNamePtr = name
		hInst, _, _ := procGetModuleHandleW.Call(0)
		cursor, _, _ := procLoadCursorW.Call(0, idcArrow)
		brush, _, _ := procCreateSolidBrush.Call(0x2b221c) // colSurface as BGR, shown until the next frame while growing
		wc := wndClassExW{
			Background: brush,
			Size:       uint32(unsafe.Sizeof(wndClassExW{})),
			Style:      csDblClks,
			WndProc:    wndProcCB,
			Instance:   hInst,
			Cursor:     cursor,
			ClassName:  classNamePtr,
		}
		atom, _, callErr := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
		if atom == 0 {
			regErr = callErr
		}
	})
	return regErr
}

func (m *Manager) runLoop(done, created chan struct{}) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer func() {
		m.mu.Lock()
		m.running = false
		m.hwnd = 0
		m.dock.expanded, m.dock.closing = false, false
		m.shown = 0
		m.bitmap = nil
		m.layout = Layout{}
		m.mu.Unlock()
		close(done)
		select {
		case created <- struct{}{}:
		default:
		}
	}()

	if err := ensureWindowClass(); err != nil {
		return
	}

	m.mu.Lock()
	cfg := m.cfg
	m.mu.Unlock()

	w := DefaultW
	h := DefaultH
	if cfg.Width >= MinWidth && cfg.Height >= MinHeight {
		w, h = cfg.Width, cfg.Height
	}
	x, y := computeInitialPosition(cfg.X, cfg.Y, w, h)

	exStyle := uintptr(wsExToolWindow | wsExLayered)
	if !cfg.Unpinned {
		exStyle |= wsExTopmost
	}
	title, _ := windows.UTF16PtrFromString("Token Dashboard Widget")
	hInst, _, _ := procGetModuleHandleW.Call(0)
	hwnd, _, _ := procCreateWindowExW.Call(
		exStyle,
		uintptr(unsafe.Pointer(classNamePtr)),
		uintptr(unsafe.Pointer(title)),
		wsPopup|wsClipChildren,
		uintptr(x), uintptr(y), uintptr(w), uintptr(h),
		0, 0, hInst, 0,
	)
	if hwnd == 0 {
		return
	}

	setAlpha(hwnd, 255)

	// Request Windows 11 native rounded corners and drop shadow.
	setCorners(hwnd, dwmwcpRound)

	activeMu.Lock()
	activeByHWND[hwnd] = m
	activeMu.Unlock()
	defer func() {
		activeMu.Lock()
		delete(activeByHWND, hwnd)
		activeMu.Unlock()
	}()

	m.mu.Lock()
	m.hwnd = hwnd
	shouldClose := !m.cfg.Enabled || m.closed
	expanded := m.dock.panel != 0 // The open main window shows the widget instead.
	if expanded {
		m.dock.expanded, m.dock.closing = true, false
		m.dock.home, m.dock.placed = windowRect(hwnd), image.Rectangle{}
	}
	m.mu.Unlock()
	created <- struct{}{}

	if shouldClose {
		procDestroyWindow.Call(hwnd)
		return
	}

	if !expanded {
		procShowWindow.Call(hwnd, swShowNoActive)
		procUpdateWindow.Call(hwnd)
	}

	var msg winMsg
	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(ret) <= 0 {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}
}

func setCorners(hwnd uintptr, preference uint32) {
	procDwmSetWindowAttribute.Call(hwnd, dwmwaCornerPref, uintptr(unsafe.Pointer(&preference)), unsafe.Sizeof(preference))
}

func computeInitialPosition(savedX, savedY *int, w, h int) (int, int) {
	var wa winRect
	procSystemParametersInfoW.Call(spiGetWorkArea, 0, uintptr(unsafe.Pointer(&wa)), 0)
	x := int(wa.Right) - w - 16
	y := int(wa.Top) + 16
	if savedX != nil && savedY != nil {
		pt := winPoint{X: int32(*savedX + w/2), Y: int32(*savedY + 12)}
		hMon, _, _ := procMonitorFromPoint.Call(uintptr(uint32(pt.X))|(uintptr(uint32(pt.Y))<<32), monitorDefault)
		var mi monitorInfo
		mi.Size = uint32(unsafe.Sizeof(mi))
		if hMon != 0 {
			ok, _, _ := procGetMonitorInfoW.Call(hMon, uintptr(unsafe.Pointer(&mi)))
			if ok != 0 {
				area := mi.Work
				x = max(int(area.Left), min(*savedX, int(area.Right)-w))
				y = max(int(area.Top), min(*savedY, int(area.Bottom)-h))
				return x, y
			}
		}
		x, y = *savedX, *savedY
	}
	return x, y
}

func windowDPI(hwnd uintptr) int {
	if procGetDpiForWindow.Find() == nil {
		if dpi, _, _ := procGetDpiForWindow.Call(hwnd); dpi >= 96 {
			return int(dpi)
		}
	}
	return 96
}

func nativeWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	activeMu.Lock()
	m := activeByHWND[hwnd]
	activeMu.Unlock()
	if m == nil {
		ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
		return ret
	}
	return m.handleMessage(hwnd, msg, wParam, lParam)
}

func (m *Manager) handleMessage(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	switch msg {
	case wmAppSync:
		m.mu.Lock()
		unpinned := m.cfg.Unpinned
		m.mu.Unlock()
		after := hwndTopmost
		if unpinned {
			after = hwndNoTopmost
		}
		procSetWindowPos.Call(hwnd, after, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
		procInvalidateRect.Call(hwnd, 0, 0)
		return 0

	case wmAppWhole:
		clearRegion(hwnd)
		setCorners(hwnd, dwmwcpRound)
		return 0

	case wmAppClose:
		procDestroyWindow.Call(hwnd)
		return 0

	case wmClose:
		if m.cb.CloseByUser != nil {
			go m.cb.CloseByUser()
		}
		procDestroyWindow.Call(hwnd)
		return 0

	case wmDestroy:
		procPostQuitMessage.Call(0)
		return 0

	case wmGetMinMaxInfo:
		dpi := windowDPI(hwnd)
		info := (*minMaxInfo)(lparamPtr(lParam))
		info.MinTrackSize.X = int32(MinWidth * dpi / 96)
		info.MinTrackSize.Y = int32(MinHeight * dpi / 96)
		return 0

	case wmSize, wmDpiChanged:
		m.mu.Lock()
		m.dirtyFrame = true
		m.mu.Unlock()
		procInvalidateRect.Call(hwnd, 0, 0)
		return 0

	case wmExitSizeMove:
		m.mu.Lock()
		docked := m.dock.expanded
		m.mu.Unlock()
		// While it grows or shrinks the window has the height of the main window.
		if !docked {
			m.scheduleBoundsSave(hwnd)
		}
		return 0

	case wmNcHitTest:
		return m.hitTestNC(hwnd, lParam)

	case wmSetCursor:
		if uint16(lParam&0xFFFF) == htClient {
			m.mu.Lock()
			hover := m.hoverID
			m.mu.Unlock()
			id := uintptr(idcArrow)
			if hover != "" {
				id = idcHand
			}
			c, _, _ := procLoadCursorW.Call(0, id)
			procSetCursor.Call(c)
			return 1
		}

	case wmMouseMove:
		lx, ly := clientLogicalPos(hwnd, lParam)
		m.mu.Lock()
		hit := m.layout.HitTest(lx, ly)
		changed := hit != m.hoverID
		m.hoverID = hit
		if !m.trackingMouse {
			m.trackingMouse = true
			tme := trackMouseEventStruct{Size: uint32(unsafe.Sizeof(trackMouseEventStruct{})), Flags: tmeLeave, HwndTrack: hwnd}
			procTrackMouseEvent.Call(uintptr(unsafe.Pointer(&tme)))
		}
		if changed {
			m.dirtyFrame = true
		}
		m.mu.Unlock()
		if changed {
			procInvalidateRect.Call(hwnd, 0, 0)
		}
		return 0

	case wmMouseLeave:
		m.mu.Lock()
		m.trackingMouse = false
		changed := m.hoverID != ""
		m.hoverID = ""
		if changed {
			m.dirtyFrame = true
		}
		m.mu.Unlock()
		if changed {
			procInvalidateRect.Call(hwnd, 0, 0)
		}
		return 0

	case wmLButtonUp:
		lx, ly := clientLogicalPos(hwnd, lParam)
		m.handleClick(hwnd, lx, ly)
		return 0

	case wmLButtonDblClk:
		lx, ly := clientLogicalPos(hwnd, lParam)
		m.mu.Lock()
		hit := m.layout.HitTest(lx, ly)
		m.mu.Unlock()
		if hit == "" && m.cb.OpenDashboard != nil {
			go m.cb.OpenDashboard()
		}
		return 0

	case wmRButtonUp:
		m.showContextMenu(hwnd, lParam)
		return 0

	case wmMouseWheel:
		delta := int16(wParam >> 16)
		m.mu.Lock()
		if m.layout.MaxScroll > 0 {
			next := max(0, min(m.layout.MaxScroll, m.scrollY-int(delta)*36/120))
			if next != m.scrollY {
				m.scrollY = next
				m.dirtyFrame = true
				m.mu.Unlock()
				procInvalidateRect.Call(hwnd, 0, 0)
				return 0
			}
		}
		m.mu.Unlock()
		return 0

	case wmPaint:
		m.paint(hwnd)
		return 0
	}

	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return ret
}

func (m *Manager) hitTestNC(hwnd uintptr, lParam uintptr) uintptr {
	sx := int(int16(lParam & 0xFFFF))
	sy := int(int16((lParam >> 16) & 0xFFFF))
	var rc winRect
	procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
	x, y := sx-int(rc.Left), sy-int(rc.Top)
	w, h := int(rc.Right-rc.Left), int(rc.Bottom-rc.Top)
	dpi := windowDPI(hwnd)
	edge := max(5, 6*dpi/96)
	grip := max(12, 14*dpi/96)

	if x >= w-grip && y >= h-grip {
		return htBottomRight
	}
	left := x < edge
	right := x >= w-edge
	top := y < edge
	bottom := y >= h-edge
	switch {
	case top && left:
		return htTopLeft
	case top && right:
		return htTopRight
	case bottom && left:
		return htBottomLeft
	case bottom && right:
		return htBottomRight
	case left:
		return htLeft
	case right:
		return htRight
	case top:
		return htTop
	case bottom:
		return htBottom
	}

	lx := x * 96 / dpi
	ly := y * 96 / dpi
	if ly < headerHeight {
		m.mu.Lock()
		hit := m.layout.HitTest(lx, ly)
		m.mu.Unlock()
		if hit == "" {
			return htCaption
		}
	}
	return htClient
}

func clientLogicalPos(hwnd uintptr, lParam uintptr) (int, int) {
	px := int(int16(lParam & 0xFFFF))
	py := int(int16((lParam >> 16) & 0xFFFF))
	dpi := windowDPI(hwnd)
	return px * 96 / dpi, py * 96 / dpi
}

func (m *Manager) handleClick(hwnd uintptr, lx, ly int) {
	m.mu.Lock()
	hit := m.layout.HitTest(lx, ly)
	unpinned := m.cfg.Unpinned
	moreMode := m.layout.MoreMode
	maxScroll := m.layout.MaxScroll
	curScroll := m.scrollY
	m.mu.Unlock()

	switch hit {
	case "pin":
		if m.cb.SetUnpinned != nil {
			go m.cb.SetUnpinned(!unpinned)
		}
	case "expand":
		if m.cb.OpenDashboard != nil {
			go m.cb.OpenDashboard()
		}
	case "close":
		if m.cb.CloseByUser != nil {
			go m.cb.CloseByUser()
		}
	case "view_picker":
		m.showViewMenu(hwnd)
	case "more":
		m.mu.Lock()
		if moreMode == "back" {
			m.scrollY = 0
		} else {
			m.scrollY = min(maxScroll, curScroll+160)
		}
		m.dirtyFrame = true
		m.mu.Unlock()
		procInvalidateRect.Call(hwnd, 0, 0)
	}
}

func (m *Manager) showViewMenu(hwnd uintptr) {
	menu, _, _ := procCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	defer procDestroyMenu.Call(menu)

	m.mu.Lock()
	cur := NormalizeView(m.cfg.View)
	var picker Rect
	for _, h := range m.layout.Hits {
		if h.ID == "view_picker" {
			picker = h.Rect
			break
		}
	}
	m.mu.Unlock()

	items := []struct {
		id    uintptr
		view  string
		label string
	}{
		{1, "limits", "Limits"},
		{2, "usage", "Usage"},
		{3, "devices", "Devices"},
	}
	for _, item := range items {
		flags := uintptr(mfString)
		if cur == item.view {
			flags |= mfChecked
		}
		txt, _ := windows.UTF16PtrFromString(item.label)
		procAppendMenuW.Call(menu, flags, item.id, uintptr(unsafe.Pointer(txt)))
	}

	dpi := windowDPI(hwnd)
	pt := winPoint{X: int32(picker.X * dpi / 96), Y: int32((picker.Y + picker.H) * dpi / 96)}
	procClientToScreen.Call(hwnd, uintptr(unsafe.Pointer(&pt)))
	procSetForegroundWindow.Call(hwnd)
	cmd, _, _ := procTrackPopupMenuEx.Call(menu, tpmReturnCmd|tpmRightButton, uintptr(pt.X), uintptr(pt.Y), hwnd, 0)
	for _, item := range items {
		if cmd == item.id && item.view != cur && m.cb.SetView != nil {
			next := item.view
			go m.cb.SetView(next)
		}
	}
}

func (m *Manager) showContextMenu(hwnd uintptr, lParam uintptr) {
	menu, _, _ := procCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	defer procDestroyMenu.Call(menu)
	addItem := func(id uintptr, label string) {
		txt, _ := windows.UTF16PtrFromString(label)
		procAppendMenuW.Call(menu, mfString, id, uintptr(unsafe.Pointer(txt)))
	}
	addItem(1, "Open dashboard")
	addItem(2, "Settings")
	procAppendMenuW.Call(menu, mfSeparator, 0, 0)
	addItem(3, "Close widget")

	pt := winPoint{X: int32(int16(lParam & 0xFFFF)), Y: int32(int16((lParam >> 16) & 0xFFFF))}
	procClientToScreen.Call(hwnd, uintptr(unsafe.Pointer(&pt)))
	procSetForegroundWindow.Call(hwnd)
	cmd, _, _ := procTrackPopupMenuEx.Call(menu, tpmReturnCmd|tpmRightButton, uintptr(pt.X), uintptr(pt.Y), hwnd, 0)
	switch cmd {
	case 1:
		if m.cb.OpenDashboard != nil {
			go m.cb.OpenDashboard()
		}
	case 2:
		if m.cb.OpenSettings != nil {
			go m.cb.OpenSettings()
		}
	case 3:
		if m.cb.CloseByUser != nil {
			go m.cb.CloseByUser()
		}
	}
}

func (m *Manager) scheduleBoundsSave(hwnd uintptr) {
	if m.cb.SaveBounds == nil {
		return
	}
	var rc winRect
	procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
	dpi := windowDPI(hwnd)
	x := int(rc.Left)
	y := int(rc.Top)
	w := max(MinWidth, int(rc.Right-rc.Left)*96/dpi)
	h := max(MinHeight, int(rc.Bottom-rc.Top)*96/dpi)

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.boundsTimer != nil {
		m.boundsTimer.Stop()
	}
	m.boundsTimer = time.AfterFunc(250*time.Millisecond, func() {
		m.mu.Lock()
		active := m.running && !m.closed && m.cfg.Enabled
		m.mu.Unlock()
		if active {
			m.cb.SaveBounds(x, y, w, h)
		}
	})
}

func (m *Manager) paint(hwnd uintptr) {
	var ps paintStruct
	hdc, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	defer procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	if hdc == 0 {
		return
	}

	var rc winRect
	procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
	physW := int(rc.Right - rc.Left)
	physH := int(rc.Bottom - rc.Top)
	if physW <= 0 || physH <= 0 {
		return
	}
	dpi := windowDPI(hwnd)

	m.mu.Lock()
	shownH := physH
	if m.shown != 0 {
		shownH = min(m.shown, physH)
	}
	opening := m.dock.opening
	needRender := m.dirtyFrame || !m.matchesSize(physW, physH)
	// Consume this update before rendering. A concurrent Refresh or Sync
	// will set the flag for the following paint.
	m.dirtyFrame = false
	cfg := m.cfg
	scrollY := m.scrollY
	hoverID := m.hoverID
	m.mu.Unlock()

	if needRender && m.renderer != nil {
		var data analytics.WidgetView
		if cfg.DisplayOffHint == "" && m.cb.FetchData != nil {
			data = m.cb.FetchData()
		}
		layout := Build(State{
			Width:          physW,
			Height:         physH,
			View:           cfg.View,
			Pinned:         !cfg.Unpinned,
			DisplayOffHint: cfg.DisplayOffHint,
			ScrollY:        scrollY,
			HoverID:        hoverID,
			Opening:        opening,
			Icons:          m.icons,
			Data:           data,
		}, dpi)
		ok := m.prepareBitmap(layout, physW, physH)
		m.mu.Lock()
		if ok {
			m.layout = layout
			if m.cfg.View == cfg.View {
				m.scrollY = layout.ScrollY
			}
		} else {
			m.dirtyFrame = true
		}
		m.mu.Unlock()
	}

	if !m.matchesSize(physW, physH) {
		return
	}
	// The footer stays at the bottom edge while the rest is cut off.
	foot := min(footerHeight*dpi/96, shownH)
	m.blit(hdc, physW, 0, 0, shownH-foot)
	m.blit(hdc, physW, shownH-foot, physH-foot, foot)
}

// blit copies whole rows of the last frame to the window.
func (m *Manager) blit(hdc uintptr, width, to, from, rows int) {
	if rows <= 0 {
		return
	}
	bmi := bitmapInfoHeader{
		Size:        uint32(unsafe.Sizeof(bitmapInfoHeader{})),
		Width:       int32(width),
		Height:      -int32(rows), // top-down DIB
		Planes:      1,
		BitCount:    32,
		Compression: 0, // BI_RGB
	}
	procSetDIBitsToDevice.Call(
		hdc,
		0, uintptr(to), uintptr(width), uintptr(rows),
		0, 0, 0, uintptr(rows),
		uintptr(unsafe.Pointer(&m.bitmap.Pix[from*width*4])),
		uintptr(unsafe.Pointer(&bmi)),
		0, // DIB_RGB_COLORS
	)
}

func lparamPtr(v uintptr) unsafe.Pointer {
	return *(*unsafe.Pointer)(unsafe.Pointer(&v))
}

func (m *Manager) matchesSize(w, h int) bool {
	return m.bitmap != nil && m.bitmap.Rect.Size() == image.Pt(w, h)
}

// Only the widget thread paints and replaces the current layout. A failed
// parse or size check leaves the previous native bitmap readable.
func (m *Manager) prepareBitmap(layout Layout, width, height int) bool {
	dst := m.bitmap
	if !m.matchesSize(width, height) {
		dst = image.NewRGBA(image.Rect(0, 0, width, height))
	} else if bytes.Equal(layout.SVG, m.layout.SVG) {
		return true
	}
	if err := m.renderer.RenderSVGInto(layout.SVG, width, height, dst); err != nil {
		return false
	}
	swapRedBlue(dst.Pix)
	m.bitmap = dst
	return true
}

func swapRedBlue(pixels []byte) {
	for i := 0; i+3 < len(pixels); i += 4 {
		pixels[i], pixels[i+2] = pixels[i+2], pixels[i]
	}
}
