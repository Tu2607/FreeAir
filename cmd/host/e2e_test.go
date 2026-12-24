package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/netip"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"freeair/internal/capture"
	"freeair/internal/clientwin"
	"freeair/internal/transport"
)

// TestEndToEnd joins the real host source, transport and playback scheduler
// with a fake screen and renderer. It needs an address that is assigned to this
// machine, for example FREEAIR_E2E=192.168.1.50:50001, so it is opt-in.
func TestEndToEnd(t *testing.T) {
	if os.Getenv("FREEAIR_E2E") == "" {
		t.Skip("set FREEAIR_E2E to a private address of this machine and a free UDP port")
	}
	addr, err := netip.ParseAddrPort(os.Getenv("FREEAIR_E2E"))
	if err != nil {
		t.Fatal(err)
	}
	hostPins, viewerPins := new(memoryPins), new(memoryPins)
	host, viewer := memoryDevice(t, hostPins), memoryDevice(t, viewerPins)

	approve := func(context.Context, transport.Candidate) (bool, error) { return true, nil }
	paired := make(chan error, 1)
	go func() { paired <- host.PairHost(t.Context(), addr, approve) }()
	time.Sleep(200 * time.Millisecond) // let the host bind
	if err := errors.Join(viewer.PairClient(t.Context(), addr, approve), <-paired); err != nil {
		t.Fatal(err)
	}

	var screen atomic.Pointer[fakeScreen]
	var started atomic.Int32
	var small atomic.Bool // the next screen is 1080p
	src := &source{
		options: capture.Options{FPS: 60, BitrateMbps: 100}, log: io.Discard,
		start: func(context.Context, capture.Options) (capturer, error) {
			s := newFakeScreen()
			if small.Load() {
				s.width, s.height = 1920, 1080
			}
			screen.Store(s)
			started.Add(1)
			return s, nil
		},
		displays: func() ([]capture.Display, error) { return nil, capture.ErrNoMainDisplay },
		locked:   func() bool { return false },
	}
	ctx, stop := context.WithCancel(t.Context())
	reports, served := make(chan error, 16), make(chan error, 1)
	go func() { served <- host.Serve(ctx, addr, src, func(_ transport.Buffers, err error) { reports <- err }) }()
	if err := <-reports; err != nil {
		t.Fatal(err)
	}

	// view plays until it ends by itself or quit is called.
	view := func(r *fakeRenderer) (p *clientwin.Player, quit func(), done chan error) {
		ctx, cancel := context.WithCancelCause(t.Context())
		p, err := clientwin.NewPlayer(func() (clientwin.Renderer, error) { return r, nil }, clientwin.PlayerOptions{
			BufferFrames: 1,
			Configured:   func(w, h uint32) error { return nil },
			Fatal:        func(err error) { cancel(err) },
		})
		if err != nil {
			t.Fatal(err)
		}
		done = make(chan error, 1)
		go func() {
			_, err := viewer.View(ctx, addr, hello, p)
			p.Close()
			done <- err
		}()
		return p, func() { cancel(context.Canceled) }, done
	}
	// settled waits until the last picture on the host's screen is presented.
	settled := func(p *clientwin.Player) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			last := p.Status().LastPresentedFrame
			if s := screen.Load(); s != nil && last != nil && *last == src.sent.Load() && s.idle() {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("host sent %d, status %+v", src.sent.Load(), p.Status())
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	waitForScreen := func(n int32) *fakeScreen {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); started.Load() < n; time.Sleep(time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("capture did not start")
			}
		}
		return screen.Load()
	}

	t.Run("motion, idle update and recovery", func(t *testing.T) {
		r := new(fakeRenderer)
		p, quit, done := view(r)
		s := waitForScreen(1)
		s.move(180) // 3 s with a periodic IDR in the middle
		settled(p)
		stats := p.Stats()
		t.Logf("motion: %d presented, %d dropped of %d", stats.FramesPresented, stats.FramesDropped, src.sent.Load())
		if stats.FramesPresented < 150 {
			t.Errorf("presented only %d of 180 pictures", stats.FramesPresented)
		}

		time.Sleep(time.Second)
		s.move(1) // one keystroke, then nothing
		settled(p)

		r.damage.Store(true)
		s.move(1) // the final update is damaged and nothing follows it
		settled(p)
		if r.damage.Load() || s.refreshes.Load() == 0 {
			t.Errorf("damage pending %v after %d refreshes", r.damage.Load(), s.refreshes.Load())
		}

		quit()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Errorf("viewer quit: %v", err)
		}
		t.Logf("host: %v", <-reports)
		if s.closes.Load() != 1 || !r.closed.Load() {
			t.Errorf("capture closed %d times, renderer closed %v", s.closes.Load(), r.closed.Load())
		}
	})

	t.Run("fatal renderer while idle", func(t *testing.T) {
		r := new(fakeRenderer)
		p, _, done := view(r)
		waitForScreen(2)
		settled(p)
		lost := errors.New("device removed")
		r.present.Store(&lost)
		p.Redraw()
		if err := <-done; !errors.Is(err, lost) {
			t.Errorf("viewer: %v", err)
		}
		t.Logf("host: %v", sessionResult(<-reports))
	})

	t.Run("display switch", func(t *testing.T) {
		r := new(fakeRenderer)
		p, quit, done := view(r)
		s := waitForScreen(3)
		s.move(30)
		settled(p)
		for i := range int32(2) { // to a 1080p display and back
			small.Store(i == 0)
			before := p.Stats().FramesPresented
			s.lost <- capture.ErrDisplayLost
			next := waitForScreen(4 + i)
			next.move(30)
			settled(p)
			if n := p.Stats().FramesPresented - before; n < 20 {
				t.Errorf("switch %d: presented only %d of 31 pictures", i+1, n)
			}
			if s.closes.Load() != 1 {
				t.Errorf("switch %d: lost capture closed %d times", i+1, s.closes.Load())
			}
			s = next
		}
		quit()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Errorf("viewer quit: %v", err)
		}
		t.Logf("host: %v", <-reports)
		if want := [][2]uint32{{2560, 1440}, {1920, 1080}, {2560, 1440}}; !slices.Equal(r.sizes, want) {
			t.Errorf("renderer sizes %v, want %v", r.sizes, want)
		}
	})

	t.Run("revocation", func(t *testing.T) {
		r := new(fakeRenderer)
		p, _, done := view(r)
		waitForScreen(6)
		settled(p)
		pin, _ := hostPins.Load()
		if err := hostPins.CompareAndSwap(pin, nil); err != nil { // as --forget does in another process
			t.Fatal(err)
		}
		began := time.Now()
		if err := <-done; err == nil {
			t.Error("viewer ended without an error")
		}
		if err := <-reports; !errors.Is(err, transport.ErrUntrustedPeer) || time.Since(began) > time.Second {
			t.Errorf("host ended after %v: %v", time.Since(began), err)
		}
		_, _, done = view(new(fakeRenderer))
		if err := <-done; !errors.Is(err, transport.ErrUntrustedPeer) {
			t.Errorf("reconnect: %v", err)
		}
		if started.Load() != 6 {
			t.Errorf("capture started %d times, want 6", started.Load())
		}
	})

	stop()
	if err := <-served; !errors.Is(err, context.Canceled) {
		t.Errorf("serve: %v", err)
	}
}

