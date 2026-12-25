package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"freeair/internal/transport"
	"freeair/internal/viewer"
	"github.com/quic-go/quic-go"
)

func remoteClose(code quic.ApplicationErrorCode) error {
	return fmt.Errorf("read: %w", &quic.ApplicationError{Remote: true, ErrorCode: code, ErrorMessage: "\x1b[2Jpeer text"})
}

var networkDown = &net.OpError{Op: "write", Net: "udp", Err: os.NewSyscallError("wsasendto", syscall.ENETUNREACH)}

// checkSentence fails for text that a user of the app cannot act on.
func checkSentence(t *testing.T, text string) {
	t.Helper()
	if command.MatchString(text) || strings.Contains(text, "peer text") || strings.ContainsAny(text, "\n\x1b") ||
		len([]rune(text)) > 400 || !strings.ContainsAny(text, ".") {
		t.Errorf("not a plain sentence: %q", text)
	}
}

func TestSessionMessages(t *testing.T) {
	for _, test := range []struct {
		err   error
		shown bool
		want  string
	}{
		{&quic.IdleTimeoutError{}, false, "Check that the address and port"},
		{&quic.HandshakeTimeoutError{}, false, "Check that the address and port"},
		{networkDown, false, "Check that the address and port"},
		{&quic.IdleTimeoutError{}, true, "Lost contact"},
		{networkDown, true, "Lost contact"},
		{&quic.StatelessResetError{}, true, "Lost contact"},
		{&quic.TransportError{ErrorCode: quic.InternalError, ErrorMessage: "write udp: network is unreachable"}, true, "Lost contact"},
		{transport.ErrHostBusy, false, "busy"},
		{fmt.Errorf("%w: the other device rejected this one", transport.ErrUntrustedPeer), false, "Choose Pair"},
		{transport.ErrUntrustedPeer, true, "Choose Pair"},
		{&quic.TransportError{Remote: true, ErrorCode: noProtocol}, false, "pairing mode"},
		{remoteClose(0), true, "The Mac ended the session"},
		{remoteClose(0), false, "The Mac ended the session"},
		{viewer.ErrEnded, true, "The Mac ended the session"},
		{fmt.Errorf("wait for session configuration: %w", os.ErrDeadlineExceeded), false, "did not send a picture"},
		{&transport.FatalError{Err: errors.New("renderer decode failed (-2): device removed")}, true, "could not be shown. Details: renderer decode"},
		{&transport.FatalError{Err: &quic.IdleTimeoutError{}}, true, "could not be shown"},
		{fmt.Errorf("%w: load local identity: denied", errIdentity), false, "key that identifies this PC"},
		{errors.New("invalid initial session configuration"), false, "The session failed. Details: invalid initial"},
	} {
		got := sessionMessage(test.err, test.shown)
		if !strings.Contains(got, test.want) {
			t.Errorf("%v (shown %v): %q, want %q", test.err, test.shown, got, test.want)
		}
		checkSentence(t, got)
	}
}

func TestPairMessages(t *testing.T) {
	for _, test := range []struct {
		err  error
		want string
	}{
		{transport.ErrApprovalRejected, "not approved"},
		{transport.ErrKeyReplacement, "already paired"},
		{context.DeadlineExceeded, "timed out"},
		{context.Canceled, "cancelled"},
		{viewer.ErrUserQuit, "cancelled"},
		{&quic.IdleTimeoutError{}, "Cannot reach the Mac"},
		{networkDown, "Cannot reach the Mac"},
		{&quic.TransportError{Remote: true, ErrorCode: noProtocol}, "not in pairing mode"},
		{fmt.Errorf("%w: denied", errIdentity), "key that identifies this PC"},
		{errors.New("commit peer pin: disk full"), "Nothing was saved. Details: commit peer pin"},
	} {
		got := pairMessage(test.err)
		if !strings.Contains(got, test.want) {
			t.Errorf("%v: %q, want %q", test.err, got, test.want)
		}
		checkSentence(t, got)
	}
}

