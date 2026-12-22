package transport

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"freeair/pkg/proto"
	"github.com/quic-go/quic-go"
)

type testKeys struct{ record IdentityRecord }

func (k *testKeys) Load() (IdentityRecord, error) {
	if k.record.PrivateKey == nil {
		return IdentityRecord{}, ErrNotFound
	}
	return k.record, nil
}
func (k *testKeys) Save(r IdentityRecord) error { k.record = r; return nil }

type testPins struct {
	mu  sync.Mutex
	pin []byte
}

func (p *testPins) Load() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.pin == nil {
		return nil, ErrNotFound
	}
	return bytes.Clone(p.pin), nil
}
func (p *testPins) CompareAndSwap(old, next []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !bytes.Equal(old, p.pin) {
		return errors.New("stale pin")
	}
	p.pin = bytes.Clone(next)
	return nil
}

func newPeer(t *testing.T) *Device {
	t.Helper()
	d, e := NewDevice(DeviceOptions{IdentityStore: &testKeys{}, PinStore: &testPins{}, LocalName: "test"})
	if e != nil {
		t.Fatal(e)
	}
	return d
}

func loopSocket(t *testing.T) *socket {
	t.Helper()
	s, e := openSocket(netip.MustParseAddrPort("127.0.0.1:0"))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(s.close)
	return s
}
func local(s *socket) netip.AddrPort { return s.udp.LocalAddr().(*net.UDPAddr).AddrPort() }

func enroll(t *testing.T, a, b *Device, ap, bp Prompt) (error, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	h, c := loopSocket(t), loopSocket(t)
	l, e := a.listen(h, true, quicConfig(true, true))
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	done := make(chan error, 1)
	go func() { done <- a.pairAccept(ctx, l, ap) }()
	clientErr := b.pairDial(ctx, c, local(h), bp)
	return <-done, clientErr
}

func yes(context.Context, Candidate) (bool, error) { return true, nil }

func paired(t *testing.T) (*Device, *Device) {
	t.Helper()
	a, b := newPeer(t), newPeer(t)
	if x, y := enroll(t, a, b, yes, yes); x != nil || y != nil {
		t.Fatalf("enroll host %v client %v", x, y)
	}
	return a, b
}

func connectPeers(t *testing.T, a, b *Device) (*quic.Conn, *quic.Conn) {
	t.Helper()
	h, c := loopSocket(t), loopSocket(t)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	l, e := a.listen(h, false, quicConfig(true, false))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { l.Close() })
	client, e := b.dial(ctx, c, local(h), false, quicConfig(false, false))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { client.CloseWithError(0, "done") })
	server, e := l.Accept(ctx)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { server.CloseWithError(0, "done") })
	return server, client
}

func TestNetworkPolicy(t *testing.T) {
	for _, addr := range []string{"0.0.0.0:50000", "127.0.0.1:50000", "8.8.8.8:50000", "[::]:1234", "10.0.0.1:0"} {
		if privateEndpoint(netip.MustParseAddrPort(addr)) == nil {
			t.Fatal(addr)
		}
	}
	if e := privateEndpoint(netip.MustParseAddrPort("192.168.1.10:50000")); e != nil {
		t.Fatal(e)
	}
	s := loopSocket(t)
	if s.buffers.Read <= 0 || s.buffers.Write <= 0 {
		t.Fatal(s.buffers)
	}
	t.Logf("effective UDP buffers %+v", s.buffers)
	if x, e := openSocket(local(s)); e == nil {
		x.close()
		t.Fatal("duplicate bind")
	}
	for _, server := range []bool{false, true} {
		cfg := quicConfig(server, true)
		if cfg.Allow0RTT || cfg.EnableDatagrams || cfg.MaxIncomingStreams >= 0 || cfg.MaxIncomingUniStreams >= 0 {
			t.Fatal("pair streams enabled")
		}
		cfg = quicConfig(server, false)
		if cfg.MaxConnectionReceiveWindow != 24<<20 || cfg.MaxStreamReceiveWindow != 8<<20 || !cfg.RequireStreamCreditRelease {
			t.Fatal("credit limits")
		}
	}
}

