// Package viewer runs one viewing session: the stream window, the player and
// its statistics.
package viewer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"freeair/internal/clientwin"
	"freeair/internal/transport"
	"freeair/pkg/proto"
)

var (
	// ErrUserQuit is the cancellation cause for Esc, closing the window and
	// anything else the user does to stop a session.
	ErrUserQuit = errors.New("quit by user")
	// ErrEnded means that the session is over without an error of its own.
	ErrEnded = errors.New("the session ended")
)

const statsInterval = time.Second

// Options describes one session. All fields except Shown are required.
type Options struct {
	Addr         netip.AddrPort // of the host
	BufferFrames int            // playback delay, 0-2
	Fullscreen   bool
	IntegerScale bool // show the picture pixel for pixel when it fits
	TitleStats   bool // show the statistics in the window title
	FPS          int
	BitrateMbps  int
	Log          io.Writer // progress, then statistics once a second
	// Shown is called once, when the stream window has appeared. It runs on the
	// render thread and must not block. Set it if a window of this process is in
	// front, so that the stream window takes the keyboard from it.
	Shown func()
}

// Run connects to the host and plays its stream until the session ends. The
// caller's thread must be locked. It becomes the thread of the stream window.
// Run returns nil only if the user quit. cancel must belong to ctx.
func Run(ctx context.Context, cancel context.CancelCauseFunc, device *transport.Device, o Options) error {
	hello := proto.Hello{Codec: "hevc", Chroma: "420-10bit", FPS: uint32(o.FPS), BitrateMbps: uint32(o.BitrateMbps)}
	return stream(ctx, cancel, o, backend{
		newWindow: func(w clientwin.WindowOptions) (window, error) {
			created, err := clientwin.NewWindow(w)
			if err != nil {
				return nil, err
			}
			return created, nil
		},
		newPlayer: func(open func() (clientwin.Renderer, error), p clientwin.PlayerOptions) (player, error) {
			created, err := clientwin.NewPlayer(open, p)
			if err != nil {
				return nil, err
			}
			return created, nil
		},
		view: func(ctx context.Context, decoder transport.Decoder) error {
			fmt.Fprintf(o.Log, "connecting to %s; the window opens with the first picture\n", o.Addr)
			_, err := device.View(ctx, o.Addr, hello, decoder)
			return err
		},
	})
}

// window and player are what a streaming session needs from clientwin.
type window interface {
	Run() error
	OpenRenderer(integerScale bool) (clientwin.Renderer, error)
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
}

func stream(ctx context.Context, cancel context.CancelCauseFunc, o Options, b backend) error {
	// The window can ask for a redraw before the player exists.
	var current atomic.Pointer[player]
	w, err := b.newWindow(clientwin.WindowOptions{
		Title:      "FreeAir",
		Fullscreen: o.Fullscreen,
		TakeFocus:  o.Shown != nil,
		Redraw: func() {
			if p := current.Load(); p != nil {
				(*p).Redraw()
			}
		},
		Close: func() { cancel(ErrUserQuit) },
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
	return <-done
}

// play owns the player from creation to Close.
func play(ctx context.Context, cancel context.CancelCauseFunc, o Options, b backend, w window,
	current *atomic.Pointer[player]) error {
	show := w.Show
	if o.Shown != nil {
		shown := sync.OnceFunc(o.Shown)
		show = func(width, height uint32) error {
			err := w.Show(width, height)
			if err == nil {
				shown()
			}
			return err
		}
	}
	p, err := b.newPlayer(
		func() (clientwin.Renderer, error) { return w.OpenRenderer(o.IntegerScale) },
		clientwin.PlayerOptions{
			BufferFrames: o.BufferFrames,
			Configured:   show,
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
		report(stop, o.TitleStats, m, w, o.Log)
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
	case errors.Is(err, ErrUserQuit):
		return nil
	case err == nil && cause == ErrUserQuit:
		return nil
	case err == nil:
		return ErrEnded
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
