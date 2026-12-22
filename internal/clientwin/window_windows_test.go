package clientwin

import (
	"errors"
	"runtime"
	"testing"
	"time"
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

func TestClockStep(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	w, err := NewWindow(WindowOptions{Title: "FreeAir clock test", Redraw: func() {}, Close: func() {}})
	if err != nil {
		t.Fatal(err)
	}
	go w.Destroy()
	if err := w.Run(); err != nil {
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
	t.Logf("time.Now advances every %v on average", mean)
	if mean > 2*time.Millisecond {
		t.Errorf("clock step %v is too coarse for 60 fps playback", mean)
	}
}