func TestFreshHandshakeAndRevocation(t *testing.T) {
	a, b := paired(t)
	for i := 0; i < 2; i++ {
		server, client := connectPeers(t, a, b)
		for _, conn := range []*quic.Conn{server, client} {
			state := conn.ConnectionState()
			if state.Used0RTT || state.TLS.DidResume || len(state.TLS.PeerCertificates) != 1 || state.TLS.NegotiatedProtocol != "freeair-v1" {
				t.Fatal("missing full authentication")
			}
		}
		release, e := a.admit(server)
		if e != nil {
			t.Fatal(e)
		}
		if i == 0 {
			release()
			server.CloseWithError(0, "reconnect")
			continue
		}
		other, _ := connectPeers(t, a, b)
		if _, err := a.admit(other); err == nil {
			t.Fatal("second viewer admitted")
		}
		if err := a.Forget(); err != nil {
			t.Fatal(err)
		}
		select {
		case <-server.Context().Done():
		case <-time.After(time.Second):
			t.Fatal("active viewer not revoked")
		}
		release()
		if _, err := a.admit(other); err == nil {
			t.Fatal("stale handshake admitted")
		}
	}
}

func TestOneSidedPair(t *testing.T) {
	a, b := newPeer(t), newPeer(t)
	x, y := enroll(t, a, b, yes, nil)
	if x != nil || y == nil {
		t.Fatalf("partial host %v client %v", x, y)
	}
	if _, err := b.tlsConfig(false, false); err == nil {
		t.Fatal("unpinned viewer enabled")
	}
	if x, y = enroll(t, a, b, yes, yes); x != nil || y != nil {
		t.Fatal(x, y)
	}
	connectPeers(t, a, b)
}

var testHello = proto.Hello{Codec: "hevc", Chroma: "420-10bit", FPS: 60, BitrateMbps: 100}
var initialConfig = proto.SessionConfig{ConfigID: 1, Width: 2560, Height: 1440, Codec: "hevc", Chroma: "420-10bit", BitDepth: 10, FPS: 60, ColorSpace: "bt709"}

func accessUnit(size int, idr bool) []byte {
	data := bytes.Repeat([]byte{0x55}, size)
	if idr {
		copy(data, []byte{0, 0, 1, 64, 1, 2, 0, 0, 1, 66, 1, 2, 0, 0, 1, 68, 1, 2, 0, 0, 1, 38, 1, 2})
	} else {
		copy(data, []byte{0, 0, 1, 2, 1, 2})
	}
	return data
}

type producer func(context.Context, *Sender, <-chan struct{}, <-chan proto.Status) error

func (producer) Configure(context.Context, proto.Hello) (proto.SessionConfig, error) {
	return initialConfig, nil
}
func (producer) Close() {}

func (f producer) Run(ctx context.Context, s *Sender, refresh <-chan struct{}, reports <-chan proto.Status) error {
	return f(ctx, s, refresh, reports)
}

type testDecoder struct {
	last   atomic.Uint64
	decode func(proto.SessionConfig, proto.Frame) error
}

func (d *testDecoder) Decode(ctx context.Context, c proto.SessionConfig, f proto.Frame, _ time.Time) error {
	if err := d.decode(c, f); err != nil {
		return err
	}
	d.last.Store(f.FrameID)
	return nil
}
func (d *testDecoder) Status() proto.Status {
	id := d.last.Load()
	if id == 0 {
		return proto.Status{}
	}
	return proto.Status{LastDecodedFrame: &id, LastPresentedFrame: &id}
}

