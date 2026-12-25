package clientwin

import (
	"errors"
	"fmt"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32 = windows.NewLazySystemDLL("user32.dll")

	procAdjustWindowRectExForDpi      = user32.NewProc("AdjustWindowRectExForDpi")
	procCreateWindowEx                = user32.NewProc("CreateWindowExW")
	procDefWindowProc                 = user32.NewProc("DefWindowProcW")
	procDestroyWindow                 = user32.NewProc("DestroyWindow")
	procDispatchMessage               = user32.NewProc("DispatchMessageW")
	procGetDpiForWindow               = user32.NewProc("GetDpiForWindow")
	procGetMessage                    = user32.NewProc("GetMessageW")
	procGetMonitorInfo                = user32.NewProc("GetMonitorInfoW")
	procGetWindowLongPtr              = user32.NewProc("GetWindowLongPtrW")
	procGetWindowRect                 = user32.NewProc("GetWindowRect")
	procLoadCursor                    = user32.NewProc("LoadCursorW")
	procMonitorFromWindow             = user32.NewProc("MonitorFromWindow")
	procPostQuitMessage               = user32.NewProc("PostQuitMessage")
	procRegisterClass                 = user32.NewProc("RegisterClassW")
	procSendNotifyMessage             = user32.NewProc("SendNotifyMessageW")
	procSetForegroundWindow           = user32.NewProc("SetForegroundWindow")
	procSetProcessDpiAwarenessContext = user32.NewProc("SetProcessDpiAwarenessContext")
	procSetWindowLongPtr              = user32.NewProc("SetWindowLongPtrW")
	procSetWindowPos                  = user32.NewProc("SetWindowPos")
	procSetWindowText                 = user32.NewProc("SetWindowTextW")
	procShowWindow                    = user32.NewProc("ShowWindow")
	procTranslateMessage              = user32.NewProc("TranslateMessage")
	procValidateRect                  = user32.NewProc("ValidateRect")
)

const (
	wmDestroy          = 0x0002
	wmSize             = 0x0005
	wmPaint            = 0x000F
	wmClose            = 0x0010
	wmKeyDown          = 0x0100
	wmSysKeyDown       = 0x0104
	wmSysChar          = 0x0106
	wmDPIChanged       = 0x02E0
	wmGetDPIScaledSize = 0x02E4
	wmCall             = 0x8000 + 1 // WM_APP + 1: run the queued calls

	vkReturn = 0x0D
	vkEscape = 0x1B
	vkF11    = 0x7A

	keyAltDown = 1 << 29 // WM_SYSKEYDOWN lParam
	keyRepeat  = 1 << 30

	wsPopup            = 0x80000000
	wsMinimize         = 0x20000000
	wsVisible          = 0x10000000
	wsOverlappedWindow = 0x00CF0000

	swpNoZOrder     = 0x0004
	swpNoActivate   = 0x0010
	swpFrameChanged = 0x0020
	swpShowWindow   = 0x0040

	gwlStyle                = ^uintptr(15) // -16
	perMonitorAwareV2       = ^uintptr(3)  // -4
	cwUseDefault            = 0x80000000
	idcArrow                = 32512
	swRestore               = 9
	monitorDefaultToNearest = 2
)

type wndClass struct {
	style      uint32
	wndProc    uintptr
	clsExtra   int32
	wndExtra   int32
	instance   windows.Handle
	icon       windows.Handle
	cursor     windows.Handle
	background windows.Handle
	menuName   *uint16
	className  *uint16
}

type message struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	x, y    int32
	private uint32
}

type monitorInfo struct {
	size    uint32
	monitor rect
	work    rect
	flags   uint32
}

type size struct{ width, height int32 }

var errWindowClosed = errors.New("the window has been destroyed")

// Window shows one stream, and only one can be open. The thread that calls
// NewWindow must be locked, call Run and stay the UI thread. Each window can have
// a thread of its own. Run ends only the message loop of its own thread.
type Window struct {
	hwnd    uintptr
	options WindowOptions
	closed  chan struct{} // closed on the UI thread when the window is destroyed

	mu    sync.Mutex
	calls []func()

	// The UI thread owns the rest.
	renderer   *nativeRenderer
	fullscreen bool
	windowed   rect // bordered position to return to from fullscreen
}

// activeWindow receives every message of the stream window. Only the UI thread
// uses it. The next window's thread starts after this one is done with it.
var activeWindow *Window

// EnableDPIAwareness makes every window of this process work in physical pixels.
// Call it before creating any other window. Windows accepts the setting once per
// process, so later calls return the first result.
var EnableDPIAwareness = sync.OnceValue(func() error {
	if err := procSetProcessDpiAwarenessContext.Find(); err != nil {
		return fmt.Errorf("FreeAir requires Windows 10 version 1703 or later: %w", err)
	}
	if ok, _, err := procSetProcessDpiAwarenessContext.Call(perMonitorAwareV2); ok == 0 {
		return fmt.Errorf("enable per-monitor DPI awareness: %w", err)
	}
	return nil
})

