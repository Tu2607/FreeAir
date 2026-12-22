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

// Source is called only after admission. Run owns a single producer and
// must return on cancellation. Close runs exactly once per session, after
// Configure and any Run have returned, even if Configure failed. It releases
// everything the session still owns. The same Source is reused across sessions.
type Source interface {
	Configure(context.Context, proto.Hello) (proto.SessionConfig, error)
	Run(ctx context.Context, send *Sender, refresh <-chan struct{}, reports <-chan proto.Status) error
	Close()
}

func compatible(h proto.Hello, c proto.SessionConfig) bool {
	return c.Codec == h.Codec && c.Chroma == h.Chroma && c.FPS == h.FPS &&
		(h.Width == 0 && h.Height == 0 || h.Width == c.Width && h.Height == c.Height)
}

// Serve binds only the selected private address. It accepts reconnects
// serially, refusing concurrent viewers without starting a second source.
// report receives effective buffers and the result of each admitted session.
// If source cleanup outlasts a session, report first gets ErrCleanupPending.
// Serve waits for that cleanup before returning.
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
	return d.serve(ctx, l, src, func(err error) {
		if report != nil {
			report(s.buffers, err)
		}
	})
}

func (d *Device) serve(ctx context.Context, l *quic.Listener, src Source, report func(error)) error {
	report(nil)
	active := make(chan struct{}, 1)
	defer func() { active <- struct{}{} }()
	// Refuse new viewers before waiting for the last session's cleanup.
	defer l.Close()
	for {
		conn, err := l.Accept(ctx)
		if err != nil {
			return err
		}
		select {
		case active <- struct{}{}:
			go func() {
				defer func() { <-active }()
				report(d.host(ctx, conn, src, func() { report(ErrCleanupPending) }))
			}()
		default:
			closeConn(conn, ErrViewerActive)
		}
	}
}

// host runs one session. It returns after src.Close, however long the
// connection has been closed by then.
func (d *Device) host(ctx context.Context, conn *quic.Conn, src Source, pending func()) error {
	s, err := d.begin(ctx, conn)
	if err != nil {
		return err
	}
	control, hello, err := s.acceptHello()
	if err == nil {
		err = s.host(control, hello, src, pending)
	}
	return s.finish(err)
}

func (s *session) acceptHello() (controlStream, proto.Hello, error) {
	var none proto.Hello
	setup, cancel := context.WithTimeout(s.ctx, helloTimeout)
	defer cancel()
	stream, err := s.conn.AcceptStream(setup)
	if err != nil {
		return nil, none, fmt.Errorf("wait for HELLO: %w", err)
	}
	deadline, _ := setup.Deadline()
	if err = stream.SetDeadline(deadline); err != nil {
		return nil, none, err
	}
	msg, err := proto.ReadControl(stream)
	if err != nil {
		return nil, none, fmt.Errorf("wait for HELLO: %w", err)
	}
	hello, ok := msg.(proto.Hello)
	if !ok {
		return nil, none, errors.New("expected HELLO")
	}
	return stream, hello, nil
}

// host owns the source from Configure through Close.
func (s *session) host(control controlStream, hello proto.Hello, src Source, pending func()) error {
	cleaned := make(chan struct{})
	defer close(cleaned)
	s.wg.Go(func() {
		<-s.ctx.Done()
		select {
		case <-cleaned:
		case <-time.After(cleanupGrace):
			pending()
		}
	})
	defer src.Close()
	err := s.stream(control, hello, src)
	// Close the connection now. Source cleanup may wait on native code.
	s.end(err)
	return err
}

// stream publishes the configuration and runs the source until the session ends.
func (s *session) stream(control controlStream, hello proto.Hello, src Source) error {
	cfg, err := s.configure(hello, src)
	if err != nil {
		return err
	}
	if cfg.ConfigID != 1 || !compatible(hello, cfg) {
		return errors.New("unsupported source configuration")
	}
	if err = control.SetDeadline(time.Now().Add(configWriteTimeout)); err != nil {
		return err
	}
	if err = proto.WriteControl(control, cfg); err != nil {
		return fmt.Errorf("send session configuration: %w", err)
	}
	if err = control.SetDeadline(time.Time{}); err != nil {
		return err
	}
	reports := make(chan proto.Status, 1)
	sender := newSender(s.conn, control, hello, cfg)
	defer sender.close()
	return s.run(
		func(ctx context.Context) error { return src.Run(ctx, sender, sender.refresh, reports) },
		sender.wait,
		func(context.Context) error { return hostFeedback(control, sender, reports) })
}

// configure gives the source one deadline for all of its setup. Native code
// can block past it, so expiry ends the session without waiting for Configure.
// A result that arrives after the session has ended is discarded.
func (s *session) configure(hello proto.Hello, src Source) (proto.SessionConfig, error) {
	setup, cancel := context.WithTimeout(s.ctx, setupTimeout)
	defer cancel()
	expired := func() error { return fmt.Errorf("source setup: %w", setup.Err()) }
	stop := context.AfterFunc(setup, func() { s.end(expired()) })
	cfg, err := src.Configure(setup, hello)
	if !stop() {
		return proto.SessionConfig{}, expired()
	}
	return cfg, err
}

func hostFeedback(r io.Reader, s *Sender, reports chan proto.Status) error {
	for {
		msg, err := proto.ReadControl(r)
		if err != nil {
			return err
		}
		switch m := msg.(type) {
		case proto.Status:
			replace(reports, m)
		case proto.RequestIDR:
			s.request() // coalesced with a request the source has not taken yet
		default:
			return errors.New("unexpected viewer control message")
		}
	}
}
