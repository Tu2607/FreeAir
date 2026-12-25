package viewer

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"freeair/internal/clientwin"
	"freeair/internal/transport"
	"freeair/pkg/proto"
)

// log records the order of session events.
type log struct {
	mu     sync.Mutex
	events []string
}

func (l *log) add(event string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.events = append(l.events, event)
}

// fakeWindow runs until destroyed, like the Win32 message loop.
type fakeWindow struct {
	log       *log
	options   clientwin.WindowOptions
	destroyed chan struct{}
	broken    chan error // ends Run with an error
	shown     [2]uint32
	err       error // from Show
}

func (w *fakeWindow) Run() error {
	defer w.log.add("run returned")
	select {
	case <-w.destroyed:
		return nil
	case err := <-w.broken:
		return err
	}
}

func (w *fakeWindow) OpenRenderer(bool) (clientwin.Renderer, error) { return nil, nil }
func (w *fakeWindow) Show(width, height uint32) error {
	w.shown = [2]uint32{width, height}
	return w.err
}
func (w *fakeWindow) SetTitle(string) {}
func (w *fakeWindow) Destroy() {
	w.log.add("destroy")
	close(w.destroyed)
}

type fakePlayer struct {
	log     *log
	options clientwin.PlayerOptions
	redraws chan struct{}
}

func (p *fakePlayer) Decode(context.Context, proto.SessionConfig, proto.Frame, time.Time) error {
	return nil
}
func (p *fakePlayer) Status() proto.Status   { return proto.Status{} }
func (p *fakePlayer) Stats() clientwin.Stats { return clientwin.Stats{} }
func (p *fakePlayer) Redraw() {
	select {
	case p.redraws <- struct{}{}:
	default:
	}
}
func (p *fakePlayer) Close() { p.log.add("player closed") }

type session struct {
	log     log
	window  fakeWindow
	player  fakePlayer
	ctx     context.Context
	cancel  context.CancelCauseFunc
	options Options
	backend backend
}

// newSession returns fakes whose view waits to be canceled, as View does.
func newSession(t *testing.T) *session {
	s := &session{options: Options{BufferFrames: 2, Log: io.Discard}}
	s.ctx, s.cancel = context.WithCancelCause(context.Background())
	t.Cleanup(func() { s.cancel(nil) })
	s.window = fakeWindow{log: &s.log, destroyed: make(chan struct{}), broken: make(chan error, 1)}
	s.player = fakePlayer{log: &s.log, redraws: make(chan struct{}, 1)}
	s.backend = backend{
		newWindow: func(o clientwin.WindowOptions) (window, error) {
			s.log.add("window")
			s.window.options = o
			return &s.window, nil
		},
		newPlayer: func(_ func() (clientwin.Renderer, error), o clientwin.PlayerOptions) (player, error) {
			s.log.add("player")
			s.player.options = o
			return &s.player, nil
		},
		view: s.view(func() {}),
	}
	return s
}

// view runs act and then waits for the session to be canceled.
func (s *session) view(act func()) func(context.Context, transport.Decoder) error {
	return func(ctx context.Context, _ transport.Decoder) error {
		s.log.add("view")
		defer s.log.add("view returned")
		act()
		<-ctx.Done()
		return context.Cause(ctx)
	}
}

func (s *session) run(t *testing.T) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- stream(s.ctx, s.cancel, s.options, s.backend) }()
	select {
	case err := <-done:
		return err
	case <-time.After(30 * time.Second):
		t.Fatal("stream did not return")
		return nil
	}
}

func (s *session) expect(t *testing.T, events ...string) {
	t.Helper()
	s.log.mu.Lock()
	defer s.log.mu.Unlock()
	if !slices.Equal(s.log.events, events) {
		t.Fatalf("events %q, want %q", s.log.events, events)
	}
}

var fullOrder = []string{"window", "player", "view", "view returned", "player closed", "destroy", "run returned"}

func TestUserQuit(t *testing.T) {
	for name, quit := range map[string]func(*session){
		"window close": func(s *session) { s.window.options.Close() },
		"ctrl-c twice": func(s *session) { s.cancel(ErrUserQuit); s.cancel(ErrUserQuit) },
	} {
		t.Run(name, func(t *testing.T) {
			s := newSession(t)
			s.backend.view = s.view(func() { quit(s) })
			if err := s.run(t); err != nil {
				t.Fatal(err)
			}
			s.expect(t, fullOrder...)
			if s.player.options.BufferFrames != 2 {
				t.Fatal("buffer frames not passed on")
			}
		})
	}
}

func TestQuitBeforeConnecting(t *testing.T) {
	s := newSession(t)
	newPlayer := s.backend.newPlayer
	s.backend.newPlayer = func(open func() (clientwin.Renderer, error), o clientwin.PlayerOptions) (player, error) {
		s.window.options.Redraw() // no player yet
		s.window.options.Close()
		return newPlayer(open, o)
	}
	if err := s.run(t); err != nil {
		t.Fatal(err)
	}
	s.expect(t, fullOrder...)
}