func TestUnknownErrorsAreCleaned(t *testing.T) {
	for _, cause := range []string{
		"no host is paired; run with --host <ip:port> --pair first",
		"run freeair-client again", "lower --bitrate", "(-verbose) shows more", "", "\x1b[2J\nfake line",
		strings.Repeat("long ", 1000),
	} {
		got := failure("The session failed.", errors.New(cause))
		if !strings.HasPrefix(got, "The session failed.") {
			t.Errorf("%.40q: %q", cause, got)
		}
		checkSentence(t, got)
	}
	for _, cause := range []string{"load C:\\x\\avcodec-62.dll: status -2147024894", "pool - too small"} {
		if got := failure("The session failed.", errors.New(cause)); !strings.HasSuffix(got, "Details: "+cause) {
			t.Errorf("%q was changed to %q", cause, got)
		}
	}
	checkSentence(t, storageMessage(errors.New("credstore: unsafe storage directory")))
	checkSentence(t, missingFileMessage("win_renderer.dll"))
}

// These cases ask quic-go itself which error a dial gives, over a network in
// memory. An update of quic-go must not turn them into unknown errors.
func TestDialErrors(t *testing.T) {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	dial := func(pc *memoryConn, protocol string) error {
		transport := &quic.Transport{Conn: pc}
		defer transport.Close()
		conn, err := transport.Dial(t.Context(), pc.peer.addr,
			&tls.Config{InsecureSkipVerify: true, NextProtos: []string{protocol}},
			&quic.Config{HandshakeIdleTimeout: 200 * time.Millisecond})
		if err == nil {
			conn.CloseWithError(0, "")
		}
		return err
	}

	pc, _ := memoryNetwork()
	if got := sessionMessage(dial(pc, "a"), false); !strings.HasPrefix(got, "Cannot reach the Mac.") {
		t.Errorf("silent address: %q", got)
	}
	pc, _ = memoryNetwork()
	pc.writeErr = networkDown
	if got := sessionMessage(dial(pc, "a"), false); !strings.HasPrefix(got, "Cannot reach the Mac.") {
		t.Errorf("network down: %q", got)
	}

	pc, mac := memoryNetwork()
	listening := &quic.Transport{Conn: mac}
	defer listening.Close()
	listener, err := listening.Listen(&tls.Config{
		Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}, NextProtos: []string{"b"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if err := dial(pc, "a"); !wrongMode(err) {
		t.Errorf("other mode: %v", err)
	}
}

// memoryConn is one end of a packet network with two addresses.
type memoryConn struct {
	addr     net.Addr
	peer     *memoryConn
	packets  chan []byte
	writeErr error

	mu       sync.Mutex
	deadline chan struct{} // closed once reads must stop
}

func memoryNetwork() (pc, mac *memoryConn) {
	end := func(host byte) *memoryConn {
		return &memoryConn{addr: &net.UDPAddr{IP: net.IPv4(192, 168, 1, host), Port: 50000},
			packets: make(chan []byte, 100), deadline: make(chan struct{})}
	}
	pc, mac = end(1), end(2)
	pc.peer, mac.peer = mac, pc
	return pc, mac
}

func (c *memoryConn) ReadFrom(p []byte) (int, net.Addr, error) {
	c.mu.Lock()
	deadline := c.deadline
	c.mu.Unlock()
	select {
	case packet := <-c.packets:
		return copy(p, packet), c.peer.addr, nil
	case <-deadline:
		return 0, nil, os.ErrDeadlineExceeded
	}
}

func (c *memoryConn) WriteTo(p []byte, _ net.Addr) (int, error) {
	if c.writeErr != nil {
		return 0, c.writeErr
	}
	select {
	case c.peer.packets <- append([]byte(nil), p...):
	default: // lost
	}
	return len(p), nil
}

// SetReadDeadline is used only to stop reads for good.
func (c *memoryConn) SetReadDeadline(t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if t.IsZero() {
		c.deadline = make(chan struct{})
	} else {
		select {
		case <-c.deadline:
		default:
			close(c.deadline)
		}
	}
	return nil
}

func (c *memoryConn) LocalAddr() net.Addr              { return c.addr }
func (c *memoryConn) Close() error                     { return nil }
func (c *memoryConn) SetDeadline(time.Time) error      { return nil }
func (c *memoryConn) SetWriteDeadline(time.Time) error { return nil }
