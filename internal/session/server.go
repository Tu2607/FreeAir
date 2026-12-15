package session

import (
	"bufio"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"io"
	"math/big"
	"net"
	"sync"
	"time"
)

const (
	requestTimeout  = 30 * time.Second
	pinLifetime     = 2 * time.Minute
	maxPINFailures  = 5
	backoffDuration = 60 * time.Second
	maxRequests     = 64
)

// Server answers AirPlay pairing on accepted connections. It pairs a sender
// once with a code shown in the console, then verifies it on every connection.
// It does not set up media yet: after pair-verify every request gets 501.
type Server struct {
	Out       io.Writer
	Key       ed25519.PrivateKey // receiver long-term key, advertised as pk
	PairingID string             // receiver identifier sent in pair-setup M6 and pair-verify M2
	Trust     *TrustStore

	mu           sync.Mutex
	pin          string
	pinExpires   time.Time
	failures     int
	backoffUntil time.Time
	setupOwner   *conn
	now          func() time.Time // for tests
}

func (s *Server) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

func (s *Server) logf(format string, args ...any) {
	fmt.Fprintf(s.Out, "%s "+format+"\n", append([]any{time.Now().Format(time.TimeOnly)}, args...)...)
}

// conn is one sender connection's pairing state.
type conn struct {
	net.Conn
	r      *bufio.Reader
	w      io.Writer
	secure bool

	method byte
	srp    *srpServer

	verifyShared   []byte
	verifyOurPub   []byte
	verifyTheirPub []byte
	verified       bool
}

// Serve handles one connection until it closes, fails or times out.
func (s *Server) Serve(nc net.Conn) {
	c := &conn{Conn: nc, r: bufio.NewReaderSize(nc, ReaderSize), w: nc}
	defer func() {
		s.mu.Lock()
		if s.setupOwner == c {
			s.setupOwner = nil
		}
		s.mu.Unlock()
		nc.Close()
	}()
	for range maxRequests {
		start := time.Now()
		nc.SetDeadline(start.Add(requestTimeout))
		req, err := ReadRequest(c.r)
		if err != nil {
			if err != io.EOF {
				s.logf("%s: closing (%v)", nc.RemoteAddr(), err)
			}
			return
		}
		code, body, ok := s.handle(c, req)
		reason := map[int]string{200: "OK", 403: "Forbidden", 501: "Not Implemented", 503: "Service Unavailable"}[code]
		if err := WriteResponse(c.w, req, code, reason, "application/octet-stream", body); err != nil {
			s.logf("%s: reply failed: %v", nc.RemoteAddr(), err)
			return
		}
		fmt.Fprint(s.Out, describe(start, nc.RemoteAddr(), req, code, c.secure))
		if !ok {
			return
		}
		if c.verified && !c.secure {
			// Pair-verify succeeded: everything after this response is encrypted.
			read := deriveKey(c.verifyShared, "Control-Salt", "Control-Write-Encryption-Key")
			write := deriveKey(c.verifyShared, "Control-Salt", "Control-Read-Encryption-Key")
			ch := newChannel(c.r, nc, read, write)
			c.r, c.w, c.secure = bufio.NewReaderSize(ch, ReaderSize), ch, true
			s.logf("%s: sender verified; control channel encrypted", nc.RemoteAddr())
		}
	}
	s.logf("%s: request limit reached, closing", nc.RemoteAddr())
}

// handle returns the status, the body and whether to keep the connection.
func (s *Server) handle(c *conn, req *Request) (int, []byte, bool) {
	if c.secure {
		return 501, nil, true
	}
	switch {
	case req.Method == "POST" && req.Path == "/pair-pin-start":
		return s.pinStart()
	case req.Method == "POST" && req.Path == "/pair-setup":
		return s.pairSetup(c, req.Body)
	case req.Method == "POST" && req.Path == "/pair-verify":
		return s.pairVerify(c, req.Body)
	case req.Method == "GET" && req.Path == "/info":
		return 501, nil, true
	default:
		// Nothing else is allowed before the sender is verified.
		return 403, nil, false
	}
}

func (s *Server) pinStart() (int, []byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.clock().Before(s.backoffUntil) {
		s.logf("pairing locked after %d wrong codes; try again in %s", maxPINFailures, s.backoffUntil.Sub(s.clock()).Round(time.Second))
		return 503, nil, false
	}
	n, err := rand.Int(rand.Reader, big.NewInt(10000))
	if err != nil {
		return 503, nil, false
	}
	s.pin = fmt.Sprintf("%04d", n.Int64())
	s.pinExpires = s.clock().Add(pinLifetime)
	fmt.Fprintf(s.Out, "\n  AirPlay code: %s   (enter it on the Mac; valid for %s)\n\n", s.pin, pinLifetime)
	return 200, nil, true
}

