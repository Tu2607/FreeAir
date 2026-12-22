package transport

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"freeair/pkg/proto"
	"github.com/quic-go/quic-go"
)

// ErrBackpressure leaves the rejected frame with the producer. A refresh
// has already been requested. Do not submit dependents of the rejected frame.
var ErrBackpressure = errors.New("video sender full")

type submission struct {
	frame   proto.Frame
	release func()
}

func (p submission) free() {
	if p.release != nil {
		p.release()
	}
}

type gopWriter struct {
	stream   *quic.SendStream
	pending  chan submission
	done     chan struct{}
	canceled atomic.Bool
	sealed   bool
}

func (g *gopWriter) seal() {
	if !g.sealed {
		g.sealed = true
		close(g.pending)
	}
}
func (g *gopWriter) retire() {
	g.canceled.Store(true)
	g.stream.CancelWrite(1)
	g.seal()
	<-g.done
}

// Sender is owned by one Source.Run invocation. At most two writes and
// two queued pictures can own payloads. A new IDR clears obsolete queued
// work before taking ownership, even if an old stream has exhausted credit.
type Sender struct {
	conn         *quic.Conn
	control      controlStream
	hello        proto.Hello
	config       proto.SessionConfig
	last         uint64
	current, old *gopWriter
	refresh      chan struct{}
	failure      chan error
	broken       atomic.Bool
}

func newSender(c *quic.Conn, control controlStream, h proto.Hello, cfg proto.SessionConfig) *Sender {
	return &Sender{conn: c, control: control, hello: h, config: cfg, refresh: make(chan struct{}, 1), failure: make(chan error, 1)}
}
func (s *Sender) wait(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case err := <-s.failure:
		return err
	}
}
func (s *Sender) close() {
	if s.old != nil {
		s.old.retire()
	}
	if s.current != nil {
		s.current.retire()
	}
}

// Dropped records a local pre-write loss, including the final idle update.
func (s *Sender) Dropped() {
	s.broken.Store(true)
	s.request()
}
func (s *Sender) request() {
	select {
	case s.refresh <- struct{}{}:
	default:
	}
}

// Send accepts consecutive frame IDs starting at 1. Supply a new configuration
// only with an IDR. On success the caller must not reuse the payload until
// release runs. Release must be concurrency-safe and must not block.
func (s *Sender) Send(ctx context.Context, cfg proto.SessionConfig, f proto.Frame, release func()) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if f.FrameID == 0 || f.FrameID != s.last+1 || len(f.Payload) == 0 || len(f.Payload) > proto.MaxPictureBytes {
		return errors.New("invalid frame sequence or size")
	}
	idr := proto.IsIDR(f.Payload)
	if idr && !proto.IsGOPStart(f.Payload) {
		return errors.New("IDR without parameter sets")
	}
	if cfg != s.config {
		if !idr || cfg.ConfigID == 0 || cfg.ConfigID != s.config.ConfigID+1 || !compatible(s.hello, cfg) {
			return errors.New("invalid configuration change")
		}
		if err := s.control.SetWriteDeadline(time.Now().Add(configWriteTimeout)); err != nil {
			return err
		}
		if err := proto.WriteControl(s.control, cfg); err != nil {
			return err
		}
		if err := s.control.SetWriteDeadline(time.Time{}); err != nil {
			return err
		}
		s.config = cfg
	}
	if idr {
		if err := s.start(ctx); err != nil {
			return err
		}
		s.broken.Store(false)
	} else if s.current == nil {
		return errors.New("first frame must be an IDR")
	} else if s.broken.Load() {
		return ErrBackpressure
	}
	select {
	case s.current.pending <- submission{f, release}:
		s.last = f.FrameID
		return nil
	default:
		s.Dropped()
		return ErrBackpressure
	}
}

func (s *Sender) start(ctx context.Context) error {
	if s.old != nil {
		s.old.retire()
		s.old = nil
	}
	if s.current != nil {
		s.current.seal()
		s.old = s.current
		s.current = nil
		// Preserve in-flight repair. A backlog cannot consume replacement capacity.
		if len(s.old.pending) > 0 {
			s.old.retire()
			s.old = nil
		}
	}
	open, cancel := context.WithTimeout(ctx, 450*time.Millisecond)
	defer cancel()
	stream, err := s.conn.OpenUniStreamSync(open)
	if err != nil {
		return err
	}
	g := &gopWriter{stream: stream, pending: make(chan submission, 2), done: make(chan struct{})}
	s.current = g
	go s.write(g, s.config.ConfigID)
	return nil
}

func (s *Sender) write(g *gopWriter, id uint32) {
	defer close(g.done)
	err := proto.WriteStreamHeader(g.stream, id)
	for p := range g.pending {
		if err == nil {
			err = proto.WriteFrame(g.stream, p.frame)
		}
		p.free()
		if err != nil {
			if !g.canceled.Load() {
				var reset *quic.StreamError
				if errors.As(err, &reset) {
					s.request()
				} else {
					select {
					case s.failure <- err:
					default:
					}
				}
			}
			break
		}
	}
	if err == nil {
		_ = g.stream.Close()
	} else {
		g.stream.CancelWrite(1)
	}
	// The producer closes the queue on GOP change or session teardown.
	for p := range g.pending {
		p.free()
	}
}
