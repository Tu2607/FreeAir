package main

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"freeair/internal/transport"
	"freeair/internal/viewer"
)

var (
	procFindWindow      = user32.NewProc("FindWindowW")
	procGetDlgItem      = user32.NewProc("GetDlgItem")
	procIsWindow        = user32.NewProc("IsWindow")
	procIsWindowEnabled = user32.NewProc("IsWindowEnabled")
	procPostMessage     = user32.NewProc("PostMessageW")
)

func TestWin32Layouts(t *testing.T) {
	for _, s := range []struct {
		name      string
		got, want uintptr
	}{
		{"WNDCLASSW", unsafe.Sizeof(wndClass{}), 72},
		{"MSG", unsafe.Sizeof(message{}), 48},
		{"MONITORINFO", unsafe.Sizeof(monitorInfo{}), 40},
		{"LOGFONTW", unsafe.Sizeof(logFont{}), 92},
		{"NONCLIENTMETRICSW", unsafe.Sizeof(nonClientMetrics{}), 504},
	} {
		if s.got != s.want {
			t.Errorf("%s size = %d, want %d", s.name, s.got, s.want)
		}
	}
}

// openLauncher runs a launcher on a thread of its own until the test ends.
func openLauncher(t *testing.T, f form) (*launcher, *fakeStore) {
	t.Helper()
	a, _, s := newApp(t)
	opened, ended := make(chan *launcher), make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		l, err := newLauncher(a, f, "Ready.")
		if err != nil {
			ended <- err
			close(opened)
			return
		}
		a.ui = l
		l.Show()
		opened <- l
		ended <- pump()
	}()
	l := <-opened
	if l == nil {
		t.Fatal(<-ended)
	}
	t.Cleanup(func() {
		l.Quit()
		select {
		case err := <-ended:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(10 * time.Second):
			t.Error("the launcher did not quit")
		}
	})
	return l, s
}

// on runs fn on the UI thread and waits.
func (l *launcher) on(fn func()) {
	done := make(chan struct{})
	l.post(func() { fn(); close(done) })
	<-done
}

func windowText(hwnd uintptr) string {
	var buffer [512]uint16
	procSendMessage.Call(hwnd, wmGetText, uintptr(len(buffer)), uintptr(unsafe.Pointer(&buffer[0])))
	return windows.UTF16ToString(buffer[:])
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("still waiting: " + what)
		}
	}
}

func is(proc *windows.LazyProc, hwnd uintptr) bool {
	result, _, _ := proc.Call(hwnd)
	return result != 0
}

func TestLauncherFields(t *testing.T) {
	want := form{address: "192.168.1.50", port: "5000", buffer: 2, bitrate: 50, fullscreen: true}
	l, _ := openLauncher(t, want)
	var got form
	l.on(func() { got = l.form() })
	if got != want {
		t.Errorf("fields contain %+v, want %+v", got, want)
	}
	if !is(procIsWindowEnabled, l.connect) || is(procIsWindowEnabled, l.cancel) || !is(procIsWindowVisible, l.hwnd) {
		t.Error("wrong state after the start")
	}
}

func TestLauncherSession(t *testing.T) {
	l, s := openLauncher(t, valid)
	s.view = func(ctx context.Context, o viewer.Options) error {
		if is(procIsWindowEnabled, l.address) || is(procIsWindowEnabled, l.connect) || !is(procIsWindowEnabled, l.cancel) {
			t.Error("wrong state while connecting")
		}
		o.Shown()
		eventually(t, "the launcher hides", func() bool { return !is(procIsWindowVisible, l.hwnd) })
		return transport.ErrHostBusy
	}
	for range 3 {
		// Enter in the address field connects.
		const wmKeyDown, vkReturn = 0x0100, 0x0D
		procPostMessage.Call(l.address, wmKeyDown, vkReturn, 0)
		eventually(t, "the launcher returns", func() bool {
			return is(procIsWindowVisible, l.hwnd) && is(procIsWindowEnabled, l.connect) && strings.Contains(windowText(l.status), "busy")
		})
		l.SetStatus("")
	}
	if len(s.dialed) != 3 {
		t.Errorf("connected %d times, want 3", len(s.dialed))
	}
}

