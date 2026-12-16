package transport

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/quic-go/quic-go"
)

const (
	streamALPN     = "freeair-v1"
	pairALPN       = "freeair-pair-v1"
	approvalWindow = 60 * time.Second
)

var (
	ErrUntrustedPeer    = errors.New("transport: peer is not trusted")
	ErrKeyReplacement   = errors.New("transport: refusing to replace an existing peer key")
	ErrViewerActive     = errors.New("transport: a viewer is already admitted")
	ErrApprovalRejected = errors.New("transport: local approval rejected")
)

// PinStore stores the one peer identity. Load returns a copy. CompareAndSwap is atomic. A nil next
// value removes the pin. Implementations must not partially commit updates.
type PinStore interface {
	Load() ([]byte, error)
	CompareAndSwap(expected, next []byte) error
}

type DeviceOptions struct {
	IdentityStore IdentityStore
	PinStore      PinStore
	LocalName     string
	Now           func() time.Time
}

// Device owns a local certificate, a peer pin and active admission state.
type Device struct {
	identity  identity
	pins      PinStore
	localName string
	now       func() time.Time
	mu        sync.Mutex
	active    *quic.Conn
}

func NewDevice(opts DeviceOptions) (*Device, error) {
	if opts.PinStore == nil {
		return nil, errors.New("transport: pin store is required")
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	id, err := loadOrCreateIdentity(opts.IdentityStore, opts.LocalName, opts.Now())
	if err != nil {
		return nil, err
	}
	pin, err := opts.PinStore.Load()
	if err != nil && !errors.Is(err, ErrNotFound) {
		return nil, fmt.Errorf("load peer pin: %w", err)
	}
	if err == nil && len(pin) != ed25519.PublicKeySize {
		return nil, errors.New("transport: corrupt peer pin")
	}
	return &Device{identity: id, pins: opts.PinStore, localName: opts.LocalName, now: opts.Now}, nil
}

// Prompt is the explicit local decision for a verified enrollment candidate.
// Returning false, returning an error or providing nil rejects the candidate.
type Prompt func(context.Context, Candidate) (bool, error)

// Candidate contains the details shown to the local user. Fingerprints are
// full SHA-256 hashes of DER-encoded SubjectPublicKeyInfo in unpadded Base64.
type Candidate struct {
	Name             string
	Address          net.Addr
	LocalFingerprint string
	Fingerprint      string
	PublicKey        ed25519.PublicKey
}

func Fingerprint(publicKey ed25519.PublicKey) (string, error) {
	if len(publicKey) != ed25519.PublicKeySize {
		return "", errors.New("transport: invalid Ed25519 public key")
	}
	der, err := x509.MarshalPKIXPublicKey(publicKey)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(der)
	return base64.RawStdEncoding.EncodeToString(sum[:]), nil
}

func (d *Device) tlsConfig(server, pair bool) (*tls.Config, error) {
	if d == nil {
		return nil, errors.New("transport: nil device")
	}
	if !pair {
		pin, err := d.pins.Load()
		if errors.Is(err, ErrNotFound) {
			return nil, ErrUntrustedPeer
		}
		if err != nil {
			return nil, fmt.Errorf("load peer pin: %w", err)
		}
		if len(pin) != ed25519.PublicKeySize {
			return nil, errors.New("transport: corrupt peer pin")
		}
	}
	localCert := d.identity.certificate
	peerRole := x509.ExtKeyUsageServerAuth
	if server {
		peerRole = x509.ExtKeyUsageClientAuth
	}
	alpn := streamALPN
	if pair {
		alpn = pairALPN
	}
	verify := func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
		if len(rawCerts) != 1 {
			return errors.New("transport: expected exactly one peer certificate")
		}
		cert, err := verifyPeerCertificate(rawCerts[0], peerRole, d.now())
		if err != nil {
			return err
		}
		if pair {
			return nil
		}
		pub := cert.PublicKey.(ed25519.PublicKey)
		pin, err := d.pins.Load()
		if errors.Is(err, ErrNotFound) {
			return ErrUntrustedPeer
		}
		if err != nil {
			return fmt.Errorf("load peer pin: %w", err)
		}
		if len(pin) != ed25519.PublicKeySize || !bytes.Equal(pub, pin) {
			return ErrUntrustedPeer
		}
		return nil
	}
	cfg := &tls.Config{
		MinVersion: tls.VersionTLS13, MaxVersion: tls.VersionTLS13,
		NextProtos: []string{alpn}, Certificates: []tls.Certificate{localCert},
		InsecureSkipVerify:    true, // peer certificates are pinned in VerifyPeerCertificate.
		VerifyPeerCertificate: verify, SessionTicketsDisabled: true,
	}
	if server {
		cfg.ClientAuth = tls.RequireAnyClientCert
	}
	return cfg, nil
}