func TestStreaming(t *testing.T) {
	a, b := paired(t)
	h, c := connectPeers(t, a, b)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	decoded := make(chan uint64, 8)
	var freed atomic.Int32
	decoder := &testDecoder{decode: func(cfg proto.SessionConfig, f proto.Frame) error {
		if f.FrameID == 3 {
			return errors.New("decoder failure")
		}
		decoded <- f.FrameID
		return nil
	}}
	src := producer(func(ctx context.Context, s *Sender, refresh <-chan struct{}, reports <-chan proto.Status) error {
		cfg := initialConfig
		if err := s.Send(ctx, cfg, proto.Frame{FrameID: 1, Payload: accessUnit(60, false)}, nil); err == nil {
			return errors.New("dependent GOP start")
		}
		for i := uint64(1); i <= 5; i++ {
			if i == 5 {
				cfg.ConfigID++
				cfg.Width = 1920
			}
			size := 1000
			if i == 1 {
				size = 1_000_000
			}
			err := s.Send(ctx, cfg, proto.Frame{FrameID: i, Payload: accessUnit(size, i == 1 || i >= 4)}, func() { freed.Add(1) })
			if err != nil {
				return err
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-refresh:
				if i != 3 {
					return fmt.Errorf("unexpected refresh on %d", i)
				}
			case got := <-decoded:
				if got != i || i == 3 {
					return fmt.Errorf("decoded %d expecting %d", got, i)
				}
			}
		}
		for n := 0; n < 2; {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-refresh:
				return errors.New("idle refresh")
			case r := <-reports:
				if r.LastPresentedFrame != nil && *r.LastPresentedFrame == 5 {
					n++
				}
			}
		}
		return nil
	})
	done := make(chan error, 1)
	go func() { done <- b.view(ctx, c, testHello, decoder) }()
	if err := a.host(ctx, h, src, func() {}); err != nil {
		t.Errorf("source: %v", err)
	}
	cancel()
	err := <-done
	if freed.Load() != 5 || decoder.last.Load() != 5 {
		t.Fatalf("released=%d last=%d client=%v", freed.Load(), decoder.last.Load(), err)
	}
}

func TestControlPriority(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	requests := make(chan proto.RequestIDR, 1)
	reports := make(chan proto.Status, 1)
	r, w := io.Pipe()
	defer r.Close()
	defer w.Close()
	done := make(chan error, 1)
	go func() { done <- controlWriter(ctx, w, requests, reports) }()
	reports <- proto.Status{}
	var prefix [4]byte
	if _, err := io.ReadFull(r, prefix[:]); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 5; i++ {
		replace(reports, proto.Status{DroppedFrames: uint64(i)})
	}
	requests <- proto.RequestIDR{Reason: "stream_stalled"}
	if _, err := proto.ReadControl(io.MultiReader(bytes.NewReader(prefix[:]), r)); err != nil {
		t.Fatal(err)
	}
	msg, err := proto.ReadControl(r)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := msg.(proto.RequestIDR); !ok {
		t.Fatal("pending status overtook refresh")
	}
	msg, err = proto.ReadControl(r)
	if err != nil || msg.(proto.Status).DroppedFrames != 5 {
		t.Fatal(msg, err)
	}
	cancel()
	<-done
}

func TestAuthenticationFailures(t *testing.T) {
	for _, kind := range []string{"no_client_certificate", "substituted_client", "substituted_server", "pair_to_stream", "stream_to_pair", "expired_client", "expired_server"} {
		t.Run(kind, func(t *testing.T) {
			a, b := paired(t)
			h, c := loopSocket(t), loopSocket(t)
			hostPair, viewerPair := kind == "stream_to_pair", kind == "pair_to_stream"
			srv, err := a.tlsConfig(true, hostPair)
			if err != nil {
				t.Fatal(err)
			}
			cli, err := b.tlsConfig(false, viewerPair)
			if err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "no_client_certificate":
				cli.Certificates = nil
			case "substituted_client":
				cli.Certificates[0] = newPeer(t).identity.certificate
			case "substituted_server":
				srv.Certificates[0] = newPeer(t).identity.certificate
			case "expired_client":
				a.now = func() time.Time { return time.Now().Add(366 * 24 * time.Hour) }
			case "expired_server":
				b.now = func() time.Time { return time.Now().Add(366 * 24 * time.Hour) }
			}
			l, err := h.transport.Listen(srv, quicConfig(true, hostPair))
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
			defer cancel()
			peer, err := c.transport.Dial(ctx, h.udp.LocalAddr(), cli, quicConfig(false, viewerPair))
			if err == nil {
				defer peer.CloseWithError(0, "test")
				select {
				case <-peer.Context().Done():
				case <-ctx.Done():
					t.Fatal("rejected handshake stayed live")
				}
			}
			// A TLS client can finish its local flight before receiving the server's
			// rejection. The server must never hand the session to application code.
			wait, stop := context.WithTimeout(t.Context(), 25*time.Millisecond)
			defer stop()
			if conn, e := l.Accept(wait); e == nil {
				conn.CloseWithError(1, "test")
				t.Fatal("unauthorized handshake reached admission")
			}
		})
	}
}

