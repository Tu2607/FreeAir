package transport

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
)

type testIdentityStore struct {
	mu               sync.Mutex
	record           *IdentityRecord
	loadErr, saveErr error
}

func (s *testIdentityStore) Load() (IdentityRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.loadErr != nil {
		return IdentityRecord{}, s.loadErr
	}
	if s.record == nil {
		return IdentityRecord{}, ErrNotFound
	}
	return cloneIdentityRecord(*s.record), nil
}
func (s *testIdentityStore) Save(r IdentityRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.saveErr != nil {
		return s.saveErr
	}
	v := cloneIdentityRecord(r)
	s.record = &v
	return nil
}
func cloneIdentityRecord(r IdentityRecord) IdentityRecord {
	return IdentityRecord{PrivateKey: append(ed25519.PrivateKey(nil), r.PrivateKey...), CertificateDER: append([]byte(nil), r.CertificateDER...)}
}

type testPinStore struct {
	mu      sync.Mutex
	pin     []byte
	err     error
	failCAS error
}

func (s *testPinStore) Load() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return nil, s.err
	}
	if s.pin == nil {
		return nil, ErrNotFound
	}
	return append([]byte(nil), s.pin...), nil
}
func (s *testPinStore) CompareAndSwap(old, next []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failCAS != nil {
		return s.failCAS
	}
	if !bytes.Equal(s.pin, old) {
		if s.pin == nil && old == nil {
		} else {
			return errors.New("CAS conflict")
		}
	}
	s.pin = append([]byte(nil), next...)
	return nil
}

func newTestDevice(t *testing.T, name string, now time.Time) (*Device, *testIdentityStore, *testPinStore) {
	t.Helper()
	ids := &testIdentityStore{}
	pins := &testPinStore{}
	d, e := NewDevice(DeviceOptions{IdentityStore: ids, PinStore: pins, LocalName: name, Now: func() time.Time { return now }})
	if e != nil {
		t.Fatal(e)
	}
	return d, ids, pins
}

