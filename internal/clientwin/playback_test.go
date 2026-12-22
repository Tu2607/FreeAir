package clientwin

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"runtime"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"freeair/internal/transport"
	"freeair/pkg/proto"
)

const (
	ms    = time.Millisecond
	frame = time.Second / 60
)

var (
	idr       = []byte{0, 0, 0, 1, 0x40, 1, 0, 0, 0, 1, 0x42, 1, 0, 0, 0, 1, 0x44, 1, 0, 0, 0, 1, 0x26, 1, 0xaa}
	dependent = []byte{0, 0, 0, 1, 0x02, 1, 0xaa}
	config    = proto.SessionConfig{ConfigID: 1, Width: 2560, Height: 1440, FPS: 60}
)

func micros(d time.Duration) uint64 { return uint64(d / time.Microsecond) }

// TestTimeline drives the timeline alone with a simulated clock and compares
// each deadline with the capture time plus the healthy path plus the delay.
func TestTimeline(t *testing.T) {
	const path = 3 * ms
	const minute, hour = 60 * 60, 60 * 60 * 60
	type window struct {
		from, to  int
		low, high time.Duration // allowed error range
	}
	step := func(at int, before, after time.Duration) func(int) time.Duration {
		return func(i int) time.Duration {
			if i < at {
				return before
			}
			return after
		}
	}
	jitter := rand.New(rand.NewPCG(1, 2))
	tests := []struct {
		name  string
		n     int
		ppm   float64                 // host clock speed relative to the client
		extra func(int) time.Duration // network delay beyond the path
		idle  time.Duration           // inserted every 15 s
		want  []window
	}{
		{name: "healthy", n: minute, want: []window{{0, minute, 0, 0}}},
		{name: "jitter", n: minute, extra: func(int) time.Duration { return time.Duration(jitter.Int64N(int64(5 * ms))) },
			want: []window{{0, 120, 0, 5 * ms}, {120, minute, 0, ms}}},
		{name: "spikes", n: minute, extra: func(i int) time.Duration {
			if i%300 == 150 {
				return 40 * ms
			}
			return 0
		}, want: []window{{0, minute, 0, 0}}},
		// A higher delay is adopted once the lower samples expire.
		{name: "step up", n: minute, extra: step(600, 0, 30*ms), want: []window{{0, 718, 0, 0}, {722, minute, 30 * ms, 30 * ms}}},
		{name: "step down", n: minute, extra: step(600, 30*ms, 0), want: []window{{0, 600, 30 * ms, 30 * ms}, {600, minute, 0, 0}}},
		{name: "late first arrival", n: minute, extra: step(1, 300*ms, 0), want: []window{{1, minute, 0, 0}}},
		{name: "idle fast host", n: minute, ppm: 200, idle: 10 * time.Minute, want: []window{{0, minute, 0, 0}}},
		{name: "idle slow host", n: minute, ppm: -200, idle: 10 * time.Minute, want: []window{{0, minute, -410 * time.Microsecond, 0}}},
	}
	for _, ppm := range []float64{-200, -100, -50, 50, 100, 200} {
		// The oldest sample is at most two seconds stale.
		bound := time.Duration(max(-ppm, 0)*2000) + 10*time.Microsecond
		tests = append(tests, tests[0])
		last := &tests[len(tests)-1]
		last.name, last.n, last.ppm, last.want = fmt.Sprintf("drift %+.0f ppm", ppm), hour, ppm, []window{{0, hour, -bound, 0}}
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			start := time.Now()
			tl := timeline{delay: frame}
			errs := make([]time.Duration, test.n)
			var idle time.Duration
			for i := range errs {
				if test.idle != 0 && i > 0 && i%900 == 0 {
					idle += test.idle
				}
				captured := time.Duration(i)*time.Second/60 + idle
				arrival := captured + path
				if test.extra != nil {
					arrival += test.extra(i)
				}
				source := tl.add(start.Add(arrival), micros(time.Duration(float64(captured)*(1+test.ppm/1e6))))
				errs[i] = tl.deadline(source).Sub(start) - (captured + path + frame)
			}
			if len(tl.offsets) > maxOffsets {
				t.Errorf("window holds %d samples", len(tl.offsets))
			}
			for _, w := range test.want {
				low, high := slices.Min(errs[w.from:w.to]), slices.Max(errs[w.from:w.to])
				t.Logf("frames %d-%d: error %v to %v", w.from, w.to, low, high)
				// Capture timestamps have microsecond precision.
				if low < w.low-2*time.Microsecond || high > w.high+2*time.Microsecond {
					t.Errorf("frames %d-%d: error %v to %v, want %v to %v", w.from, w.to, low, high, w.low, w.high)
				}
			}
		})
	}
}

