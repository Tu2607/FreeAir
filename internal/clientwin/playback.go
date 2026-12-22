package clientwin

import (
	"context"
	"errors"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"freeair/internal/transport"
	"freeair/pkg/proto"
)

const (
	maxPending    = 3 // candidate slots in the native renderer
	offsetWindow  = 2 * time.Second
	maxOffsets    = 120
	backlogBudget = 150 * time.Millisecond
	backlogFrames = 4
	hiddenRetry   = 250 * time.Millisecond // Windows may not announce the end of an occlusion
)

var (
	errClosed   = errors.New("clientwin: player is closed")
	errBacklog  = errors.New("clientwin: decode backlog exceeds the catch-up budget")
	errNeedsIDR = errors.New("clientwin: picture does not continue the decoded stream")
)

// PlayerOptions configures a Player. Both callbacks are required, run on the
// render thread and must not call Close.
type PlayerOptions struct {
	BufferFrames int // 0, 1 or 2
	// Configured is called before the first decode of a new size. It may block
	// briefly. An error is fatal.
	Configured func(width, height uint32) error
	// Fatal is called at most once, for a fatal failure outside Decode.
	Fatal func(error)
}

// Player schedules decoded pictures on a playback timeline. It implements
// transport.Decoder. One locked OS thread makes every Renderer call.
type Player struct {
	options  PlayerOptions
	requests chan *request
	redraw   chan struct{}
	stop     chan struct{}
	stopOnce sync.Once
	done     chan struct{}
	snapshot atomic.Pointer[snapshot]

	// The render thread owns everything below.
	renderer  Renderer
	err       error // ends playback
	timeline  timeline
	pending   []candidate // mirrors the renderer's slots, oldest first
	hidden    bool        // the last presentation was not shown
	config    proto.SessionConfig
	broken    bool // decoding cannot continue without a fresh IDR
	behind    int  // consecutive pictures over the backlog budget
	decoded   uint64
	presented uint64
}

type candidate struct {
	id     uint64
	source time.Time
	due    time.Time
}

type request struct {
	ctx     context.Context
	cfg     proto.SessionConfig
	frame   proto.Frame
	arrival time.Time
	idr     bool
	done    chan error
	restart bool      // starts a new decoder chain and timeline
	source  time.Time // position on the timeline
}

type snapshot struct {
	stats              Stats
	decoded, presented uint64
}

// NewPlayer starts the render thread and runs open on it.
func NewPlayer(open func() (Renderer, error), o PlayerOptions) (*Player, error) {
	if o.BufferFrames < 0 || o.BufferFrames > 2 || o.Configured == nil || o.Fatal == nil {
		return nil, errors.New("clientwin: invalid player options")
	}
	p := &Player{
		options:  o,
		requests: make(chan *request),
		redraw:   make(chan struct{}, 1),
		stop:     make(chan struct{}),
		done:     make(chan struct{}),
	}
	opened := make(chan error)
	go func() {
		defer close(p.done)
		runtime.LockOSThread() // The thread exits with this goroutine.
		var err error
		if p.renderer, err = open(); err != nil {
			opened <- err
			return
		}
		defer p.renderer.Close()
		p.publish()
		opened <- nil
		p.run()
	}()
	if err := <-opened; err != nil {
		return nil, err
	}
	return p, nil
}

// Decode waits for presentation capacity, decodes the picture and schedules it.
// It does not wait for the picture to be shown.
func (p *Player) Decode(ctx context.Context, cfg proto.SessionConfig, frame proto.Frame, arrival time.Time) error {
	r := &request{ctx: ctx, cfg: cfg, frame: frame, arrival: arrival, idr: proto.IsIDR(frame.Payload), done: make(chan error, 1)}
	select {
	case p.requests <- r:
		// The render thread may be reading the payload, so always wait for it.
		return <-r.done
	case <-ctx.Done():
		return ctx.Err()
	case <-p.stop:
		return errClosed
	}
}

// Status reports progress without waiting for the render thread.
func (p *Player) Status() proto.Status {
	s := p.snapshot.Load()
	status := proto.Status{DroppedFrames: s.stats.FramesDropped}
	if s.decoded != 0 {
		status.LastDecodedFrame = new(s.decoded)
	}
	if s.presented != 0 {
		status.LastPresentedFrame = new(s.presented)
	}
	return status
}

// Stats returns the renderer counters after its latest operation.
func (p *Player) Stats() Stats { return p.snapshot.Load().stats }

// Redraw asks the render thread to retry the newest due picture or repaint the
// last one. It never blocks.
func (p *Player) Redraw() {
	select {
	case p.redraw <- struct{}{}:
	default:
	}
}

// Close stops the render thread and waits until it has closed the renderer.
func (p *Player) Close() {
	p.stopOnce.Do(func() { close(p.stop) })
	<-p.done
}

func (p *Player) run() {
	timer := time.NewTimer(0)
	defer timer.Stop()
	var waiting *request // accepted, but every slot holds a future picture
	for p.err == nil {
		if !p.hidden {
			p.presentDue()
		}
		if p.err != nil {
			break
		}
		if waiting != nil && (waiting.restart || p.hidden || len(p.pending) < maxPending) {
			waiting.done <- p.decode(waiting)
			waiting = nil
			p.hidden = false // New input earns one more attempt.
			continue
		}

		requests := p.requests
		var canceled <-chan struct{}
		if waiting != nil {
			requests, canceled = nil, waiting.ctx.Done()
		}
		var due <-chan time.Time
		if len(p.pending) > 0 {
			wait := hiddenRetry
			if !p.hidden {
				next := p.pending[0].due
				for _, c := range p.pending[1:] {
					if c.due.Before(next) {
						next = c.due
					}
				}
				wait = time.Until(next)
			}
			timer.Reset(wait)
			due = timer.C
		}
		select {
		case <-due:
			p.hidden = false
		case r := <-requests:
			if err := p.accept(r); err != nil {
				r.done <- err
			} else {
				waiting = r
			}
		case <-p.redraw:
			if !p.presentDue() {
				p.present(0)
			}
		case <-canceled:
			waiting.done <- waiting.ctx.Err()
			waiting = nil
		case <-p.stop:
			p.err = errClosed
		}
	}
	if waiting != nil {
		waiting.done <- p.err
	}
	for {
		select {
		case r := <-p.requests:
			r.done <- p.err
		case <-p.stop:
			return
		}
	}
}

