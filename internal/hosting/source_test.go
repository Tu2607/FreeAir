package hosting

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"freeair/internal/capture"
	"freeair/internal/transport"
	"freeair/pkg/proto"
)

var hello = proto.Hello{Codec: "hevc", Chroma: "420-10bit", FPS: 60, BitrateMbps: 100}

// fakeCapture hands out queued frames and then idles until its context ends.
type fakeCapture struct {
	t         *testing.T
	frames    chan capture.Frame
	failure   error // returned instead of idling
	stats     capture.Stats
	display   capture.Display
	lost      chan error    // ends a blocked Next
	closing   time.Duration // how long Close takes
	made      int
	released  map[int]int // releases per frame
	refreshes int
	closes    int
}

func newFakeCapture(t *testing.T) *fakeCapture {
	return &fakeCapture{t: t, frames: make(chan capture.Frame, 32), released: map[int]int{}, lost: make(chan error, 1),
		display: capture.Display{ID: 7, Width: 2560, Height: 1440, Main: true}}
}

// queue adds one frame per letter: I for an IDR, P for a dependent frame. The
// payload is the frame's number.
func (c *fakeCapture) queue(kinds string) {
	for _, kind := range kinds {
		n := c.made
		c.made++
		c.frames <- capture.Frame{
			Payload: []byte{byte(n)}, PTSMicros: uint64(n) * 1000, IDR: kind == 'I',
			OnRelease: func() { c.released[n]++ },
		}
	}
}

func (c *fakeCapture) Display() capture.Display { return c.display }
func (c *fakeCapture) Size() (int, int)         { return c.display.Width, c.display.Height }
func (c *fakeCapture) Next(ctx context.Context) (capture.Frame, error) {
	if err := ctx.Err(); err != nil {
		return capture.Frame{}, err
	}
	select {
	case f := <-c.frames:
		return f, nil
	default:
	}
	if c.failure != nil {
		return capture.Frame{}, c.failure
	}
	select {
	case f := <-c.frames:
		return f, nil
	case err := <-c.lost:
		return capture.Frame{}, err
	case <-ctx.Done():
		return capture.Frame{}, ctx.Err()
	}
}
func (c *fakeCapture) Refresh()             { c.open("Refresh"); c.refreshes++ }
func (c *fakeCapture) Stats() capture.Stats { c.open("Stats"); return c.stats }
func (c *fakeCapture) Close() error {
	c.closes++
	time.Sleep(c.closing)
	return nil
}

func (c *fakeCapture) open(call string) {
	if c.closes != 0 {
		c.t.Errorf("%s called on the closed capture of display %d", call, c.display.ID)
	}
}

// releasedOnce checks the first n frames; no other frame may be released.
func (c *fakeCapture) releasedOnce(n int) {
	c.t.Helper()
	for i := range c.made {
		want := 0
		if i < n {
			want = 1
		}
		if c.released[i] != want {
			c.t.Errorf("frame %d released %d times, want %d", i, c.released[i], want)
		}
	}
}

func newSource(c *fakeCapture, log *bytes.Buffer) *source {
	return &source{
		options: capture.Options{FPS: 60, BitrateMbps: 100}, log: log,
		start:    func(context.Context, capture.Options) (capturer, error) { return c, nil },
		displays: func() ([]capture.Display, error) { return nil, capture.ErrNoMainDisplay },
		locked:   func() bool { return false },
	}
}