type shown struct {
	id uint64
	at time.Duration
}

// fakeRenderer enforces the ring rules of renderer_api.cpp on one locked thread.
// Tests reach its state through harness.state and harness.set.
type fakeRenderer struct {
	player *Player // set before the first picture
	start  time.Time
	thread []byte
	last   uint64

	mu sync.Mutex
	fakeState
}

type fakeState struct {
	ring      []uint64
	stats     Stats
	decodes   []uint64
	flags     []DecodeFlags
	presents  []shown // successful, excluding redraws
	attempts  int
	redraws   int
	closed    int
	violation string

	hidden         bool
	decodeCost     func(id uint64) time.Duration
	presentCost    time.Duration
	configureError error
	decodeError    error
	presentError   error
}

// enter checks the calling thread, spends the simulated cost and locks.
func (f *fakeRenderer) enter(cost func() time.Duration) (unlock func()) {
	buf := make([]byte, 64)
	buf = buf[:runtime.Stack(buf, false)]
	thread, _, _ := bytes.Cut(buf, []byte("["))
	f.mu.Lock()
	if f.thread == nil {
		f.thread = thread
	}
	if !bytes.Contains(buf, []byte("locked to thread")) || !bytes.Equal(f.thread, thread) || f.closed != 0 {
		f.violation = "renderer used off its thread or after Close"
	}
	if cost != nil {
		d := cost()
		f.mu.Unlock()
		time.Sleep(d)
		f.mu.Lock()
	}
	return f.mu.Unlock
}

func (f *fakeRenderer) ConfigureStream(width, height uint32) error {
	defer f.enter(nil)()
	if f.configureError != nil {
		return f.configureError
	}
	f.stats.FramesDropped += uint64(len(f.ring))
	f.stats.StreamWidth, f.stats.StreamHeight = width, height
	f.ring, f.last = nil, 0
	return nil
}

func (f *fakeRenderer) Decode(picture []byte, id uint64, flags DecodeFlags) error {
	defer f.enter(func() time.Duration {
		if f.decodeCost == nil {
			return 0
		}
		return f.decodeCost(id)
	})()
	if flags&DecodeFlush != 0 {
		f.stats.FramesDropped += uint64(len(f.ring))
		f.ring, f.last = nil, 0
	}
	if f.stats.StreamWidth == 0 || flags&DecodeReferenceOnly != 0 || (flags&DecodeKeyframe != 0) != proto.IsIDR(picture) || id <= f.last {
		f.violation = fmt.Sprintf("invalid decode of %d with flags %d", id, flags)
	}
	if f.decodeError != nil {
		return f.decodeError
	}
	f.last = id
	if len(f.ring) == 3 {
		f.ring = f.ring[1:]
		f.stats.FramesDropped++
	}
	f.ring = append(f.ring, id)
	f.stats.FramesDecoded++
	f.decodes, f.flags = append(f.decodes, id), append(f.flags, flags)
	return nil
}

func (f *fakeRenderer) Present(id uint64) (bool, error) {
	defer f.enter(func() time.Duration { return f.presentCost })()
	f.attempts++
	if id != 0 {
		i := slices.Index(f.ring, id)
		if i < 0 {
			f.violation = fmt.Sprintf("present of unknown picture %d", id)
			return false, errors.New(f.violation)
		}
		f.ring = f.ring[i:]
		f.stats.FramesDropped += uint64(i)
	}
	if f.presentError != nil || f.hidden {
		return false, f.presentError
	}
	if id == 0 {
		f.redraws++
		return true, nil
	}
	f.ring = f.ring[1:]
	f.stats.FramesPresented++
	f.presents = append(f.presents, shown{id, time.Since(f.start)})
	return true, nil
}

