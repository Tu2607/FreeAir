package session

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"math/big"
	"strings"
	"testing"
)

// Test vector from Apple's HomeKit ADK, Tests/HAPCryptoTest.c (test_srp).
// M1, K and M2 depend on u, so matching them also checks u.
var adkSRP = map[string]string{
	"salt": "beb25379d1a8581eb5a727673a2441ee",
	"b":    "e487cb59d31ac550471e81f00f6928e01dda08e974a004f49e61f5d105284d20",
	"K":    "5cbc219db052138ee1148c71cd4498963d682549ce91ca24f098468f06015beb6af245c2093f98c3651bca83ab8cab2b580bbf02184fefdf26142f73df95ac50",
	"M1":   "5f7c14ab57ed0e94fd1d78c6b4dd09ed7e340b7e05d419a9fd760f6b35e523d1310777a1ae1d2826f596f3a85116cc457c7c964d4f44ded5559da818c88b617f",
	"M2":   "2fa0e81f5cb73b88fa0964270f321dd641f2227a5d805c40f1bfe96aaf6a19ffce8e23287965a39eab9d5a02215f89e128177ed2c4f103e655a045531bcbf7ad",
	"v":    "9b5e061701ea7aeb39cf6e3519655a853cf94c75caf2555ef1faf759bb79cb477014e04a88d68ffc05323891d4c205b8de81c2f203d8fad1b24d2c109737f1bebbd71f912447c4a03c26b9fad8edb3e780778e302529ed1ee138ccfc36d4ba313cc48b14ea8c22a0186b222e655f2df5603fd75df76b3b08ff8950069add03a754ee4ae88587cce1bfde36794dbae4592b7b904f442b041cb17aebad1e3aebe3cbe99de65f4bb1fa00b0e7af06863db53b02254ec66e781e3b62a8212c86beb0d50b5ba6d0b478d8c4e9bbcec21765326fbd14058d2bbde2c33045f03873e53948d78b794f0790e48c36aed6e880f557427b2fc06db5e1e2e1d7e661ac482d18e528d7295ef7437295ff1a72d402771713f16876dd050ae5b7ad53ccb90855c93956648358adfd966422f52498732d68d1d7fbef10d78034ab8dcb6f0fcf885cc2b2ea2c3e6ac86609ea058a9da8cc63531dc915414df568b09482ddac1954dec7eb714f6ff7d44cd5b86f6bd115810930637c01d0f6013bc9740fa2c633ba89",
	"A":    "fab6f5d2615d1e323512e7991cc37443f487da604ca8c9230fcb04e541dce6280b27ca4680b0374f179dc3bdc7553fe62459798c701ad864a91390a28c93b644adbf9c00745b942b79f9012a21b9b78782319d83a1f8362866fbd6f46bfc0ddb2e1ab6e4b45a9906b82e37f05d6f97f6a3eb6e182079759c4f6847837b62321ac1b4fa68641fcb4bb98dd697a0c73641385f4bab25b793584cc39fc8d48d4bd867a9a3c10f8ea12170268e34fe3bbe6ff89998d60da2f3e4283cbec1393d52af724a57230c604e9fbce583d7613e6bffd67596ad121a8707eec46944957033686a155f644d5c5863b48f61bdbf19a53eab6dad0a186b8c152e5f5d8cad4b0ef8aa4ea5008834c3cd342e5e0f167ad04592cd8bd279639398ef9e114dfaaab919e14e850989224ddd98576d79385d2210902e9f9b1f2d86cfa47ee244635465f71058421a0184be51dd10cc9d079e6f1604e7aa9b7cf7883c7d4ce12b06ebe16081e23f27a231d18432d7d1bb55c28ae21ffcf005f57528d15a88881bb3bbb7fe",
	"B":    "40f57088a482d4c7733384fe0d301fddca9080ad7d4f6fdf09a01006c3cb6d562e41639ae8fa21de3b5dba7585b275589bdb279863c562807b2b99083cd1429cdbe89e25bfbd7e3cad3173b2e3c5a0b174da6d5391e6a06e465f037a4006254839a56bf76da84b1c94e0ae208576156fe5c140a4ba4ffc9e38c3b07b88845fc6f7ddda93381fe0ca6084c4cd2d336e5451c464ccb6ec65e7d16e548a273e826284af2559b6264274215960fff47bdd63d3aff064d6137af769661c9d4fee47382603c88eaa0980581d07758461b777e4356dda5835198b51feea308d70f75450b71675c08c7d8302fd7539dd1ff2a11cb4258aa70d234436aa42b6a0615f3f915d55cc3b966b2716b36e4d1a06ce5e5d2ea3bee5a1270e8751da45b60b997b0ffdb0f9962fee4f03bee780ba0a845b1d9271421783ae6601a61ea2e342e4f2e8bc935a409ead19f221bd1b74e2964dd19fc845f60efc09338b60b6b256d8cac889cca306cc370a0b18c8b886e95da0af5235fef4393020d2b7f3056904759042",
}