func verifyPeerCertificate(der []byte, role x509.ExtKeyUsage, now time.Time) (*x509.Certificate, error) {
	cert, err := verifyPeerCertificateAnyRole(der, now)
	if err != nil {
		return nil, err
	}
	found := false
	for _, usage := range cert.ExtKeyUsage {
		if usage == role || usage == x509.ExtKeyUsageAny {
			found = true
			break
		}
	}
	if !found {
		return nil, errors.New("transport: peer certificate has wrong TLS role")
	}
	return cert, nil
}

func verifyPeerCertificateAnyRole(der []byte, now time.Time) (*x509.Certificate, error) {
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, fmt.Errorf("parse peer certificate: %w", err)
	}
	if _, ok := cert.PublicKey.(ed25519.PublicKey); !ok {
		return nil, errors.New("transport: peer key is not Ed25519")
	}
	if now.Before(cert.NotBefore) || !now.Before(cert.NotAfter) {
		return nil, errors.New("transport: peer certificate is outside its validity period")
	}
	if cert.SignatureAlgorithm != x509.PureEd25519 || cert.CheckSignature(cert.SignatureAlgorithm, cert.RawTBSCertificate, cert.Signature) != nil {
		return nil, errors.New("transport: peer certificate self-signature is invalid")
	}
	if len(cert.ExtKeyUsage) == 0 {
		return nil, errors.New("transport: peer certificate has no TLS role")
	}
	validRole := false
	for _, usage := range cert.ExtKeyUsage {
		if usage == x509.ExtKeyUsageClientAuth || usage == x509.ExtKeyUsageServerAuth || usage == x509.ExtKeyUsageAny {
			validRole = true
			break
		}
	}
	if !validRole {
		return nil, errors.New("transport: peer certificate has wrong TLS role")
	}
	return cert, nil
}

