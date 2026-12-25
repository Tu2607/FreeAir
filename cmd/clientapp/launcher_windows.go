package main

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"

	"freeair/internal/clientwin"
	"freeair/internal/settings"
)

const idPair = 100

// launcher is the app's main window. It implements ui.
type launcher struct {
	*panel
	app *app

	address, port, buffer, bitrate, fullscreen, connect, pair, cancel, status uintptr

	closed chan struct{} // closed when the window is destroyed
	mu     sync.Mutex
	calls  []func()
}

// newLauncher creates the window, still hidden. The calling thread must be
// locked and becomes the UI thread.
func newLauncher(a *app, f form, status string) (*launcher, error) {
	if err := clientwin.EnableDPIAwareness(); err != nil {
		return nil, err
	}
	p, err := newPanel("FreeAir", wsCaption|wsSysMenu|wsMinimizeBox, 0)
	if err != nil {
		return nil, err
	}
	l := &launcher{panel: p, app: a, closed: make(chan struct{})}

	const fieldX, fieldHeight, buttonWidth, buttonHeight = 112, 24, 96, 28
	label := func(name string, y int32) { p.add("STATIC", name, 0, 0, 0, 16, y+4, fieldX-24, 18) }
	label("Mac address", 16)
	l.address = p.add("EDIT", f.address, wsTabStop|esAutoHScroll, wsExClient, 0, fieldX, 16, 176, fieldHeight)
	label("Port", 48)
	l.port = p.add("EDIT", f.port, wsTabStop|esAutoHScroll|esNumber, wsExClient, 0, fieldX, 48, 72, fieldHeight)
	label("Buffer", 80)
	// The height of a box includes its list.
	l.buffer = p.add("COMBOBOX", "", wsTabStop|wsVScroll|cbsDropDown, 0, 0, fieldX, 80, 96, 120)
	label("Bitrate", 112)
	l.bitrate = p.add("COMBOBOX", "", wsTabStop|wsVScroll|cbsDropDown, 0, 0, fieldX, 112, 96, 120)
	l.fullscreen = p.add("BUTTON", "Fullscreen on connect", wsTabStop|bsAutoCheckbox, 0, 0, fieldX, 144, 200, 20)
	l.connect = p.add("BUTTON", "Connect", wsTabStop|bsDefButton, 0, idOK, 16, 180, buttonWidth, buttonHeight)
	l.pair = p.add("BUTTON", "Pair…", wsTabStop|bsPushButton, 0, idPair, 120, 180, buttonWidth, buttonHeight)
	l.cancel = p.add("BUTTON", "Cancel", wsTabStop|bsPushButton, 0, idCancel, 224, 180, buttonWidth, buttonHeight)
	l.status = p.add("STATIC", status, ssNoPrefix|ssEditControl, 0, 0, 16, 224, 408, 104)
	if p.err != nil {
		procDestroyWindow.Call(p.hwnd)
		return nil, p.err
	}
	for _, name := range []string{"0 frames", "1 frame", "2 frames"} {
		procSendMessage.Call(l.buffer, cbAddString, 0, uintptr(unsafe.Pointer(text(name))))
	}
	procSendMessage.Call(l.buffer, cbSetCurSel, uintptr(f.buffer), 0)
	for _, mbps := range settings.Bitrates {
		procSendMessage.Call(l.bitrate, cbAddString, 0, uintptr(unsafe.Pointer(text(fmt.Sprintf("%d Mbps", mbps)))))
	}
	procSendMessage.Call(l.bitrate, cbSetCurSel, uintptr(slices.Index(settings.Bitrates, f.bitrate)), 0)
	if f.fullscreen {
		procSendMessage.Call(l.fullscreen, bmSetCheck, 1, 0)
	}
	procSendMessage.Call(l.address, emLimitText, 45, 0) // the longest IPv6 address
	procSendMessage.Call(l.port, emLimitText, 5, 0)
	procEnableWindow.Call(l.cancel, 0)

	p.defaultID, p.focus = idOK, l.address
	p.command = func(id uintptr) {
		switch id {
		case idOK:
			a.connect(l.form())
		case idPair:
			a.pair(l.form())
		case idCancel:
			a.stop()
		}
	}
	p.closing = func() { a.close(l.form()) }
	p.gone = func() {
		close(l.closed)
		procPostQuitMessage.Call(0)
	}
	p.call = l.runCalls
	p.width, p.height = 440, 336
	width, height := p.outerSize()
	procSetWindowPos.Call(p.hwnd, 0, 0, 0, uintptr(width), uintptr(height), swpNoMove|swpNoZOrder|swpNoActivate)
	return l, nil
}

// form reads the fields on the UI thread.
func (l *launcher) form() form {
	read := func(hwnd uintptr) string {
		var buffer [64]uint16
		procSendMessage.Call(hwnd, wmGetText, uintptr(len(buffer)), uintptr(unsafe.Pointer(&buffer[0])))
		return windows.UTF16ToString(buffer[:])
	}
	buffer, _, _ := procSendMessage.Call(l.buffer, cbGetCurSel, 0, 0)
	bitrate, _, _ := procSendMessage.Call(l.bitrate, cbGetCurSel, 0, 0)
	bitrate = min(bitrate, uintptr(len(settings.Bitrates)-1)) // -1 means that nothing is selected
	checked, _, _ := procSendMessage.Call(l.fullscreen, bmGetCheck, 0, 0)
	return form{address: read(l.address), port: read(l.port), buffer: int(int32(buffer)),
		bitrate: settings.Bitrates[bitrate], fullscreen: checked == 1}
}

