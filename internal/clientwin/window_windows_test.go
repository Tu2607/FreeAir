package clientwin

import (
	"errors"
	"runtime"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestWindowLifecycle(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	w, err := NewWindow(WindowOptions{Title: "FreeAir test", Redraw: func() {}, Close: func() {}})
	if err != nil {
		t.Fatal(err)
	}
	shown := make(chan error, 1)
	go func() {
		shown <- w.Show(640, 360)
		w.SetTitle("FreeAir test 2")
		w.Destroy()
		w.Destroy()
	}()
	if err := w.Run(); err != nil {
		t.Fatal(err)
	}
	if err := <-shown; err != nil {
		t.Fatal(err)
	}
	// Renderer.Close uses the same call, so it must not hang here.
	if err := w.call(func() {}); !errors.Is(err, errWindowClosed) {
		t.Fatalf("call after the loop ended: got %v", err)
	}
	w.Destroy()
}

// The desktop app opens a new window on a new thread for every session.
func TestManyWindows(t *testing.T) {
	getGuiResources := user32.NewProc("GetGuiResources")
	objects := func() uintptr {
		const userObjects = 1
		n, _, _ := getGuiResources.Call(uintptr(windows.CurrentProcess()), userObjects)
		return n
	}
	var before uintptr
	for i := range 50 {
		done := make(chan error, 1)
		go func() {
			runtime.LockOSThread() // the thread exits with this goroutine
			w, err := NewWindow(WindowOptions{Title: "FreeAir test", TakeFocus: true, Redraw: func() {}, Close: func() {}})
			if err != nil {
				done <- err
				return
			}
			if _, err := NewWindow(WindowOptions{Title: "second", Redraw: func() {}, Close: func() {}}); err == nil {
				t.Error("two windows were open at once")
			}
			shown := make(chan error, 1)
			go func() {
				shown <- w.Show(320, 180)
				w.Destroy()
			}()
			done <- errors.Join(w.Run(), <-shown)
		}()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("window %d: %v", i+1, err)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("window %d is stuck", i+1)
		}
		if i == 4 {
			before = objects()
		}
	}
	if after := objects(); after > before+5 {
		t.Errorf("window objects grew from %d to %d", before, after)
	}
}

func TestClockStep(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	w, err := NewWindow(WindowOptions{Title: "FreeAir clock test", Redraw: func() {}, Close: func() {}})
	if err != nil {
		t.Fatal(err)
	}
	const steps = 200
	var changes int
	begin := time.Now()
	for last := begin; changes < steps; {
		if now := time.Now(); now != last {
			last = now
			changes++
		}
	}
	mean := time.Since(begin) / steps
	go w.Destroy() // the clock can slow down again after this
	if err := w.Run(); err != nil {
		t.Fatal(err)
	}
	t.Logf("time.Now advances every %v on average", mean)
	if mean > 2*time.Millisecond {
		t.Errorf("clock step %v is too coarse for 60 fps playback", mean)
	}
}
