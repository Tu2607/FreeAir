package session

import (
	"bufio"
	"bytes"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}
func (s *syncBuffer) String() string { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

func newTestServer(t *testing.T) (*Server, *syncBuffer) {
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	trust, err := OpenTrustStore(filepath.Join(t.TempDir(), "paired-senders"))
	if err != nil {
		t.Fatal(err)
	}
	out := &syncBuffer{}
	return &Server{Out: out, Key: key, PairingID: "11111111-2222-4333-8444-555555555555", Trust: trust}, out
}

// client is a test sender speaking the same protocol as the Mac.
type client struct {
	t    *testing.T
	conn net.Conn
	r    *bufio.Reader
	w    io.Writer
	seq  int
}

func dial(t *testing.T, s *Server) *client {
	a, b := net.Pipe()
	go s.Serve(b)
	a.SetDeadline(time.Now().Add(10 * time.Second))
	t.Cleanup(func() { a.Close() })
	return &client{t: t, conn: a, r: bufio.NewReader(a), w: a}
}

func (c *client) do(method, path string, body []byte) (int, []byte) {
	c.t.Helper()
	fmt.Fprintf(c.w, "%s %s RTSP/1.0\r\nCSeq: %d\r\nContent-Length: %d\r\n\r\n", method, path, c.seq, len(body))
	if len(body) > 0 { // an empty write on net.Pipe blocks until read
		c.w.Write(body)
	}
	c.seq++
	line, err := c.r.ReadString('\n')
	if err != nil {
		c.t.Fatal(err)
	}
	code, _ := strconv.Atoi(strings.Fields(line)[1])
	n := 0
	for {
		h, err := c.r.ReadString('\n')
		if err != nil {
			c.t.Fatal(err)
		}
		if h == "\r\n" {
			break
		}
		if v, ok := strings.CutPrefix(h, "Content-Length: "); ok {
			n, _ = strconv.Atoi(strings.TrimSpace(v))
		}
	}
	out := make([]byte, n)
	io.ReadFull(c.r, out)
	return code, out
}

func tlv(t *testing.T, b []byte) map[byte][]byte {
	t.Helper()
	m, err := decodeTLV8(b)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

var pinRE = regexp.MustCompile(`AirPlay code: (\d{4})`)

// pair runs pin-start and pair-setup with the given code guess (or the shown code if empty).
func pair(t *testing.T, s *Server, out *syncBuffer, id string, ltsk ed25519.PrivateKey, guess string) (ok bool) {
	c := dial(t, s)
	if code, _ := c.do("POST", "/pair-pin-start", nil); code != 200 {
		t.Fatal("pin-start", code)
	}
	codes := pinRE.FindAllStringSubmatch(out.String(), -1)
	pin := codes[len(codes)-1][1]
	if guess != "" {
		pin = guess
	}
	_, body := c.do("POST", "/pair-setup", encodeTLV8(tlvByte(tlvMethod, 1), tlvByte(tlvState, 1)))
	m2 := tlv(t, body)
	if m2[tlvState][0] != 2 || len(m2[tlvError]) != 0 {
		t.Fatalf("M2: %x", body)
	}
	A, proof, K := srpClient(t, []byte("Pair-Setup"), []byte(pin), m2[tlvSalt], m2[tlvPublicKey])
	_, body = c.do("POST", "/pair-setup", encodeTLV8(tlvByte(tlvState, 3), tlvItem{tlvPublicKey, A}, tlvItem{tlvProof, proof}))
	m4 := tlv(t, body)
	if len(m4[tlvError]) != 0 {
		return false
	}
	encKey := deriveKey(K, "Pair-Setup-Encrypt-Salt", "Pair-Setup-Encrypt-Info")
	x := deriveKey(K, "Pair-Setup-Controller-Sign-Salt", "Pair-Setup-Controller-Sign-Info")
	pub := ltsk.Public().(ed25519.PublicKey)
	inner := encodeTLV8(tlvItem{tlvIdentifier, []byte(id)}, tlvItem{tlvPublicKey, pub}, tlvItem{tlvSignature, ed25519.Sign(ltsk, append(append(x, id...), pub...))})
	_, body = c.do("POST", "/pair-setup", encodeTLV8(tlvByte(tlvState, 5), tlvItem{tlvEncryptedData, sealLabel(encKey, "PS-Msg05", inner)}))
	m6 := tlv(t, body)
	plain, err := openLabel(encKey, "PS-Msg06", m6[tlvEncryptedData])
	if err != nil {
		t.Fatal("M6", err)
	}
	sub := tlv(t, plain)
	ax := deriveKey(K, "Pair-Setup-Accessory-Sign-Salt", "Pair-Setup-Accessory-Sign-Info")
	if string(sub[tlvIdentifier]) != s.PairingID || !ed25519.Verify(sub[tlvPublicKey], append(append(ax, sub[tlvIdentifier]...), sub[tlvPublicKey]...), sub[tlvSignature]) {
		t.Fatal("bad M6 signature")
	}
	return true
}

// verify runs pair-verify and, on success, sends one encrypted request.
func verify(t *testing.T, s *Server, id string, ltsk ed25519.PrivateKey) bool {
	c := dial(t, s)
	eph, _ := ecdh.X25519().GenerateKey(rand.Reader)
	_, body := c.do("POST", "/pair-verify", encodeTLV8(tlvByte(tlvMethod, 7), tlvByte(tlvState, 1), tlvItem{tlvPublicKey, eph.PublicKey().Bytes()}))
	m2 := tlv(t, body)
	if len(m2[tlvError]) != 0 {
		return false
	}
	theirs, _ := ecdh.X25519().NewPublicKey(m2[tlvPublicKey])
	shared, _ := eph.ECDH(theirs)
	key := deriveKey(shared, "Pair-Verify-Encrypt-Salt", "Pair-Verify-Encrypt-Info")
	plain, err := openLabel(key, "PV-Msg02", m2[tlvEncryptedData])
	if err != nil {
		t.Fatal(err)
	}
	sub := tlv(t, plain)
	signed := append(append(append([]byte{}, m2[tlvPublicKey]...), sub[tlvIdentifier]...), eph.PublicKey().Bytes()...)
	if !ed25519.Verify(s.Key.Public().(ed25519.PublicKey), signed, sub[tlvSignature]) {
		t.Fatal("bad receiver signature in pair-verify M2")
	}
	sig := ed25519.Sign(ltsk, append(append(append([]byte{}, eph.PublicKey().Bytes()...), id...), m2[tlvPublicKey]...))
	inner := encodeTLV8(tlvItem{tlvIdentifier, []byte(id)}, tlvItem{tlvSignature, sig})
	_, body = c.do("POST", "/pair-verify", encodeTLV8(tlvByte(tlvState, 3), tlvItem{tlvEncryptedData, sealLabel(key, "PV-Msg03", inner)}))
	if len(tlv(t, body)[tlvError]) != 0 {
		return false
	}
	ch := newChannel(c.r, c.conn, deriveKey(shared, "Control-Salt", "Control-Read-Encryption-Key"), deriveKey(shared, "Control-Salt", "Control-Write-Encryption-Key"))
	c.r, c.w = bufio.NewReader(ch), ch
	if code, _ := c.do("POST", "/fp-setup", bytes.Repeat([]byte{1}, 2000)); code != 501 {
		t.Fatal("encrypted request got", code)
	}
	return true
}

func TestPairSetupAndVerify(t *testing.T) {
	s, out := newTestServer(t)
	_, mac, _ := ed25519.GenerateKey(rand.Reader)
	_, stranger, _ := ed25519.GenerateKey(rand.Reader)
	if verify(t, s, "mac", mac) {
		t.Fatal("verified before pairing")
	}
	if pair(t, s, out, "mac", mac, "0000x") {
		t.Fatal("wrong code paired")
	}
	if !pair(t, s, out, "mac", mac, "") {
		t.Fatal("correct code rejected")
	}
	if !verify(t, s, "mac", mac) {
		t.Fatal("paired sender not verified")
	}
	if verify(t, s, "stranger", stranger) || verify(t, s, "mac", stranger) {
		t.Fatal("unpaired key verified")
	}
	// The trust store survives a restart.
	reloaded, err := OpenTrustStore(s.Trust.path)
	if err != nil || reloaded.Len() != 1 {
		t.Fatal(reloaded, err)
	}
	if strings.Contains(out.String(), "PS-Msg") || strings.Contains(out.String(), "mac ") {
		t.Error("log leaked pairing data")
	}
	if !strings.Contains(out.String(), "(encrypted): POST /fp-setup") {
		t.Error("encrypted request not logged")
	}
}

func TestPairSetupLockout(t *testing.T) {
	s, out := newTestServer(t)
	_, mac, _ := ed25519.GenerateKey(rand.Reader)
	for range maxPINFailures {
		if pair(t, s, out, "mac", mac, "abcd") {
			t.Fatal("wrong code paired")
		}
	}
	c := dial(t, s)
	if code, _ := c.do("POST", "/pair-pin-start", nil); code != 503 {
		t.Fatal("no lockout:", code)
	}
}

func TestPairSetupRejects(t *testing.T) {
	s, _ := newTestServer(t)
	for name, body := range map[string][]byte{
		"no code":   encodeTLV8(tlvByte(tlvMethod, 0), tlvByte(tlvState, 1)),
		"transient": encodeTLV8(tlvByte(tlvMethod, 0), tlvByte(tlvState, 1), tlvByte(tlvFlags, 0x10)),
		"bad state": encodeTLV8(tlvByte(tlvState, 9)),
		"M3 first":  encodeTLV8(tlvByte(tlvState, 3)),
		"M5 first":  encodeTLV8(tlvByte(tlvState, 5)),
		"garbage":   {1, 2, 3},
	} {
		c := dial(t, s)
		if _, body := c.do("POST", "/pair-setup", body); len(tlv(t, body)[tlvError]) == 0 {
			t.Errorf("%s: accepted", name)
		}
	}
	c := dial(t, s)
	if code, _ := c.do("POST", "/fp-setup", nil); code != 403 {
		t.Errorf("unverified media request got %d", code)
	}
}

func TestTrustStoreRejectsCorruption(t *testing.T) {
	p := filepath.Join(t.TempDir(), "paired-senders")
	ts, _ := OpenTrustStore(p)
	_, k, _ := ed25519.GenerateKey(rand.Reader)
	if err := ts.Add("a b", k.Public().(ed25519.PublicKey)); err == nil {
		t.Error("accepted identifier with a space")
	}
	for _, bad := range []string{"id zz\n", "id\n", "id 00\n"} {
		writeFile(t, p, bad)
		if _, err := OpenTrustStore(p); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestChannelRejectsTampering(t *testing.T) {
	var wire bytes.Buffer
	k := bytes.Repeat([]byte{9}, 32)
	w := newChannel(nil, &wire, k, k)
	w.Write(bytes.Repeat([]byte("x"), 2500))
	frames := append([]byte{}, wire.Bytes()...)
	r := newChannel(bytes.NewReader(frames), nil, k, k)
	if got, err := io.ReadAll(r); err != nil || len(got) != 2500 {
		t.Fatal(len(got), err)
	}
	frames[5] ^= 1
	if _, err := io.ReadAll(newChannel(bytes.NewReader(frames), nil, k, k)); err == nil {
		t.Error("tampered frame accepted")
	}
	if _, err := io.ReadAll(newChannel(bytes.NewReader([]byte{0xff, 0xff}), nil, k, k)); err == nil {
		t.Error("oversized frame accepted")
	}
}

func writeFile(t *testing.T, p, s string) {
	t.Helper()
	if err := os.WriteFile(p, []byte(s), 0600); err != nil {
		t.Fatal(err)
	}
}