// fakeScreen is a capturer with 60 fps motion on demand and forced IDRs of its
// latest picture.
type fakeScreen struct {
	frames    chan capture.Frame
	lost      chan error // ends the capture
	width     int
	height    int
	begin     time.Time
	mu        sync.Mutex
	made      int
	moving    bool
	last      uint64
	refreshes atomic.Int32
	closes    atomic.Int32
}

func newFakeScreen() *fakeScreen {
	s := &fakeScreen{frames: make(chan capture.Frame, 8), lost: make(chan error, 1), width: 2560, height: 1440, begin: time.Now()}
	s.emit(true)
	return s
}

func (s *fakeScreen) emit(idr bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	pts := max(uint64(time.Since(s.begin)/time.Microsecond), s.last+1)
	s.last = pts
	size := 200_000
	payload := bytes.Repeat([]byte{0x55}, size)
	copy(payload, []byte{0, 0, 1, 2, 1, 2})
	if idr {
		copy(payload, []byte{0, 0, 1, 64, 1, 2, 0, 0, 1, 66, 1, 2, 0, 0, 1, 68, 1, 2, 0, 0, 1, 38, 1, 2})
	}
	s.made++
	s.frames <- capture.Frame{Payload: payload, PTSMicros: pts, IDR: idr}
}

