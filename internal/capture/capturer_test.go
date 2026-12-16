package capture

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"freeair/pkg/proto"
)

type harness struct {
	*Capturer
	refreshes atomic.Int32
	stops     atomic.Int32
	pts       int64
}

func newHarness() *harness {
	h := &harness{}
	h.Capturer = newCapturer(2560, 1440, func() { h.refreshes.Add(1) }, func() { h.stops.Add(1) })
	return h
}

func (h *harness) key() {
	h.pts += 16667
	h.deliver(0, prefixed(4, idr), 4, [][]byte{vps, sps, pps}, h.pts, true, time.Millisecond)
}

func (h *harness) dependent() {
	h.pts += 16667
	h.deliver(0, prefixed(4, slice), 4, nil, h.pts, false, time.Millisecond)
}

func (h *harness) next(t *testing.T) Frame {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	f, err := h.Next(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func (h *harness) empty(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if f, err := h.Next(ctx); err == nil {
		t.Fatalf("unexpected frame IDR=%v", f.IDR)
	}
}

func TestDeliverQueuesFrames(t *testing.T) {
	h := newHarness()
	h.key()
	h.dependent()
	f := h.next(t)
	if !f.IDR || !proto.IsGOPStart(f.Payload) || f.PTSMicros != 0 {
		t.Fatalf("first frame IDR=%v PTS=%d", f.IDR, f.PTSMicros)
	}
	f.Release()
	f = h.next(t)
	if f.IDR || f.PTSMicros != 16667 || proto.IsIDR(f.Payload) {
		t.Fatalf("second frame IDR=%v PTS=%d", f.IDR, f.PTSMicros)
	}
	f.Release()
	s := h.Stats()
	if s.Frames != 2 || s.IDRs != 1 || s.Drops != 0 || s.EncodeTime != 2*time.Millisecond {
		t.Fatalf("stats %+v", s)
	}
}

func TestOverflowDropsChainAndRefreshesWhenRoom(t *testing.T) {
	h := newHarness()
	h.key()
	h.dependent()
	h.dependent() // queue full: dropped, chain broken
	if h.refreshes.Load() != 0 {
		t.Fatal("refresh requested while the queue was still full")
	}
	h.dependent() // depends on the dropped frame
	f := h.next(t)
	if h.refreshes.Load() != 1 {
		t.Fatalf("refreshes = %d after the queue gained room", h.refreshes.Load())
	}
	f.Release()
	h.dependent() // still broken
	h.key()       // the forced IDR restores the chain
	if f = h.next(t); f.IDR {
		t.Fatal("expected the frame queued before the overflow")
	}
	f.Release()
	if f = h.next(t); !f.IDR {
		t.Fatal("expected the refresh IDR")
	}
	f.Release()
	h.dependent()
	if f = h.next(t); f.IDR {
		t.Fatal("expected a dependent frame after the IDR")
	}
	f.Release()
	h.empty(t)
	if s := h.Stats(); s.Drops != 3 || h.refreshes.Load() != 1 {
		t.Fatalf("drops %d refreshes %d", s.Drops, h.refreshes.Load())
	}
}

func TestOversizedDependentFrameRefreshesAtOnce(t *testing.T) {
	h := newHarness()
	h.key()
	h.next(t).Release()
	big := make([]byte, proto.MaxPictureBytes)
	big[0], big[1] = 1<<1, 1
	h.pts += 16667
	h.deliver(0, prefixed(4, big), 4, nil, h.pts, false, 0)
	if h.refreshes.Load() != 1 || h.Stats().Drops != 1 {
		t.Fatalf("refreshes %d drops %d", h.refreshes.Load(), h.Stats().Drops)
	}
	h.dependent()
	h.empty(t)
}

func TestDeliverFailures(t *testing.T) {
	big := make([]byte, proto.MaxPictureBytes)
	big[0], big[1] = 19<<1, 1
	tests := map[string]struct {
		run  func(h *harness)
		want string
	}{
		"oversized IDR": {func(h *harness) {
			h.deliver(0, prefixed(4, big), 4, [][]byte{vps, sps, pps}, 1, true, 0)
		}, "lower --bitrate"},
		"IDR without parameter sets": {func(h *harness) {
			h.deliver(0, prefixed(4, idr), 4, nil, 1, true, 0)
		}, "without parameter sets"},
		"malformed sample": {func(h *harness) {
			h.deliver(0, []byte{0, 0, 0, 9, 2}, 4, nil, 1, false, 0)
		}, "malformed"},
		"encoder error": {func(h *harness) {
			h.deliver(-12902, nil, 0, nil, 0, false, 0)
		}, "status -12902"},
		"oversized IDR sample": {func(h *harness) {
			h.deliver(statusTooLarge, nil, 0, nil, 0, true, 0)
		}, "lower --bitrate"},
		"unreadable sample": {func(h *harness) {
			h.deliver(statusNoData, nil, 0, nil, 0, false, 0)
		}, "unreadable"},
		"timestamps": {func(h *harness) {
			h.key()
			h.pts -= 16667
			h.dependent()
		}, "timestamps"},
		"stopped": {func(h *harness) {
			h.fail(errors.New("capture: capture stopped: display asleep"))
		}, "display asleep"},
	}
	for name, tt := range tests {
		h := newHarness()
		tt.run(h)
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		var err error
		for err == nil {
			var f Frame
			f, err = h.Next(ctx)
			f.Release()
		}
		cancel()
		if !strings.Contains(err.Error(), tt.want) {
			t.Fatalf("%s: error %v, want %q", name, err, tt.want)
		}
		h.key() // ignored after failure
		h.Close()
		if h.stops.Load() != 1 {
			t.Fatalf("%s: stop called %d times", name, h.stops.Load())
		}
	}
}

func TestEncoderSkipRefreshes(t *testing.T) {
	for _, status := range []int{statusDropped, statusTooLarge} {
		h := newHarness()
		h.key()
		h.next(t).Release()
		// The skipped frame may be a refresh or the last update before idle.
		h.deliver(status, nil, 0, nil, 0, false, 0)
		if h.Stats().Drops != 1 || h.refreshes.Load() != 1 {
			t.Fatalf("status %d: drops %d refreshes %d", status, h.Stats().Drops, h.refreshes.Load())
		}
		h.dependent() // the chain is broken until the refresh IDR
		h.empty(t)
		h.key()
		if f := h.next(t); !f.IDR {
			t.Fatalf("status %d: refresh IDR not delivered", status)
		}
	}
}

func TestSkippedRefreshIsRetried(t *testing.T) {
	h := newHarness()
	h.key()
	h.dependent()
	h.dependent() // overflow: chain broken
	h.next(t).Release()
	h.deliver(statusDropped, nil, 0, nil, 0, true, 0) // the encoder skips the refresh IDR
	if h.refreshes.Load() != 2 {
		t.Fatalf("refreshes = %d, want a retry after the skipped IDR", h.refreshes.Load())
	}
}

func TestCloseReleasesQueuedFrames(t *testing.T) {
	h := newHarness()
	h.key()
	held := h.next(t)
	h.dependent()
	h.dependent()
	h.Close()
	h.Close()
	if h.stops.Load() != 1 {
		t.Fatalf("stop called %d times", h.stops.Load())
	}
	if _, err := h.Next(context.Background()); !errors.Is(err, ErrClosed) {
		t.Fatalf("Next after Close: %v", err)
	}
	if len(h.free) != 2 {
		t.Fatalf("%d queued buffers recycled, want 2", len(h.free))
	}
	held.Release()
	held.Release()
	if len(h.free) != 3 {
		t.Fatalf("held frame recycled %d buffers", len(h.free)-2)
	}
	h.key() // late encoder output after Close is ignored
	if h.Stats().Frames != 3 {
		t.Fatal("frame accepted after Close")
	}
}

func TestBuffersAreReused(t *testing.T) {
	h := newHarness()
	h.key()
	f := h.next(t)
	first := &f.Payload[:1][0]
	f.Release()
	h.dependent()
	f = h.next(t)
	if &f.Payload[:1][0] != first {
		t.Fatal("released buffer was not reused")
	}
	f.Release()
}

func TestNextHonoursContext(t *testing.T) {
	h := newHarness()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := h.Next(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Next with canceled context: %v", err)
	}
}
