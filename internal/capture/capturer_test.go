package capture

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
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

func TestStartupDependentRequestsOneIDR(t *testing.T) {
	h := newHarness()
	defer h.Close()
	h.dependent()
	if h.refreshes.Load() != 1 || len(h.frames) != 0 {
		t.Fatal("first dependent frame must request an immediate refresh without queuing")
	}
	h.dependent()
	if h.refreshes.Load() != 1 || h.Stats().Drops != 2 {
		t.Fatalf("refreshes %d drops %d", h.refreshes.Load(), h.Stats().Drops)
	}
	h.key()
	h.dependent()
	first := h.next(t)
	defer first.Release()
	if !first.IDR || !proto.IsGOPStart(first.Payload) || first.PTSMicros != 0 {
		t.Fatal("expected a valid initial IDR at timestamp zero")
	}
	next := h.next(t)
	defer next.Release()
	if next.IDR || next.PTSMicros != 16667 {
		t.Fatal("expected normal dependent delivery after the initial IDR")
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

func TestNextCancellationWithFullQueue(t *testing.T) {
	h := newHarness()
	defer h.Close()
	h.key()
	h.dependent()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := h.Next(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Next with full queue: %v, want context.Canceled", err)
	}
	f := h.next(t)
	defer f.Release()
	if !f.IDR {
		t.Fatal("cancelled read consumed the first IDR")
	}
}

func TestStartupTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness()
		defer h.Close()
		start := time.Now()
		h.watchStartup()
		_, err := h.Next(t.Context())
		if err == nil || !strings.Contains(err.Error(), "no encoded frame") || time.Since(start) != 10*time.Second {
			t.Fatalf("Next after %v: %v", time.Since(start), err)
		}
		h.key()
		if h.Stats().Frames != 0 {
			t.Fatal("accepted late output after startup timeout")
		}
	})
}

func TestStartupFirstFrame(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, early := range []bool{true, false} {
			h := newHarness()
			defer h.Close()
			if early {
				h.key()
			}
			h.watchStartup()
			if !early {
				h.key()
			}
			h.next(t).Release()
			time.Sleep(11 * time.Second)
			h.dependent()
			h.next(t).Release()
		}
	})
}

func TestStartupFailureOrClose(t *testing.T) {
	for _, want := range []error{ErrClosed, errors.New("start failed")} {
		h := newHarness()
		h.watchStartup()
		if want != ErrClosed {
			h.fail(want)
		}
		h.Close()
		h.fail(errors.New("late startup callback"))
		if _, err := h.Next(t.Context()); err != want {
			t.Fatalf("Next = %v, want %v", err, want)
		}
	}
}

// startup drives start with a fake platform whose steps take the given times.
type startup struct {
	list, open time.Duration
	listErr    error
	openErr    error
	none       bool          // no display is the main one
	limit      time.Duration // the wait that list was allowed
	opened     int
	h          *harness
}

func (s *startup) start(ctx context.Context) (*Capturer, error) {
	s.h = newHarness()
	return start(ctx, Options{FPS: 60, BitrateMbps: 100},
		func(limit time.Duration) ([]Display, error) {
			s.limit = limit
			time.Sleep(s.list)
			return []Display{{Width: 2560, Height: 1440, Main: !s.none}}, s.listErr
		},
		func(_ Display, w, h int, scale bool) (*Capturer, error) {
			s.opened++
			time.Sleep(s.open)
			if s.openErr != nil {
				return nil, s.openErr
			}
			return s.h.Capturer, nil
		})
}

func TestStartContextSharesOneBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		begin := time.Now()
		time.Sleep(time.Second)
		s := &startup{list: 4 * time.Second, open: 3 * time.Second}
		c, err := s.start(ctx)
		if err != nil || s.limit != 9*time.Second || s.opened != 1 {
			t.Fatalf("limit %v, opened %d: %v", s.limit, s.opened, err)
		}
		defer c.Close()
		// The first frame gets only the two seconds that are left.
		if _, err = c.Next(ctx); !errors.Is(err, context.DeadlineExceeded) || time.Since(begin) != 10*time.Second {
			t.Fatalf("Next after %v: %v", time.Since(begin), err)
		}
	})
}

func TestStartContextEnds(t *testing.T) {
	failed := errors.New("native failure")
	tests := map[string]struct {
		s             startup
		cancel        time.Duration // 0 leaves the 10 s deadline to expire
		want          error
		opened, stops int
	}{
		"already cancelled":    {startup{}, -1, context.Canceled, 0, 0},
		"late list":            {startup{list: 11 * time.Second}, 0, context.DeadlineExceeded, 0, 0},
		"native list timeout":  {startup{list: 10 * time.Second, listErr: failed}, 0, context.DeadlineExceeded, 0, 0},
		"list failure":         {startup{listErr: failed}, 0, failed, 0, 0},
		"no main display":      {startup{none: true}, 0, ErrNoMainDisplay, 0, 0},
		"late success":         {startup{list: 5 * time.Second, open: 6 * time.Second}, 0, context.DeadlineExceeded, 1, 1},
		"success after cancel": {startup{open: 3 * time.Second}, time.Second, context.Canceled, 1, 1},
		"late failure":         {startup{open: 11 * time.Second, openErr: failed}, 0, context.DeadlineExceeded, 1, 0},
		"failure":              {startup{openErr: failed}, 0, failed, 1, 0},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancel()
				if tt.cancel < 0 {
					cancel()
				} else if tt.cancel > 0 {
					time.AfterFunc(tt.cancel, cancel)
				}
				c, err := tt.s.start(ctx)
				if c != nil || !errors.Is(err, tt.want) {
					t.Fatalf("start = %v, %v, want %v", c, err, tt.want)
				}
				if tt.s.opened != tt.opened || int(tt.s.h.stops.Load()) != tt.stops {
					t.Fatalf("opened %d stopped %d, want %d %d", tt.s.opened, tt.s.h.stops.Load(), tt.opened, tt.stops)
				}
			})
		})
	}
}

func TestStartWithoutDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &startup{list: 9 * time.Second, open: 30 * time.Second}
		c, err := s.start(context.Background())
		if err != nil || s.limit != 10*time.Second {
			t.Fatalf("limit %v: %v", s.limit, err)
		}
		defer c.Close()
		// Recording still allows 10 s for the first frame after setup.
		begin := time.Now()
		if _, err = c.Next(t.Context()); err == nil || time.Since(begin) != 10*time.Second {
			t.Fatalf("Next after %v: %v", time.Since(begin), err)
		}
	})
}