func TestConfigureNegotiation(t *testing.T) {
	tests := map[string]struct {
		change       func(*source, *proto.Hello)
		fps, bitrate int
		err          string
	}{
		"defaults":             {func(*source, *proto.Hello) {}, 60, 100, ""},
		"viewer lowers rate":   {func(_ *source, h *proto.Hello) { h.BitrateMbps = 40 }, 60, 40, ""},
		"host caps rate":       {func(s *source, h *proto.Hello) { s.options.BitrateMbps = 50; h.BitrateMbps = 1 << 31 }, 60, 50, ""},
		"rate at least 1":      {func(_ *source, h *proto.Hello) { h.BitrateMbps = 0 }, 60, 1, ""},
		"viewer picks fps":     {func(_ *source, h *proto.Hello) { h.FPS = 30 }, 30, 100, ""},
		"explicit fps matches": {func(s *source, h *proto.Hello) { s.fpsSet = true }, 60, 100, ""},
		"explicit fps differs": {func(s *source, h *proto.Hello) { s.fpsSet = true; h.FPS = 30 }, 0, 0, "--fps 60"},
		"fps too low":          {func(_ *source, h *proto.Hello) { h.FPS = 0 }, 0, 0, "outside 1-60"},
		"fps too high":         {func(_ *source, h *proto.Hello) { h.FPS = 61 }, 0, 0, "outside 1-60"},
		"codec":                {func(_ *source, h *proto.Hello) { h.Codec = "h264" }, 0, 0, "unsupported video"},
		"chroma":               {func(_ *source, h *proto.Hello) { h.Chroma = "444" }, 0, 0, "unsupported video"},
		"exact size":           {func(_ *source, h *proto.Hello) { h.Width, h.Height = 2560, 1440 }, 60, 100, ""},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			c := newFakeCapture(t)
			c.queue("I")
			s, h := newSource(c, new(bytes.Buffer)), hello
			tt.change(s, &h)
			var started []capture.Options
			s.start = func(_ context.Context, o capture.Options) (capturer, error) {
				started = append(started, o)
				return c, nil
			}
			cfg, err := s.Configure(t.Context(), h)
			s.Close()
			if tt.err != "" {
				if err == nil || !strings.Contains(err.Error(), tt.err) || len(started) != 0 {
					t.Fatalf("started %v: %v, want %q", started, err, tt.err)
				}
				return
			}
			want := proto.SessionConfig{ConfigID: 1, Width: 2560, Height: 1440, FPS: uint32(tt.fps),
				Codec: "hevc", Chroma: "420-10bit", BitDepth: 10, ColorSpace: "bt709"}
			if err != nil || cfg != want {
				t.Fatalf("config %+v, %v", cfg, err)
			}
			if !slices.Equal(started, []capture.Options{{FPS: tt.fps, BitrateMbps: tt.bitrate}}) {
				t.Fatalf("capture options %+v", started)
			}
			c.releasedOnce(1) // the primed frame was never submitted
			if c.closes != 1 {
				t.Fatalf("closed %d times", c.closes)
			}
		})
	}
}

func TestConfigureFailuresCleanUp(t *testing.T) {
	failed := errors.New("start failed")
	tests := map[string]struct {
		change func(*source, *fakeCapture, *proto.Hello)
		want   string
		closes int
	}{
		"start fails": {func(s *source, _ *fakeCapture, _ *proto.Hello) {
			s.start = func(context.Context, capture.Options) (capturer, error) { return nil, failed }
		}, "start failed", 0},
		"no main display": {func(s *source, _ *fakeCapture, _ *proto.Hello) {
			s.start = func(context.Context, capture.Options) (capturer, error) { return nil, capture.ErrNoMainDisplay }
		}, "no main display", 0},
		"display lost":  {func(_ *source, c *fakeCapture, _ *proto.Hello) { c.failure = capture.ErrDisplayLost }, "disconnected", 1},
		"size differs":  {func(_ *source, _ *fakeCapture, h *proto.Hello) { h.Width, h.Height = 1920, 1080 }, "captured at 2560x1440", 1},
		"capture fails": {func(_ *source, c *fakeCapture, _ *proto.Hello) { c.failure = failed }, "start failed", 1},
		"no first IDR":  {func(*source, *fakeCapture, *proto.Hello) {}, "deadline exceeded", 1},
		"late success": {func(s *source, c *fakeCapture, _ *proto.Hello) {
			s.start = func(context.Context, capture.Options) (capturer, error) {
				time.Sleep(15 * time.Second)
				c.queue("I")
				return c, nil
			}
		}, "deadline exceeded", 1},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				c, h := newFakeCapture(t), hello
				s := newSource(c, new(bytes.Buffer))
				tt.change(s, c, &h)
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancel()
				if _, err := s.Configure(ctx, h); err == nil || !strings.Contains(err.Error(), tt.want) {
					t.Fatalf("Configure: %v, want %q", err, tt.want)
				}
				s.Close()
				if c.closes != tt.closes {
					t.Fatalf("closed %d times, want %d", c.closes, tt.closes)
				}
				// The same source serves the next session.
				next := newFakeCapture(t)
				next.queue("I")
				s.start = func(context.Context, capture.Options) (capturer, error) { return next, nil }
				if _, err := s.Configure(t.Context(), hello); err != nil {
					t.Fatal(err)
				}
				s.Close()
				next.releasedOnce(1)
				if c.closes != tt.closes || next.closes != 1 {
					t.Fatalf("closes %d and %d after reuse", c.closes, next.closes)
				}
			})
		})
	}
}

