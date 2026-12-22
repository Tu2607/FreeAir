package transport

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"sync/atomic"
	"time"

	"freeair/pkg/proto"
	"github.com/quic-go/quic-go"
)

// Decoder borrows each frame only for the duration of Decode. arrival is the
// local monotonic time at which the complete picture was read. A nil return
// confirms decode, not presentation. A *FatalError ends the session; any other
// error requests recovery. Status must be safe during Decode and return an
// independent snapshot. Transport overwrites its QueueDepth. Both operations
// must honor shutdown.
type Decoder interface {
	Decode(ctx context.Context, cfg proto.SessionConfig, frame proto.Frame, arrival time.Time) error
	Status() proto.Status
}

// View connects once. Reconnect by invoking View again, with fresh authentication.
// It returns ErrHostBusy if the host refuses a second viewer, ErrUntrustedPeer
// once trust is revoked and the cause of ctx if that ends the session.
func (d *Device) View(ctx context.Context, addr netip.AddrPort, hello proto.Hello, decoder Decoder) (Buffers, error) {
	s, err := clientSocket(addr)
	if err != nil {
		return Buffers{}, err
	}
	defer s.close()
	conn, err := d.dial(ctx, s, addr, false, quicConfig(false, false))
	if err != nil {
		if ctx.Err() != nil {
			err = context.Cause(ctx)
		}
		return s.buffers, closeError(err)
	}
	return s.buffers, d.view(ctx, conn, hello, decoder)
}

func (d *Device) view(ctx context.Context, conn *quic.Conn, hello proto.Hello, decoder Decoder) error {
	s, err := d.begin(ctx, conn)
	if err != nil {
		return err
	}
	return s.finish(s.view(hello, decoder))
}

func (s *session) view(hello proto.Hello, decoder Decoder) error {
	control, initial, err := s.requestConfig(hello)
	if err != nil {
		return err
	}
	configs := make(chan proto.SessionConfig, 1)
	requests := make(chan proto.RequestIDR, 1)
	reports := make(chan proto.Status, 1)
	var depth atomic.Uint32
	return s.run(
		func(ctx context.Context) error {
			prev := initial.ConfigID
			for {
				msg, err := proto.ReadControl(control)
				if err != nil {
					return err
				}
				cfg, ok := msg.(proto.SessionConfig)
				if !ok || cfg.ConfigID == 0 || cfg.ConfigID != prev+1 || !compatible(hello, cfg) {
					return fmt.Errorf("unexpected host control after configuration %d", prev)
				}
				prev = cfg.ConfigID
				select {
				case configs <- cfg:
				case <-ctx.Done():
					return ctx.Err()
				}
			}
		},
		func(ctx context.Context) error { return controlWriter(ctx, control, requests, reports) },
		func(ctx context.Context) error {
			tick := time.NewTicker(reportInterval)
			defer tick.Stop()
			for {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-tick.C:
					status := decoder.Status()
					status.QueueDepth = depth.Load()
					replace(reports, status)
				}
			}
		},
		func(ctx context.Context) error {
			return receive(ctx, s.conn, initial, configs, decoder, &depth, func(req proto.RequestIDR) { replace(requests, req) })
		})
}

// requestConfig sends HELLO and waits for the host to finish its setup.
func (s *session) requestConfig(hello proto.Hello) (controlStream, proto.SessionConfig, error) {
	var none proto.SessionConfig
	stream, err := s.conn.OpenStream()
	if err != nil {
		return nil, none, err
	}
	if err = stream.SetDeadline(time.Now().Add(helloTimeout)); err != nil {
		return nil, none, err
	}
	if err = proto.WriteControl(stream, hello); err != nil {
		return nil, none, fmt.Errorf("send HELLO: %w", err)
	}
	if err = stream.SetDeadline(time.Now().Add(configReadTimeout)); err != nil {
		return nil, none, err
	}
	msg, err := proto.ReadControl(stream)
	if err != nil {
		return nil, none, fmt.Errorf("wait for session configuration: %w", err)
	}
	initial, ok := msg.(proto.SessionConfig)
	if !ok || initial.ConfigID != 1 || !compatible(hello, initial) {
		return nil, none, errors.New("invalid initial session configuration")
	}
	return stream, initial, stream.SetDeadline(time.Time{})
}

// Each mailbox has a single producer and one slot. A blocked QUIC writer
// must not make an old status snapshot accumulate behind it.
func replace[T any](ch chan T, v T) {
	select {
	case ch <- v:
		return
	default:
	}
	select {
	case <-ch:
	default:
	}
	ch <- v
}

func controlWriter(ctx context.Context, w io.Writer, requests <-chan proto.RequestIDR, reports <-chan proto.Status) error {
	var pending *proto.Status
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		var msg any
		select {
		case req := <-requests:
			msg = req
		default:
			if pending != nil {
				select {
				case latest := <-reports:
					pending = &latest
				default:
				}
				msg = *pending
				pending = nil
			} else {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case req := <-requests:
					msg = req
				case status := <-reports:
					pending = &status
					continue
				}
			}
		}
		if err := proto.WriteControl(w, msg); err != nil {
			return err
		}
	}
}
