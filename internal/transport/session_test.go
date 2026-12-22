package transport

import (
	"context"
	"crypto/ed25519"
	"errors"
	"net"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"freeair/pkg/proto"
	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/testutils/simnet"
)

// These tests run real QUIC sessions over a simulated network in a synctest
// bubble. Production deadlines elapse on a fake clock, so timing assertions
// are exact, and a bubble fails if a session leaves a goroutine behind.

// margin covers handshakes and delivery on the simulated network.
const margin = 50 * time.Millisecond

// wire drops everything sent from the muted address.
type wire struct {
	simnet.PerfectRouter
	muted atomic.Pointer[net.UDPAddr]
}

func (w *wire) SendPacket(p simnet.Packet) error {
	if muted := w.muted.Load(); muted != nil && muted.String() == p.From.String() {
		return nil
	}
	return w.PerfectRouter.SendPacket(p)
}

type lab struct {
	t                    *testing.T
	wire                 *wire
	net                  *simnet.Simnet
	host, viewer         *Device
	hostPins, viewerPins *testPinStore
	listener             *quic.Listener
	endpoints            byte
	reports              chan error
	served               chan error
	shutdown             context.CancelFunc
}

func newLab(t *testing.T) *lab {
	t.Helper()
	l := &lab{t: t, wire: &wire{}, reports: make(chan error, 16), served: make(chan error, 1), shutdown: func() {}}
	l.net = &simnet.Simnet{Router: l.wire}
	t.Cleanup(func() { l.net.Close() })
	l.host, _, l.hostPins = newTestDevice(t, "host", time.Now())
	l.viewer, _, l.viewerPins = newTestDevice(t, "viewer", time.Now())
	l.hostPins.pin = slices.Clone(l.viewer.identity.private.Public().(ed25519.PublicKey))
	l.viewerPins.pin = slices.Clone(l.host.identity.private.Public().(ed25519.PublicKey))
	tlsCfg, err := l.host.tlsConfig(true, false)
	if err != nil {
		t.Fatal(err)
	}
	l.listener, err = l.endpoint().Listen(tlsCfg, quicConfig(true, false))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.listener.Close() })
	return l
}

func (l *lab) endpoint() *quic.Transport {
	l.endpoints++
	addr := &net.UDPAddr{IP: net.IPv4(10, 0, 0, l.endpoints).To4(), Port: 50000}
	conn := l.net.NewEndpoint(addr, simnet.NodeBiDiLinkSettings{Latency: time.Millisecond})
	tr := &quic.Transport{Conn: conn}
	l.t.Cleanup(func() { tr.Close(); conn.Close() })
	return tr
}

func (l *lab) dial() (*quic.Conn, error) {
	tlsCfg, err := l.viewer.tlsConfig(false, false)
	if err != nil {
		return nil, err
	}
	return l.endpoint().Dial(l.t.Context(), l.listener.Addr(), tlsCfg, quicConfig(false, false))
}

func (l *lab) connect() (server, client *quic.Conn) {
	l.t.Helper()
	client, err := l.dial()
	if err != nil {
		l.t.Fatal(err)
	}
	if server, err = l.listener.Accept(l.t.Context()); err != nil {
		l.t.Fatal(err)
	}
	return server, client
}

func (l *lab) serve(src Source) {
	ctx, cancel := context.WithCancel(l.t.Context())
	l.shutdown = cancel
	go func() {
		l.served <- l.host.serve(ctx, l.listener, src, func(err error) { l.reports <- err })
	}()
	if err := <-l.reports; err != nil {
		l.t.Error(err)
	}
	l.t.Cleanup(cancel)
}

// view makes one connection attempt, as View does.
func (l *lab) view(ctx context.Context, d Decoder) <-chan error {
	done := make(chan error, 1)
	go func() {
		conn, err := l.dial()
		if err == nil {
			err = l.viewer.view(ctx, conn, testHello, d)
		}
		done <- closeError(err)
	}()
	return done
}