// Stats is called after every operation, so it also compares the player's
// schedule with the ring.
func (f *fakeRenderer) Stats() Stats {
	defer f.enter(nil)()
	if f.player != nil && !slices.EqualFunc(f.player.pending, f.ring, func(c candidate, id uint64) bool { return c.id == id }) {
		f.violation = fmt.Sprintf("player holds %v, renderer holds %v", f.player.pending, f.ring)
	}
	return f.stats
}

func (f *fakeRenderer) Close() {
	defer f.enter(nil)()
	f.closed++
}

type harness struct {
	*Player
	t      *testing.T
	fake   *fakeRenderer
	sizes  [][2]uint32
	fatals chan error
}

// play runs body in a bubble with a simulated clock.
func play(t *testing.T, buffer int, body func(t *testing.T, h *harness)) {
	synctest.Test(t, func(t *testing.T) {
		h := &harness{t: t, fake: &fakeRenderer{start: time.Now()}, fatals: make(chan error, 10)}
		var err error
		h.Player, err = NewPlayer(func() (Renderer, error) { return h.fake, nil }, PlayerOptions{
			BufferFrames: buffer,
			Configured: func(width, height uint32) error {
				h.sizes = append(h.sizes, [2]uint32{width, height})
				return nil
			},
			Fatal: func(err error) { h.fatals <- err },
		})
		if err != nil {
			t.Fatal(err)
		}
		defer h.Close()
		h.fake.player = h.Player
		body(t, h)
		h.Close()
		if s := h.state(); s.closed != 1 {
			t.Errorf("renderer closed %d times", s.closed)
		}
	})
}

// state waits for the player to settle and returns a copy of the fake's state.
func (h *harness) state() fakeState {
	h.t.Helper()
	synctest.Wait()
	h.fake.mu.Lock()
	defer h.fake.mu.Unlock()
	s := h.fake.fakeState
	s.ring, s.presents = slices.Clone(s.ring), slices.Clone(s.presents)
	if s.violation != "" {
		h.t.Error(s.violation)
	}
	return s
}

func (h *harness) set(change func(*fakeState)) {
	synctest.Wait()
	h.fake.mu.Lock()
	defer h.fake.mu.Unlock()
	change(&h.fake.fakeState)
}

func (h *harness) now() time.Duration { return time.Since(h.fake.start) }

// send decodes a picture that arrives now, then overwrites the borrowed bytes.
func (h *harness) send(cfg proto.SessionConfig, id uint64, pts time.Duration, payload []byte) error {
	payload = bytes.Clone(payload)
	err := h.Decode(h.t.Context(), cfg, proto.Frame{FrameID: id, PTSMicros: micros(pts), Payload: payload}, time.Now())
	clear(payload)
	return err
}

func (h *harness) mustSend(id uint64, pts time.Duration, payload []byte) {
	h.t.Helper()
	if err := h.send(config, id, pts, payload); err != nil {
		h.t.Fatalf("picture %d: %v", id, err)
	}
}

func (h *harness) wantShown(want ...shown) {
	h.t.Helper()
	if got := h.state().presents; !slices.Equal(got, want) {
		h.t.Errorf("shown %v, want %v", got, want)
	}
}

