package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync/atomic"
	"time"

	"freeair/internal/clientwin"
	"freeair/internal/transport"
	"freeair/pkg/proto"
)

// errUserQuit is the cancellation cause for Esc, closing the window and Ctrl-C.
var errUserQuit = errors.New("quit by user")

const statsInterval = time.Second

// window and player are what a streaming session needs from clientwin.
type window interface {
	Run() error
	OpenRenderer(vsync, integerScale bool) (clientwin.Renderer, error)
	Show(width, height uint32) error
	SetTitle(title string)
	Destroy()
}

type player interface {
	transport.Decoder
	Stats() clientwin.Stats
	Redraw()
	Close()
}

// backend holds the operations that tests replace.
type backend struct {
	newWindow func(clientwin.WindowOptions) (window, error)
	newPlayer func(func() (clientwin.Renderer, error), clientwin.PlayerOptions) (player, error)
	view      func(context.Context, transport.Decoder) error
	out       io.Writer
}

// stream runs one session. The caller's thread becomes the UI thread. It
// returns nil only if the user quit.
func stream(ctx context.Context, cancel context.CancelCauseFunc, o options, b backend) error {
	// The window can ask for a redraw before the player exists.
	var current atomic.Pointer[player]
	w, err := b.newWindow(clientwin.WindowOptions{
		Title:      "FreeAir",
		Fullscreen: o.fullscreen,
		Redraw: func() {
			if p := current.Load(); p != nil {
				(*p).Redraw()
			}
		},
		Close: func() { cancel(errUserQuit) },
	})
	if err != nil {
		return err
	}

	done := make(chan error, 1)
	go func() {
		// play closes the player while the message loop still runs.
		err := play(ctx, cancel, o, b, w, &current)
		w.Destroy()
		done <- err
	}()
	if err := w.Run(); err != nil {
		cancel(&transport.FatalError{Err: err})
	}
	return explain(<-done)
}

// play owns the player from creation to Close.
func play(ctx context.Context, cancel context.CancelCauseFunc, o options, b backend, w window,
	current *atomic.Pointer[player]) error {
	p, err := b.newPlayer(
		func() (clientwin.Renderer, error) { return w.OpenRenderer(o.vsync, o.integerScale) },
		clientwin.PlayerOptions{
			BufferFrames: o.bufferFrames,
			Configured:   w.Show,
			Fatal:        func(err error) { cancel(err) },
		})
	if err != nil {
		return err
	}
	defer p.Close()
	current.Store(&p)

	m := &meter{player: p}
	stop := make(chan struct{})
	reported := make(chan struct{})
	go func() {
		defer close(reported)
		report(stop, o.titleStats, m, w, b.out)
	}()
	err = b.view(ctx, m)
	close(stop)
	<-reported
	return result(context.Cause(ctx), err)
}

// result picks the session's outcome from the cancellation cause and what View
// returned. A fatal cause wins over the errors that follow from it.
func result(cause, err error) error {
	var fatal *transport.FatalError
	switch {
	case errors.As(cause, &fatal):
		return cause
	case errors.Is(err, errUserQuit):
		return nil
	case err == nil && cause == errUserQuit:
		return nil
	case err == nil:
		return errors.New("the session ended")
	}
	return err
}

// explain adds what the user can do about a session error.
func explain(err error) error {
	switch {
	case errors.Is(err, transport.ErrHostBusy):
		return fmt.Errorf("%w; it may still be ending the previous session, try again in about 10 seconds", err)
	case errors.Is(err, transport.ErrUntrustedPeer):
		return fmt.Errorf("%w; to pair again, run --forget on both devices and then --pair on both", err)
	}
	return err
}

// meter counts the received picture bytes, which the renderer does not report.
type meter struct {
	player
	bytes atomic.Uint64
}

func (m *meter) Decode(ctx context.Context, cfg proto.SessionConfig, frame proto.Frame, arrival time.Time) error {
	m.bytes.Add(uint64(len(frame.Payload)))
	return m.player.Decode(ctx, cfg, frame, arrival)
}

// report prints statistics once a second until stop is closed.
func report(stop <-chan struct{}, title bool, m *meter, w window, out io.Writer) {
	tick := time.NewTicker(statsInterval)
	defer tick.Stop()
	last, lastBytes, lastTime := m.Stats(), m.bytes.Load(), time.Now()
	for {
		select {
		case <-stop:
			return
		case now := <-tick.C:
			stats, bytes := m.Stats(), m.bytes.Load()
			line := statsLine(last, stats, bytes-lastBytes, now.Sub(lastTime))
			last, lastBytes, lastTime = stats, bytes, now
			fmt.Fprintln(out, line)
			if title {
				w.SetTitle("FreeAir | " + line)
			}
		}
	}
}

// statsLine describes the interval between two renderer snapshots.
func statsLine(last, now clientwin.Stats, bytes uint64, elapsed time.Duration) string {
	// A counter that went backwards was reset, so it counts from zero.
	delta := func(a, b uint64) uint64 {
		if b < a {
			return b
		}
		return b - a
	}
	decoded := delta(last.FramesDecoded, now.FramesDecoded)
	presented := delta(last.FramesPresented, now.FramesPresented)
	meanMS := func(us, frames uint64) float64 {
		if frames == 0 {
			return 0
		}
		return float64(us) / float64(frames) / 1000
	}
	seconds := elapsed.Seconds()
	return fmt.Sprintf("FPS %.1f | Bitrate %.1f Mbps | Decode %.2f ms | Present %.2f ms | Drops %d",
		float64(presented)/seconds,
		float64(bytes)*8/1e6/seconds,
		meanMS(delta(last.DecodeTimeUS, now.DecodeTimeUS), decoded),
		meanMS(delta(last.PresentTimeUS, now.PresentTimeUS), presented),
		delta(last.FramesDropped, now.FramesDropped))
}
