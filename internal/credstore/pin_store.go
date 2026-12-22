package credstore

import (
	"bytes"
	"crypto/ed25519"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"sync"

	"freeair/internal/transport"
)

var errPinChanged = errors.New("credstore: peer pin changed")

// filePinStore keeps the approved peer's raw Ed25519 public key in one file.
type filePinStore struct {
	path string
	lock string
	mu   sync.Mutex
}

// Load takes a shared lock because Windows cannot replace a file that another
// process has open.
func (s *filePinStore) Load() (pin []byte, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	err = withLock(s.lock, false, func() error {
		pin, err = s.read()
		return err
	})
	return pin, err
}

func (s *filePinStore) CompareAndSwap(expected, next []byte) error {
	if next != nil && len(next) != ed25519.PublicKeySize {
		return errors.New("credstore: invalid peer public key")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return withLock(s.lock, true, func() error {
		current, err := s.read()
		if err != nil && !errors.Is(err, transport.ErrNotFound) {
			return err
		}
		if !bytes.Equal(current, expected) {
			return errPinChanged
		}
		if next != nil {
			return writeFile(s.path, next)
		}
		if current == nil {
			return nil
		}
		return removeFile(s.path)
	})
}

// read returns transport.ErrNotFound only when the file does not exist.
func (s *filePinStore) read() ([]byte, error) {
	pin, err := readFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, transport.ErrNotFound
	}
	if err == nil && len(pin) != ed25519.PublicKeySize {
		err = fmt.Errorf("found %d bytes, want %d", len(pin), ed25519.PublicKeySize)
	}
	if err != nil {
		return nil, fmt.Errorf("credstore: unusable peer pin %s (inspect and delete this file, then pair again): %w", s.path, err)
	}
	return pin, nil
}

func createLock(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return checkAccess(path, false)
}

// withLock runs fn while holding an OS lock on an existing lock file. Lock
// files are never deleted, since that would split later holders.
func withLock(path string, exclusive bool, fn func() error) error {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return fmt.Errorf("credstore: open lock file: %w", err)
	}
	defer f.Close()
	if err := lockFile(f, exclusive); err != nil {
		return fmt.Errorf("credstore: lock %s: %w", path, err)
	}
	defer unlockFile(f)
	return fn()
}

func readFile(path string) ([]byte, error) {
	if err := checkAccess(path, false); err != nil {
		return nil, err
	}
	return os.ReadFile(path)
}

// writeFile durably replaces path. The caller holds the exclusive lock, so one
// fixed temporary name is enough and a crash leaves at most one stale file.
func writeFile(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.Remove(tmp); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = replaceFile(tmp, path)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}