// approve handles one pair-mode connection. No application streams are opened
// here; both peers must approve independently before a fresh streaming dial.
func (d *Device) approve(ctx context.Context, conn *quic.Conn, prompt Prompt) error {
	if conn == nil {
		return errors.New("transport: nil enrollment connection")
	}
	ctx, cancel := context.WithTimeout(ctx, approvalWindow)
	defer cancel()
	state := conn.ConnectionState()
	if !state.TLS.HandshakeComplete || state.TLS.NegotiatedProtocol != pairALPN || state.TLS.DidResume || state.Used0RTT {
		return errors.New("transport: enrollment requires a fresh pair-mode TLS handshake")
	}
	if len(state.TLS.PeerCertificates) != 1 {
		return errors.New("transport: enrollment peer certificate missing")
	}
	cert := state.TLS.PeerCertificates[0]
	if _, err := verifyPeerCertificateAnyRole(cert.Raw, d.now()); err != nil {
		return err
	}
	pub, ok := cert.PublicKey.(ed25519.PublicKey)
	if !ok {
		return errors.New("transport: enrollment peer key is not Ed25519")
	}
	localPub := d.identity.private.Public().(ed25519.PublicKey)
	localFP, err := Fingerprint(localPub)
	if err != nil {
		return err
	}
	peerFP, err := Fingerprint(pub)
	if err != nil {
		return err
	}
	candidate := Candidate{Name: cert.Subject.CommonName, Address: conn.RemoteAddr(), LocalFingerprint: localFP, Fingerprint: peerFP, PublicKey: append(ed25519.PublicKey(nil), pub...)}
	if err := d.checkApprovalPin(pub); err != nil {
		return err
	}
	if prompt == nil {
		return ErrApprovalRejected
	}
	type decision struct {
		approved bool
		err      error
	}
	result := make(chan decision, 1)
	go func() { approved, err := prompt(ctx, candidate); result <- decision{approved, err} }()
	var approved bool
	select {
	case <-ctx.Done():
		return ctx.Err()
	case d := <-result:
		approved = d.approved
		if d.err != nil {
			return d.err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !approved {
		return ErrApprovalRejected
	}
	return d.commitPin(pub)
}

func (d *Device) commitPin(publicKey ed25519.PublicKey) error {
	if len(publicKey) != ed25519.PublicKeySize {
		return errors.New("transport: invalid peer public key")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	current, err := d.pins.Load()
	if err == nil {
		if len(current) == ed25519.PublicKeySize && bytes.Equal(current, publicKey) {
			return nil
		}
		return ErrKeyReplacement
	}
	if !errors.Is(err, ErrNotFound) {
		return fmt.Errorf("load existing peer pin: %w", err)
	}
	if err := d.pins.CompareAndSwap(nil, append([]byte(nil), publicKey...)); err != nil {
		return fmt.Errorf("commit peer pin: %w", err)
	}
	return nil
}

func (d *Device) checkApprovalPin(publicKey ed25519.PublicKey) error {
	current, err := d.pins.Load()
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("load existing peer pin: %w", err)
	}
	if len(current) != ed25519.PublicKeySize {
		return errors.New("transport: corrupt peer pin")
	}
	if !bytes.Equal(current, publicKey) {
		return ErrKeyReplacement
	}
	return nil
}

// admit rechecks the current pin after TLS, then reserves the single viewer
// slot. The returned release function is idempotent.
func (d *Device) admit(conn *quic.Conn) (func(), error) {
	if conn == nil {
		return nil, errors.New("transport: nil connection")
	}
	state := conn.ConnectionState()
	if !state.TLS.HandshakeComplete || state.TLS.NegotiatedProtocol != streamALPN || state.TLS.DidResume || state.Used0RTT {
		return nil, ErrUntrustedPeer
	}
	if len(state.TLS.PeerCertificates) != 1 {
		return nil, ErrUntrustedPeer
	}
	cert, err := verifyPeerCertificateAnyRole(state.TLS.PeerCertificates[0].Raw, d.now())
	if err != nil {
		return nil, err
	}
	peer, ok := cert.PublicKey.(ed25519.PublicKey)
	if !ok {
		return nil, ErrUntrustedPeer
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	pin, err := d.pins.Load()
	if errors.Is(err, ErrNotFound) {
		return nil, ErrUntrustedPeer
	}
	if err != nil {
		return nil, fmt.Errorf("load peer pin: %w", err)
	}
	if len(pin) != ed25519.PublicKeySize || !bytes.Equal(peer, pin) {
		return nil, ErrUntrustedPeer
	}
	if d.active != nil {
		return nil, ErrViewerActive
	}
	d.active = conn
	var once sync.Once
	return func() {
		once.Do(func() {
			d.mu.Lock()
			if d.active == conn {
				d.active = nil
			}
			d.mu.Unlock()
		})
	}, nil
}

// Forget atomically removes the current peer pin and then closes admitted
// access. If the store update fails, the active connection remains intact.
func (d *Device) Forget() error {
	d.mu.Lock()
	current, err := d.pins.Load()
	if errors.Is(err, ErrNotFound) {
		active := d.active
		d.active = nil
		d.mu.Unlock()
		if active != nil {
			return active.CloseWithError(0, "peer trust revoked")
		}
		return nil
	}
	if err != nil {
		d.mu.Unlock()
		return fmt.Errorf("load peer pin: %w", err)
	}
	if len(current) != ed25519.PublicKeySize {
		d.mu.Unlock()
		return errors.New("transport: corrupt peer pin")
	}
	if err = d.pins.CompareAndSwap(current, nil); err != nil {
		d.mu.Unlock()
		return fmt.Errorf("forget peer pin: %w", err)
	}
	active := d.active
	d.active = nil
	d.mu.Unlock()
	if active != nil {
		return active.CloseWithError(0, "peer trust revoked")
	}
	return nil
}