func (s *fakeScreen) move(pictures int) {
	tick := time.NewTicker(time.Second / 60)
	defer tick.Stop()
	for i := range pictures {
		<-tick.C
		s.emit(i == 90)
	}
}

func (s *fakeScreen) idle() bool               { return len(s.frames) == 0 }
func (s *fakeScreen) Display() capture.Display { return capture.Display{ID: 1, Main: true} }
func (s *fakeScreen) Size() (int, int)         { return s.width, s.height }
func (s *fakeScreen) Refresh()                 { s.refreshes.Add(1); s.emit(true) }
func (s *fakeScreen) Stats() capture.Stats     { return capture.Stats{} }
func (s *fakeScreen) Close() error             { s.closes.Add(1); return nil }
func (s *fakeScreen) Next(ctx context.Context) (capture.Frame, error) {
	select {
	case f := <-s.frames:
		return f, nil
	case err := <-s.lost:
		return capture.Frame{}, err
	case <-ctx.Done():
		return capture.Frame{}, ctx.Err()
	}
}

// fakeRenderer keeps the newest three candidates, as the native renderer does.
type fakeRenderer struct {
	ids     []uint64
	sizes   [][2]uint32 // of every configured stream
	stats   clientwin.Stats
	damage  atomic.Bool
	present atomic.Pointer[error]
	closed  atomic.Bool
}

func (r *fakeRenderer) ConfigureStream(w, h uint32) error {
	r.ids, r.sizes = nil, append(r.sizes, [2]uint32{w, h})
	return nil
}

func (r *fakeRenderer) Decode(picture []byte, id uint64, flags clientwin.DecodeFlags) error {
	if r.damage.CompareAndSwap(true, false) {
		return errors.New("damaged picture")
	}
	if flags&clientwin.DecodeFlush != 0 {
		r.ids = nil
	}
	if len(r.ids) == 3 {
		r.ids = r.ids[1:]
		r.stats.FramesDropped++
	}
	r.ids = append(r.ids, id)
	r.stats.FramesDecoded++
	return nil
}

func (r *fakeRenderer) Present(id uint64) (bool, error) {
	if err := r.present.Load(); err != nil {
		return false, *err
	}
	if id == 0 {
		return true, nil
	}
	for i, have := range r.ids {
		if have == id {
			r.stats.FramesDropped += uint64(i)
			r.stats.FramesPresented++
			r.ids = r.ids[i+1:]
			return true, nil
		}
	}
	return false, errors.New("unknown picture")
}

func (r *fakeRenderer) Stats() clientwin.Stats { return r.stats }
func (r *fakeRenderer) Close()                 { r.closed.Store(true) }

type memoryIdentity struct{ record *transport.IdentityRecord }

func (m *memoryIdentity) Load() (transport.IdentityRecord, error) {
	if m.record == nil {
		return transport.IdentityRecord{}, transport.ErrNotFound
	}
	return *m.record, nil
}
func (m *memoryIdentity) Save(r transport.IdentityRecord) error { m.record = &r; return nil }

type memoryPins struct {
	mu  sync.Mutex
	pin []byte
}

func (m *memoryPins) Load() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.pin == nil {
		return nil, transport.ErrNotFound
	}
	return bytes.Clone(m.pin), nil
}

func (m *memoryPins) CompareAndSwap(expected, next []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !bytes.Equal(m.pin, expected) {
		return errors.New("pin changed")
	}
	m.pin = bytes.Clone(next)
	return nil
}

func memoryDevice(t *testing.T, pins transport.PinStore) *transport.Device {
	t.Helper()
	d, err := transport.NewDevice(transport.DeviceOptions{IdentityStore: new(memoryIdentity), PinStore: pins, LocalName: "test"})
	if err != nil {
		t.Fatal(err)
	}
	return d
}
