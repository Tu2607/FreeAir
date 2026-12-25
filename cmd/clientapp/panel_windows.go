package main

import (
	"fmt"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// NewLazySystemDLL looks only in System32.
var (
	comctl32 = windows.NewLazySystemDLL("comctl32.dll")
	gdi32    = windows.NewLazySystemDLL("gdi32.dll")
	user32   = windows.NewLazySystemDLL("user32.dll")

	procInitCommonControlsEx = comctl32.NewProc("InitCommonControlsEx")

	procCreateFontIndirect = gdi32.NewProc("CreateFontIndirectW")
	procDeleteObject       = gdi32.NewProc("DeleteObject")
	procSelectObject       = gdi32.NewProc("SelectObject")

	procAdjustWindowRectExForDpi   = user32.NewProc("AdjustWindowRectExForDpi")
	procCreateWindowEx             = user32.NewProc("CreateWindowExW")
	procDefWindowProc              = user32.NewProc("DefWindowProcW")
	procDestroyWindow              = user32.NewProc("DestroyWindow")
	procDispatchMessage            = user32.NewProc("DispatchMessageW")
	procDrawText                   = user32.NewProc("DrawTextW")
	procEnableWindow               = user32.NewProc("EnableWindow")
	procGetActiveWindow            = user32.NewProc("GetActiveWindow")
	procGetAncestor                = user32.NewProc("GetAncestor")
	procGetDC                      = user32.NewProc("GetDC")
	procGetDpiForWindow            = user32.NewProc("GetDpiForWindow")
	procGetFocus                   = user32.NewProc("GetFocus")
	procGetMessage                 = user32.NewProc("GetMessageW")
	procGetMonitorInfo             = user32.NewProc("GetMonitorInfoW")
	procIsDialogMessage            = user32.NewProc("IsDialogMessageW")
	procIsIconic                   = user32.NewProc("IsIconic")
	procIsWindowVisible            = user32.NewProc("IsWindowVisible")
	procLoadCursor                 = user32.NewProc("LoadCursorW")
	procMonitorFromWindow          = user32.NewProc("MonitorFromWindow")
	procPostQuitMessage            = user32.NewProc("PostQuitMessage")
	procRegisterClass              = user32.NewProc("RegisterClassW")
	procReleaseDC                  = user32.NewProc("ReleaseDC")
	procSendMessage                = user32.NewProc("SendMessageW")
	procSendNotifyMessage          = user32.NewProc("SendNotifyMessageW")
	procSetFocus                   = user32.NewProc("SetFocus")
	procSetForegroundWindow        = user32.NewProc("SetForegroundWindow")
	procSetWindowPos               = user32.NewProc("SetWindowPos")
	procSetWindowText              = user32.NewProc("SetWindowTextW")
	procShowWindow                 = user32.NewProc("ShowWindow")
	procSystemParametersInfoForDpi = user32.NewProc("SystemParametersInfoForDpi")
	procTranslateMessage           = user32.NewProc("TranslateMessage")
)

const (
	wmDestroy    = 0x0002
	wmActivate   = 0x0006
	wmClose      = 0x0010
	wmGetText    = 0x000D
	wmSetFont    = 0x0030
	wmNCDestroy  = 0x0082
	wmCommand    = 0x0111
	wmDPIChanged = 0x02E0
	dmGetDefID   = 0x0400
	wmCall       = 0x8000 + 1 // WM_APP + 1: run the queued calls

	bmGetCheck     = 0x00F0
	bmSetCheck     = 0x00F1
	emLimitText    = 0x00C5
	cbAddString    = 0x0143
	cbGetCurSel    = 0x0147
	cbSetCurSel    = 0x014E
	dcHasDefID     = 0x534B
	bsPushButton   = 0x0000
	bsDefButton    = 0x0001
	bsAutoCheckbox = 0x0003
	esAutoHScroll  = 0x0080
	esNumber       = 0x2000
	cbsDropDown    = 0x0003 // CBS_DROPDOWNLIST
	ssNoPrefix     = 0x0080
	ssEditControl  = 0x2000 // wraps long words

	wsChild       = 0x40000000
	wsVisible     = 0x10000000
	wsCaption     = 0x00C00000
	wsSysMenu     = 0x00080000
	wsTabStop     = 0x00010000
	wsMinimizeBox = 0x00020000
	wsVScroll     = 0x00200000
	wsExClient    = 0x00000200 // sunken edge

	swpNoSize     = 0x0001
	swpNoMove     = 0x0002
	swpNoZOrder   = 0x0004
	swpNoActivate = 0x0010

	dtFlags = 0x0010 | 0x0400 | 0x0800 | 0x2000 // word break, measure only, no prefix, as an edit control

	cwUseDefault          = 0x80000000
	idcArrow              = 32512
	colorButtonFace       = 15
	gaRoot                = 2
	monitorNearest        = 2
	spiNonClientMetrics   = 0x0029
	standardClasses       = 0x4000 // ICC_STANDARD_CLASSES
	swHide                = 0
	swShow                = 5
	swRestore             = 9
	hwndTopmost           = ^uintptr(0) // -1
	hwndNotTopmost        = ^uintptr(1) // -2
	idOK, idCancel, idYes = 1, 2, 6
)

type rect struct{ left, top, right, bottom int32 }

type message struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	x, y    int32
	private uint32
}