// Same-GOP reads are serialized behind Decode, so a slow start also delays the
// apparent arrival of the pictures after it.
func TestStartupDelaySettles(t *testing.T) {
	const pictures, decodeCost = 600, 2 * ms
	run := func(t *testing.T, buffer int, firstDecode, firstArrival time.Duration) (latency []time.Duration, recoveries int) {
		play(t, buffer, func(t *testing.T, h *harness) {
			h.set(func(s *fakeState) {
				s.decodeCost = func(id uint64) time.Duration {
					if id == 1 {
						return max(firstDecode, decodeCost)
					}
					return decodeCost
				}
			})
			var resume time.Duration
			payload := idr
			for i := range pictures {
				captured := time.Duration(i) * frame
				if captured < resume {
					continue // The host restarts from a fresh IDR.
				}
				available := captured + 3*ms
				if i == 0 {
					available += firstArrival
				}
				time.Sleep(available - h.now())
				switch err := h.send(config, uint64(i+1), captured, payload); {
				case err == nil:
					payload = dependent
				case errors.Is(err, errBacklog):
					recoveries++
					resume, payload = h.now()+10*ms, idr
				default:
					t.Fatal(err)
				}
			}
			time.Sleep(time.Second)
			for _, s := range h.state().presents {
				latency = append(latency, s.at-time.Duration(s.id-1)*frame)
			}
		})
		return latency, recoveries
	}
	for buffer := range 3 {
		healthy, _ := run(t, buffer, 0, 0)
		want := healthy[len(healthy)-1]
		for _, test := range []struct {
			name            string
			decode, arrival time.Duration
			recoveries      int
		}{
			{"first decode 300ms", 300 * ms, 0, 1},
			{"first arrival 300ms", 0, 300 * ms, 0},
			{"first decode 25ms", 25 * ms, 0, 0},
			{"first arrival 25ms", 0, 25 * ms, 0},
		} {
			t.Run(fmt.Sprintf("buffer %d %s", buffer, test.name), func(t *testing.T) {
				got, recoveries := run(t, buffer, test.decode, test.arrival)
				settled := len(got)
				// A deadline can fall during the next picture's decode.
				for settled > 0 && (got[settled-1]-want).Abs() <= decodeCost+time.Microsecond {
					settled--
				}
				t.Logf("healthy %v, settled after %d shown pictures, %d recoveries", want, settled, recoveries)
				if settled > 60 || recoveries != test.recoveries {
					t.Errorf("latency still %v after %d pictures, %d recoveries", got[max(settled-1, 0)], settled, recoveries)
				}
			})
		}
	}
}

func TestLonePictureThenIdle(t *testing.T) {
	for buffer := range 3 {
		play(t, buffer, func(t *testing.T, h *harness) {
			if s := h.Status(); s.LastDecodedFrame != nil || s.LastPresentedFrame != nil {
				t.Errorf("initial status %+v", s)
			}
			h.mustSend(1, 0, idr)
			if buffer > 0 {
				synctest.Wait()
				if s := h.Status(); *s.LastDecodedFrame != 1 || s.LastPresentedFrame != nil {
					t.Errorf("status before the deadline %+v", s)
				}
			}
			time.Sleep(time.Hour)
			due := time.Duration(buffer) * time.Second / 60
			h.wantShown(shown{1, due})
			// After idle the picture still gets the full delay.
			h.mustSend(2, time.Hour, dependent)
			time.Sleep(time.Hour)
			h.wantShown(shown{1, due}, shown{2, time.Hour + due})
			if s := h.Status(); *s.LastPresentedFrame != 2 || h.state().attempts != 2 {
				t.Errorf("presented %d in %d attempts", *s.LastPresentedFrame, h.state().attempts)
			}
		})
	}
}

func TestNewestDuePicture(t *testing.T) {
	play(t, 1, func(t *testing.T, h *harness) {
		h.mustSend(1, 0, idr)
		time.Sleep(ms)
		h.mustSend(2, ms, dependent)
		time.Sleep(9 * ms)
		h.mustSend(3, 10*ms, dependent)
		// Occupy the render thread until the first two are due.
		h.set(func(s *fakeState) { s.presentCost = 9 * ms })
		h.Redraw()
		time.Sleep(time.Second)
		s := h.state()
		if !slices.Equal(s.decodes, []uint64{1, 2, 3}) || h.Status().DroppedFrames != 1 || h.Stats().FramesDropped != 1 {
			t.Errorf("decoded %v, status %+v", s.decodes, h.Status())
		}
		if got := s.presents; len(got) != 2 || got[0].id != 2 || got[1].id != 3 {
			t.Errorf("shown %v, want 2 then 3", got)
		}
	})
}

