package baseline

// This file contains the QUIC experiment endpoint and synthetic picture codec.
// It is deliberately isolated from the production transport package.

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"time"

	quic "github.com/quic-go/quic-go"
)

const (
	maxPictureBytes = 8 << 20
	maxPictureStore = 32 << 20
	maxLiveGOPs     = 2
)

type picture struct {
	id   uint64
	data []byte
}

func makePicture(id uint64, size int) picture {
	if size < 8+sha256.Size {
		size = 8 + sha256.Size
	}
	if size > maxPictureBytes {
		size = maxPictureBytes
	}
	b := make([]byte, size)
	binary.BigEndian.PutUint64(b[:8], id)
	seed := sha256.Sum256(b[:8])
	for i := 8; i < len(b); i++ {
		b[i] = seed[(i-8)%len(seed)] ^ byte(i*31)
	}
	sum := sha256.Sum256(b[:len(b)-sha256.Size])
	copy(b[len(b)-sha256.Size:], sum[:])
	return picture{id: id, data: b}
}

func verifyPicture(id uint64, b []byte) error {
	if len(b) < 8+sha256.Size || len(b) > maxPictureBytes {
		return fmt.Errorf("invalid picture size %d", len(b))
	}
	if got := binary.BigEndian.Uint64(b[:8]); got != id {
		return fmt.Errorf("picture id %d, expected %d", got, id)
	}
	sum := sha256.Sum256(b[:len(b)-sha256.Size])
	if !equalBytes(sum[:], b[len(b)-sha256.Size:]) {
		return errors.New("picture checksum mismatch")
	}
	return nil
}

func equalBytes(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	var d byte
	for i := range a {
		d |= a[i] ^ b[i]
	}
	return d == 0
}

type identities struct {
	host, client       tls.Certificate
	hostDER, clientDER []byte
}

func newIdentities() (identities, error) {
	h, hd, err := makeIdentity("baseline host")
	if err != nil {
		return identities{}, err
	}
	c, cd, err := makeIdentity("baseline client")
	if err != nil {
		return identities{}, err
	}
	return identities{h, c, hd, cd}, nil
}

func makeIdentity(name string) (tls.Certificate, []byte, error) {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: name}, NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth}, BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, pub, key)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: cert}, der, nil
}

func tlsConfigs(ids identities) (*tls.Config, *tls.Config) {
	verify := func(pinned []byte) func([][]byte, [][]*x509.Certificate) error {
		return func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
			if len(rawCerts) != 1 || !equalBytes(rawCerts[0], pinned) {
				return errors.New("peer certificate pin mismatch")
			}
			return nil
		}
	}
	// The only accepted certificate is the exact peer DER generated for this trial.
	server := &tls.Config{MinVersion: tls.VersionTLS13, MaxVersion: tls.VersionTLS13, NextProtos: []string{"freeair-baseline-v1"}, Certificates: []tls.Certificate{ids.host}, ClientAuth: tls.RequireAnyClientCert, VerifyPeerCertificate: verify(ids.clientDER), SessionTicketsDisabled: true}
	client := &tls.Config{MinVersion: tls.VersionTLS13, MaxVersion: tls.VersionTLS13, NextProtos: []string{"freeair-baseline-v1"}, Certificates: []tls.Certificate{ids.client}, InsecureSkipVerify: true, VerifyPeerCertificate: verify(ids.hostDER), SessionTicketsDisabled: true}
	return server, client
}

func quicConfig(maxBidi, maxUni int64, qlogDir string) *quic.Config {
	c := &quic.Config{KeepAlivePeriod: 2 * time.Second, MaxIdleTimeout: 6 * time.Second, MaxIncomingStreams: maxBidi, MaxIncomingUniStreams: maxUni, EnableDatagrams: false, Allow0RTT: false}
	if qlogDir != "" {
		c.Tracer = QlogTracer(qlogDir)
	}
	return c
}

type endpoint struct {
	listener *quic.Listener
	conn     *quic.Conn
	control  *quic.Stream
}

