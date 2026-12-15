package session

import (
	"crypto/rand"
	"crypto/sha512"
	"crypto/subtle"
	"errors"
	"math/big"
)

// SRP-6a server for HomeKit-style pair-setup: RFC 5054 3072-bit group,
// generator 5, SHA-512. Padding and leading-zero rules follow Apple's
// open-source HomeKit ADK (HAPOpenSSL.c), checked against its test vector.

const srpBytes = 384

var (
	srpN = mustHex("" +
		"FFFFFFFFFFFFFFFFC90FDAA22168C234C4C6628B80DC1CD129024E088A67CC74" +
		"020BBEA63B139B22514A08798E3404DDEF9519B3CD3A431B302B0A6DF25F1437" +
		"4FE1356D6D51C245E485B576625E7EC6F44C42E9A637ED6B0BFF5CB6F406B7ED" +
		"EE386BFB5A899FA5AE9F24117C4B1FE649286651ECE45B3DC2007CB8A163BF05" +
		"98DA48361C55D39A69163FA8FD24CF5F83655D23DCA3AD961C62F356208552BB" +
		"9ED529077096966D670C354E4ABC9804F1746C08CA18217C32905E462E36CE3B" +
		"E39E772C180E86039B2783A2EC07A28FB5C55DF06F4C52C9DE2BCBF695581718" +
		"3995497CEA956AE515D2261898FA051015728E5A8AAAC42DAD33170D04507A33" +
		"A85521ABDF1CBA64ECFB850458DBEF0A8AEA71575D060C7DB3970F85A6E1E4C7" +
		"ABF5AE8CDB0933D71E8C94E04A25619DCEE3D2261AD2EE6BF12FFA06D98A0864" +
		"D87602733EC86A64521F2B18177B200CBBE117577A615D6C770988C0BAD946E2" +
		"08E24FA074E5AB3143DB5BFCE0FD108E4B82D120A93AD2CAFFFFFFFFFFFFFFFF")
	srpG = big.NewInt(5)
	srpK = new(big.Int).SetBytes(srpHash(pad(srpN), pad(srpG)))
)

func mustHex(s string) *big.Int {
	n, ok := new(big.Int).SetString(s, 16)
	if !ok {
		panic("bad constant")
	}
	return n
}

func srpHash(parts ...[]byte) []byte {
	h := sha512.New()
	for _, p := range parts {
		h.Write(p)
	}
	return h.Sum(nil)
}

func pad(n *big.Int) []byte { return n.FillBytes(make([]byte, srpBytes)) }

// srpServer holds one pair-setup attempt's SRP state.
type srpServer struct {
	salt, username []byte
	v, b, B        *big.Int
	key            []byte // K, set after a successful proof
}

func newSRPServer(username, password []byte) (*srpServer, error) {
	salt := make([]byte, 16)
	priv := make([]byte, 32)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	if _, err := rand.Read(priv); err != nil {
		return nil, err
	}
	return newSRPServerWith(username, password, salt, priv), nil
}

func newSRPServerWith(username, password, salt, priv []byte) *srpServer {
	x := new(big.Int).SetBytes(srpHash(salt, srpHash(username, []byte(":"), password)))
	v := new(big.Int).Exp(srpG, x, srpN)
	b := new(big.Int).SetBytes(priv)
	B := new(big.Int).Exp(srpG, b, srpN)
	B.Add(B, new(big.Int).Mul(srpK, v)).Mod(B, srpN)
	return &srpServer{salt: salt, username: username, v: v, b: b, B: B}
}

// PublicKey returns B without leading zero bytes, as sent in M2.
func (s *srpServer) PublicKey() []byte { return s.B.Bytes() }

var errSRPProof = errors.New("SRP proof mismatch")

// Verify checks the client's A and proof M1. It returns the server proof M2
// and stores the session key on success.
func (s *srpServer) Verify(aBytes, m1 []byte) ([]byte, error) {
	if len(aBytes) == 0 || len(aBytes) > srpBytes || len(m1) != sha512.Size {
		return nil, errSRPProof
	}
	A := new(big.Int).SetBytes(aBytes)
	if new(big.Int).Mod(A, srpN).Sign() == 0 {
		return nil, errSRPProof
	}
	u := new(big.Int).SetBytes(srpHash(pad(A), pad(s.B)))
	if u.Sign() == 0 {
		return nil, errSRPProof
	}
	S := new(big.Int).Exp(s.v, u, srpN)
	S.Mul(S, A).Mod(S, srpN).Exp(S, s.b, srpN)
	K := srpHash(S.Bytes())
	hN, hG := srpHash(pad(srpN)), srpHash(srpG.Bytes())
	for i := range hN {
		hN[i] ^= hG[i]
	}
	expected := srpHash(hN, srpHash(s.username), s.salt, A.Bytes(), s.B.Bytes(), K)
	if subtle.ConstantTimeCompare(expected, m1) != 1 {
		return nil, errSRPProof
	}
	s.key = K
	return srpHash(pad(A), m1, K), nil
}