func TestFullSlots(t *testing.T) {
	const due = 2 * time.Second / 60
	fill := func(h *harness) {
		for i := range uint64(3) {
			payload := dependent
			if i == 0 {
				payload = idr
			}
			h.mustSend(i+1, time.Duration(i)*ms, payload)
			time.Sleep(ms)
		}
	}
	// fourth submits the next picture and returns its eventual result.
	fourth := func(h *harness, ctx context.Context, pts time.Duration) chan error {
		result := make(chan error, 1)
		go func() {
			result <- h.Decode(ctx, config, proto.Frame{FrameID: 4, PTSMicros: micros(pts), Payload: dependent}, time.Now())
		}()
		synctest.Wait()
		return result
	}
	t.Run("deferred until the first deadline", func(t *testing.T) {
		play(t, 2, func(t *testing.T, h *harness) {
			fill(h)
			result := fourth(h, t.Context(), 3*ms)
			time.Sleep(due - h.now() - time.Nanosecond)
			if s := h.state(); len(result) != 0 || len(s.decodes) != 3 || h.Status().DroppedFrames != 0 {
				t.Fatalf("fourth picture was not deferred: %+v", h.Status())
			}
			time.Sleep(time.Nanosecond)
			synctest.Wait()
			if err := <-result; err != nil {
				t.Fatal(err)
			}
			time.Sleep(time.Second)
			h.wantShown(shown{1, due}, shown{2, due + ms}, shown{3, due + 2*ms}, shown{4, due + 3*ms})
		})
	})
	t.Run("lower offset releases overdue pictures at once", func(t *testing.T) {
		play(t, 2, func(t *testing.T, h *harness) {
			fill(h)
			// The path became 31.8 ms faster, which makes only the first two due.
			const pts = 34833 * time.Microsecond
			if err := <-fourth(h, t.Context(), pts); err != nil {
				t.Fatal(err)
			}
			h.wantShown(shown{2, 3 * ms})
			time.Sleep(time.Second)
			h.wantShown(shown{2, 3 * ms}, shown{3, 5*ms + due - pts}, shown{4, 3*ms + due})
		})
	})
	t.Run("higher offset never postpones a scheduled picture", func(t *testing.T) {
		play(t, 2, func(t *testing.T, h *harness) {
			h.mustSend(1, 0, idr)
			time.Sleep(1990 * ms)
			h.mustSend(2, 1970*ms, dependent)
			time.Sleep(11 * ms) // The first sample expires.
			h.mustSend(3, 1981*ms, dependent)
			time.Sleep(time.Second)
			h.wantShown(shown{1, due}, shown{2, 1970*ms + due}, shown{3, 2001*ms + due})
		})
	})
	t.Run("recovery does not wait", func(t *testing.T) {
		play(t, 2, func(t *testing.T, h *harness) {
			fill(h)
			h.mustSend(9, 8*ms, idr)
			if s := h.state(); h.now() != 3*ms || !slices.Equal(s.ring, []uint64{9}) {
				t.Errorf("ring %v at %v", s.ring, h.now())
			}
		})
	})
	t.Run("canceled", func(t *testing.T) {
		play(t, 2, func(t *testing.T, h *harness) {
			fill(h)
			ctx, cancel := context.WithCancel(t.Context())
			result := fourth(h, ctx, 3*ms)
			cancel()
			if err := <-result; !errors.Is(err, context.Canceled) || h.now() != 3*ms {
				t.Errorf("%v at %v", err, h.now())
			}
		})
	})
	t.Run("closed", func(t *testing.T) {
		play(t, 2, func(t *testing.T, h *harness) {
			fill(h)
			result := fourth(h, t.Context(), 3*ms)
			h.Close()
			if err := <-result; !errors.Is(err, errClosed) || h.now() != 3*ms {
				t.Errorf("%v at %v", err, h.now())
			}
		})
	})
}

