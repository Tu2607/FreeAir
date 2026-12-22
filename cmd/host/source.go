package main

import (
	"context"
	"errors"
	"fmt"
	"io"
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

// source captures one display for one viewer session at a time. Transport calls
// Configure, Run and Close in that order and never concurrently.
type source struct {
	options capture.Options
	fpsSet  bool // reject viewers that ask for another frame rate
	start   func(context.Context, capture.Options) (capturer, error)
	log     io.Writer

	// Session state, released by Close.
	capture capturer
	config  proto.SessionConfig
	first   capture.Frame // the initial IDR until Run takes it

	sent    atomic.Uint64 // last frame ID the sender accepted
	dropped atomic.Uint64 // encoded frames that were not sent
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

	c, err := s.start(ctx, o)
	if err != nil {
		return none, err
	}
	s.capture = c
	w, h := c.Size()
	if (hello.Width != 0 || hello.Height != 0) && (hello.Width != uint32(w) || hello.Height != uint32(h)) {
		return none, fmt.Errorf("viewer asked for %dx%d, but the display is captured at %dx%d", hello.Width, hello.Height, w, h)
	}
	if s.first, err = c.Next(ctx); err != nil {
		return none, err
	}
	s.config = proto.SessionConfig{
		ConfigID: 1, Width: uint32(w), Height: uint32(h), FPS: hello.FPS,
		Codec: hello.Codec, Chroma: hello.Chroma, BitDepth: 10, ColorSpace: "bt709",
	}
	fmt.Fprintf(s.log, "viewer connected: %s, %dx%d, %d fps, %d Mbps\n", describe(c.Display()), w, h, o.FPS, o.BitrateMbps)
	return s.config, nil
}

// Close releases whatever Configure and Run left behind.
func (s *source) Close() {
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
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer wg.Wait()
	defer cancel()
	wg.Go(func() { s.monitor(ctx, refresh, reports) })

	f := s.first
	s.first = capture.Frame{}
	id := uint64(1)
	broken := false // the viewer lacks a reference; wait for the next IDR
	for {
		if broken && !f.IDR {
			f.Release()
			s.dropped.Add(1)
		} else {
			err := send(ctx, s.config, proto.Frame{FrameID: id, PTSMicros: f.PTSMicros, Payload: f.Payload}, f.Release)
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
		if f, err = s.capture.Next(ctx); err != nil {
			return err
		}
	}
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
			s.capture.Refresh()
		case viewer = <-reports:
		case <-tick.C:
			stats := s.capture.Stats()
			stats.Drops += s.dropped.Load()
			presented := "none"
			if viewer.LastPresentedFrame != nil {
				presented = fmt.Sprint(*viewer.LastPresentedFrame)
			}
			fmt.Fprintf(s.log, "%s | sent %d | client presented %s (q=%d drop=%d)\n",
				statsLine(prev, stats), s.sent.Load(), presented, viewer.QueueDepth, viewer.DroppedFrames)
			prev = stats
		}
	}
}
