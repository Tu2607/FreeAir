package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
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

const hostFlag = "--host=192.168.1.10:9000"

func TestDefaults(t *testing.T) {
	o, err := parseOptions([]string{hostFlag}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	want := options{addr: o.addr, bufferFrames: 1, integerScale: true, titleStats: true, fps: 60, bitrate: 100}
	if o != want || o.addr.String() != "192.168.1.10:9000" {
		t.Fatalf("got %+v", o)
	}
}

func TestFlagValidation(t *testing.T) {
	valid := [][]string{
		{"--forget"},
		{"--forget", "--verbose"},
		{hostFlag, "--pair"},
		{hostFlag, "--pair", "--verbose"},
		{hostFlag, "--verbose"},
		{"--host=[fd00::1]:9000"},
		{hostFlag, "--buffer-frames=0", "--fps=1", "--bitrate=1"},
		{hostFlag, "--buffer-frames=2", "--fps=60", "--bitrate=200"},
		{hostFlag, "--fullscreen", "--vsync", "--integer-scale=false", "--title-stats=false"},
	}
	for _, args := range valid {
		if _, err := parseOptions(args, io.Discard); err != nil {
			t.Errorf("%v: %v", args, err)
		}
	}

	invalid := [][]string{
		{},
		{"--pair"},
		{"--forget", "--pair"},
		{"--forget", hostFlag},
		{"--forget", "--host="},
		{hostFlag, "extra"},
		{"--host=192.168.1.10"},
		{"--host=example.local:9000"},
		{"--host=8.8.8.8:9000"},
		{"--host=127.0.0.1:9000"},
		{"--host=192.168.1.10:0"},
		{hostFlag, "--buffer-frames=-1"},
		{hostFlag, "--buffer-frames=3"},
		{hostFlag, "--fps=0"},
		{hostFlag, "--fps=61"},
		{hostFlag, "--bitrate=0"},
		{hostFlag, "--bitrate=201"},
		{hostFlag, "--unknown"},
	}
	// Streaming flags are rejected in other modes even at their defaults.
	for _, f := range []string{"--buffer-frames=1", "--fullscreen=false", "--vsync=false",
		"--integer-scale=true", "--title-stats=true", "--fps=60", "--bitrate=100"} {
		invalid = append(invalid, []string{hostFlag, "--pair", f}, []string{"--forget", f})
	}
	for _, args := range invalid {
		if _, err := parseOptions(args, io.Discard); err == nil {
			t.Errorf("%v: accepted", args)
		}
	}
}

func TestHelpWarnsAboutVSync(t *testing.T) {
	var usage bytes.Buffer
	if _, err := parseOptions([]string{"--help"}, &usage); !errors.Is(err, flag.ErrHelp) {
		t.Fatal(err)
	}
	if !strings.Contains(usage.String(), "at or below 60 Hz this can add steadily growing delay") {
		t.Fatal(usage.String())
	}
}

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

func (w *fakeWindow) OpenRenderer(bool, bool) (clientwin.Renderer, error) { return nil, nil }
func (w *fakeWindow) Show(width, height uint32) error {
	w.shown = [2]uint32{width, height}
	return nil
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
	backend backend
}

// newSession returns fakes whose view waits to be canceled, as View does.
func newSession(t *testing.T) *session {
	s := &session{}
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
		out:  io.Discard,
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
	go func() { done <- stream(s.ctx, s.cancel, options{bufferFrames: 2}, s.backend) }()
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
		"ctrl-c twice": func(s *session) { s.cancel(errUserQuit); s.cancel(errUserQuit) },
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
		{transport.ErrHostBusy, "try again in about 10 seconds"},
		{transport.ErrUntrustedPeer, "--forget"},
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
		s.cancel(errUserQuit)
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
		s.cancel(errUserQuit)
	})
	if err := s.run(t); err != nil {
		t.Fatal(err)
	}
	if s.window.shown != [2]uint32{1920, 1080} {
		t.Fatal(s.window.shown)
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
