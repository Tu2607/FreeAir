package hosting

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"freeair/internal/capture"
	"freeair/internal/transport"
	"freeair/pkg/proto"
)

// capturer is the part of *capture.Capturer that a session uses.
type capturer interface {
	Display() capture.Display
	Size() (width, height int)
	Next(context.Context) (capture.Frame, error)
	Refresh()
	Stats() capture.Stats
	Close() error
}

func startCapture(ctx context.Context, o capture.Options) (capturer, error) {
	c, err := capture.StartContext(ctx, o)
	if err != nil {
		return nil, err // not a nil *Capturer inside the interface
	}
	return c, nil
}

const (
	recoveryLimit = 10 * time.Second // from losing a display to the first picture of the next
	recoveryRetry = 100 * time.Millisecond
)

var (
	// ErrNoReplacement ends a session whose display was not replaced in time.
	ErrNoReplacement = fmt.Errorf("the main display was disconnected and no new one delivered a picture within %v", recoveryLimit)
	// ErrLocked ends a session that lost its display while the Mac was locked.
	ErrLocked = errors.New("the main display was disconnected while the Mac was locked; unlock it and rerun freeair-client")
)

// DisplayConnectedError ends a session when macOS stops the capture of a
// display that is still there.
type DisplayConnectedError struct{ ID uint32 }

func (e *DisplayConnectedError) Error() string {
	return fmt.Sprintf("capture stopped, but its display (ID %d) is still connected; rerun freeair-client", e.ID)
}

// source captures one display for one viewer session at a time. Transport calls
// Configure, Run and Close in that order and never concurrently.
type source struct {
	options  capture.Options
	fpsSet   bool // reject viewers that ask for another frame rate
	start    func(context.Context, capture.Options) (capturer, error)
	displays func() ([]capture.Display, error)
	locked   func() bool
	log      io.Writer
	resized  func(width, height int) // optional, see Options.Resized

	// Session state, released by Close. While replace runs, it belongs to the
	// goroutine started there.
	hello   proto.Hello
	session capture.Options // options with the viewer's choices
	capture capturer
	config  proto.SessionConfig
	first   capture.Frame // the initial IDR of capture until run takes it
	began   time.Time     // when the session's first picture was ready
	native  sync.WaitGroup

	sent    atomic.Uint64 // last frame ID the sender accepted
	dropped atomic.Uint64 // encoded frames that were not sent

	mu   sync.Mutex    // guards the fields below and log during run
	live capturer      // for monitor; nil while a lost display is being replaced
	past capture.Stats // of the session's earlier captures
}

// Configure starts capture and waits for the first IDR, so the viewer is told
// about a stream that is ready.
func (s *source) Configure(ctx context.Context, hello proto.Hello) (proto.SessionConfig, error) {
	var none proto.SessionConfig
	o := s.options
	switch {
	case hello.Codec != "hevc" || hello.Chroma != "420-10bit":
		return none, fmt.Errorf("viewer asked for unsupported video %q %q", hello.Codec, hello.Chroma)
	case hello.FPS < 1 || hello.FPS > 60:
		return none, fmt.Errorf("viewer asked for %d fps, outside 1-60", hello.FPS)
	case s.fpsSet && hello.FPS != uint32(o.FPS):
		return none, fmt.Errorf("viewer asked for %d fps, but this host was started with --fps %d", hello.FPS, o.FPS)
	}
	o.FPS = int(hello.FPS)
	o.BitrateMbps = int(min(uint32(o.BitrateMbps), max(hello.BitrateMbps, 1)))

	s.hello, s.session = hello, o
	s.config = proto.SessionConfig{
		FPS: hello.FPS, Codec: hello.Codec, Chroma: hello.Chroma, BitDepth: 10, ColorSpace: "bt709",
	}
	if err := s.open(ctx); err != nil {
		return none, err
	}
	s.began = time.Now()
	fmt.Fprintf(s.log, "viewer connected: %s, %d fps, %d Mbps\n", s.picture(), o.FPS, o.BitrateMbps)
	s.announce()
	return s.config, nil
}

// open starts capture, waits for its first IDR and gives it the next
// configuration ID. On failure, release cleans up.
func (s *source) open(ctx context.Context) error {
	c, err := s.start(ctx, s.session)
	if err != nil {
		return err
	}
	s.capture = c
	w, h := c.Size()
	if want := s.hello; (want.Width != 0 || want.Height != 0) && (want.Width != uint32(w) || want.Height != uint32(h)) {
		return fmt.Errorf("viewer asked for %dx%d, but the display is captured at %dx%d", want.Width, want.Height, w, h)
	}
	if s.first, err = c.Next(ctx); err != nil {
		return err
	}
	s.config.ConfigID++
	s.config.Width, s.config.Height = uint32(w), uint32(h)
	return nil
}

// picture describes what is being captured.
func (s *source) picture() string {
	w, h := s.capture.Size()
	return fmt.Sprintf("%s, %dx%d", Describe(s.capture.Display()), w, h)
}

func (s *source) announce() {
	if s.resized != nil {
		s.resized(s.capture.Size())
	}
}

// Close releases whatever Configure and Run left behind. It waits for native
// calls that outlasted the session.
func (s *source) Close() {
	s.native.Wait()
	s.release()
}

func (s *source) release() {
	s.first.Release()
	s.first = capture.Frame{}
	if s.capture != nil {
		s.capture.Close()
		s.capture = nil
	}
}

func (s *source) Run(ctx context.Context, sender *transport.Sender, refresh <-chan struct{}, reports <-chan proto.Status) error {
	return s.run(ctx, sender.Send, refresh, reports)
}