func TestPairTimeoutAndPinReplacement(t *testing.T) {
	a, b := newPeer(t), newPeer(t)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	h, c := loopSocket(t), loopSocket(t)
	l, e := a.listen(h, true, quicConfig(true, true))
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	timeout := func(ctx context.Context, _ Candidate) (bool, error) { <-ctx.Done(); return true, nil }
	done := make(chan error, 1)
	go func() { done <- a.pairAccept(ctx, l, timeout) }()
	if e = b.pairDial(ctx, c, local(h), timeout); e == nil {
		t.Fatal("late approval")
	}
	if e = <-done; e == nil {
		t.Fatal("late host approval")
	}
	if x, y := enroll(t, a, b, yes, yes); x != nil || y != nil {
		t.Fatal(x, y)
	}
	var prompted atomic.Bool
	x, _ := enroll(t, a, newPeer(t), func(context.Context, Candidate) (bool, error) { prompted.Store(true); return true, nil }, yes)
	if x == nil || prompted.Load() {
		t.Fatal("changed identity reached prompt")
	}
	connectPeers(t, a, b)
}

func TestRejectPrematureStatus(t *testing.T) {
	a, b := paired(t)
	server, client := connectPeers(t, a, b)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	stream, e := client.OpenStream()
	if e != nil {
		t.Fatal(e)
	}
	if e = proto.WriteControl(stream, proto.Status{}); e != nil {
		t.Fatal(e)
	}
	if e = a.host(ctx, server, nil, func() {}); e == nil {
		t.Fatal("accepted STATUS before HELLO")
	}
}

func TestSenderBounded(t *testing.T) {
	a, b := paired(t)
	server, _ := connectPeers(t, a, b)
	s := newSender(server, nil, testHello, initialConfig)
	var freed atomic.Int32
	release := func() { freed.Add(1) }
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	first := accessUnit(proto.MaxPictureBytes, true)
	if e := s.Send(ctx, initialConfig, proto.Frame{FrameID: 1, Payload: first}, release); e != nil {
		t.Fatal(e)
	}
	var i uint64
	for i = 2; i <= 5; i++ {
		err := s.Send(ctx, initialConfig, proto.Frame{FrameID: i, Payload: accessUnit(1024, false)}, release)
		if errors.Is(err, ErrBackpressure) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if i > 5 {
		t.Fatal("queue did not apply backpressure")
	}
	select {
	case <-s.refresh:
	default:
		t.Fatal("no pre-write refresh")
	}
	if e := s.Send(ctx, initialConfig, proto.Frame{FrameID: i, Payload: accessUnit(1000, true)}, release); e != nil {
		t.Fatal(e)
	}
	s.close()
	if uint64(freed.Load()) != i {
		t.Fatalf("released %d expected %d", freed.Load(), i)
	}
}

func TestLargeReplacement(t *testing.T) {
	// Timing gate: an 8 MiB IDR must finish inside the 100 ms stall deadline
	// without a duplicate request. Race instrumentation slows the transfer past
	// that deadline, so measure it only in uninstrumented runs.
	if raceEnabled {
		t.Skip("timing gate; run without -race")
	}
	a, b := paired(t)
	h, c := connectPeers(t, a, b)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	large := accessUnit(proto.MaxPictureBytes, true)
	complete := make(chan struct{}, 1)
	decoder := &testDecoder{decode: func(cfg proto.SessionConfig, f proto.Frame) error {
		if f.FrameID == 1 {
			return errors.New("force replacement")
		}
		if f.FrameID != 2 || !bytes.Equal(f.Payload, large) {
			return errors.New("wrong replacement")
		}
		complete <- struct{}{}
		return nil
	}}
	src := producer(func(ctx context.Context, s *Sender, refresh <-chan struct{}, reports <-chan proto.Status) error {
		if err := s.Send(ctx, initialConfig, proto.Frame{FrameID: 1, Payload: accessUnit(64, true)}, nil); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-refresh:
		}
		started := time.Now()
		if err := s.Send(ctx, initialConfig, proto.Frame{FrameID: 2, Payload: large}, nil); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-refresh:
			return errors.New("duplicate IDR while replacement in flight")
		case <-complete:
		}
		t.Logf("8 MiB IDR in %v", time.Since(started))
		select {
		case <-refresh:
			return errors.New("duplicate IDR after replacement")
		case <-time.After(125 * time.Millisecond):
			return nil
		}
	})
	done := make(chan error, 1)
	go func() { done <- b.view(ctx, c, testHello, decoder) }()
	err := a.host(ctx, h, src, func() {})
	cancel()
	if viewErr := <-done; err != nil {
		t.Fatalf("%v, viewer %v", err, viewErr)
	}
}

