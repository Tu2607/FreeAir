package transport

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"time"

	"freeair/pkg/proto"
	"github.com/quic-go/quic-go"
)

const negotiation = 2 * time.Second
const reportInterval = 250 * time.Millisecond

// Decoder borrows each frame only for the duration of Decode. A nil return
// confirms decode, not presentation. Status must be safe during Decode and
// return an independent snapshot. Both operations must honor shutdown.
type Decoder interface {
	Decode(context.Context, proto.SessionConfig, proto.Frame) error
	Status() proto.Status
}

// View connects once. Reconnect by invoking View again, with fresh authentication.
func (d *Device) View(ctx context.Context, addr netip.AddrPort, hello proto.Hello, decoder Decoder) (Buffers, error) {
	s, err := clientSocket(addr)
	if err != nil {
		return Buffers{}, err
	}
	defer s.close()
	conn, err := d.dial(ctx, s, addr, false, quicConfig(false, false))
	if err != nil {
		return s.buffers, err
	}
	return s.buffers, d.view(ctx, conn, hello, decoder)
}

func (d *Device) view(ctx context.Context, conn *quic.Conn, hello proto.Hello, decoder Decoder) error {
	defer conn.CloseWithError(0, "viewer closed")
	release, err := d.admit(conn)
	if err != nil {
		return err
	}
	defer release()
	stop := context.AfterFunc(ctx, func() { conn.CloseWithError(0, "canceled") })
	defer stop()
	stream, err := conn.OpenStream()
	if err != nil {
		return err
	}
	if err = stream.SetDeadline(time.Now().Add(negotiation)); err != nil {
		return err
	}
	if err = proto.WriteControl(stream, hello); err != nil {
		return err
	}
	msg, err := proto.ReadControl(stream)
	if err != nil {
		return err
	}
	initial, ok := msg.(proto.SessionConfig)
	if !ok || initial.ConfigID != 1 || !compatible(hello, initial) {
		return errors.New("invalid initial session configuration")
	}
	if err = stream.SetDeadline(time.Time{}); err != nil {
		return err
	}

	configs := make(chan proto.SessionConfig, 1)
	requests := make(chan proto.RequestIDR, 1)
	reports := make(chan proto.Status, 1)
	return session(ctx, conn,
		func(ctx context.Context) error {
			prev := initial.ConfigID
			for {
				msg, err := proto.ReadControl(stream)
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
		func(ctx context.Context) error { return controlWriter(ctx, stream, requests, reports) },
		func(ctx context.Context) error {
			tick := time.NewTicker(reportInterval)
			defer tick.Stop()
			for {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-tick.C:
					replace(reports, decoder.Status())
				}
			}
		},
		func(ctx context.Context) error {
			return receive(ctx, conn, initial, configs, decoder, func(req proto.RequestIDR) { replace(requests, req) })
		})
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

// Cancel all session operations and unblock QUIC I/O before waiting for peers.
func session(parent context.Context, conn *quic.Conn, ops ...func(context.Context) error) error {
	ctx, cancel := context.WithCancel(parent)
	done := make(chan error, len(ops))
	for _, op := range ops {
		go func() { done <- op(ctx) }()
	}
	err := <-done
	cancel()
	_ = conn.CloseWithError(0, "session ended")
	for i := 1; i < len(ops); i++ {
		<-done
	}
	if parent.Err() != nil {
		return parent.Err()
	}
	return err
}
