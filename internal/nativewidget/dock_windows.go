//go:build windows

package nativewidget

import (
	"image"
	"time"
	"unsafe"
)

var (
	procSetWindowRgn    = user32.NewProc("SetWindowRgn")
	procSendMessageW    = user32.NewProc("SendMessageW")
	procIsZoomed        = user32.NewProc("IsZoomed")
	procSetLayeredAttrs = user32.NewProc("SetLayeredWindowAttributes")
	procCreateRectRgn   = gdi32.NewProc("CreateRectRgn")
	procDwmFlush        = dwmapi.NewProc("DwmFlush")
)

const (
	swHide       = 0
	swRestore    = 9
	swpNoZOrder  = 0x0004
	lwaAlpha     = 2
	openTime     = 600 * time.Millisecond
	closeTime    = 500 * time.Millisecond
	fadeTime     = 160 * time.Millisecond
	paintTimeout = 5 * time.Second
	defaultMainW = 1330 // without the widget column
	defaultMainH = 880
)

// dock tracks the main window. While it is open it draws the widget itself and
// the native widget window stays hidden. Guarded by Manager.mu, which is never
// held while moving a window: that waits for the window's own thread.
type dock struct {
	panel    uintptr // main window; 0 while it is closed or collapsed
	expanded bool    // the main window shows the widget
	closing  bool
	opening  bool          // from the click until the main window has its full size
	painted  chan struct{} // receives once the page has drawn its content
	home     image.Rectangle
	placed   image.Rectangle // where the last Expand put the main window
	size     image.Point     // last size chosen by the user, in logical pixels
}

// Expand grows the hidden main window out of the widget. It returns false when
// there is nothing to grow, and the caller shows the window itself.
func (m *Manager) Expand(panel uintptr, show func()) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.dock.panel = panel
	if m.hwnd == 0 || m.dock.expanded {
		return false
	}
	painted := make(chan struct{}, 1)
	m.dock.expanded, m.dock.closing, m.dock.opening, m.dock.painted = true, false, true, painted
	go m.expand(m.hwnd, panel, painted, show)
	return true
}

func (m *Manager) expand(widget, panel uintptr, painted chan struct{}, show func()) {
	m.dockMu.Lock()
	defer m.dockMu.Unlock()
	m.redraw(widget) // The handle answers the click at once.
	home := windowRect(widget)
	dpi := windowDPI(widget)
	m.mu.Lock()
	size := m.dock.size.Mul(dpi).Div(96)
	m.mu.Unlock()
	if size == (image.Point{}) {
		size = image.Pt(defaultMainW*dpi/96+home.Dx(), defaultMainH*dpi/96)
	}
	target := planOpen(workArea(home), home, size)
	m.mu.Lock()
	m.dock.home, m.dock.placed = home, target
	m.mu.Unlock()

	// Show the window cut down to nothing, so that the page draws its content first.
	setRegion(panel, image.Rectangle{})
	stack(panel, hwndTopmost) // Windows may refuse to activate it, so bring it to the front as well.
	if is(procIsZoomed, panel) {
		procShowWindow.Call(panel, swRestore)
	}
	place(panel, target)
	show()
	place(panel, target) // Moving to a monitor with another DPI resizes the window once.
	select {
	case <-painted:
	case <-time.After(paintTimeout):
	}

	stack(widget, hwndTopmost)
	m.slide(widget, panel, home, target, home.Min.X, target.Max.X-home.Dx(), home.Dx(), openTime)
	m.cb.OnMain(func() { clearRegion(panel) })
	stack(panel, hwndNoTopmost)
	fade(widget, 255, 0)
	procShowWindow.Call(widget, swHide)
	setAlpha(widget, 255)
	m.setShown(0)
	procSendMessageW.Call(widget, wmAppWhole, 0, 0)
	m.mu.Lock()
	m.dock.opening = false
	m.mu.Unlock()
}

// Painted is called when the page has drawn its content.
func (m *Manager) Painted() {
	m.mu.Lock()
	defer m.mu.Unlock()
	select {
	case m.dock.painted <- struct{}{}:
	default:
	}
}

// Collapse shrinks the main window back to the widget and hides it with hide.
func (m *Manager) Collapse(hide func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.hwnd == 0 || m.dock.panel == 0 || !m.dock.expanded || m.dock.closing {
		return
	}
	m.dock.closing = true
	go m.collapse(m.hwnd, m.dock.panel, hide)
}