// within returns the next value and fails if it takes longer than limit.
func within[T any](t *testing.T, ch <-chan T, limit time.Duration) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(limit):
		t.Fatalf("nothing within %v", limit)
		panic("unreachable")
	}
}

func remoteClose(err error, code quic.ApplicationErrorCode, reason string) bool {
	var closed *quic.ApplicationError
	return errors.As(err, &closed) && closed.Remote && closed.ErrorCode == code && closed.ErrorMessage == reason
}

// fakeSource counts calls and checks the Source contract on every session.
type fakeSource struct {
	t                        *testing.T
	configure                func(context.Context) (proto.SessionConfig, error)
	run                      producer
	configured, runs, closed atomic.Int32
	inside                   atomic.Int32
	closeDelay               time.Duration
}

func (s *fakeSource) enter() func() {
	if s.inside.Add(1) != 1 {
		s.t.Error("overlapping source calls")
	}
	return func() { s.inside.Add(-1) }
}

func (s *fakeSource) Configure(ctx context.Context, _ proto.Hello) (proto.SessionConfig, error) {
	defer s.enter()()
	if s.configured.Add(1) != s.closed.Load()+1 {
		s.t.Error("source configured before its last session was closed")
	}
	if s.configure == nil {
		return initialConfig, nil
	}
	return s.configure(ctx)
}

func (s *fakeSource) Run(ctx context.Context, send *Sender, refresh <-chan struct{}, reports <-chan proto.Status) error {
	defer s.enter()()
	s.runs.Add(1)
	if s.run != nil {
		return s.run(ctx, send, refresh, reports)
	}
	if err := send.Send(ctx, initialConfig, proto.Frame{FrameID: 1, Payload: accessUnit(64, true)}, nil); err != nil {
		return err
	}
	select {
	case <-refresh:
		s.t.Error("unexpected refresh request")
	case <-ctx.Done():
	}
	return ctx.Err()
}

func (s *fakeSource) Close() {
	defer s.enter()()
	time.Sleep(s.closeDelay)
	if s.closed.Add(1) != s.configured.Load() {
		s.t.Error("source closed more than once")
	}
}

func (s *fakeSource) counts(configured, runs, closed int32) {
	s.t.Helper()
	if a, b, c := s.configured.Load(), s.runs.Load(), s.closed.Load(); a != configured || b != runs || c != closed {
		s.t.Fatalf("configured %d ran %d closed %d, want %d %d %d", a, b, c, configured, runs, closed)
	}
}

// signalDecoder accepts every picture and announces it.
func signalDecoder() (*testDecoder, <-chan uint64) {
	decoded := make(chan uint64, 16)
	return &testDecoder{decode: func(_ proto.SessionConfig, f proto.Frame) error {
		decoded <- f.FrameID
		return nil
	}}, decoded
}

// stream runs one complete healthy session, then disconnects the viewer.
func (l *lab) stream() {
	l.t.Helper()
	ctx, cancel := context.WithCancel(l.t.Context())
	defer cancel()
	decoder, decoded := signalDecoder()
	done := l.view(ctx, decoder)
	select {
	case <-decoded:
	case err := <-done:
		l.t.Fatalf("session failed: %v", err)
	case <-time.After(time.Second):
		l.t.Fatal("no picture")
	}
	cancel()
	if err := within(l.t, done, margin); !errors.Is(err, context.Canceled) {
		l.t.Fatal(err)
	}
	if err := within(l.t, l.reports, margin); !remoteClose(err, closeNormal, "session ended") {
		l.t.Fatalf("host reported %v", err)
	}
}