func TestHiddenWindow(t *testing.T) {
	for buffer := range 3 {
		play(t, buffer, func(t *testing.T, h *harness) {
			h.mustSend(1, 0, idr)
			time.Sleep(100 * ms)
			h.set(func(s *fakeState) { s.hidden = true })
			const last = 60
			for i := uint64(2); i <= last; i++ {
				before := h.now()
				h.mustSend(i, h.now(), dependent)
				if h.now()-before > frame {
					t.Fatalf("buffer %d: decode of %d blocked for %v", buffer, i, h.now()-before)
				}
				time.Sleep(frame)
			}
			time.Sleep(time.Minute)
			if s := h.state(); s.attempts > 2*last+int(time.Minute/hiddenRetry) {
				t.Errorf("buffer %d: %d attempts while hidden", buffer, s.attempts)
			}
			h.set(func(s *fakeState) { s.hidden = false })
			h.Redraw()
			time.Sleep(time.Second)
			f, s := h.state(), h.Status()
			if got := f.presents[len(f.presents)-1].id; got != last || *s.LastPresentedFrame != last {
				t.Errorf("buffer %d: restored picture %d", buffer, got)
			}
			if s.DroppedFrames != last-2 || f.redraws != 0 {
				t.Errorf("buffer %d: %d drops, %d redraws", buffer, s.DroppedFrames, f.redraws)
			}
		})
	}
	t.Run("restored silently", func(t *testing.T) {
		play(t, 1, func(t *testing.T, h *harness) {
			h.mustSend(1, 0, idr)
			time.Sleep(100 * ms)
			h.set(func(s *fakeState) { s.hidden = true })
			h.mustSend(2, 100*ms, dependent) // the last update before idle
			time.Sleep(5 * time.Second)
			h.set(func(s *fakeState) { s.hidden = false })
			time.Sleep(hiddenRetry)
			if last := h.Status().LastPresentedFrame; *last != 2 {
				t.Errorf("last presented picture is %d, want 2", *last)
			}
		})
	})
	t.Run("restored by new input", func(t *testing.T) {
		play(t, 1, func(t *testing.T, h *harness) {
			h.set(func(s *fakeState) { s.hidden = true })
			h.mustSend(1, 0, idr)
			time.Sleep(100 * ms)
			h.set(func(s *fakeState) { s.hidden = false })
			time.Sleep(100 * ms)
			h.wantShown()
			h.mustSend(2, 200*ms, dependent)
			time.Sleep(time.Second)
			h.wantShown(shown{1, 200 * ms}, shown{2, 200*ms + frame})
		})
	})
	t.Run("restored before the deadline", func(t *testing.T) {
		play(t, 1, func(t *testing.T, h *harness) {
			h.mustSend(1, 0, idr)
			time.Sleep(100 * ms)
			h.set(func(s *fakeState) { s.hidden = true })
			h.Redraw()
			h.mustSend(2, 100*ms, dependent)
			h.set(func(s *fakeState) { s.hidden = false })
			h.Redraw()
			time.Sleep(time.Second)
			h.wantShown(shown{1, frame}, shown{2, 100*ms + frame})
		})
	})
}

func TestDecoderChains(t *testing.T) {
	const none, key, flush = DecodeFlags(0), DecodeKeyframe, DecodeKeyframe | DecodeFlush
	resized := proto.SessionConfig{ConfigID: 2, Width: 1920, Height: 1080, FPS: 60}
	play(t, 2, func(t *testing.T, h *harness) {
		h.mustSend(1, 0, idr)
		h.mustSend(2, ms, dependent)
		// A periodic IDR keeps the pictures already scheduled.
		h.mustSend(3, 2*ms, idr)
		if s := h.state(); len(s.ring) != 3 {
			t.Errorf("periodic IDR left %v", s.ring)
		}
		// A gap needs an IDR, which replaces them.
		if err := h.send(config, 5, 4*ms, dependent); !errors.Is(err, errNeedsIDR) {
			t.Errorf("dependent picture after a gap: %v", err)
		}
		h.mustSend(6, 5*ms, idr)

		// So does a damaged picture, even with a consecutive ID.
		damaged := errors.New("damaged")
		h.set(func(s *fakeState) { s.decodeError = damaged })
		if err := h.send(config, 7, 6*ms, dependent); !errors.Is(err, damaged) {
			t.Errorf("damaged picture: %v", err)
		}
		h.set(func(s *fakeState) { s.decodeError = nil })
		if s := h.state(); len(s.ring) != 1 {
			t.Errorf("damage discarded a good picture")
		}
		if err := h.send(config, 7, 6*ms, dependent); !errors.Is(err, errNeedsIDR) {
			t.Errorf("dependent picture after damage: %v", err)
		}
		h.mustSend(7, 6*ms, idr)

		if err := h.send(resized, 8, 7*ms, idr); err != nil {
			t.Fatal(err)
		}
		if err := h.send(config, 9, 8*ms, dependent); !errors.Is(err, errNeedsIDR) {
			t.Errorf("late picture of the old configuration: %v", err)
		}
		// The same size again needs no window change.
		again := resized
		again.ConfigID = 3
		if err := h.send(again, 9, 8*ms, idr); err != nil {
			t.Fatal(err)
		}
		if want := []DecodeFlags{key, none, key, flush, flush, key, key}; !slices.Equal(h.state().flags, want) {
			t.Errorf("flags %v, want %v", h.state().flags, want)
		}
		if want := [][2]uint32{{2560, 1440}, {1920, 1080}}; !slices.Equal(h.sizes, want) {
			t.Errorf("sizes %v, want %v", h.sizes, want)
		}
		if len(h.fatals) != 0 {
			t.Errorf("fatal error %v", <-h.fatals)
		}
		time.Sleep(time.Second)
		if s := h.state(); s.stats.FramesDropped != 6 {
			t.Errorf("%d drops", s.stats.FramesDropped)
		}
	})
}

