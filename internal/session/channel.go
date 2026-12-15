package session

import (
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/sha512"
	"encoding/binary"
	"errors"
	"io"

	"golang.org/x/crypto/chacha20poly1305"
)

const maxFramePlaintext = 1024

func deriveKey(secret []byte, salt, info string) []byte {
	k, err := hkdf.Key(sha512.New, secret, []byte(salt), info, chacha20poly1305.KeySize)
	if err != nil {
		panic(err) // only possible for invalid lengths, which are constant here
	}
	return k
}

// nonce8 builds a 12-byte nonce from an 8-byte label, as HomeKit pairing does.
func nonce8(label string) []byte {
	n := make([]byte, chacha20poly1305.NonceSize)
	copy(n[4:], label)
	return n
}

func sealLabel(key []byte, label string, plaintext []byte) []byte {
	aead, _ := chacha20poly1305.New(key)
	return aead.Seal(nil, nonce8(label), plaintext, nil)
}

func openLabel(key []byte, label string, ciphertext []byte) ([]byte, error) {
	aead, err := chacha20poly1305.New(key)
	if err != nil {
		return nil, err
	}
	return aead.Open(nil, nonce8(label), ciphertext, nil)
}

// channel is the encrypted control connection after pair-verify. Each frame is
// a 2-byte little-endian length (also the associated data), then up to 1024
// bytes of ChaCha20-Poly1305 ciphertext and a 16-byte tag. Each direction
// counts its frames in the nonce.
type channel struct {
	r          io.Reader
	w          io.Writer
	open, seal cipher.AEAD
	inN, outN  uint64
	plain      []byte
}

func newChannel(r io.Reader, w io.Writer, readKey, writeKey []byte) *channel {
	o, _ := chacha20poly1305.New(readKey)
	s, _ := chacha20poly1305.New(writeKey)
	return &channel{r: r, w: w, open: o, seal: s}
}

func counterNonce(n uint64) []byte {
	b := make([]byte, chacha20poly1305.NonceSize)
	binary.LittleEndian.PutUint64(b[4:], n)
	return b
}

var errFrame = errors.New("invalid encrypted frame")

func (c *channel) Read(p []byte) (int, error) {
	for len(c.plain) == 0 {
		var hdr [2]byte
		if _, err := io.ReadFull(c.r, hdr[:]); err != nil {
			return 0, err
		}
		n := int(binary.LittleEndian.Uint16(hdr[:]))
		if n == 0 || n > maxFramePlaintext {
			return 0, errFrame
		}
		buf := make([]byte, n+chacha20poly1305.Overhead)
		if _, err := io.ReadFull(c.r, buf); err != nil {
			return 0, err
		}
		plain, err := c.open.Open(buf[:0], counterNonce(c.inN), buf, hdr[:])
		if err != nil {
			return 0, errFrame
		}
		c.inN++
		c.plain = plain
	}
	n := copy(p, c.plain)
	c.plain = c.plain[n:]
	return n, nil
}

func (c *channel) Write(p []byte) (int, error) {
	written := 0
	for len(p) > 0 {
		n := min(len(p), maxFramePlaintext)
		var hdr [2]byte
		binary.LittleEndian.PutUint16(hdr[:], uint16(n))
		frame := c.seal.Seal(hdr[:], counterNonce(c.outN), p[:n], hdr[:])
		c.outN++
		if _, err := c.w.Write(frame); err != nil {
			return written, err
		}
		written += n
		p = p[n:]
	}
	return written, nil
}