func TestSetupBeyondTwoSecondsStartsWhenReady(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLab(t)
		start := time.Now()
		src := &fakeSource{t: t}
		src.configure = func(ctx context.Context) (proto.SessionConfig, error) {
			// Display lookup and first IDR share one deadline.
			first, _ := ctx.Deadline()
			if budget := time.Until(first); budget != setupTimeout {
				t.Errorf("setup budget %v", budget)
			}
			time.Sleep(4 * time.Second)
			time.Sleep(5900 * time.Millisecond)
			if again, _ := ctx.Deadline(); ctx.Err() != nil || !again.Equal(first) {
				t.Errorf("deadline moved or expired: %v", ctx.Err())
			}
			return initialConfig, nil
		}
		l.serve(src)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		decoder, decoded := signalDecoder()
		done := l.view(ctx, decoder)
		within(t, decoded, 11*time.Second)
		if took := time.Since(start); took < 9900*time.Millisecond || took > 9900*time.Millisecond+margin {
			t.Fatalf("first picture after %v", took)
		}
		// fakeSource.Run fails the test on a refresh. An initial picture timer
		// that ran during setup would have sent one.
		time.Sleep(time.Second)
		cancel()
		<-done
		within(t, l.reports, margin)
		src.counts(1, 1, 1)
	})
}

// Every way to end a session while Configure is stuck in native code.
func TestBlockedSetup(t *testing.T) {
	const pause = 3 * time.Second
	for name, tc := range map[string]struct {
		trigger func(l *lab, disconnect context.CancelFunc)
		after   time.Duration
		host    error
		viewer  func(error) bool
	}{
		"expiry": {
			trigger: func(*lab, context.CancelFunc) {},
			after:   setupTimeout,
			host:    context.DeadlineExceeded,
			viewer:  func(err error) bool { return remoteClose(err, closeNormal, "session ended") },
		},
		"disconnect": {
			trigger: func(_ *lab, disconnect context.CancelFunc) { disconnect() },
			after:   pause,
			host:    &quic.ApplicationError{Remote: true, ErrorCode: closeNormal},
			viewer:  func(err error) bool { return errors.Is(err, context.Canceled) },
		},
		"revocation": {
			trigger: func(l *lab, _ context.CancelFunc) { l.hostPins.set(nil, nil) },
			after:   pause + revocationInterval,
			host:    ErrUntrustedPeer,
			viewer:  func(err error) bool { return errors.Is(err, ErrUntrustedPeer) },
		},
		"shutdown": {
			trigger: func(l *lab, _ context.CancelFunc) { l.shutdown() },
			after:   pause,
			host:    context.Canceled,
			viewer:  func(err error) bool { return remoteClose(err, closeNormal, "session ended") },
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				l := newLab(t)
				native := make(chan struct{})
				src := &fakeSource{t: t}
				src.configure = func(context.Context) (proto.SessionConfig, error) {
					<-native
					return initialConfig, nil // Success, but far too late.
				}
				l.serve(src)
				start := time.Now()
				ctx, disconnect := context.WithCancel(t.Context())
				defer disconnect()
				decoder, decoded := signalDecoder()
				done := l.view(ctx, decoder)
				time.Sleep(pause)
				tc.trigger(l, disconnect)
				if err := within(t, done, setupTimeout); !tc.viewer(err) {
					t.Fatalf("viewer: %v", err)
				}
				if took := time.Since(start); took > tc.after+margin {
					t.Fatalf("connection closed after %v, want %v", took, tc.after)
				}
				if err := within(t, l.reports, cleanupGrace+margin); !errors.Is(err, ErrCleanupPending) {
					t.Fatalf("host reported %v before cleanup", err)
				}
				time.Sleep(time.Minute)
				src.counts(1, 0, 0)
				if name == "disconnect" || name == "expiry" {
					if err := <-l.view(t.Context(), decoder); !errors.Is(err, ErrHostBusy) {
						t.Fatalf("viewer during cleanup: %v", err)
					}
				}
				select {
				case err := <-l.reports:
					t.Fatalf("reported again during cleanup: %v", err)
				case err := <-l.served:
					t.Fatalf("Serve returned during cleanup: %v", err)
				default:
				}
				close(native)
				if err := within(t, l.reports, margin); !errors.Is(err, tc.host) {
					t.Fatalf("host: %v, want %v", err, tc.host)
				}
				src.counts(1, 0, 1)
				if len(decoded) != 0 {
					t.Fatal("late result reached the viewer")
				}
				switch name {
				case "shutdown":
					if err := within(t, l.served, margin); !errors.Is(err, context.Canceled) {
						t.Fatal(err)
					}
				case "revocation":
					if err := <-l.view(t.Context(), decoder); err == nil {
						t.Fatal("revoked viewer reconnected")
					}
					src.counts(1, 0, 1)
				default:
					src.configure = nil
					l.stream()
					src.counts(2, 1, 2)
				}
			})
		})
	}
}

func TestHelloDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLab(t)
		src := &fakeSource{t: t}
		l.serve(src)
		conn, err := l.dial()
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		if err := within(t, l.reports, helloTimeout+margin); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
		if took := time.Since(start); took < helloTimeout-margin {
			t.Fatalf("gave up after %v", took)
		}
		within(t, conn.Context().Done(), margin)
		src.counts(0, 0, 0)
		l.stream()
	})
}

func TestViewerWaitsForConfiguration(t *testing.T) {
	for _, reply := range []time.Duration{11900 * time.Millisecond, 0} {
		t.Run(reply.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				l := newLab(t)
				server, client := l.connect()
				decoder, _ := signalDecoder()
				done := make(chan error, 1)
				start := time.Now()
				go func() { done <- l.viewer.view(t.Context(), client, testHello, decoder) }()
				stream, err := server.AcceptStream(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				if _, err := proto.ReadControl(stream); err != nil {
					t.Fatal(err)
				}
				if reply == 0 {
					err := <-done
					if took := time.Since(start); err == nil || took < configReadTimeout || took > configReadTimeout+margin {
						t.Fatalf("%v after %v", err, took)
					}
					return
				}
				time.Sleep(reply)
				if err := proto.WriteControl(stream, initialConfig); err != nil {
					t.Fatal(err)
				}
				// The 150 ms picture timer starts only now.
				configured := time.Now()
				msg, err := proto.ReadControl(stream)
				if req, ok := msg.(proto.RequestIDR); !ok || req.Reason != "initial_picture_timeout" {
					t.Fatal(msg, err)
				}
				if took := time.Since(configured); took < initialPictureTimeout || took > initialPictureTimeout+margin {
					t.Fatalf("picture timeout after %v", took)
				}
				server.CloseWithError(closeNormal, "test done")
				<-done
			})
		})
	}
}

// faultyControl fails partway through a write or when a deadline is cleared.
type faultyControl struct {
	controlStream
	partial, clear bool
}

var errInjected = errors.New("injected failure")

func (c faultyControl) Write(p []byte) (int, error) {
	if !c.partial {
		return c.controlStream.Write(p)
	}
	n, _ := c.controlStream.Write(p[:len(p)/2])
	return n, errInjected
}

func (c faultyControl) SetDeadline(t time.Time) error {
	if c.clear && t.IsZero() {
		return errInjected
	}
	return c.controlStream.SetDeadline(t)
}

func TestNegotiationFailureNeverRuns(t *testing.T) {
	invalid := initialConfig
	invalid.FPS = 30
	for name, tc := range map[string]struct {
		cfg    proto.SessionConfig
		err    error
		faulty faultyControl
	}{
		"priming":          {err: errInjected},
		"validation":       {cfg: invalid},
		"partial write":    {cfg: initialConfig, faulty: faultyControl{partial: true}},
		"deadline cleared": {cfg: initialConfig, faulty: faultyControl{clear: true}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				l := newLab(t)
				src := &fakeSource{t: t, configure: func(context.Context) (proto.SessionConfig, error) { return tc.cfg, tc.err }}
				decoder, decoded := signalDecoder()
				done := l.view(t.Context(), decoder)
				conn, err := l.listener.Accept(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				s, err := l.host.begin(t.Context(), conn)
				if err != nil {
					t.Fatal(err)
				}
				control, hello, err := s.acceptHello()
				if err != nil {
					t.Fatal(err)
				}
				tc.faulty.controlStream = control
				err = s.finish(s.host(tc.faulty, hello, src, func() { t.Error("cleanup reported pending") }))
				if err == nil || name != "validation" && !errors.Is(err, errInjected) {
					t.Fatalf("host: %v", err)
				}
				if err := within(t, done, margin); !remoteClose(err, closeNormal, "session ended") {
					t.Fatalf("viewer: %v", err)
				}
				src.counts(1, 0, 1)
				if len(decoded) != 0 {
					t.Fatal("video before negotiation finished")
				}
				// The viewer neither retries nor falls back to pairing.
				quiet, cancel := context.WithTimeout(t.Context(), time.Minute)
				defer cancel()
				if _, err := l.listener.Accept(quiet); !errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("second connection attempt: %v", err)
				}
				src.configure = nil
				l.serve(src)
				l.stream()
				src.counts(2, 1, 2)
				l.hostPins.set(nil, nil)
				if err := <-l.view(t.Context(), decoder); err == nil {
					t.Fatal("connected after revocation")
				}
				src.counts(2, 1, 2)
			})
		})
	}
}

