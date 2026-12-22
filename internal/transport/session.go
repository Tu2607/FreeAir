package transport

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/quic-go/quic-go"
)

const (
	helloTimeout       = 2 * time.Second
	setupTimeout       = 10 * time.Second
	configWriteTimeout = 2 * time.Second
	// The viewer's wait covers all host setup and delivery of the result.
	configReadTimeout  = 12 * time.Second
	revocationInterval = 250 * time.Millisecond
	reportInterval     = 250 * time.Millisecond
	// Routine source cleanup finishes within this time and is not reported.
	cleanupGrace = 100 * time.Millisecond
)

const revokedReason = "peer trust revoked"

// errFinished ends a session whose operation returned without an error.
var errFinished = errors.New("transport: session finished")

// session owns one admitted connection. Its context ends once. The first cause
// picks the close code and the returned error, and later causes are ignored.
type session struct {
	device  *Device
	conn    *quic.Conn
	peer    ed25519.PublicKey
	release func()
	ctx     context.Context
	cancel  context.CancelCauseFunc
	wg      sync.WaitGroup
}

// begin admits conn and watches its trust. The caller must finish the session.
// A connection that is not admitted is closed.
func (d *Device) begin(parent context.Context, conn *quic.Conn) (*session, error) {
	release, err := d.admit(conn)
	if err != nil {
		closeConn(conn, err)
		return nil, err
	}
	// Admission has already checked the certificate and its key type.
	peer := conn.ConnectionState().TLS.PeerCertificates[0].PublicKey.(ed25519.PublicKey)
	s := &session{device: d, conn: conn, peer: peer, release: release}
	s.ctx, s.cancel = context.WithCancelCause(parent)
	s.wg.Go(s.closeAtEnd)
	s.wg.Go(s.watchTrust)
	return s, nil
}

// end records why the session is over. Only the first call has an effect.
func (s *session) end(err error) {
	if err == nil {
		err = errFinished
	}
	s.cancel(closeError(err))
}

// finish ends the session if nothing else has, joins its goroutines and
// returns the first cause.
func (s *session) finish(err error) error {
	s.end(err)
	s.wg.Wait()
	s.release()
	if err := context.Cause(s.ctx); err != errFinished {
		return err
	}
	return nil
}

// closeAtEnd is the only place that closes an admitted session. It never waits
// for session work, so blocked native calls cannot delay the close.
func (s *session) closeAtEnd() {
	select {
	case <-s.conn.Context().Done():
		s.end(context.Cause(s.conn.Context()))
	case <-s.ctx.Done():
	}
	closeConn(s.conn, context.Cause(s.ctx))
}

func (s *session) watchTrust() {
	tick := time.NewTicker(revocationInterval)
	defer tick.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-tick.C:
			if err := s.device.checkPin(s.peer); err != nil {
				s.end(err)
				return
			}
		}
	}
}

// run starts every operation and waits for all of them. The first to return
// ends the session, which cancels the rest and unblocks their QUIC I/O.
// Nothing starts if the session is already over or its peer was revoked.
func (s *session) run(ops ...func(context.Context) error) error {
	if err := s.device.checkPin(s.peer); err != nil {
		return err
	}
	if s.ctx.Err() != nil {
		return context.Cause(s.ctx)
	}
	var wg sync.WaitGroup
	for _, op := range ops {
		wg.Go(func() { s.end(op(s.ctx)) })
	}
	wg.Wait()
	return nil
}

// closeConn maps the reason a connection is over to its close code. The wire
// carries a fixed category only, never a local diagnostic.
func closeConn(conn *quic.Conn, cause error) {
	var fatal *FatalError
	switch {
	case errors.As(cause, &fatal):
		_ = conn.CloseWithError(closeRendererFailed, "client renderer failure")
	case errors.Is(cause, ErrViewerActive):
		_ = conn.CloseWithError(closeBusy, "busy")
	case errors.Is(cause, ErrUntrustedPeer):
		_ = conn.CloseWithError(closeNormal, revokedReason)
	default:
		_ = conn.CloseWithError(closeNormal, "session ended")
	}
}

// alertBadCertificate is the TLS alert from a peer whose pin check failed.
const alertBadCertificate = 0x100 + 42

// closeError translates the closes that have a meaning of their own: a busy
// host, Device.Forget on either side and a peer that rejected this device's key.
// Others, including the viewer's renderer failure, already name their category.
func closeError(err error) error {
	var rejected *quic.TransportError
	if errors.As(err, &rejected) && rejected.Remote && rejected.ErrorCode == alertBadCertificate {
		return fmt.Errorf("%w: the other device rejected this one", ErrUntrustedPeer)
	}
	var closed *quic.ApplicationError
	if !errors.As(err, &closed) {
		return err
	}
	switch {
	case closed.Remote && closed.ErrorCode == closeBusy:
		return ErrHostBusy
	case closed.ErrorCode == closeNormal && closed.ErrorMessage == revokedReason:
		return ErrUntrustedPeer
	}
	return err
}

// controlStream is the part of *quic.Stream that carries control messages.
type controlStream interface {
	io.ReadWriter
	SetDeadline(time.Time) error
	SetWriteDeadline(time.Time) error
}