func TestBacklog(t *testing.T) {
	play(t, 1, func(t *testing.T, h *harness) {
		h.mustSend(1, 0, idr)
		// A short hitch shows the late picture at once and keeps the schedule.
		time.Sleep(200 * ms)
		h.mustSend(2, 20*ms, dependent)
		h.mustSend(3, 200*ms, dependent)
		time.Sleep(100 * ms)
		h.wantShown(shown{1, frame}, shown{2, 200 * ms}, shown{3, 200*ms + frame})

		time.Sleep(200 * ms) // now 500 ms
		for i := range uint64(3) {
			h.mustSend(4+i, time.Duration(300+i)*ms, dependent)
		}
		err := h.send(config, 7, 303*ms, dependent)
		if _, ok := errors.AsType[*transport.FatalError](err); !errors.Is(err, errBacklog) || ok {
			t.Fatalf("sustained backlog: %v", err)
		}
		if err := h.send(config, 8, 304*ms, dependent); !errors.Is(err, errNeedsIDR) {
			t.Errorf("dependent picture after the backlog: %v", err)
		}
		at := h.now()
		h.mustSend(9, 490*ms, idr)
		time.Sleep(time.Second)
		s := h.state()
		if got := s.presents[len(s.presents)-1]; got != (shown{9, at + frame}) {
			t.Errorf("recovered picture %v, want the fresh timeline at %v", got, at+frame)
		}
	})
}