// set changes the store directly, as another process would.
func (s *testPinStore) set(pin []byte, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pin, s.err = pin, err
}

func TestRevocationFromAnotherProcess(t *testing.T) {
	changes := map[string]func(*testPinStore){
		"missing":    func(p *testPinStore) { p.set(nil, nil) },
		"changed":    func(p *testPinStore) { p.set(make([]byte, ed25519.PublicKeySize), nil) },
		"unreadable": func(p *testPinStore) { p.set(nil, errors.New("disk error")) },
	}
	for _, side := range []string{"host", "viewer"} {
		for _, phase := range []string{"negotiating", "streaming"} {
			for change, revoke := range changes {
				t.Run(side+"/"+phase+"/"+change, func(t *testing.T) {
					synctest.Test(t, func(t *testing.T) {
						l := newLab(t)
						src := &fakeSource{t: t}
						if phase == "negotiating" {
							src.configure = func(ctx context.Context) (proto.SessionConfig, error) {
								<-ctx.Done()
								return proto.SessionConfig{}, ctx.Err()
							}
						}
						l.serve(src)
						decoder, decoded := signalDecoder()
						done := l.view(t.Context(), decoder)
						time.Sleep(1100 * time.Millisecond)
						if phase == "streaming" && len(decoded) != 1 {
							t.Fatal("not streaming")
						}
						pins := l.hostPins
						if side == "viewer" {
							pins = l.viewerPins
						}
						revoke(pins)
						viewErr := within(t, done, 500*time.Millisecond)
						hostErr := within(t, l.reports, margin)
						local, remote := hostErr, viewErr
						if side == "viewer" {
							local, remote = viewErr, hostErr
						}
						if !errors.Is(local, ErrUntrustedPeer) || !errors.Is(remote, ErrUntrustedPeer) {
							t.Fatalf("local %v, remote %v", local, remote)
						}
						runs := src.runs.Load()
						src.counts(1, runs, 1)
						if err := <-l.view(t.Context(), decoder); err == nil {
							t.Fatal("reconnected after revocation")
						}
						time.Sleep(time.Minute)
						src.counts(1, runs, 1)
					})
				})
			}
		}
	}
}

// Trust is lost after the last poll, so only the synchronous check can see it.
func TestRevocationBetweenPolls(t *testing.T) {
	for _, side := range []string{"host", "viewer"} {
		t.Run(side, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				l := newLab(t)
				src := &fakeSource{t: t}
				src.configure = func(context.Context) (proto.SessionConfig, error) {
					if side == "host" {
						l.hostPins.set(nil, nil)
					} else {
						l.viewerPins.set(nil, nil)
					}
					return initialConfig, nil
				}
				l.serve(src)
				decoder, decoded := signalDecoder()
				start := time.Now()
				viewErr := <-l.view(t.Context(), decoder)
				hostErr := <-l.reports
				if took := time.Since(start); took >= revocationInterval {
					t.Fatalf("a poll may have caught it after %v", took)
				}
				if len(decoded) != 0 {
					t.Fatal("viewer received video")
				}
				if side == "host" {
					src.counts(1, 0, 1)
					viewErr, hostErr = hostErr, viewErr
				}
				if !errors.Is(viewErr, ErrUntrustedPeer) || !errors.Is(hostErr, ErrUntrustedPeer) {
					t.Fatalf("local %v, remote %v", viewErr, hostErr)
				}
			})
		})
	}
}