// registerClass runs once per process, because Go never frees a callback.
var registerClass = sync.OnceValues(func() (*wndClass, error) {
	if err := EnableDPIAwareness(); err != nil {
		return nil, err
	}
	name, err := windows.UTF16PtrFromString("FreeAirClient")
	if err != nil {
		return nil, err
	}
	class := &wndClass{wndProc: windows.NewCallback(windowProc), className: name}
	err = windows.GetModuleHandleEx(windows.GET_MODULE_HANDLE_EX_FLAG_UNCHANGED_REFCOUNT, nil, &class.instance)
	if err != nil {
		return nil, err
	}
	cursor, _, err := procLoadCursor.Call(0, idcArrow)
	if cursor == 0 {
		return nil, fmt.Errorf("load cursor: %w", err)
	}
	class.cursor = windows.Handle(cursor)
	if atom, _, err := procRegisterClass.Call(uintptr(unsafe.Pointer(class))); atom == 0 {
		return nil, fmt.Errorf("register window class: %w", err)
	}
	return class, nil
})

// NewWindow creates a hidden window. The renderer can attach before Show.
func NewWindow(o WindowOptions) (*Window, error) {
	if activeWindow != nil {
		return nil, errors.New("a window is already open")
	}
	class, err := registerClass()
	if err != nil {
		return nil, err
	}
	title, err := windows.UTF16PtrFromString(o.Title)
	if err != nil {
		return nil, err
	}
	// time.Now advances once per system clock tick, which can take 15.6 ms.
	// Playback needs 1 ms until the window is destroyed.
	if err := windows.TimeBeginPeriod(1); err != nil {
		return nil, fmt.Errorf("raise the clock rate: %w", err)
	}
	w := &Window{options: o, fullscreen: o.Fullscreen, closed: make(chan struct{})}
	activeWindow = w
	w.hwnd, _, err = procCreateWindowEx.Call(0, uintptr(unsafe.Pointer(class.className)),
		uintptr(unsafe.Pointer(title)), wsOverlappedWindow, cwUseDefault, cwUseDefault, 800, 600,
		0, 0, uintptr(class.instance), 0)
	if w.hwnd == 0 {
		activeWindow = nil
		windows.TimeEndPeriod(1)
		return nil, fmt.Errorf("create window: %w", err)
	}
	procGetWindowRect.Call(w.hwnd, uintptr(unsafe.Pointer(&w.windowed)))
	return w, nil
}

// Run pumps messages on the UI thread until Destroy.
func (w *Window) Run() error {
	var m message
	for {
		got, _, err := procGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		switch int32(got) {
		case 0:
			return nil
		case -1:
			procDestroyWindow.Call(w.hwnd)
			return fmt.Errorf("read window message: %w", err)
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
	}
}

// Show sizes the client area to the stream and shows the window, or updates the
// size of a window that is already visible. It waits for the UI thread.
func (w *Window) Show(width, height uint32) error {
	var err error
	if callErr := w.call(func() { err = w.show(int32(width), int32(height)) }); callErr != nil {
		return callErr
	}
	return err
}

// SetTitle changes the title without waiting for the UI thread.
func (w *Window) SetTitle(title string) {
	w.post(func() {
		if text, err := windows.UTF16PtrFromString(title); err == nil {
			procSetWindowText.Call(w.hwnd, uintptr(unsafe.Pointer(text)))
		}
	})
}

// Destroy closes the window and ends Run. It does not wait. Close the renderer
// first.
func (w *Window) Destroy() {
	w.post(func() { procDestroyWindow.Call(w.hwnd) })
}

// post queues fn for the UI thread. A sent message, unlike a posted one, needs
// no queue space, and it still arrives while the user drags or sizes the window.
func (w *Window) post(fn func()) {
	select {
	case <-w.closed:
		return
	default:
	}
	w.mu.Lock()
	w.calls = append(w.calls, fn)
	w.mu.Unlock()
	procSendNotifyMessage.Call(w.hwnd, wmCall, 0, 0)
}

// call runs fn on the UI thread and waits. It fails only once the window has
// been destroyed, so it cannot hang after the message loop ends.
func (w *Window) call(fn func()) error {
	done := make(chan struct{})
	w.post(func() {
		fn()
		close(done)
	})
	select {
	case <-done:
		return nil
	case <-w.closed:
		return errWindowClosed
	}
}

func (w *Window) runCalls() {
	w.mu.Lock()
	calls := w.calls
	w.calls = nil
	w.mu.Unlock()
	for _, fn := range calls {
		fn()
	}
}

func windowProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	if w := activeWindow; w != nil {
		if result, handled := w.handle(hwnd, msg, wParam, lParam); handled {
			return result
		}
	}
	result, _, _ := procDefWindowProc.Call(hwnd, uintptr(msg), wParam, lParam)
	return result
}