func startEndpoints(ctx context.Context, relay *Relay, qlogDir string) (*endpoint, *endpoint, func(), error) {
	ids, err := newIdentities()
	if err != nil {
		return nil, nil, nil, err
	}
	return connect(ctx, relay, qlogDir, ids)
}

func connect(ctx context.Context, relay *Relay, qlogDir string, ids identities) (*endpoint, *endpoint, func(), error) {
	serverTLS, clientTLS := tlsConfigs(ids)
	udp, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		return nil, nil, nil, err
	}
	if err := relay.SetHostAddr(udp.LocalAddr()); err != nil {
		udp.Close()
		return nil, nil, nil, err
	}
	listener, err := quic.Listen(udp, serverTLS, quicConfig(1, -1, qlogDir))
	if err != nil {
		udp.Close()
		return nil, nil, nil, err
	}
	server := &endpoint{listener: listener}
	serverDone := make(chan error, 1)
	go func() {
		c, e := listener.Accept(ctx)
		if e == nil {
			server.conn = c
			s, se := c.AcceptStream(ctx)
			if se == nil {
				server.control = s
				var bootstrap [1]byte
				_, se = io.ReadFull(s, bootstrap[:])
			}
			e = se
		}
		serverDone <- e
	}()
	clientUDP, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		listener.Close()
		udp.Close()
		return nil, nil, nil, err
	}
	clientConn, err := quic.Dial(ctx, clientUDP, relay.ClientAddr(), clientTLS, quicConfig(-1, maxLiveGOPs, qlogDir))
	if err != nil {
		listener.Close()
		udp.Close()
		clientUDP.Close()
		return nil, nil, nil, err
	}
	client := &endpoint{conn: clientConn}
	control, err := clientConn.OpenStreamSync(ctx)
	if err != nil {
		clientConn.CloseWithError(1, "control stream failed")
		listener.Close()
		udp.Close()
		clientUDP.Close()
		return nil, nil, nil, err
	}
	client.control = control
	if _, err := control.Write([]byte{0x42}); err != nil {
		clientConn.CloseWithError(1, "control bootstrap failed")
		listener.Close()
		udp.Close()
		clientUDP.Close()
		return nil, nil, nil, err
	}
	select {
	case err = <-serverDone:
		if err != nil {
			clientConn.CloseWithError(1, "server accept failed")
			listener.Close()
			udp.Close()
			clientUDP.Close()
			return nil, nil, nil, err
		}
	case <-ctx.Done():
		clientConn.CloseWithError(1, "setup timeout")
		listener.Close()
		udp.Close()
		clientUDP.Close()
		return nil, nil, nil, ctx.Err()
	}
	cleanup := func() {
		_ = control.Close()
		_ = clientConn.CloseWithError(0, "trial complete")
		if server.conn != nil {
			_ = server.conn.CloseWithError(0, "trial complete")
		}
		_ = listener.Close()
		_ = udp.Close()
		_ = clientUDP.Close()
	}
	return server, client, cleanup, nil
}

func writePicture(w io.Writer, p picture) error {
	if len(p.data) > maxPictureBytes {
		return fmt.Errorf("picture exceeds %d bytes", maxPictureBytes)
	}
	var h [12]byte
	binary.BigEndian.PutUint64(h[:8], p.id)
	binary.BigEndian.PutUint32(h[8:], uint32(len(p.data)))
	if _, err := w.Write(h[:]); err != nil {
		return err
	}
	_, err := w.Write(p.data)
	return err
}

func readPicture(r io.Reader) (picture, error) {
	var h [12]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return picture{}, err
	}
	id := binary.BigEndian.Uint64(h[:8])
	n := binary.BigEndian.Uint32(h[8:])
	if n < 8+sha256.Size || n > maxPictureBytes {
		return picture{}, fmt.Errorf("invalid picture length %d", n)
	}
	b := make([]byte, int(n))
	if _, err := io.ReadFull(r, b); err != nil {
		return picture{}, err
	}
	if err := verifyPicture(id, b); err != nil {
		return picture{}, err
	}
	return picture{id, b}, nil
}