// post queues fn for the UI thread. A sent message, unlike a posted one, also
// arrives while the user moves the window or has a list open.
func (l *launcher) post(fn func()) {
	select {
	case <-l.closed:
		return
	default:
	}
	l.mu.Lock()
	l.calls = append(l.calls, fn)
	l.mu.Unlock()
	procSendNotifyMessage.Call(l.hwnd, wmCall, 0, 0)
}

func (l *launcher) runCalls() {
	for {
		l.mu.Lock()
		if len(l.calls) == 0 {
			l.mu.Unlock()
			return
		}
		fn := l.calls[0]
		l.calls = l.calls[1:]
		l.mu.Unlock()
		fn()
	}
}

func (l *launcher) SetBusy(busy bool) {
	l.post(func() {
		var cancel, fields uintptr = 0, 1
		next := l.connect
		if busy {
			cancel, fields = 1, 0
			// Not the Cancel button: a second press of Enter would stop the
			// connection that the first one started. Esc still cancels.
			next = l.hwnd
		}
		procEnableWindow.Call(l.connect, fields)
		l.focusOn(next) // a disabled control must not keep the keyboard
		for _, hwnd := range []uintptr{l.address, l.port, l.buffer, l.bitrate, l.fullscreen, l.pair} {
			procEnableWindow.Call(hwnd, fields)
		}
		procEnableWindow.Call(l.cancel, cancel)
	})
}

func (l *launcher) SetStatus(status string) {
	l.post(func() { procSetWindowText.Call(l.status, uintptr(unsafe.Pointer(text(status)))) })
}

func (l *launcher) Hide() {
	l.post(func() { procShowWindow.Call(l.hwnd, swHide) })
}

func (l *launcher) Show() {
	l.post(func() {
		if visible, _, _ := procIsWindowVisible.Call(l.hwnd); visible != 0 {
			return // it was never hidden, so leave it where the user has it
		}
		procShowWindow.Call(l.hwnd, swRestore)
		// Windows can refuse the foreground if the user last used another app.
		// The launcher then still appears above the other windows.
		for _, position := range []uintptr{hwndTopmost, hwndNotTopmost} {
			procSetWindowPos.Call(l.hwnd, position, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
		}
		procSetForegroundWindow.Call(l.hwnd)
	})
}

func (l *launcher) Quit() {
	l.post(func() { procDestroyWindow.Call(l.hwnd) })
}

func (l *launcher) Ask(ctx context.Context, title, question string) bool {
	answer := make(chan bool, 1)
	var dialog *panel // used only on the UI thread
	l.post(func() { dialog = l.openDialog(title, question, answer) })
	select {
	case yes := <-answer:
		return yes
	case <-ctx.Done():
		l.post(func() {
			if dialog != nil && panels[dialog.hwnd] == dialog {
				l.closeDialog(dialog)
			}
		})
	case <-l.closed:
	}
	return false
}

// openDialog asks a question in a window that blocks the launcher. The first
// answer counts. Everything except the Yes button answers No.
func (l *launcher) openDialog(title, question string, answer chan<- bool) *panel {
	reply := func(yes bool) {
		select {
		case answer <- yes:
		default:
		}
	}
	d, err := newPanel(title, wsCaption|wsSysMenu, l.hwnd)
	if err != nil {
		reply(false)
		return nil
	}
	const textWidth, buttonWidth, buttonHeight = 408, 96, 28
	d.width = textWidth + 32
	textHeight := d.textHeight(question, textWidth)
	d.height = textHeight + buttonHeight + 40
	d.add("STATIC", question, ssNoPrefix|ssEditControl, 0, 0, 16, 16, textWidth, textHeight)
	y := textHeight + 24
	// No letter is underlined, so that a key typed too early cannot say Yes.
	d.add("BUTTON", "Yes", wsTabStop|bsPushButton, 0, idYes, d.width-2*buttonWidth-24, y, buttonWidth, buttonHeight)
	d.focus = d.add("BUTTON", "No", wsTabStop|bsDefButton, 0, idCancel, d.width-buttonWidth-16, y, buttonWidth, buttonHeight)
	d.defaultID = idCancel
	d.command = func(id uintptr) {
		if id == idYes || id == idCancel {
			reply(id == idYes)
			l.closeDialog(d)
		}
	}
	d.closing = func() { l.closeDialog(d) }
	d.gone = func() { reply(false) }
	if d.err != nil { // never ask with a part of the question missing
		l.closeDialog(d)
		return nil
	}
	if minimized, _, _ := procIsIconic.Call(l.hwnd); minimized != 0 {
		procShowWindow.Call(l.hwnd, swRestore) // it would hide the dialog
	}
	procEnableWindow.Call(l.hwnd, 0)
	d.center(l.hwnd)
	procShowWindow.Call(d.hwnd, swShow)
	procSetForegroundWindow.Call(d.hwnd)
	return d
}

func (l *launcher) closeDialog(d *panel) {
	// The launcher must be enabled first, or Windows activates another app.
	procEnableWindow.Call(l.hwnd, 1)
	procDestroyWindow.Call(d.hwnd)
}