func TestRevocationAndSameKeyRenewal(t *testing.T) {
	a, b := paired(t)
	renewed, e := issueIdentity(b.identity.private, "renewed", time.Now())
	if e != nil {
		t.Fatal(e)
	}
	b.identity = renewed
	server, _ := connectPeers(t, a, b)
	release, e := a.admit(server)
	if e != nil {
		t.Fatal(e)
	}
	defer release()
	if e = a.Forget(); e != nil {
		t.Fatal(e)
	}
	if _, e = a.tlsConfig(true, false); !errors.Is(e, ErrUntrustedPeer) {
		t.Fatalf("revoked peer still trusted: %v", e)
	}
}

func TestTruncatedGOPAndRetry(t *testing.T) {
	a, b := paired(t)
	server, client := connectPeers(t, a, b)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	requests := make(chan time.Time, 5)
	decoded := make(chan uint64, 1)
	decoder := &testDecoder{decode: func(c proto.SessionConfig, f proto.Frame) error { decoded <- f.FrameID; return nil }}
	done := make(chan error, 1)
	go func() {
		done <- receive(ctx, client, initialConfig, nil, decoder, new(atomic.Uint32), func(proto.RequestIDR) { requests <- time.Now() })
	}()
	var prev time.Time
	for i := 0; i < 2; i++ {
		out, err := server.OpenUniStreamSync(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err = proto.WriteStreamHeader(out, 1); err != nil {
			t.Fatal(err)
		}
		if _, err = out.Write([]byte{0, 0, 0, 0, 0, 0, 0, 1}); err != nil {
			t.Fatal(err)
		}
		if err = out.Close(); err != nil {
			t.Fatal(err)
		}
		select {
		case at := <-requests:
			if i > 0 && at.Sub(prev) < 74*time.Millisecond {
				t.Fatal("early retry")
			}
			prev = at
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	out, err := server.OpenUniStreamSync(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = proto.WriteStreamHeader(out, 1); err != nil {
		t.Fatal(err)
	}
	if err = proto.WriteFrame(out, proto.Frame{FrameID: 3, Payload: accessUnit(1000, true)}); err != nil {
		t.Fatal(err)
	}
	select {
	case id := <-decoded:
		if id != 3 {
			t.Fatal(id)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	select {
	case <-requests:
		t.Fatal("unnecessary retry")
	case <-time.After(100 * time.Millisecond):
	}
	cancel()
	<-done
}

func TestRapidConfigTransitions(t *testing.T) {
	a, b := paired(t)
	h, c := connectPeers(t, a, b)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	inCfg2 := make(chan struct{})
	releaseCfg2 := make(chan struct{})
	decoded := make(chan receivedFrame, 8)
	decoder := &testDecoder{decode: func(cfg proto.SessionConfig, f proto.Frame) error {
		if cfg.ConfigID == 2 {
			close(inCfg2)
			select {
			case <-releaseCfg2:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		decoded <- receivedFrame{cfg.ConfigID, f.FrameID}
		return nil
	}}
	src := producer(func(ctx context.Context, s *Sender, refresh <-chan struct{}, reports <-chan proto.Status) error {
		cfg1 := initialConfig
		if err := s.Send(ctx, cfg1, proto.Frame{FrameID: 1, Payload: accessUnit(256, true)}, nil); err != nil {
			return err
		}
		if got := takeFrame(t, decoded); got.config != 1 || got.id != 1 {
			return fmt.Errorf("frame 1: %+v", got)
		}
		cfg2 := cfg1
		cfg2.ConfigID = 2
		cfg2.Width = 1920
		cfg2.Height = 1080
		if err := s.Send(ctx, cfg2, proto.Frame{FrameID: 2, Payload: accessUnit(256, true)}, nil); err != nil {
			return err
		}
		select {
		case <-inCfg2:
		case <-ctx.Done():
			return ctx.Err()
		}
		// Send config 3 while config 2's IDR is still decoding.
		cfg3 := cfg2
		cfg3.ConfigID = 3
		cfg3.Width = 1600
		cfg3.Height = 900
		if err := s.Send(ctx, cfg3, proto.Frame{FrameID: 3, Payload: accessUnit(256, true)}, nil); err != nil {
			return err
		}
		close(releaseCfg2)
		for {
			got := takeFrame(t, decoded)
			if got.config == 3 && got.id == 3 {
				break
			}
		}
		if err := s.Send(ctx, cfg3, proto.Frame{FrameID: 4, Payload: accessUnit(256, false)}, nil); err != nil {
			return err
		}
		if got := takeFrame(t, decoded); got.config != 3 || got.id != 4 {
			return fmt.Errorf("frame 4: %+v", got)
		}
		return nil
	})
	done := make(chan error, 1)
	go func() { done <- b.view(ctx, c, testHello, decoder) }()
	if err := a.host(ctx, h, src, func() {}); err != nil {
		t.Fatalf("host: %v", err)
	}
	cancel()
	<-done
}

func TestDroppedFinalUpdateTriggersIdleRefresh(t *testing.T) {
	a, b := paired(t)
	h, c := connectPeers(t, a, b)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	decoded := make(chan uint64, 4)
	decoder := &testDecoder{decode: func(cfg proto.SessionConfig, f proto.Frame) error {
		decoded <- f.FrameID
		return nil
	}}
	src := producer(func(ctx context.Context, s *Sender, refresh <-chan struct{}, reports <-chan proto.Status) error {
		if err := s.Send(ctx, initialConfig, proto.Frame{FrameID: 1, Payload: accessUnit(256, true)}, nil); err != nil {
			return err
		}
		select {
		case id := <-decoded:
			if id != 1 {
				return fmt.Errorf("got %d want 1", id)
			}
		case <-ctx.Done():
			return ctx.Err()
		}
		// Simulate a pre-write drop of the final update before the desktop goes idle.
		s.Dropped()
		select {
		case <-refresh:
		case <-ctx.Done():
			return ctx.Err()
		}
		// Source services the idle refresh with a fresh IDR.
		if err := s.Send(ctx, initialConfig, proto.Frame{FrameID: 2, Payload: accessUnit(256, true)}, nil); err != nil {
			return err
		}
		select {
		case id := <-decoded:
			if id != 2 {
				return fmt.Errorf("got %d want 2", id)
			}
		case <-ctx.Done():
			return ctx.Err()
		}
		// Confirm STATUS reports the final presented frame during idle and no further refreshes fire.
		for {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-refresh:
				return errors.New("unexpected idle refresh after final IDR")
			case r := <-reports:
				if r.LastPresentedFrame != nil && *r.LastPresentedFrame == 2 {
					return nil
				}
			}
		}
	})
	done := make(chan error, 1)
	go func() { done <- b.view(ctx, c, testHello, decoder) }()
	if err := a.host(ctx, h, src, func() {}); err != nil {
		t.Fatalf("host: %v", err)
	}
	cancel()
	<-done
}