func (m *Manager) collapse(widget, panel uintptr, hide func()) {
	m.dockMu.Lock()
	defer m.dockMu.Unlock()
	m.mu.Lock()
	home, placed := m.dock.home, m.dock.placed
	m.mu.Unlock()
	window := windowRect(panel)
	work := workArea(window)
	target := home
	if is(procIsZoomed, panel) {
		window = window.Intersect(work) // A maximized window extends past the screen.
	} else {
		target = planClose(work, window, placed, home)
		if window.Size() != placed.Size() {
			m.mu.Lock()
			m.dock.size = window.Size().Mul(96).Div(windowDPI(panel))
			m.mu.Unlock()
		}
	}
	column := widgetColumn(window, home.Dx())
	setCorners(widget, dwmwcpSquare)
	setAlpha(widget, 0)
	place(widget, column)
	procShowWindow.Call(widget, swShowNoActive)
	stack(widget, hwndTopmost)
	m.redraw(widget)
	fade(widget, 0, 255)
	m.slide(widget, panel, window, target, column.Min.X, target.Min.X, home.Dx(), closeTime)
	m.setShown(0)
	place(widget, target)
	m.redraw(widget)
	procSendMessageW.Call(widget, wmAppWhole, 0, 0)
	hide()

	m.mu.Lock()
	m.dock.panel, m.dock.expanded, m.dock.closing = 0, false, false
	unpinned := m.cfg.Unpinned
	m.mu.Unlock()
	if unpinned {
		stack(widget, hwndNoTopmost)
	}
	m.scheduleBoundsSave(widget)
}

// PanelClosed forgets the main window.
func (m *Manager) PanelClosed() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.dock.panel, m.dock.expanded = 0, false
}

func (m *Manager) redraw(widget uintptr) {
	m.mu.Lock()
	m.dirtyFrame = true
	m.mu.Unlock()
	procInvalidateRect.Call(widget, 0, 0)
	procUpdateWindow.Call(widget)
}

func (m *Manager) setShown(height int) {
	m.mu.Lock()
	m.shown = height
	m.mu.Unlock()
}

func stack(hwnd, after uintptr) {
	procSetWindowPos.Call(hwnd, after, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
}

// slide shows both windows through one growing or shrinking frame. Neither is
// resized on the way, so both are laid out only once.
func (m *Manager) slide(widget, panel uintptr, from, to image.Rectangle, columnFrom, columnTo, width int, duration time.Duration) {
	origin := windowRect(panel).Min
	height := max(from.Dy(), to.Dy())
	setCorners(widget, dwmwcpSquare) // Without it the shadow follows the part that is cut off.
	animate(duration, func(t float64) {
		frame := between(from, to, t)
		column := columnFrom + int(float64(columnTo-columnFrom)*t)
		m.setShown(frame.Dy())
		setRegion(widget, image.Rect(0, 0, width, frame.Dy()))
		place(widget, image.Rect(column, frame.Min.Y, column+width, frame.Min.Y+height))
		procInvalidateRect.Call(widget, 0, 0)
		procUpdateWindow.Call(widget)
		setRegion(panel, frame.Sub(origin))
	})
}

func fade(hwnd uintptr, from, to int) {
	animate(fadeTime, func(t float64) { setAlpha(hwnd, from+int(float64(to-from)*t)) })
}

func setAlpha(hwnd uintptr, alpha int) {
	procSetLayeredAttrs.Call(hwnd, 0, uintptr(alpha), lwaAlpha)
}

// animate calls step once per screen refresh with an eased 0 to 1.
func animate(duration time.Duration, step func(t float64)) {
	step(0)
	for start := time.Now(); ; {
		if hr, _, _ := procDwmFlush.Call(); hr != 0 {
			time.Sleep(10 * time.Millisecond)
		}
		elapsed := min(1, float64(time.Since(start))/float64(duration))
		step(ease(elapsed))
		if elapsed == 1 {
			return
		}
	}
}

// The system owns the region after SetWindowRgn.
func setRegion(hwnd uintptr, r image.Rectangle) {
	region, _, _ := procCreateRectRgn.Call(uintptr(r.Min.X), uintptr(r.Min.Y), uintptr(r.Max.X), uintptr(r.Max.Y))
	procSetWindowRgn.Call(hwnd, region, 1)
}

// clearRegion only takes effect on the thread that owns the window.
func clearRegion(hwnd uintptr) { procSetWindowRgn.Call(hwnd, 0, 1) }

func place(hwnd uintptr, r image.Rectangle) {
	procSetWindowPos.Call(hwnd, 0, uintptr(r.Min.X), uintptr(r.Min.Y), uintptr(r.Dx()), uintptr(r.Dy()), swpNoActivate|swpNoZOrder)
}

func is(state interface {
	Call(...uintptr) (uintptr, uintptr, error)
}, hwnd uintptr) bool {
	ret, _, _ := state.Call(hwnd)
	return ret != 0
}

func windowRect(hwnd uintptr) image.Rectangle {
	var rc winRect
	procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
	return rc.rectangle()
}

func (r winRect) rectangle() image.Rectangle {
	return image.Rect(int(r.Left), int(r.Top), int(r.Right), int(r.Bottom))
}

// workArea returns the work area of the monitor nearest to the center of r.
func workArea(r image.Rectangle) image.Rectangle {
	x, y := (r.Min.X+r.Max.X)/2, (r.Min.Y+r.Max.Y)/2
	monitor, _, _ := procMonitorFromPoint.Call(uintptr(uint32(int32(x)))|uintptr(uint32(int32(y)))<<32, monitorDefault)
	info := monitorInfo{Size: uint32(unsafe.Sizeof(monitorInfo{}))}
	procGetMonitorInfoW.Call(monitor, uintptr(unsafe.Pointer(&info)))
	return info.Work.rectangle()
}