func TestLauncherCancelsAndCloses(t *testing.T) {
	l, s := openLauncher(t, valid)
	s.view = func(ctx context.Context, _ viewer.Options) error { return untilCancelled(ctx) }
	procPostMessage.Call(l.hwnd, wmCommand, idOK, 0)
	eventually(t, "Cancel is enabled", func() bool { return is(procIsWindowEnabled, l.cancel) })
	procPostMessage.Call(l.hwnd, wmCommand, idCancel, 0)
	eventually(t, "the session is cancelled", func() bool { return windowText(l.status) == "Cancelled." })

	procPostMessage.Call(l.hwnd, wmCommand, idOK, 0)
	eventually(t, "Cancel is enabled again", func() bool { return is(procIsWindowEnabled, l.cancel) })
	procPostMessage.Call(l.hwnd, wmClose, 0, 0)
	select {
	case <-l.closed:
	case <-time.After(10 * time.Second):
		t.Fatal("the launcher did not close")
	}
}

func TestQuestion(t *testing.T) {
	l, _ := openLauncher(t, valid)
	const wmKeyDown, vkReturn, vkEscape = 0x0100, 0x0D, 0x1B
	ctx, cancel := context.WithCancel(t.Context())
	for _, test := range []struct {
		name string
		act  func(dialog, no uintptr)
		want bool
	}{
		{"Enter", func(_, no uintptr) { procPostMessage.Call(no, wmKeyDown, vkReturn, 0) }, false},
		{"Esc", func(_, no uintptr) { procPostMessage.Call(no, wmKeyDown, vkEscape, 0) }, false},
		{"No", func(dialog, _ uintptr) { procPostMessage.Call(dialog, wmCommand, idCancel, 0) }, false},
		{"closing", func(dialog, _ uintptr) { procPostMessage.Call(dialog, wmClose, 0, 0) }, false},
		{"Yes", func(dialog, _ uintptr) { procPostMessage.Call(dialog, wmCommand, idYes, 0) }, true},
		{"end of time", func(_, _ uintptr) { cancel() }, false}, // must stay last
	} {
		t.Run(test.name, func(t *testing.T) {
			title := "FreeAir question " + test.name
			answer := make(chan bool, 1)
			go func() { answer <- l.Ask(ctx, title, strings.Repeat("A long question. ", 40)+"\n\nLast line.") }()
			var dialog uintptr
			eventually(t, "the dialog opens", func() bool {
				dialog, _, _ = procFindWindow.Call(uintptr(unsafe.Pointer(text(panelClass))), uintptr(unsafe.Pointer(text(title))))
				return dialog != 0 && is(procIsWindowVisible, dialog)
			})
			if is(procIsWindowEnabled, l.hwnd) {
				t.Error("the launcher is not blocked")
			}
			no, _, _ := procGetDlgItem.Call(dialog, idCancel)
			test.act(dialog, no)
			select {
			case got := <-answer:
				if got != test.want {
					t.Errorf("answer %v, want %v", got, test.want)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("no answer")
			}
			eventually(t, "the dialog closes", func() bool { return !is(procIsWindow, dialog) && is(procIsWindowEnabled, l.hwnd) })
		})
	}
}

func TestQuitAnswersNo(t *testing.T) {
	l, _ := openLauncher(t, valid)
	answer := make(chan error, 1)
	go func() {
		if l.Ask(t.Context(), "FreeAir quit question", "?") {
			answer <- errors.New("answered Yes")
		}
		answer <- nil
	}()
	eventually(t, "the dialog opens", func() bool { return !is(procIsWindowEnabled, l.hwnd) })
	l.Quit()
	if err := <-answer; err != nil {
		t.Error(err)
	}
	if l.Ask(t.Context(), "FreeAir late question", "?") {
		t.Error("a closed launcher answered Yes")
	}
}