func (w *Window) handle(hwnd uintptr, msg uint32, wParam, lParam uintptr) (result uintptr, handled bool) {
	switch msg {
	case wmCall:
		w.runCalls()
	case wmSize:
		if w.renderer != nil {
			w.renderer.resize(uint32(lParam&0xFFFF), uint32(lParam>>16&0xFFFF))
		}
		w.options.Redraw()
	case wmPaint:
		procValidateRect.Call(hwnd, 0)
		w.options.Redraw()
	case wmKeyDown, wmSysKeyDown:
		switch {
		case wParam == vkEscape:
			w.options.Close()
		case wParam == vkF11, wParam == vkReturn && lParam&keyAltDown != 0:
			if lParam&keyRepeat == 0 {
				w.toggleFullscreen()
			}
		default:
			return 0, false
		}
	case wmSysChar:
		// Windows beeps if the character from Alt+Enter goes unhandled.
		return 0, wParam == vkReturn
	case wmGetDPIScaledSize:
		return w.keepClientSize(uint32(wParam), pointerTo[size](lParam)), true
	case wmDPIChanged:
		if w.fullscreen {
			_ = w.applyMode()
		} else {
			r := pointerTo[rect](lParam)
			_ = w.place(*r, swpNoZOrder|swpNoActivate)
		}
	case wmClose:
		w.options.Close()
	case wmDestroy:
		w.renderer = nil
		activeWindow = nil
		windows.TimeEndPeriod(1)
		close(w.closed)
		procPostQuitMessage.Call(0)
	default:
		return 0, false
	}
	return 0, true
}

// pointerTo reads a pointer that Windows passed in a message parameter. The
// memory belongs to Windows, so the garbage collector has no part in it.
func pointerTo[T any](param uintptr) *T {
	return *(**T)(unsafe.Pointer(&param))
}

func (w *Window) show(width, height int32) error {
	if w.style()&wsMinimize != 0 {
		procShowWindow.Call(w.hwnd, swRestore)
	}
	if !w.fullscreen {
		procGetWindowRect.Call(w.hwnd, uintptr(unsafe.Pointer(&w.windowed)))
	}
	dpi, _, _ := procGetDpiForWindow.Call(w.hwnd)
	outer, err := outerSize(width, height, uint32(dpi))
	if err != nil {
		return err
	}
	w.windowed.right = w.windowed.left + outer.width
	w.windowed.bottom = w.windowed.top + outer.height
	if err := w.applyMode(); err != nil {
		return err
	}
	if w.options.TakeFocus {
		w.options.TakeFocus = false // only once
		procSetForegroundWindow.Call(w.hwnd)
	}
	return nil
}

func (w *Window) toggleFullscreen() {
	if !w.fullscreen {
		procGetWindowRect.Call(w.hwnd, uintptr(unsafe.Pointer(&w.windowed)))
	}
	w.fullscreen = !w.fullscreen
	_ = w.applyMode() // the window stays usable at its old size
}

// applyMode covers the current monitor in fullscreen, or places the bordered
// window inside its work area. It also shows a hidden window.
func (w *Window) applyMode() error {
	monitor, _, _ := procMonitorFromWindow.Call(w.hwnd, monitorDefaultToNearest)
	info := monitorInfo{size: uint32(unsafe.Sizeof(monitorInfo{}))}
	if ok, _, err := procGetMonitorInfo.Call(monitor, uintptr(unsafe.Pointer(&info))); ok == 0 {
		return fmt.Errorf("read monitor size: %w", err)
	}
	style, target := uintptr(wsOverlappedWindow), fitWindow(info.work, w.windowed)
	if w.fullscreen {
		style, target = wsPopup, info.monitor
	}
	procSetWindowLongPtr.Call(w.hwnd, gwlStyle, style|w.style()&wsVisible)
	return w.place(target, swpFrameChanged|swpShowWindow)
}

func (w *Window) place(r rect, flags uintptr) error {
	ok, _, err := procSetWindowPos.Call(w.hwnd, 0, uintptr(r.left), uintptr(r.top),
		uintptr(r.right-r.left), uintptr(r.bottom-r.top), flags)
	if ok == 0 {
		return fmt.Errorf("place window: %w", err)
	}
	return nil
}

func (w *Window) style() uintptr {
	style, _, _ := procGetWindowLongPtr.Call(w.hwnd, gwlStyle)
	return style
}

// keepClientSize answers WM_GETDPISCALEDSIZE. Windows would scale the whole
// window with the DPI, but the stream is shown in physical pixels, so only the
// frame may change.
func (w *Window) keepClientSize(dpi uint32, window *size) uintptr {
	if w.fullscreen {
		return 0
	}
	current, _, _ := procGetDpiForWindow.Call(w.hwnd)
	before, err := outerSize(0, 0, uint32(current))
	if err != nil {
		return 0
	}
	after, err := outerSize(0, 0, dpi)
	if err != nil {
		return 0
	}
	window.width += after.width - before.width
	window.height += after.height - before.height
	return 1
}

// outerSize adds the bordered window frame to a client size.
func outerSize(width, height int32, dpi uint32) (size, error) {
	r := rect{right: width, bottom: height}
	ok, _, err := procAdjustWindowRectExForDpi.Call(uintptr(unsafe.Pointer(&r)), wsOverlappedWindow, 0, 0, uintptr(dpi))
	if ok == 0 {
		return size{}, fmt.Errorf("measure window frame: %w", err)
	}
	return size{r.right - r.left, r.bottom - r.top}, nil
}