func TestForgetEndsActiveSession(t *testing.T) {
	for _, side := range []string{"host", "viewer"} {
		t.Run(side, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				l := newLab(t)
				l.serve(&fakeSource{t: t})
				decoder, decoded := signalDecoder()
				done := l.view(t.Context(), decoder)
				within(t, decoded, time.Second)
				device := l.host
				if side == "viewer" {
					device = l.viewer
				}
				if err := device.Forget(); err != nil {
					t.Fatal(err)
				}
				local, remote := within(t, l.reports, margin), within(t, done, margin)
				if side == "viewer" {
					local, remote = remote, local
				}
				if !errors.Is(local, ErrUntrustedPeer) || !errors.Is(remote, ErrUntrustedPeer) {
					t.Fatalf("local %v, remote %v", local, remote)
				}
			})
		})
	}
}

func TestEachIDRRequestReachesSource(t *testing.T) {
	host, viewer := net.Pipe()
	defer host.Close()
	defer viewer.Close()
	s := &Sender{refresh: make(chan struct{}, 1)}
	go hostFeedback(host, s, make(chan proto.Status, 1))
	for i := range 3 { // spaced more closely than the viewer's own 75 ms
		if err := proto.WriteControl(viewer, proto.RequestIDR{Reason: "test"}); err != nil {
			t.Fatal(err)
		}
		select {
		case <-s.refresh:
		case <-time.After(time.Second):
			t.Fatalf("request %d was dropped", i)
		}
	}
}

// The viewer finishes its side of the handshake before the host rejects its
// certificate, so the rejection arrives as a remote TLS alert.
func TestForgottenViewerIsUntrusted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLab(t)
		l.serve(&fakeSource{t: t})
		if err := l.host.Forget(); err != nil {
			t.Fatal(err)
		}
		decoder, _ := signalDecoder()
		if err := within(t, l.view(t.Context(), decoder), time.Second); !errors.Is(err, ErrUntrustedPeer) {
			t.Fatalf("got %v, want ErrUntrustedPeer", err)
		}
	})
}

func TestQueueDepthTransitions(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLab(t)
		server, client := l.connect()
		var depth atomic.Uint32
		release := make(chan struct{})
		entered := make(chan uint32, 4)
		decoder := &testDecoder{decode: func(proto.SessionConfig, proto.Frame) error {
			entered <- depth.Load()
			<-release
			return nil
		}}
		configs := make(chan proto.SessionConfig, 1)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() {
			done <- receive(ctx, client, initialConfig, configs, decoder, &depth, func(proto.RequestIDR) {})
		}()
		settle := func(step string, want uint32) {
			t.Helper()
			time.Sleep(10 * time.Millisecond)
			synctest.Wait()
			if got := depth.Load(); got != want {
				t.Fatalf("%s: depth %d, want %d", step, got, want)
			}
		}
		settle("start", 0)
		writeGOP(t, ctx, server, 1, proto.Frame{FrameID: 1, Payload: accessUnit(64, true)})
		settle("first in Decode", 1)
		writeGOP(t, ctx, server, 1, proto.Frame{FrameID: 2, Payload: accessUnit(64, true)})
		settle("second queued", 2)
		time.Sleep(time.Second)
		settle("native decode", 2)
		<-entered
		release <- struct{}{}
		if seen := <-entered; seen == 0 {
			t.Fatal("handoff passed through zero")
		}
		settle("second in Decode", 1)
		// A picture for a configuration that is then superseded is discarded.
		next := initialConfig
		next.ConfigID = 2
		configs <- next
		writeGOP(t, ctx, server, 2, proto.Frame{FrameID: 3, Payload: accessUnit(64, true)})
		settle("third queued", 2)
		next.ConfigID = 3
		configs <- next
		settle("third discarded", 1)
		release <- struct{}{}
		settle("idle", 0)
		writeGOP(t, ctx, server, 3, proto.Frame{FrameID: 4, Payload: accessUnit(64, true)})
		settle("fourth in Decode", 1)
		cancel()
		close(release)
		<-done
		if depth.Load() != 0 {
			t.Fatal("stale depth after cancellation")
		}
	})
}

