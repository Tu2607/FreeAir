// Package credstore persists the local device identity and the approved peer
// key for the current user.
package credstore

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"freeair/internal/transport"
)

// Role separates the records of a host and a client on the same machine.
type Role string

const (
	Host   Role = "host"
	Client Role = "client"
)

// Store holds one role's identity and peer pin.
type Store struct {
	dir          string
	pins         *filePinStore
	identity     transport.IdentityStore
	identityLock string
	now          func() time.Time // nil means time.Now
}

// Open creates the storage directory if needed and verifies that only the
// current user can access it. It does not read the identity or the pin.
func Open(role Role) (*Store, error) {
	if role != Host && role != Client {
		return nil, fmt.Errorf("credstore: unknown role %q", role)
	}
	config, err := os.UserConfigDir()
	if err != nil {
		return nil, fmt.Errorf("credstore: find storage directory: %w", err)
	}
	dir := filepath.Join(config, "FreeAir")
	identity, err := newIdentityStore(dir, role)
	if err != nil {
		return nil, err
	}
	return newStore(dir, role, identity)
}

func newStore(dir string, role Role, identity transport.IdentityStore) (*Store, error) {
	if err := createDir(dir); err != nil {
		return nil, fmt.Errorf("credstore: create storage directory: %w", err)
	}
	if err := checkAccess(dir, true); err != nil {
		return nil, fmt.Errorf("credstore: unsafe storage directory: %w", err)
	}
	prefix := filepath.Join(dir, string(role))
	s := &Store{
		dir:          dir,
		pins:         &filePinStore{path: prefix + "-peer.pin", lock: prefix + "-peer.lock"},
		identity:     identity,
		identityLock: prefix + "-identity.lock",
	}
	for _, path := range []string{s.pins.lock, s.identityLock} {
		if err := createLock(path); err != nil {
			return nil, fmt.Errorf("credstore: create lock file: %w", err)
		}
	}
	return s, nil
}

// Dir returns the storage directory, which only the current user can access.
func (s *Store) Dir() string { return s.dir }

// Pins returns the store for the approved peer key.
func (s *Store) Pins() transport.PinStore { return s.pins }

// OpenDevice loads the local identity, creating or renewing it as needed. The
// lock makes this one critical section, so two processes cannot create
// different identities.
func (s *Store) OpenDevice(localName string) (*transport.Device, error) {
	var device *transport.Device
	err := withLock(s.identityLock, true, func() (err error) {
		device, err = transport.NewDevice(transport.DeviceOptions{
			IdentityStore: s.identity, PinStore: s.pins, LocalName: localName, Now: s.now,
		})
		return err
	})
	if err != nil {
		return nil, err
	}
	return device, nil
}

// Forget removes the approved peer key and leaves the local identity alone. It
// reports false when nothing is paired.
func (s *Store) Forget() (removed bool, err error) {
	for {
		pin, err := s.pins.Load()
		if errors.Is(err, transport.ErrNotFound) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		err = s.pins.CompareAndSwap(pin, nil)
		if errors.Is(err, errPinChanged) {
			continue // Another process changed the pin first.
		}
		return err == nil, err
	}
}