func TestIdentityCreateRenewAndCorrupt(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	ids := &testIdentityStore{}
	pins := &testPinStore{}
	d, e := NewDevice(DeviceOptions{IdentityStore: ids, PinStore: pins, LocalName: "test host", Now: func() time.Time { return now }})
	if e != nil {
		t.Fatal(e)
	}
	r, _ := ids.Load()
	cert, e := x509.ParseCertificate(r.CertificateDER)
	if e != nil {
		t.Fatal(e)
	}
	if got := cert.NotAfter.Sub(now); got < 364*24*time.Hour || got > 366*24*time.Hour {
		t.Fatalf("certificate lifetime %v", got)
	}
	key := append(ed25519.PrivateKey(nil), r.PrivateKey...)
	old, err := issueIdentity(key, "test host", now.Add(-340*24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if err := ids.Save(identityRecord(old)); err != nil {
		t.Fatal(err)
	}
	d2, err := NewDevice(DeviceOptions{IdentityStore: ids, PinStore: pins, LocalName: "test host", Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(d.identity.private, d2.identity.private) {
		t.Fatal("renewal changed Ed25519 identity")
	}
	updated, _ := ids.Load()
	renewed, err := x509.ParseCertificate(updated.CertificateDER)
	if err != nil {
		t.Fatal(err)
	}
	if !renewed.NotAfter.After(now.Add(360 * 24 * time.Hour)) {
		t.Fatalf("certificate not renewed: %v", renewed.NotAfter)
	}
	bad := cloneIdentityRecord(updated)
	bad.PrivateKey[0] ^= 0xff
	if _, err := parseIdentity(bad); err == nil {
		t.Fatal("accepted mismatched private key")
	}
	ids.loadErr = errors.New("store unavailable")
	if _, err := NewDevice(DeviceOptions{IdentityStore: ids, PinStore: pins, Now: func() time.Time { return now }}); err == nil {
		t.Fatal("failed open with inaccessible identity store")
	}
}

func TestFingerprintUsesSPKIHash(t *testing.T) {
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Fingerprint(pub)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	// Verify URL-safe display alphabet/padding conventions and the 32-byte value.
	b, err := base64.RawStdEncoding.DecodeString(got)
	if err != nil || len(b) != 32 {
		t.Fatalf("fingerprint %q: %v", got, err)
	}
	if stringsContains(got, "=") {
		t.Fatal("fingerprint must be unpadded")
	}
	sum := sha256.Sum256(der)
	if !bytes.Equal(b, sum[:]) {
		t.Fatal("fingerprint is not SHA-256 of DER SubjectPublicKeyInfo")
	}
}

func TestTLSConfigRequiresPinAndUsesModeALPN(t *testing.T) {
	d, _, pins := newTestDevice(t, "local", time.Now())
	if _, err := d.tlsConfig(false, false); !errors.Is(err, ErrUntrustedPeer) {
		t.Fatalf("stream config without pin: %v", err)
	}
	pair, err := d.tlsConfig(true, true)
	if err != nil {
		t.Fatal(err)
	}
	if pair.NextProtos[0] != pairALPN || pair.MinVersion != tls.VersionTLS13 || pair.MaxVersion != tls.VersionTLS13 || !pair.SessionTicketsDisabled {
		t.Fatalf("pair config %#v", pair)
	}
	if pair.ClientAuth != tls.RequireAnyClientCert {
		t.Fatal("pair server does not require peer certificate")
	}
	pins.pin = make([]byte, ed25519.PublicKeySize)
	stream, err := d.tlsConfig(false, false)
	if err != nil {
		t.Fatal(err)
	}
	if stream.NextProtos[0] != streamALPN || stream.MinVersion != tls.VersionTLS13 || !stream.SessionTicketsDisabled {
		t.Fatalf("stream config %#v", stream)
	}
}

func TestPeerCertificateValidityRoleAndSignature(t *testing.T) {
	now := time.Now()
	id, err := createIdentity("peer", now)
	if err != nil {
		t.Fatal(err)
	}
	der := id.certificate.Certificate[0]
	if _, err := verifyPeerCertificate(der, x509.ExtKeyUsageClientAuth, now); err != nil {
		t.Fatal(err)
	}
	if _, err := verifyPeerCertificate(der, x509.ExtKeyUsageServerAuth, now); err != nil {
		t.Fatal(err)
	}
	if _, err := verifyPeerCertificate(der, x509.ExtKeyUsageCodeSigning, now); err == nil {
		t.Fatal("accepted wrong TLS role")
	}
	if _, err := verifyPeerCertificate(der, x509.ExtKeyUsageClientAuth, now.Add(366*24*time.Hour)); err == nil {
		t.Fatal("accepted expired certificate")
	}
	bad := append([]byte(nil), der...)
	bad[len(bad)-1] ^= 1
	if _, err := verifyPeerCertificate(bad, x509.ExtKeyUsageClientAuth, now); err == nil {
		t.Fatal("accepted bad certificate signature")
	}
}

func TestPinCASAndRevocationFailure(t *testing.T) {
	_, _, pins := newTestDevice(t, "local", time.Now())
	key := make([]byte, ed25519.PublicKeySize)
	key[0] = 1
	if err := pins.CompareAndSwap(nil, key); err != nil {
		t.Fatal(err)
	}
	other := append([]byte(nil), key...)
	other[1] = 2
	if err := pins.CompareAndSwap(key, other); err != nil {
		t.Fatal(err)
	}
	got, _ := pins.Load()
	if !bytes.Equal(got, other) {
		t.Fatal("CAS did not replace pin")
	}
	pins.failCAS = errors.New("disk full")
	if err := pins.CompareAndSwap(other, nil); err == nil {
		t.Fatal("CAS failure not reported")
	}
	got, _ = pins.Load()
	if !bytes.Equal(got, other) {
		t.Fatal("failed CAS destroyed prior pin")
	}
}

func TestApprovePromptDeadlineAndKeyReplacement(t *testing.T) {
	now := time.Now()
	host, _, hostPins := newTestDevice(t, "host", now)
	client, clientIDs, _ := newTestDevice(t, "client", now)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	serverConn, clientConn, closePair := pairConnections(t, ctx, host, client)
	defer closePair()
	var candidate Candidate
	if err := host.approve(ctx, serverConn, func(_ context.Context, c Candidate) (bool, error) { candidate = c; return true, nil }); err != nil {
		t.Fatal(err)
	}
	localFP, _ := Fingerprint(host.identity.private.Public().(ed25519.PublicKey))
	peerRecord, _ := clientIDs.Load()
	peerCert, _ := x509.ParseCertificate(peerRecord.CertificateDER)
	peerFP, _ := Fingerprint(peerCert.PublicKey.(ed25519.PublicKey))
	if candidate.LocalFingerprint != localFP || candidate.Fingerprint != peerFP {
		t.Fatalf("fingerprints local=%q peer=%q expected %q/%q", candidate.LocalFingerprint, candidate.Fingerprint, localFP, peerFP)
	}
	if candidate.Name != "client" || candidate.Address == nil {
		t.Fatalf("candidate context %#v", candidate)
	}
	if _, err := client.tlsConfig(false, false); !errors.Is(err, ErrUntrustedPeer) {
		t.Fatalf("one-sided approval trusted streaming: %v", err)
	}
	if err := client.approve(ctx, clientConn, func(context.Context, Candidate) (bool, error) { return true, nil }); err != nil {
		t.Fatal(err)
	}
	if len(hostPins.pin) != ed25519.PublicKeySize {
		t.Fatal("host peer pin missing")
	}
}

func TestApproveRejectsNilTimeoutAndChangedPin(t *testing.T) {
	now := time.Now()
	host, _, pins := newTestDevice(t, "host", now)
	client, _, _ := newTestDevice(t, "client", now)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	serverConn, _, closePair := pairConnections(t, ctx, host, client)
	defer closePair()
	if err := host.approve(ctx, serverConn, nil); !errors.Is(err, ErrApprovalRejected) {
		t.Fatalf("nil prompt: %v", err)
	}
	peer := client.identity.private.Public().(ed25519.PublicKey)
	different := make([]byte, ed25519.PublicKeySize)
	different[0] = 9
	pins.pin = append([]byte(nil), different...)
	called := false
	if err := host.approve(ctx, serverConn, func(context.Context, Candidate) (bool, error) { called = true; return true, nil }); !errors.Is(err, ErrKeyReplacement) {
		t.Fatalf("changed key: %v", err)
	}
	if called {
		t.Fatal("prompt shown for changed key")
	}
	pins.pin = nil
	blocked := make(chan struct{})
	short, cancelShort := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancelShort()
	if err := host.approve(short, serverConn, func(context.Context, Candidate) (bool, error) { <-blocked; return true, nil }); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("stalled approval: %v", err)
	}
	close(blocked)
	if bytes.Equal(pins.pin, peer) {
		t.Fatal("timed out approval committed a pin")
	}
}

func TestAdmissionSingleViewerAndForget(t *testing.T) {
	now := time.Now()
	host, _, hostPins := newTestDevice(t, "host", now)
	client, _, clientPins := newTestDevice(t, "client", now)
	hostPins.pin = append([]byte(nil), client.identity.private.Public().(ed25519.PublicKey)...)
	clientPins.pin = append([]byte(nil), host.identity.private.Public().(ed25519.PublicKey)...)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	hostConn, clientConn, closeFirst := streamConnections(t, ctx, host, client)
	defer closeFirst()
	release, err := host.admit(hostConn)
	if err != nil {
		t.Fatal(err)
	}
	hostConn2, clientConn2, closeSecond := streamConnections(t, ctx, host, client)
	defer closeSecond()
	if _, err := host.admit(hostConn2); !errors.Is(err, ErrViewerActive) {
		t.Fatalf("second viewer: %v", err)
	}
	release()
	release2, err := host.admit(hostConn2)
	if err != nil {
		t.Fatal(err)
	}
	defer release2()
	if err := host.Forget(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-clientConn2.Context().Done():
	case <-time.After(time.Second):
		t.Fatal("revocation did not close active connection")
	}
	if _, err := hostPins.Load(); !errors.Is(err, ErrNotFound) {
		t.Fatalf("pin remains after forget: %v", err)
	}
	if _, err := host.admit(hostConn); !errors.Is(err, ErrUntrustedPeer) {
		t.Fatalf("admitted after revocation: %v", err)
	}
	_ = clientConn
}

func pairConnections(t *testing.T, ctx context.Context, server, client *Device) (*quic.Conn, *quic.Conn, func()) {
	return testConnections(t, ctx, server, client, true)
}
func streamConnections(t *testing.T, ctx context.Context, server, client *Device) (*quic.Conn, *quic.Conn, func()) {
	return testConnections(t, ctx, server, client, false)
}
func testConnections(t *testing.T, ctx context.Context, server, client *Device, pair bool) (*quic.Conn, *quic.Conn, func()) {
	t.Helper()
	serverTLS, err := server.tlsConfig(true, pair)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := quic.ListenAddr("127.0.0.1:0", serverTLS, &quic.Config{MaxIncomingStreams: -1, MaxIncomingUniStreams: -1})
	if err != nil {
		t.Fatal(err)
	}
	clientTLS, err := client.tlsConfig(false, pair)
	if err != nil {
		listener.Close()
		t.Fatal(err)
	}
	type accepted struct {
		c *quic.Conn
		e error
	}
	ch := make(chan accepted, 1)
	go func() { c, e := listener.Accept(ctx); ch <- accepted{c, e} }()
	clientConn, err := quic.DialAddr(ctx, listener.Addr().String(), clientTLS, &quic.Config{MaxIncomingStreams: -1, MaxIncomingUniStreams: -1})
	if err != nil {
		listener.Close()
		t.Fatal(err)
	}
	var serverConn *quic.Conn
	select {
	case a := <-ch:
		if a.e != nil {
			clientConn.CloseWithError(1, "accept failed")
			listener.Close()
			t.Fatal(a.e)
		}
		serverConn = a.c
	case <-ctx.Done():
		clientConn.CloseWithError(1, "timeout")
		listener.Close()
		t.Fatal(ctx.Err())
	}
	closeFn := func() {
		_ = clientConn.CloseWithError(0, "test done")
		_ = serverConn.CloseWithError(0, "test done")
		_ = listener.Close()
	}
	return serverConn, clientConn, closeFn
}

func stringsContains(s, sub string) bool { return bytes.Contains([]byte(s), []byte(sub)) }