func TestSetupFailures(t *testing.T) {
	failure := errors.New("no DLL")

	s := newSession(t)
	s.backend.newWindow = func(clientwin.WindowOptions) (window, error) { return nil, failure }
	if err := s.run(t); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	s.expect(t)

	s = newSession(t)
	s.backend.newPlayer = func(func() (clientwin.Renderer, error), clientwin.PlayerOptions) (player, error) {
		return nil, failure
	}
	if err := s.run(t); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	s.expect(t, "window", "destroy", "run returned") // never dialed
}

func TestViewErrors(t *testing.T) {
	dial := errors.New("dial failed")
	decode := &transport.FatalError{Err: errors.New("device removed")}
	tests := []struct {
		err  error
		hint string
	}{
		{dial, "dial failed"},
		{decode, "device removed"},
		{transport.ErrHostBusy, "busy"},
		{nil, "session ended"},
	}
	for _, test := range tests {
		s := newSession(t)
		s.backend.view = func(context.Context, transport.Decoder) error { return test.err }
		err := s.run(t)
		if err == nil || !strings.Contains(err.Error(), test.hint) || test.err != nil && !errors.Is(err, test.err) {
			t.Errorf("view %v: got %v", test.err, err)
		}
		s.expect(t, "window", "player", "player closed", "destroy", "run returned")
	}
}

func TestFatalDuringIdle(t *testing.T) {
	s := newSession(t)
	fatal := &transport.FatalError{Err: errors.New("presentation failed")}
	s.backend.view = s.view(func() {
		s.player.options.Fatal(fatal)
		s.window.options.Close() // a later quit does not hide the failure
	})
	if err := s.run(t); err != fatal {
		t.Fatal(err)
	}
	s.expect(t, fullOrder...)
}

func TestMessageLoopFailure(t *testing.T) {
	s := newSession(t)
	failure := errors.New("read window message")
	s.backend.view = s.view(func() { s.window.broken <- failure })
	if err := s.run(t); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	// The order of Run returning and the teardown is not fixed here.
	if !slices.Contains(s.log.events, "player closed") {
		t.Fatal(s.log.events)
	}
}

// The UI thread may redraw while the player is being published.
func TestRedraw(t *testing.T) {
	s := newSession(t)
	stop := make(chan struct{})
	var wg sync.WaitGroup
	newWindow := s.backend.newWindow
	s.backend.newWindow = func(o clientwin.WindowOptions) (window, error) {
		wg.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
					o.Redraw()
				}
			}
		})
		return newWindow(o)
	}
	s.backend.view = s.view(func() {
		<-s.player.redraws
		s.cancel(ErrUserQuit)
	})
	err := s.run(t)
	close(stop)
	wg.Wait()
	if err != nil {
		t.Fatal(err)
	}
}

func TestConfiguredShowsWindow(t *testing.T) {
	s := newSession(t)
	s.backend.view = s.view(func() {
		if err := s.player.options.Configured(1920, 1080); err != nil {
			t.Error(err)
		}
		s.cancel(ErrUserQuit)
	})
	if err := s.run(t); err != nil {
		t.Fatal(err)
	}
	if s.window.shown != [2]uint32{1920, 1080} {
		t.Fatal(s.window.shown)
	}
}

func TestShownRunsOnce(t *testing.T) {
	s := newSession(t)
	calls := 0
	s.options.Shown = func() { calls++ }
	s.backend.view = s.view(func() {
		if !s.window.options.TakeFocus || calls != 0 {
			t.Errorf("before the first picture: focus %v, %d calls", s.window.options.TakeFocus, calls)
		}
		s.window.err = errors.New("no monitor")
		if err := s.player.options.Configured(2560, 1440); err == nil || calls != 0 {
			t.Errorf("failed show: %v, %d calls", err, calls)
		}
		s.window.err = nil
		for range 2 { // the size changes when the Mac's display does
			if err := s.player.options.Configured(1920, 1080); err != nil {
				t.Error(err)
			}
		}
		s.cancel(ErrUserQuit)
	})
	if err := s.run(t); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("Shown ran %d times", calls)
	}
}

func TestMeterCountsPayload(t *testing.T) {
	m := &meter{player: &fakePlayer{}}
	for range 2 {
		m.Decode(context.Background(), proto.SessionConfig{}, proto.Frame{Payload: make([]byte, 100)}, time.Now())
	}
	if m.bytes.Load() != 200 {
		t.Fatal(m.bytes.Load())
	}
}

func TestStatsLine(t *testing.T) {
	last := clientwin.Stats{FramesDecoded: 10, FramesPresented: 10, FramesDropped: 1, DecodeTimeUS: 1000, PresentTimeUS: 1000}
	now := clientwin.Stats{FramesDecoded: 70, FramesPresented: 70, FramesDropped: 3, DecodeTimeUS: 121000, PresentTimeUS: 61000}
	want := "FPS 60.0 | Bitrate 100.0 Mbps | Decode 2.00 ms | Present 1.00 ms | Drops 2"
	if got := statsLine(last, now, 12_500_000, time.Second); got != want {
		t.Fatal(got)
	}
	want = "FPS 0.0 | Bitrate 0.0 Mbps | Decode 0.00 ms | Present 0.00 ms | Drops 0"
	if got := statsLine(now, now, 0, time.Second); got != want {
		t.Fatal(got)
	}
}