// takePIN returns the current code and consumes it, so each code allows one guess.
func (s *Server) takePIN() string {
	pin := s.pin
	s.pin = ""
	if s.clock().After(s.pinExpires) {
		return ""
	}
	return pin
}

func (s *Server) pairSetup(c *conn, body []byte) (int, []byte, bool) {
	m, err := decodeTLV8(body)
	if err != nil || len(m[tlvState]) != 1 {
		return 200, tlvErrorReply(2, errCodeUnknown), false
	}
	switch m[tlvState][0] {
	case 1:
		return s.setupM1(c, m)
	case 3:
		return s.setupM3(c, m)
	case 5:
		return s.setupM5(c, m)
	}
	return 200, tlvErrorReply(m[tlvState][0]+1, errCodeUnknown), false
}

func (s *Server) setupM1(c *conn, m map[byte][]byte) (int, []byte, bool) {
	if len(m[tlvMethod]) != 1 || m[tlvMethod][0] > 1 || len(m[tlvFlags]) != 0 {
		s.logf("pair-setup refused: unsupported method or flags (transient pairing is not allowed)")
		return 200, tlvErrorReply(2, errCodeUnknown), false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.clock().Before(s.backoffUntil) {
		return 200, tlvErrorReply(2, errCodeBackoff), false
	}
	if s.setupOwner != nil && s.setupOwner != c {
		return 200, tlvErrorReply(2, errCodeBusy), false
	}
	pin := s.takePIN()
	if pin == "" {
		s.logf("pair-setup refused: no current code (select the PC again on the Mac)")
		return 200, tlvErrorReply(2, errCodeAuthentication), false
	}
	srp, err := newSRPServer([]byte("Pair-Setup"), []byte(pin))
	if err != nil {
		return 200, tlvErrorReply(2, errCodeUnknown), false
	}
	s.setupOwner, c.srp, c.method = c, srp, m[tlvMethod][0]
	return 200, encodeTLV8(tlvByte(tlvState, 2), tlvItem{tlvPublicKey, srp.PublicKey()}, tlvItem{tlvSalt, srp.salt}), true
}

func (s *Server) setupM3(c *conn, m map[byte][]byte) (int, []byte, bool) {
	if c.srp == nil || c.srp.key != nil {
		return 200, tlvErrorReply(4, errCodeUnknown), false
	}
	m2, err := c.srp.Verify(m[tlvPublicKey], m[tlvProof])
	if err != nil {
		s.mu.Lock()
		s.failures++
		if s.failures >= maxPINFailures {
			s.failures = 0
			s.backoffUntil = s.clock().Add(backoffDuration)
			s.logf("wrong code; pairing locked for %s", backoffDuration)
		} else {
			s.logf("wrong code (%d of %d before lockout)", s.failures, maxPINFailures)
		}
		s.mu.Unlock()
		return 200, tlvErrorReply(4, errCodeAuthentication), false
	}
	s.mu.Lock()
	s.failures = 0
	s.mu.Unlock()
	if c.method == 1 {
		s.logf("code accepted; sender asked for MFi authentication (method 1), replying without it")
	} else {
		s.logf("code accepted")
	}
	return 200, encodeTLV8(tlvByte(tlvState, 4), tlvItem{tlvProof, m2}), true
}

func (s *Server) setupM5(c *conn, m map[byte][]byte) (int, []byte, bool) {
	if c.srp == nil || c.srp.key == nil {
		return 200, tlvErrorReply(6, errCodeUnknown), false
	}
	K := c.srp.key
	encKey := deriveKey(K, "Pair-Setup-Encrypt-Salt", "Pair-Setup-Encrypt-Info")
	plain, err := openLabel(encKey, "PS-Msg05", m[tlvEncryptedData])
	if err != nil {
		s.logf("pair-setup M5 could not be decrypted")
		return 200, tlvErrorReply(6, errCodeAuthentication), false
	}
	sub, err := decodeTLV8(plain)
	id, ltpk, sig := string(sub[tlvIdentifier]), sub[tlvPublicKey], sub[tlvSignature]
	if err != nil || !validSenderID(id) || len(ltpk) != ed25519.PublicKeySize || len(sig) != ed25519.SignatureSize {
		s.logf("pair-setup M5 is malformed")
		return 200, tlvErrorReply(6, errCodeAuthentication), false
	}
	x := deriveKey(K, "Pair-Setup-Controller-Sign-Salt", "Pair-Setup-Controller-Sign-Info")
	if !ed25519.Verify(ltpk, append(append(x, id...), ltpk...), sig) {
		s.logf("pair-setup M5 signature is invalid")
		return 200, tlvErrorReply(6, errCodeAuthentication), false
	}
	if err := s.Trust.Add(id, ltpk); err != nil {
		s.logf("could not save the paired sender: %v", err)
		return 200, tlvErrorReply(6, errCodeUnknown), false
	}
	ourPub := s.Key.Public().(ed25519.PublicKey)
	ax := deriveKey(K, "Pair-Setup-Accessory-Sign-Salt", "Pair-Setup-Accessory-Sign-Info")
	ourSig := ed25519.Sign(s.Key, append(append(ax, s.PairingID...), ourPub...))
	inner := encodeTLV8(tlvItem{tlvIdentifier, []byte(s.PairingID)}, tlvItem{tlvPublicKey, ourPub}, tlvItem{tlvSignature, ourSig})
	s.logf("paired with a new sender (%d paired in total)", s.Trust.Len())
	s.mu.Lock()
	s.setupOwner = nil
	s.mu.Unlock()
	c.srp = nil
	return 200, encodeTLV8(tlvByte(tlvState, 6), tlvItem{tlvEncryptedData, sealLabel(encKey, "PS-Msg06", inner)}), true
}

func (s *Server) pairVerify(c *conn, body []byte) (int, []byte, bool) {
	m, err := decodeTLV8(body)
	if err != nil || len(m[tlvState]) != 1 {
		return 200, tlvErrorReply(2, errCodeUnknown), false
	}
	switch m[tlvState][0] {
	case 1:
		theirs, err := ecdh.X25519().NewPublicKey(m[tlvPublicKey])
		if err != nil || s.Trust.Len() == 0 {
			// Unknown receiver to this sender: it falls back to pair-setup.
			return 200, tlvErrorReply(2, errCodeAuthentication), true
		}
		ours, err := ecdh.X25519().GenerateKey(rand.Reader)
		if err != nil {
			return 200, tlvErrorReply(2, errCodeUnknown), false
		}
		shared, err := ours.ECDH(theirs)
		if err != nil {
			return 200, tlvErrorReply(2, errCodeAuthentication), false
		}
		ourPub := ours.PublicKey().Bytes()
		c.verifyShared, c.verifyOurPub, c.verifyTheirPub = shared, ourPub, theirs.Bytes()
		key := deriveKey(shared, "Pair-Verify-Encrypt-Salt", "Pair-Verify-Encrypt-Info")
		sig := ed25519.Sign(s.Key, append(append(append([]byte{}, ourPub...), s.PairingID...), theirs.Bytes()...))
		inner := encodeTLV8(tlvItem{tlvIdentifier, []byte(s.PairingID)}, tlvItem{tlvSignature, sig})
		return 200, encodeTLV8(tlvByte(tlvState, 2), tlvItem{tlvPublicKey, ourPub}, tlvItem{tlvEncryptedData, sealLabel(key, "PV-Msg02", inner)}), true
	case 3:
		if c.verifyShared == nil {
			return 200, tlvErrorReply(4, errCodeUnknown), false
		}
		key := deriveKey(c.verifyShared, "Pair-Verify-Encrypt-Salt", "Pair-Verify-Encrypt-Info")
		plain, err := openLabel(key, "PV-Msg03", m[tlvEncryptedData])
		if err != nil {
			s.logf("pair-verify M3 could not be decrypted")
			return 200, tlvErrorReply(4, errCodeAuthentication), false
		}
		sub, err := decodeTLV8(plain)
		id := string(sub[tlvIdentifier])
		ltpk, known := s.Trust.Key(id)
		if err != nil || !known {
			s.logf("pair-verify rejected: sender is not paired")
			return 200, tlvErrorReply(4, errCodeAuthentication), false
		}
		msg := append(append(append([]byte{}, c.verifyTheirPub...), id...), c.verifyOurPub...)
		if !ed25519.Verify(ltpk, msg, sub[tlvSignature]) {
			s.logf("pair-verify rejected: bad signature")
			return 200, tlvErrorReply(4, errCodeAuthentication), false
		}
		c.verified = true
		return 200, encodeTLV8(tlvByte(tlvState, 4)), true
	}
	return 200, tlvErrorReply(m[tlvState][0]+1, errCodeUnknown), false
}
