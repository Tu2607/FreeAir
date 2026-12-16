package transport

import (
	"context"
	"errors"
	"io"
	"net/netip"
	"time"

	"freeair/pkg/proto"
	"github.com/quic-go/quic-go"
)

// Source is called only after admission. Run owns a single producer and
// must return on cancellation. It can reuse the same Source across sessions.
type Source interface {
	Configure(context.Context, proto.Hello) (proto.SessionConfig, error)
	Run(ctx context.Context, send *Sender, refresh <-chan struct{}, reports <-chan proto.Status) error
}

func compatible(h proto.Hello, c proto.SessionConfig) bool {
	return c.Codec == h.Codec && c.Chroma == h.Chroma && c.FPS == h.FPS &&
		(h.Width == 0 && h.Height == 0 || h.Width == c.Width && h.Height == c.Height)
}

// Serve binds only the selected private address. It accepts reconnects
// serially, refusing concurrent viewers without starting a second source.
// report receives effective buffers and the result of each admitted session.
func (d *Device) Serve(ctx context.Context, addr netip.AddrPort, src Source, report func(Buffers, error)) error {
	if err := privateEndpoint(addr); err != nil {
		return err
	}
	s, err := openSocket(addr)
	if err != nil {
		return err
	}
	defer s.close()
	l, err := d.listen(s, false, quicConfig(true, false))
	if err != nil {
		return err
	}
	defer l.Close()
	if report != nil {
		report(s.buffers, nil)
	}
	active := make(chan struct{}, 1)
	defer func() { active <- struct{}{} }()
	for {
		conn, err := l.Accept(ctx)
		if err != nil {
			return err
		}
		select {
		case active <- struct{}{}:
			go func() {
				defer func() { <-active }()
				err := d.host(ctx, conn, src)
				if report != nil {
					report(s.buffers, err)
				}
			}()
		default:
			_ = conn.CloseWithError(1, "busy")
		}
	}
}

func (d *Device) host(ctx context.Context, conn *quic.Conn, src Source) error {
	defer conn.CloseWithError(0, "host closed")
	release, err := d.admit(conn)
	if err != nil {
		return err
	}
	defer release()
	stop := context.AfterFunc(ctx, func() { conn.CloseWithError(0, "canceled") })
	defer stop()
	setup, cancel := context.WithTimeout(ctx, negotiation)
	defer cancel()
	stream, err := conn.AcceptStream(setup)
	if err != nil {
		return err
	}
	deadline, _ := setup.Deadline()
	if err = stream.SetDeadline(deadline); err != nil {
		return err
	}
	msg, err := proto.ReadControl(stream)
	if err != nil {
		return err
	}
	hello, ok := msg.(proto.Hello)
	if !ok {
		return errors.New("expected HELLO")
	}
	cfg, err := src.Configure(setup, hello)
	if err != nil {
		return err
	}
	if cfg.ConfigID != 1 || !compatible(hello, cfg) {
		return errors.New("unsupported source configuration")
	}
	if err = proto.WriteControl(stream, cfg); err != nil {
		return err
	}
	if err = stream.SetDeadline(time.Time{}); err != nil {
		return err
	}
	cancel()
	reports := make(chan proto.Status, 1)
	sender := newSender(conn, stream, hello, cfg)
	defer sender.close()
	return session(ctx, conn,
		func(ctx context.Context) error { return src.Run(ctx, sender, sender.refresh, reports) },
		func(ctx context.Context) error { return sender.wait(ctx) },
		func(ctx context.Context) error { return hostFeedback(stream, sender, reports) })
}

func hostFeedback(r io.Reader, s *Sender, reports chan proto.Status) error {
	var last time.Time
	for {
		msg, err := proto.ReadControl(r)
		if err != nil {
			return err
		}
		switch m := msg.(type) {
		case proto.Status:
			replace(reports, m)
		case proto.RequestIDR:
			if time.Since(last) >= 75*time.Millisecond {
				s.request()
				last = time.Now()
			}
		default:
			return errors.New("unexpected viewer control message")
		}
	}
}