// session configures s and runs it in a synctest bubble, which also fails if
// run leaves a goroutine behind.
type session struct {
	refresh chan struct{}
	reports chan proto.Status
	cancel  context.CancelFunc
	done    chan error
}

// wait returns the result of run. It gives up after a minute, because the
// statistics timer would keep a bubble with an endless session busy forever.
func (r *session) wait(t *testing.T) error {
	t.Helper()
	select {
	case err := <-r.done:
		return err
	case <-time.After(time.Minute):
		t.Fatal("run did not end")
		return nil
	}
}

func startSession(t *testing.T, s *source, send sendFunc) *session {
	t.Helper()
	if _, err := s.Configure(t.Context(), hello); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	r := &session{make(chan struct{}, 1), make(chan proto.Status, 1), cancel, make(chan error, 1)}
	go func() { r.done <- s.run(ctx, send, r.refresh, r.reports) }()
	return r
}

func TestRunBackpressure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newFakeCapture(t)
		//        0123456789
		c.queue("IPPPPIPIPP")
		s := newSource(c, new(bytes.Buffer))
		type attempt struct {
			id    uint64
			frame byte
		}
		var attempts []attempt
		var held []func()
		r := startSession(t, s, func(_ context.Context, cfg proto.SessionConfig, f proto.Frame, release func()) error {
			if cfg != s.config || f.PTSMicros != uint64(f.Payload[0])*1000 {
				t.Errorf("frame %+v with config %+v", f, cfg)
			}
			attempts = append(attempts, attempt{f.FrameID, f.Payload[0]})
			if n := f.Payload[0]; n == 2 || n == 5 { // a dependent frame, then its replacement IDR
				return transport.ErrBackpressure
			}
			held = append(held, release)
			return nil
		})
		synctest.Wait()
		want := []attempt{{1, 0}, {2, 1}, {3, 2}, {3, 5}, {3, 7}, {4, 8}, {5, 9}}
		if !slices.Equal(attempts, want) {
			t.Errorf("attempts %v, want %v", attempts, want)
		}
		if s.sent.Load() != 5 || s.dropped.Load() != 5 {
			t.Errorf("sent %d dropped %d", s.sent.Load(), s.dropped.Load())
		}
		r.cancel()
		if err := r.wait(t); !errors.Is(err, context.Canceled) {
			t.Errorf("run: %v", err)
		}
		// Dropped frames are already released; the sender still owns the rest.
		if len(c.released) != 5 || c.released[0] != 0 || c.released[2] != 1 {
			t.Errorf("releases before the sender finished: %v", c.released)
		}
		for _, release := range held {
			release()
		}
		s.Close()
		c.releasedOnce(10)
		if c.closes != 1 {
			t.Errorf("closed %d times", c.closes)
		}
	})
}

