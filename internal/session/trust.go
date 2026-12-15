package session

import (
	"bufio"
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const maxTrustedSenders = 16

// TrustStore keeps the pairing identifier and Ed25519 long-term public key of
// each paired sender in a small text file, one "identifier hexkey" per line.
// Public keys are not secret, so the file is not encrypted.
type TrustStore struct {
	path string
	mu   sync.Mutex
	keys map[string]ed25519.PublicKey
}

// OpenTrustStore loads the file at path. A missing file means no senders.
// A malformed file is an error so that corruption is never silently ignored.
func OpenTrustStore(path string) (*TrustStore, error) {
	t := &TrustStore{path: path, keys: map[string]ed25519.PublicKey{}}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return t, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read paired senders: %w", err)
	}
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		id, keyHex, ok := strings.Cut(strings.TrimSpace(sc.Text()), " ")
		key, err := hex.DecodeString(keyHex)
		if !ok || !validSenderID(id) || err != nil || len(key) != ed25519.PublicKeySize || len(t.keys) == maxTrustedSenders {
			return nil, fmt.Errorf("paired senders file %s is malformed; delete it or run --forget-senders", path)
		}
		t.keys[id] = key
	}
	return t, nil
}

func validSenderID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for i := 0; i < len(id); i++ {
		if id[i] <= ' ' || id[i] >= 0x7f {
			return false
		}
	}
	return true
}

// Key returns the stored key for a sender identifier.
func (t *TrustStore) Key(id string) (ed25519.PublicKey, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	k, ok := t.keys[id]
	return k, ok
}

// Len reports how many senders are paired.
func (t *TrustStore) Len() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.keys)
}

// Add stores or replaces a sender's key and writes the file atomically.
func (t *TrustStore) Add(id string, key ed25519.PublicKey) error {
	if !validSenderID(id) || len(key) != ed25519.PublicKeySize {
		return errors.New("invalid sender identity")
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, exists := t.keys[id]; !exists && len(t.keys) == maxTrustedSenders {
		return errors.New("too many paired senders; run --forget-senders")
	}
	next := map[string]ed25519.PublicKey{id: append(ed25519.PublicKey(nil), key...)}
	var b strings.Builder
	for k, v := range t.keys {
		if k != id {
			next[k] = v
		}
	}
	for k, v := range next {
		fmt.Fprintf(&b, "%s %s\n", k, hex.EncodeToString(v))
	}
	if err := os.MkdirAll(filepath.Dir(t.path), 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(t.path), ".paired-senders-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.WriteString(b.String()); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), t.path); err != nil {
		return err
	}
	t.keys = next
	return nil
}