func TestStatusReportsQueueDepth(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLab(t)
		src := &fakeSource{t: t}
		statuses := make(chan proto.Status)
		second := make(chan struct{}, 1)
		src.run = func(ctx context.Context, send *Sender, _ <-chan struct{}, reports <-chan proto.Status) error {
			id := uint64(1)
			for {
				if err := send.Send(ctx, initialConfig, proto.Frame{FrameID: id, Payload: accessUnit(64, true)}, nil); err != nil {
					return err
				}
				id++
				for waiting := true; waiting; {
					select {
					case <-ctx.Done():
						return ctx.Err()
					case s := <-reports:
						statuses <- s
					case <-second:
						waiting = false
					}
				}
			}
		}
		l.serve(src)
		release := make(chan struct{})
		blocked := &testDecoder{decode: func(proto.SessionConfig, proto.Frame) error { <-release; return nil }}
		expect := func(want uint32) {
			t.Helper()
			for range 3 {
				if got := <-statuses; got.QueueDepth != want {
					t.Fatalf("STATUS depth %d, want %d", got.QueueDepth, want)
				}
			}
		}
		skip := func() { <-statuses } // The report in flight may predate a change.
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := l.view(ctx, blocked)
		expect(1)
		second <- struct{}{}
		skip()
		expect(2)
		release <- struct{}{}
		skip()
		expect(1)
		release <- struct{}{}
		skip()
		expect(0)
		// Disconnect with two pictures waiting, then check for stale counts.
		second <- struct{}{}
		time.Sleep(20 * time.Millisecond)
		second <- struct{}{}
		skip()
		expect(2)
		cancel()
		close(release)
		<-done
		<-l.reports
		ctx, cancel = context.WithCancel(t.Context())
		defer cancel()
		decoder, _ := signalDecoder()
		done = l.view(ctx, decoder)
		expect(0)
		cancel()
		<-done
	})
}

func TestRecoverableDecodeErrorRequestsIDR(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLab(t)
		src := &fakeSource{t: t}
		src.run = func(ctx context.Context, send *Sender, refresh <-chan struct{}, _ <-chan proto.Status) error {
			for id := uint64(1); id <= 2; id++ {
				if err := send.Send(ctx, initialConfig, proto.Frame{FrameID: id, Payload: accessUnit(64, true)}, nil); err != nil {
					return err
				}
				if id == 1 {
					within(t, refresh, margin)
				}
			}
			<-ctx.Done()
			return ctx.Err()
		}
		l.serve(src)
		decoded := make(chan uint64, 1)
		decoder := &testDecoder{decode: func(_ proto.SessionConfig, f proto.Frame) error {
			if f.FrameID == 1 {
				return errors.New("damaged picture")
			}
			decoded <- f.FrameID
			return nil
		}}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := l.view(ctx, decoder)
		within(t, decoded, time.Second)
		cancel()
		<-done
	})
}

