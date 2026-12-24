package capture

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"freeair/pkg/proto"
)

// These tests use the real display and encoder. They need Screen Recording
// permission for the terminal, so they run only with FREEAIR_CAPTURE=1.
func requireCapture(t *testing.T) {
	t.Helper()
	if os.Getenv("FREEAIR_CAPTURE") != "1" {
		t.Skip("set FREEAIR_CAPTURE=1 to capture the display (needs Screen Recording permission)")
	}
}

func startCapture(t *testing.T) *Capturer {
	t.Helper()
	c, err := Start(Options{FPS: 60, BitrateMbps: 100})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

// collect reads frames for d and checks the stream invariants.
func collect(t *testing.T, c *Capturer, d time.Duration) (frames int, idrPTS []uint64) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	var last uint64
	for {
		f, err := c.Next(ctx)
		if errors.Is(err, context.DeadlineExceeded) {
			return frames, idrPTS
		}
		if err != nil {
			t.Fatal(err)
		}
		switch {
		case frames == 0 && !f.IDR:
			t.Fatal("first frame is not an IDR")
		case f.IDR && !proto.IsGOPStart(f.Payload):
			t.Fatalf("frame %d: IDR without VPS, SPS and PPS", frames)
		case !f.IDR && proto.IsIDR(f.Payload):
			t.Fatalf("frame %d: unflagged IDR", frames)
		case frames > 0 && f.PTSMicros <= last:
			t.Fatalf("frame %d: PTS %d after %d", frames, f.PTSMicros, last)
		}
		if f.IDR {
			idrPTS = append(idrPTS, f.PTSMicros)
		}
		last = f.PTSMicros
		frames++
		f.Release()
	}
}

func TestDisplays(t *testing.T) {
	requireCapture(t)
	ds, err := Displays()
	if err != nil {
		t.Fatal(err)
	}
	if !ds[0].Main {
		t.Fatal("display 0 is not the main display")
	}
	for _, d := range ds {
		t.Logf("display %d: id %d, %dx%d, main %v", d.Index, d.ID, d.Width, d.Height, d.Main)
	}
}

func TestCaptureEncode(t *testing.T) {
	requireCapture(t)
	c := startCapture(t)
	frames, idrs := collect(t, c, 5*time.Second)
	if frames == 0 {
		t.Fatal("no frames in 5 s")
	}
	s := c.Stats()
	t.Logf("%d frames, %d IDRs, %d drops, %.1f MB, encode %.1f ms average", frames, len(idrs), s.Drops,
		float64(s.Bytes)/1e6, float64(s.EncodeTime/time.Microsecond)/float64(s.Frames)/1000)
}

func TestIdleRefresh(t *testing.T) {
	requireCapture(t)
	c := startCapture(t)
	deadline := time.Now().Add(30 * time.Second)
	for {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		f, err := c.Next(ctx)
		cancel()
		if errors.Is(err, context.DeadlineExceeded) {
			break // one quiet second
		}
		if err != nil {
			t.Fatal(err)
		}
		f.Release()
		if time.Now().After(deadline) {
			t.Skip("the desktop never stayed still for 1 s; pause moving content and keep the pointer still")
		}
	}
	// Log only at the end: test output on the captured display is itself a
	// screen change. Dependent frames from such changes are skipped; the
	// refresh IDR must still arrive within 100 ms.
	var results []string
	for i := 0; i < 3; i++ {
		drain(c)
		start := time.Now()
		c.Refresh()
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		skipped := 0
		for {
			f, err := c.Next(ctx)
			if err != nil {
				cancel()
				t.Fatalf("refresh %d: no IDR within 100 ms (%d dependent frames skipped): %v", i, skipped, err)
			}
			idr, complete, size := f.IDR, proto.IsGOPStart(f.Payload), len(f.Payload)
			f.Release()
			if !idr {
				skipped++
				continue
			}
			if !complete {
				cancel()
				t.Fatalf("refresh %d: IDR without VPS, SPS and PPS", i)
			}
			results = append(results, fmt.Sprintf("refresh %d: IDR of %d bytes after %v, %d dependent frames skipped",
				i, size, time.Since(start).Round(100*time.Microsecond), skipped))
			break
		}
		cancel()
		time.Sleep(200 * time.Millisecond)
	}
	for _, r := range results {
		t.Log(r)
	}
}

// drain releases frames already queued by unrelated screen changes.
func drain(c *Capturer) {
	// This test is the only reader. Leave new arrivals for the refresh check.
	for range len(c.frames) {
		c.took(<-c.frames).Release()
	}
}

func TestKeyframeInterval(t *testing.T) {
	requireCapture(t)
	c := startCapture(t)
	frames, idrs := collect(t, c, 12*time.Second)
	if frames < 600 {
		t.Skipf("only %d frames in 12 s; open tools/capture-probe/motion.html for continuous motion", frames)
	}
	if len(idrs) < 3 {
		t.Fatalf("%d IDRs in 12 s of motion, want an IDR about every 5 s", len(idrs))
	}
	for i := 1; i < len(idrs); i++ {
		gap := time.Duration(idrs[i]-idrs[i-1]) * time.Microsecond
		if gap > 5500*time.Millisecond {
			t.Fatalf("IDR gap %v", gap)
		}
		t.Logf("IDR gap %v", gap.Round(time.Millisecond))
	}
}

func TestCloseWithFramesInFlight(t *testing.T) {
	requireCapture(t)
	c, err := Start(Options{FPS: 60, BitrateMbps: 100})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	held, err := c.Next(ctx)
	if err != nil {
		t.Fatal(err)
	}
	c.Refresh() // leave work in the encoder
	closed := make(chan struct{})
	go func() {
		c.Close()
		close(closed)
	}()
	select {
	case <-closed:
	case <-time.After(10 * time.Second):
		t.Fatal("Close did not return")
	}
	held.Release()
	if _, err := c.Next(ctx); !errors.Is(err, ErrClosed) {
		t.Fatalf("Next after Close: %v", err)
	}
	c.Close()
}

func TestCloseImmediatelyAfterStart(t *testing.T) {
	requireCapture(t)
	c := startCapture(t)
	c.Close()
	if _, err := c.Next(t.Context()); !errors.Is(err, ErrClosed) {
		t.Fatalf("Next after immediate Close: %v", err)
	}
}

// TestScreenLocked needs no permission. The result depends on the login session.
func TestScreenLocked(t *testing.T) {
	t.Logf("screen locked: %v", ScreenLocked())
}

func TestPreflight(t *testing.T) {
	requireCapture(t)
	_, w, h, err := Preflight(Options{Height: 720, FPS: 60, BitrateMbps: 100})
	if err != nil || h != 720 || w <= 0 || w > MaxWidth {
		t.Fatalf("Preflight = %dx%d, %v", w, h, err)
	}
}

func TestStartContextExpires(t *testing.T) {
	requireCapture(t)
	ctx, cancel := context.WithTimeout(t.Context(), time.Millisecond)
	defer cancel()
	if c, err := StartContext(ctx, Options{FPS: 60, BitrateMbps: 100}); c != nil || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("StartContext = %v, %v", c, err)
	}
	startCapture(t) // the display is free for a normal start
}