type wndClass struct {
	style      uint32
	wndProc    uintptr
	clsExtra   int32
	wndExtra   int32
	instance   windows.Handle
	icon       windows.Handle
	cursor     uintptr
	background uintptr
	menuName   *uint16
	className  *uint16
}

type monitorInfo struct {
	size    uint32
	monitor rect
	work    rect
	flags   uint32
}

type logFont struct {
	height, width, escapement, orientation, weight int32
	attributes                                     [8]byte
	faceName                                       [32]uint16
}

type nonClientMetrics struct {
	size                                   uint32
	borderWidth, scrollWidth, scrollHeight int32
	captionWidth, captionHeight            int32
	captionFont                            logFont
	smallCaptionWidth, smallCaptionHeight  int32
	smallCaptionFont                       logFont
	menuWidth, menuHeight                  int32
	menuFont, statusFont, messageFont      logFont
	paddedBorderWidth                      int32
}

// panel is a window of a fixed size with ordinary controls. Its measures are in
// units of 1/96 inch. Only the UI thread uses it.
type panel struct {
	hwnd      uintptr
	style     uintptr
	width     int32 // of the client area
	height    int32
	dpi       int32
	font      uintptr
	controls  []control
	focus     uintptr // gets the keyboard when the window becomes active
	defaultID uintptr // of the button that Enter presses
	err       error   // from creating a control

	command func(id uintptr) // a button, Enter or Esc
	closing func()           // the user wants to close the window
	gone    func()           // the window is being destroyed
	call    func()           // runs calls from other threads; optional
}

type control struct {
	hwnd                uintptr
	x, y, width, height int32
}

const panelClass = "FreeAirPanel"

// panels finds the panel of a window message.
var panels = map[uintptr]*panel{}

var registerPanel = sync.OnceValues(func() (windows.Handle, error) {
	// This loads the library that draws the current visual style. Without it the
	// controls still work and only look older.
	classes := struct{ size, classes uint32 }{8, standardClasses}
	if procInitCommonControlsEx.Find() == nil {
		procInitCommonControlsEx.Call(uintptr(unsafe.Pointer(&classes)))
	}
	name, err := windows.UTF16PtrFromString(panelClass)
	if err != nil {
		return 0, err
	}
	class := &wndClass{wndProc: windows.NewCallback(panelProc), background: colorButtonFace + 1, className: name}
	err = windows.GetModuleHandleEx(windows.GET_MODULE_HANDLE_EX_FLAG_UNCHANGED_REFCOUNT, nil, &class.instance)
	if err != nil {
		return 0, err
	}
	class.cursor, _, _ = procLoadCursor.Call(0, idcArrow)
	if atom, _, err := procRegisterClass.Call(uintptr(unsafe.Pointer(class))); atom == 0 {
		return 0, fmt.Errorf("register window class: %w", err)
	}
	return class.instance, nil
})