func TestFatalRendererError(t *testing.T) {
	device := errors.New("device removed: adapter detail")
	fatal := &FatalError{Err: device}
	for _, kind := range []string{"decode", "decode then cancel", "idle presentation", "presentation then cancel", "during setup"} {
		t.Run(kind, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				l := newLab(t)
				// fakeSource.Run fails the test on any refresh request.
				src := &fakeSource{t: t}
				if kind == "during setup" {
					src.configure = func(ctx context.Context) (proto.SessionConfig, error) {
						<-ctx.Done()
						return proto.SessionConfig{}, ctx.Err()
					}
				}
				l.serve(src)
				ctx, cancel := context.WithCancelCause(t.Context())
				defer cancel(nil)
				decoder, decoded := signalDecoder()
				if kind == "decode" || kind == "decode then cancel" {
					decoder = &testDecoder{decode: func(proto.SessionConfig, proto.Frame) error { return fatal }}
				}
				conn, err := l.dial()
				if err != nil {
					t.Fatal(err)
				}
				if kind == "decode then cancel" {
					context.AfterFunc(conn.Context(), func() { cancel(nil) })
				}
				done := make(chan error, 1)
				go func() { done <- l.viewer.view(ctx, conn, testHello, decoder) }()
				switch kind {
				case "during setup":
					time.Sleep(time.Second)
					cancel(fatal)
				case "idle presentation", "presentation then cancel":
					within(t, decoded, time.Second)
					time.Sleep(3 * time.Second)
					cancel(fatal)
					if kind == "presentation then cancel" {
						cancel(nil)
					}
				}
				err = within(t, done, margin)
				var got *FatalError
				if !errors.As(err, &got) || got != fatal || !errors.Is(err, device) {
					t.Fatalf("viewer: %v", err)
				}
				if err := within(t, l.reports, margin); !remoteClose(err, closeRendererFailed, "client renderer failure") {
					t.Fatalf("host: %v", err)
				}
				time.Sleep(time.Minute)
				if n := src.configured.Load(); n != 1 {
					t.Fatalf("%d sessions after a fatal error", n)
				}
				src.configure = nil
				l.stream()
			})
		})
	}
}

func TestLostFatalCloseHoldsHostUntilIdleTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLab(t)
		src := &fakeSource{t: t}
		l.serve(src)
		ctx, cancel := context.WithCancelCause(t.Context())
		defer cancel(nil)
		decoder, decoded := signalDecoder()
		conn, err := l.dial()
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- l.viewer.view(ctx, conn, testHello, decoder) }()
		within(t, decoded, time.Second)
		time.Sleep(time.Second)
		l.wire.muted.Store(conn.LocalAddr().(*net.UDPAddr))
		cancel(&FatalError{Err: errors.New("present failed")})
		var fatal *FatalError
		if err := within(t, done, margin); !errors.As(err, &fatal) {
			t.Fatal(err)
		}
		if err := <-l.view(t.Context(), decoder); !errors.Is(err, ErrHostBusy) {
			t.Fatalf("rerun: %v", err)
		}
		src.counts(1, 1, 0)
		var idle *quic.IdleTimeoutError
		// The host's last keepalive restarts its 6 s idle timer up to 2 s in.
		if err := within(t, l.reports, 8*time.Second+margin); !errors.As(err, &idle) {
			t.Fatalf("host: %v", err)
		}
		src.counts(1, 1, 1)
		l.stream()
		src.counts(2, 2, 2)
	})
}

// Slow cleanup after Configure has returned must not delay the close either.
func TestSlowCleanupReportsPendingOnce(t *testing.T) {
	const slow = 5 * time.Second
	for _, stage := range []string{"Run", "Close"} {
		t.Run(stage, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				l := newLab(t)
				src := &fakeSource{t: t}
				runs := int32(0)
				if stage == "Run" {
					runs = 1
					src.run = func(context.Context, *Sender, <-chan struct{}, <-chan proto.Status) error {
						l.hostPins.set(nil, errInjected) // End the session from outside Run.
						time.Sleep(slow)
						return nil
					}
				} else {
					src.closeDelay = slow
					src.configure = func(context.Context) (proto.SessionConfig, error) { return proto.SessionConfig{}, errInjected }
				}
				l.serve(src)
				decoder, _ := signalDecoder()
				if err := within(t, l.view(t.Context(), decoder), revocationInterval+margin); err == nil {
					t.Fatal("viewer ended without an error")
				}
				if err := within(t, l.reports, cleanupGrace+margin); !errors.Is(err, ErrCleanupPending) {
					t.Fatal(err)
				}
				src.counts(1, runs, 0)
				if err := within(t, l.reports, slow); !errors.Is(err, errInjected) {
					t.Fatal(err)
				}
				src.counts(1, runs, 1)
			})
		})
	}
}