func vec(t *testing.T, name string) []byte {
	b, err := hex.DecodeString(strings.ReplaceAll(adkSRP[name], " ", ""))
	if err != nil {
		t.Fatal(name, err)
	}
	return b
}

func TestSRPAgainstADKVector(t *testing.T) {
	s := newSRPServerWith([]byte("alice"), []byte("password123"), vec(t, "salt"), vec(t, "b"))
	if !bytes.Equal(pad(s.v), vec(t, "v")) {
		t.Error("verifier mismatch")
	}
	if !bytes.Equal(pad(s.B), vec(t, "B")) {
		t.Error("B mismatch")
	}
	A := vec(t, "A")
	m2, err := s.Verify(A, vec(t, "M1"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(s.key, vec(t, "K")) || !bytes.Equal(m2, vec(t, "M2")) {
		t.Error("K or M2 mismatch")
	}
	bad := vec(t, "M1")
	bad[0] ^= 1
	if _, err := newSRPServerWith([]byte("alice"), []byte("password123"), vec(t, "salt"), vec(t, "b")).Verify(A, bad); err == nil {
		t.Error("accepted wrong proof")
	}
}

// srpClient is a test controller following the same rules.
func srpClient(t *testing.T, username, password, salt, B []byte) (A, m1, K []byte) {
	priv := make([]byte, 32)
	rand.Read(priv)
	a := new(big.Int).SetBytes(priv)
	An := new(big.Int).Exp(srpG, a, srpN)
	Bn := new(big.Int).SetBytes(B)
	u := new(big.Int).SetBytes(srpHash(pad(An), pad(Bn)))
	x := new(big.Int).SetBytes(srpHash(salt, srpHash(username, []byte(":"), password)))
	gx := new(big.Int).Exp(srpG, x, srpN)
	base := new(big.Int).Sub(Bn, new(big.Int).Mul(srpK, gx))
	base.Mod(base, srpN)
	exp := new(big.Int).Add(a, new(big.Int).Mul(u, x))
	S := new(big.Int).Exp(base, exp, srpN)
	K = srpHash(S.Bytes())
	hN, hG := srpHash(pad(srpN)), srpHash(srpG.Bytes())
	for i := range hN {
		hN[i] ^= hG[i]
	}
	m1 = srpHash(hN, srpHash(username), salt, An.Bytes(), Bn.Bytes(), K)
	return An.Bytes(), m1, K
}

func TestSRPRoundTripAndRejects(t *testing.T) {
	s, err := newSRPServer([]byte("Pair-Setup"), []byte("1234"))
	if err != nil {
		t.Fatal(err)
	}
	A, m1, K := srpClient(t, []byte("Pair-Setup"), []byte("1234"), s.salt, s.PublicKey())
	if _, err := s.Verify(A, m1); err != nil || !bytes.Equal(s.key, K) {
		t.Fatal(err)
	}
	s2, _ := newSRPServer([]byte("Pair-Setup"), []byte("1234"))
	A, m1, _ = srpClient(t, []byte("Pair-Setup"), []byte("9999"), s2.salt, s2.PublicKey())
	if _, err := s2.Verify(A, m1); err == nil {
		t.Error("wrong PIN accepted")
	}
	for _, A := range [][]byte{nil, {0}, pad(srpN), make([]byte, srpBytes+1)} {
		if _, err := s2.Verify(A, m1); err == nil {
			t.Errorf("accepted invalid A of %d bytes", len(A))
		}
	}
}

func TestTLV8(t *testing.T) {
	long := bytes.Repeat([]byte{7}, 300)
	enc := encodeTLV8(tlvByte(tlvState, 2), tlvItem{tlvPublicKey, long}, tlvItem{tlvSalt, []byte{1, 2}})
	if len(enc) != 3+2+255+2+45+4 {
		t.Fatal(len(enc))
	}
	m, err := decodeTLV8(enc)
	if err != nil || !bytes.Equal(m[tlvPublicKey], long) || m[tlvState][0] != 2 || len(m[tlvSalt]) != 2 {
		t.Fatal(m, err)
	}
	for _, bad := range [][]byte{{6}, {6, 2, 1}, {6, 1, 1, 3, 0, 6, 1, 1}} {
		if _, err := decodeTLV8(bad); err == nil {
			t.Errorf("accepted %x", bad)
		}
	}
	if m, err := decodeTLV8(nil); err != nil || len(m) != 0 {
		t.Error(m, err)
	}
}

func FuzzDecodeTLV8(f *testing.F) {
	f.Add(encodeTLV8(tlvByte(tlvState, 1), tlvByte(tlvMethod, 0)))
	f.Fuzz(func(t *testing.T, in []byte) {
		m, err := decodeTLV8(in)
		if err != nil {
			return
		}
		total := 0
		for _, v := range m {
			total += len(v)
		}
		if total > len(in) {
			t.Fatal("decoded more bytes than input")
		}
	})
}