// accept places a picture on the timeline before it waits for a slot. An
// earlier offset also advances the pictures already scheduled.
func (p *Player) accept(r *request) error {
	r.restart = p.broken || r.cfg.ConfigID != p.config.ConfigID || r.frame.FrameID != p.decoded+1
	if r.restart {
		if !r.idr {
			return errNeedsIDR
		}
		p.timeline = timeline{delay: time.Duration(p.options.BufferFrames) * time.Second / time.Duration(r.cfg.FPS)}
		p.behind = 0
	}
	r.source = p.timeline.add(r.arrival, r.frame.PTSMicros)
	if !r.restart {
		for i := range p.pending {
			c := &p.pending[i]
			if due := p.timeline.deadline(c.source); due.Before(c.due) {
				c.due = due
			}
		}
	}
	return nil
}

func (p *Player) decode(r *request) error {
	due := p.timeline.deadline(r.source)
	if time.Since(due) <= backlogBudget {
		p.behind = 0
	} else if p.behind++; p.behind >= backlogFrames {
		p.broken = true
		return errBacklog
	}

	var flags DecodeFlags
	if r.idr {
		flags = DecodeKeyframe
	}
	if r.cfg.ConfigID != p.config.ConfigID {
		if err := p.configure(r.cfg); err != nil {
			p.err = fatal(err)
			return p.err
		}
	} else if r.restart {
		flags |= DecodeFlush
		p.pending = p.pending[:0]
	}

	err := p.renderer.Decode(r.frame.Payload, r.frame.FrameID, flags)
	if err != nil {
		p.broken = true
		if _, ok := errors.AsType[*transport.FatalError](err); ok {
			p.err = err
		}
	} else {
		if len(p.pending) == maxPending { // The renderer evicted its oldest.
			p.pending = slices.Delete(p.pending, 0, 1)
		}
		p.pending = append(p.pending, candidate{r.frame.FrameID, r.source, due})
		p.decoded = r.frame.FrameID
		p.broken = false
	}
	p.publish()
	return err
}

func (p *Player) configure(cfg proto.SessionConfig) error {
	if err := p.renderer.ConfigureStream(cfg.Width, cfg.Height); err != nil {
		return err
	}
	p.pending = p.pending[:0]
	resized := cfg.Width != p.config.Width || cfg.Height != p.config.Height
	p.config = cfg
	if resized {
		return p.options.Configured(cfg.Width, cfg.Height)
	}
	return nil
}

// presentDue tries the newest due picture and reports whether there was one.
func (p *Player) presentDue() bool {
	now := time.Now()
	for i := len(p.pending) - 1; i >= 0; i-- {
		if !p.pending[i].due.After(now) {
			// The renderer drops older pictures even if this one stays hidden.
			p.pending = slices.Delete(p.pending, 0, i)
			p.present(p.pending[0].id)
			return true
		}
	}
	return false
}

// present shows the oldest pending picture, or repaints the last for ID zero.
func (p *Player) present(id uint64) {
	shown, err := p.renderer.Present(id)
	p.hidden = !shown
	if shown && err == nil && id != 0 {
		p.pending = slices.Delete(p.pending, 0, 1)
		p.presented = id
	}
	p.publish()
	if err != nil {
		p.err = fatal(err)
		p.options.Fatal(p.err)
	}
}

func (p *Player) publish() {
	p.snapshot.Store(&snapshot{p.renderer.Stats(), p.decoded, p.presented})
}

func fatal(err error) error {
	if _, ok := errors.AsType[*transport.FatalError](err); ok {
		return err
	}
	return &transport.FatalError{Err: err}
}

// timeline maps capture timestamps to local presentation deadlines. The lowest
// recent arrival offset is the best estimate of an undelayed path, so jitter
// and stalls do not move the schedule. Clocks are compared only by elapsed time.
type timeline struct {
	delay   time.Duration
	origin  time.Time // arrival of the first picture, whose timestamp is pts
	pts     uint64
	offsets []arrivalOffset // rolling window, oldest first
	lowest  time.Duration
}

type arrivalOffset struct {
	arrival time.Time
	value   time.Duration
}

// add records an arrival and returns the picture's place on the source clock.
func (t *timeline) add(arrival time.Time, pts uint64) time.Time {
	if t.origin.IsZero() {
		t.origin, t.pts = arrival, pts
	}
	source := t.origin.Add(time.Duration(pts-t.pts) * time.Microsecond)
	old := 0
	for old < len(t.offsets) && (len(t.offsets)-old >= maxOffsets || arrival.Sub(t.offsets[old].arrival) > offsetWindow) {
		old++
	}
	t.lowest = arrival.Sub(source)
	t.offsets = append(t.offsets[:copy(t.offsets, t.offsets[old:])], arrivalOffset{arrival, t.lowest})
	for _, o := range t.offsets {
		t.lowest = min(t.lowest, o.value)
	}
	return source
}

// deadline applies the current offset and the playback delay to a source time.
func (t *timeline) deadline(source time.Time) time.Time {
	return source.Add(t.lowest + t.delay)
}