type sendFunc func(context.Context, proto.SessionConfig, proto.Frame, func()) error

// run sends frames while monitor handles everything that must continue on an
// idle desktop, when Next blocks. Only this goroutine calls send.
func (s *source) run(ctx context.Context, send sendFunc, refresh <-chan struct{}, reports <-chan proto.Status) error {
	s.sent.Store(0)
	s.dropped.Store(0)
	s.live, s.past = s.capture, capture.Stats{}
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer wg.Wait()
	defer cancel()
	wg.Go(func() { s.monitor(ctx, refresh, reports) })

	f := s.first
	s.first = capture.Frame{}
	id := uint64(1)
	broken := false         // the viewer lacks a reference; wait for the next IDR
	var offset, last uint64 // of this capture's timestamps, and the session's latest one
	for {
		last = offset + f.PTSMicros
		if broken && !f.IDR {
			f.Release()
			s.dropped.Add(1)
		} else {
			err := send(ctx, s.config, proto.Frame{FrameID: id, PTSMicros: last, Payload: f.Payload}, f.Release)
			switch {
			case err == nil:
				s.sent.Store(id)
				id++
				broken = false
			case errors.Is(err, transport.ErrBackpressure):
				// The sender has already asked for a refresh.
				f.Release()
				s.dropped.Add(1)
				broken = true
			default:
				f.Release()
				return err
			}
		}
		var err error
		f, err = s.capture.Next(ctx)
		if errors.Is(err, capture.ErrDisplayLost) && s.options.Display == 0 && s.options.DisplayID == 0 {
			if err = s.replace(ctx); err == nil {
				f, s.first = s.first, capture.Frame{} // an IDR, so nothing is missing any more
				// Every capture counts from its own first picture. The viewer
				// restarts its playback clock for each configuration, so the
				// slightly different encoding delays of the two do not matter.
				offset = max(uint64(time.Since(s.began)/time.Microsecond), last+1)
			}
		}
		if err != nil {
			return err
		}
	}
}

// replace moves the session to the new main display after its display was lost.
// One deadline covers everything until the new capture has an IDR. Native calls
// cannot be interrupted, so they run in a goroutine that Close waits for.
func (s *source) replace(ctx context.Context) error {
	lost := time.Now()
	ctx, cancel := context.WithTimeoutCause(ctx, recoveryLimit, ErrNoReplacement)
	defer cancel()

	s.mu.Lock()
	s.past, s.live = s.totalLocked(), nil
	fmt.Fprintf(s.log, "display lost: %s; looking for the new main display\n", s.picture())
	s.mu.Unlock()

	done := make(chan error, 1)
	s.native.Go(func() { done <- s.reopen(ctx) })
	var err error
	select {
	case err = <-done:
	case <-ctx.Done():
	}
	if ctx.Err() != nil {
		return context.Cause(ctx) // s now belongs to the goroutine
	}
	if err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.live = s.capture
	fmt.Fprintf(s.log, "stream resumed after %d ms: %s\n", time.Since(lost).Milliseconds(), s.picture())
	s.announce()
	return nil
}

// reopen closes the lost capture and opens one on the current main display. It
// retries only while macOS has no main display or takes it away again.
func (s *source) reopen(ctx context.Context) error {
	// Streaming across a lock needs its own security decision.
	if s.locked() {
		return ErrLocked
	}
	lost := s.capture.Display()
	s.release()
	// Only a fresh ScreenCaptureKit list is reliable: CoreGraphics still reported
	// lost displays as online.
	ds, err := s.displays()
	if err != nil && !errors.Is(err, capture.ErrNoMainDisplay) {
		return err
	}
	if slices.ContainsFunc(ds, func(d capture.Display) bool { return d.ID == lost.ID }) {
		return &DisplayConnectedError{lost.ID}
	}
	for {
		err := s.open(ctx)
		if err == nil {
			if s.locked() {
				return ErrLocked
			}
			return nil
		}
		s.release()
		if !errors.Is(err, capture.ErrNoMainDisplay) && !errors.Is(err, capture.ErrDisplayLost) {
			return err
		}
		select {
		case <-time.After(recoveryRetry):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// totalLocked adds up the statistics of all captures in this session.
func (s *source) totalLocked() capture.Stats {
	t := s.past
	if s.live != nil {
		c := s.live.Stats()
		t.Frames += c.Frames
		t.IDRs += c.IDRs
		t.Bytes += c.Bytes
		t.Drops += c.Drops
		t.EncodeTime += c.EncodeTime
	}
	return t
}

// monitor forwards refresh requests and prints statistics once a second.
func (s *source) monitor(ctx context.Context, refresh <-chan struct{}, reports <-chan proto.Status) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	var prev capture.Stats
	var viewer proto.Status
	for {
		select {
		case <-ctx.Done():
			return
		case <-refresh:
			s.mu.Lock()
			if s.live != nil { // otherwise a new IDR is on its way
				s.live.Refresh()
			}
			s.mu.Unlock()
		case viewer = <-reports:
		case <-tick.C:
			s.mu.Lock()
			stats := s.totalLocked()
			stats.Drops += s.dropped.Load()
			presented := "none"
			if viewer.LastPresentedFrame != nil {
				presented = fmt.Sprint(*viewer.LastPresentedFrame)
			}
			fmt.Fprintf(s.log, "%s | sent %d | client presented %s (q=%d drop=%d)\n",
				StatsLine(prev, stats), s.sent.Load(), presented, viewer.QueueDepth, viewer.DroppedFrames)
			s.mu.Unlock()
			prev = stats
		}
	}
}