func TestRunErrorsReleaseFrame(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		broken := errors.New("broken")
		c := newFakeCapture(t)
		c.queue("IP")
		s := newSource(c, new(bytes.Buffer))
		r := startSession(t, s, func(context.Context, proto.SessionConfig, proto.Frame, func()) error { return broken })
		if err := r.wait(t); !errors.Is(err, broken) {
			t.Fatalf("send failure: %v", err)
		}
		s.Close()
		c.releasedOnce(1) // the second frame stays with the capturer

		c = newFakeCapture(t)
		c.queue("I")
		c.failure = broken
		s = newSource(c, new(bytes.Buffer))
		r = startSession(t, s, func(_ context.Context, _ proto.SessionConfig, _ proto.Frame, release func()) error {
			release()
			return nil
		})
		if err := r.wait(t); !errors.Is(err, broken) {
			t.Fatalf("capture failure: %v", err)
		}
		s.Close()
		c.releasedOnce(1)
	})
}

func TestIdleDesktopServicesRefreshAndStatus(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var log bytes.Buffer
		c := newFakeCapture(t)
		c.queue("I")
		c.stats = capture.Stats{Frames: 1, IDRs: 1, Bytes: 125000, EncodeTime: 12 * time.Millisecond}
		s := newSource(c, &log)
		r := startSession(t, s, func(_ context.Context, _ proto.SessionConfig, _ proto.Frame, release func()) error {
			release()
			return nil
		})
		time.Sleep(1500 * time.Millisecond)
		// Next is blocked now.
		r.refresh <- struct{}{}
		synctest.Wait()
		if c.refreshes != 1 {
			t.Fatalf("%d refreshes on an idle desktop", c.refreshes)
		}
		id := uint64(1)
		r.reports <- proto.Status{LastDecodedFrame: &id, LastPresentedFrame: &id, QueueDepth: 2, DroppedFrames: 3}
		time.Sleep(time.Second)
		r.cancel()
		r.wait(t)
		s.Close()
		want := `viewer connected: main display (ID 7), 2560x1440, 60 fps, 100 Mbps
  1 fps |    1.0 Mbps | encode  12.0 ms | IDR 1 | drops 0 | sent 1 | client presented none (q=0 drop=0)
  0 fps |    0.0 Mbps | encode   0.0 ms | IDR 0 | drops 0 | sent 1 | client presented 1 (q=2 drop=3)
`
		if log.String() != want {
			t.Fatalf("log:\n%s\nwant:\n%s", log.String(), want)
		}
	})
}

func TestResized(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newMac(t, opens(onDisplay(t, 8, 1920, 1080, "I"), 0))
		var sizes [][2]int
		m.resized = func(w, h int) { sizes = append(sizes, [2]int{w, h}) }
		r := startSession(t, m.source, m.send)
		if want := [][2]int{{2560, 1440}}; !slices.Equal(sizes, want) {
			t.Errorf("sizes %v when the session was ready, want %v", sizes, want)
		}
		m.first.lost <- stopped
		synctest.Wait()
		if want := [][2]int{{2560, 1440}, {1920, 1080}}; !slices.Equal(sizes, want) {
			t.Errorf("sizes %v after a display change, want %v", sizes, want)
		}
		r.cancel()
		r.wait(t)
		m.Close()
	})
}

func TestKeepDisplay(t *testing.T) {
	if o := keepDisplay(capture.Options{Display: 1}, capture.Display{Index: 1, ID: 5}); o.DisplayID != 5 {
		t.Errorf("--display 1 uses ID %d, want 5", o.DisplayID)
	}
	if o := keepDisplay(capture.Options{}, capture.Display{ID: 5, Main: true}); o.DisplayID != 0 {
		t.Errorf("the default is fixed to ID %d, want the current main display", o.DisplayID)
	}
}