// newPanel creates a hidden window. Set the callbacks and add controls before
// showing it.
func newPanel(title string, style, owner uintptr) (*panel, error) {
	instance, err := registerPanel()
	if err != nil {
		return nil, err
	}
	hwnd, _, err := procCreateWindowEx.Call(0, uintptr(unsafe.Pointer(text(panelClass))), uintptr(unsafe.Pointer(text(title))), style,
		cwUseDefault, cwUseDefault, 100, 100, owner, 0, uintptr(instance), 0)
	if hwnd == 0 {
		return nil, fmt.Errorf("create window: %w", err)
	}
	p := &panel{hwnd: hwnd, style: style, focus: hwnd,
		command: func(uintptr) {}, closing: func() {}, gone: func() {}}
	panels[hwnd] = p
	dpi, _, _ := procGetDpiForWindow.Call(hwnd)
	p.setDPI(int32(dpi))
	return p, nil
}

// text converts s for Windows. Text that contains a zero is dropped.
func text(s string) *uint16 {
	p, err := windows.UTF16PtrFromString(s)
	if err != nil {
		return new(uint16)
	}
	return p
}

func (p *panel) scale(n int32) int32 { return (n*p.dpi + 48) / 96 }

func (p *panel) add(class, label string, style, exStyle, id uintptr, x, y, width, height int32) uintptr {
	hwnd, _, err := procCreateWindowEx.Call(exStyle, uintptr(unsafe.Pointer(text(class))), uintptr(unsafe.Pointer(text(label))), wsChild|wsVisible|style,
		uintptr(p.scale(x)), uintptr(p.scale(y)), uintptr(p.scale(width)), uintptr(p.scale(height)), p.hwnd, id, 0, 0)
	if hwnd == 0 {
		p.err = fmt.Errorf("create %s control: %w", class, err)
		return 0
	}
	procSendMessage.Call(hwnd, wmSetFont, p.font, 0)
	p.controls = append(p.controls, control{hwnd, x, y, width, height})
	return hwnd
}

// setDPI switches to the system's message font for dpi and moves the controls.
func (p *panel) setDPI(dpi int32) {
	old := p.font
	p.dpi = dpi
	metrics := nonClientMetrics{size: uint32(unsafe.Sizeof(nonClientMetrics{}))}
	procSystemParametersInfoForDpi.Call(spiNonClientMetrics, uintptr(metrics.size), uintptr(unsafe.Pointer(&metrics)), 0, uintptr(dpi))
	p.font, _, _ = procCreateFontIndirect.Call(uintptr(unsafe.Pointer(&metrics.messageFont)))
	for _, c := range p.controls {
		procSendMessage.Call(c.hwnd, wmSetFont, p.font, 0)
		procSetWindowPos.Call(c.hwnd, 0, uintptr(p.scale(c.x)), uintptr(p.scale(c.y)),
			uintptr(p.scale(c.width)), uintptr(p.scale(c.height)), swpNoZOrder|swpNoActivate)
	}
	if old != 0 {
		procDeleteObject.Call(old)
	}
}

// outerSize adds the window frame to the client size.
func (p *panel) outerSize() (width, height int32) {
	r := rect{right: p.scale(p.width), bottom: p.scale(p.height)}
	procAdjustWindowRectExForDpi.Call(uintptr(unsafe.Pointer(&r)), p.style, 0, 0, uintptr(p.dpi))
	return r.right - r.left, r.bottom - r.top
}