func TestFatalErrors(t *testing.T) {
	lost := &transport.FatalError{Err: errors.New("device lost")}
	t.Run("decode", func(t *testing.T) {
		play(t, 1, func(t *testing.T, h *harness) {
			h.set(func(s *fakeState) { s.decodeError = lost })
			for i := range uint64(2) {
				if err := h.send(config, i+1, 0, idr); err != lost {
					t.Errorf("got %v", err)
				}
				h.set(func(s *fakeState) { s.decodeError = nil })
			}
			if len(h.fatals) != 0 {
				t.Errorf("fatal callback %v", <-h.fatals)
			}
		})
	})
	t.Run("configure", func(t *testing.T) {
		play(t, 1, func(t *testing.T, h *harness) {
			unsupported := errors.New("unsupported")
			h.set(func(s *fakeState) { s.configureError = unsupported })
			err := h.send(config, 1, 0, idr)
			if _, ok := errors.AsType[*transport.FatalError](err); !ok || !errors.Is(err, unsupported) {
				t.Errorf("got %v", err)
			}
		})
	})
	for _, cause := range []error{lost, errors.New("present failed")} {
		for _, redraw := range []bool{false, true} {
			t.Run(fmt.Sprintf("idle %v redraw %v", cause, redraw), func(t *testing.T) {
				play(t, 1, func(t *testing.T, h *harness) {
					h.mustSend(1, 0, idr)
					if redraw {
						time.Sleep(time.Second)
					}
					h.set(func(s *fakeState) { s.presentError = cause })
					if redraw {
						h.Redraw()
					}
					time.Sleep(time.Second)
					h.Redraw()
					time.Sleep(time.Second)
					if len(h.fatals) != 1 {
						t.Fatalf("%d fatal callbacks", len(h.fatals))
					}
					got := <-h.fatals
					if _, ok := errors.AsType[*transport.FatalError](got); !ok || !errors.Is(got, cause) {
						t.Errorf("fatal callback %v", got)
					}
					if err := h.send(config, 2, ms, dependent); err != got {
						t.Errorf("later decode: %v", err)
					}
					if cause == lost && got != cause {
						t.Errorf("fatal error was wrapped again")
					}
				})
			})
		}
	}
	t.Run("while a picture waits", func(t *testing.T) {
		play(t, 2, func(t *testing.T, h *harness) {
			for i := range uint64(3) {
				payload := dependent
				if i == 0 {
					payload = idr
				}
				h.mustSend(i+1, 0, payload)
			}
			h.set(func(s *fakeState) { s.presentError = lost })
			if err := h.send(config, 4, 0, dependent); err != lost || len(h.fatals) != 1 {
				t.Errorf("waiting decode: %v, %d callbacks", err, len(h.fatals))
			}
		})
	})
}

func TestIdleRedraw(t *testing.T) {
	play(t, 1, func(t *testing.T, h *harness) {
		h.mustSend(1, 0, idr)
		time.Sleep(time.Second)
		for range 10 {
			h.Redraw()
		}
		h.wantShown(shown{1, frame})
		if n := h.state().redraws; n < 1 || n > 2 || *h.Status().LastPresentedFrame != 1 {
			t.Errorf("%d redraws, status %+v", n, h.Status())
		}
		var wg sync.WaitGroup
		for range 3 {
			wg.Go(h.Close)
		}
		wg.Wait()
		h.Redraw()
		if err := h.send(config, 2, ms, dependent); !errors.Is(err, errClosed) {
			t.Errorf("decode after close: %v", err)
		}
		if h.Stats().FramesPresented != 1 {
			t.Errorf("final stats %+v", h.Stats())
		}
	})
}

// Status, Stats, Redraw and Close race with playback in real time.
func TestConcurrentUse(t *testing.T) {
	fake := &fakeRenderer{start: time.Now()}
	p, err := NewPlayer(func() (Renderer, error) { return fake, nil }, PlayerOptions{
		BufferFrames: 1, Configured: func(uint32, uint32) error { return nil }, Fatal: func(err error) { t.Error(err) },
	})
	if err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
					p.Status()
					p.Stats()
					p.Redraw()
					runtime.Gosched()
				}
			}
		})
	}
	wg.Go(func() {
		payload := idr
		for id := uint64(1); ; id++ {
			err := p.Decode(t.Context(), config, proto.Frame{FrameID: id, PTSMicros: id * 1000, Payload: payload}, time.Now())
			switch {
			case errors.Is(err, errClosed):
				return
			case errors.Is(err, errBacklog):
				payload = idr // possible on a heavily loaded machine
			case err != nil:
				t.Error(err)
				return
			default:
				payload = dependent
			}
		}
	})
	time.Sleep(50 * ms)
	p.Close()
	close(stop)
	wg.Wait()
	if fake.violation != "" || fake.closed != 1 {
		t.Errorf("violation %q, closed %d times", fake.violation, fake.closed)
	}
}

func TestNewPlayerErrors(t *testing.T) {
	want := errors.New("no device")
	open := func() (Renderer, error) { return nil, want }
	options := PlayerOptions{Configured: func(uint32, uint32) error { return nil }, Fatal: func(error) {}}
	if _, err := NewPlayer(open, options); err != want {
		t.Errorf("open failure: %v", err)
	}
	for _, buffer := range []int{-1, 3} {
		options.BufferFrames = buffer
		if _, err := NewPlayer(open, options); err == nil || err == want {
			t.Errorf("buffer %d: %v", buffer, err)
		}
	}
}