// center puts the window in the middle of the owner's screen.
func (p *panel) center(owner uintptr) {
	monitor, _, _ := procMonitorFromWindow.Call(owner, monitorNearest)
	info := monitorInfo{size: uint32(unsafe.Sizeof(monitorInfo{}))}
	procGetMonitorInfo.Call(monitor, uintptr(unsafe.Pointer(&info)))
	for range 2 { // moving to another screen can change the scale and so the size
		width, height := p.outerSize()
		x := max(info.work.left, (info.work.left+info.work.right-width)/2)
		y := max(info.work.top, (info.work.top+info.work.bottom-height)/2)
		procSetWindowPos.Call(p.hwnd, 0, uintptr(x), uintptr(y), uintptr(width), uintptr(height), swpNoZOrder|swpNoActivate)
	}
}

// textHeight measures wrapped text in the panel's font, with a line to spare.
func (p *panel) textHeight(s string, width int32) int32 {
	dc, _, _ := procGetDC.Call(p.hwnd)
	old, _, _ := procSelectObject.Call(dc, p.font)
	r := rect{right: p.scale(width)}
	procDrawText.Call(dc, uintptr(unsafe.Pointer(text(s))), ^uintptr(0), uintptr(unsafe.Pointer(&r)), dtFlags)
	procSelectObject.Call(dc, old)
	procReleaseDC.Call(p.hwnd, dc)
	return r.bottom*96/p.dpi + 16
}

// focusOn moves the keyboard now, or when the window next becomes active.
func (p *panel) focusOn(hwnd uintptr) {
	p.focus = hwnd
	if active, _, _ := procGetActiveWindow.Call(); active == p.hwnd {
		procSetFocus.Call(hwnd)
	}
}

func panelProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	if p := panels[hwnd]; p != nil {
		if result, handled := p.handle(msg, wParam, lParam); handled {
			return result
		}
	}
	result, _, _ := procDefWindowProc.Call(hwnd, uintptr(msg), wParam, lParam)
	return result
}

func (p *panel) handle(msg uint32, wParam, lParam uintptr) (result uintptr, handled bool) {
	switch msg {
	case wmCall:
		if p.call != nil {
			p.call()
		}
	case wmCommand:
		if wParam>>16 != 0 {
			return 0, false // a change in a field
		}
		p.command(wParam & 0xFFFF)
	case dmGetDefID:
		return dcHasDefID<<16 | p.defaultID, true
	case wmActivate:
		// Windows does this only for its own dialogs.
		if wParam&0xFFFF == 0 {
			if focus, _, _ := procGetFocus.Call(); focus != 0 {
				p.focus = focus
			}
		} else {
			procSetFocus.Call(p.focus)
		}
	case wmDPIChanged:
		p.setDPI(int32(wParam & 0xFFFF))
		suggested := *(**rect)(unsafe.Pointer(&lParam)) // belongs to Windows
		width, height := p.outerSize()
		procSetWindowPos.Call(p.hwnd, 0, uintptr(suggested.left), uintptr(suggested.top),
			uintptr(width), uintptr(height), swpNoZOrder|swpNoActivate)
	case wmClose:
		p.closing()
	case wmDestroy:
		p.gone()
	case wmNCDestroy: // the controls are gone too
		delete(panels, p.hwnd)
		procDeleteObject.Call(p.font)
		return 0, false
	default:
		return 0, false
	}
	return 0, true
}

// pump handles the messages of every panel until PostQuitMessage. Tab, Enter and
// Esc work as in a dialog.
func pump() error {
	var m message
	for {
		got, _, err := procGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		switch int32(got) {
		case 0:
			return nil
		case -1:
			return fmt.Errorf("read window message: %w", err)
		}
		root, _, _ := procGetAncestor.Call(m.hwnd, gaRoot)
		if panels[root] != nil {
			if done, _, _ := procIsDialogMessage.Call(root, uintptr(unsafe.Pointer(&m))); done != 0 {
				continue
			}
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
	}
}
