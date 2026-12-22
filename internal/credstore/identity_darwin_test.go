package credstore

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"freeair/internal/transport"
)

// These tests use a temporary keychain with its own password. It never joins
// the search list, and prompts are off, so the login keychain is not involved.

const (
	testPassword  = "test"
	identityFiles = "host-identity.lock host-peer.lock" // No certificate file.
)

func prepareProcess() error { return allowKeychainPrompts(false) }

func testKeychain(root string) string { return filepath.Join(root, "test.keychain-db") }

func testIdentityStore(root string, role Role) transport.IdentityStore {
	return newKeychainStore(testKeychain(root), role)
}

func security(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command("/usr/bin/security", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("security %s: %v\n%s", args[0], err, out)
	}
	return string(out)
}

func setupIdentity(t *testing.T, root string) {
	t.Helper()
	security(t, "create-keychain", "-p", testPassword, testKeychain(root))
	if strings.Contains(security(t, "list-keychains"), filepath.Base(root)) {
		t.Fatal("test keychain joined the search list")
	}
}

// blockIdentity locks the keychain, which denies access while prompts are off.
func blockIdentity(t *testing.T, root string) (restore func()) {
	t.Helper()
	security(t, "lock-keychain", testKeychain(root))
	return func() {
		t.Helper()
		security(t, "unlock-keychain", "-p", testPassword, testKeychain(root))
	}
}

func writeRawIdentity(t *testing.T, root string, data []byte) {
	t.Helper()
	store := newKeychainStore(testKeychain(root), Host)
	store.exists = true
	if err := store.save(data); err != nil {
		t.Fatal(err)
	}
}

func checkIdentityItem(t *testing.T, root string) {
	t.Helper()
	dump := security(t, "dump-keychain", testKeychain(root))
	if strings.Count(dump, "class: ") != 1 || !strings.Contains(dump, "com.freeair.host") || !strings.Contains(dump, "ed25519-identity-key") {
		t.Fatalf("want exactly one identity item:\n%s", dump)
	}
}

func TestDeniedKeychainIsNeverReplaced(t *testing.T) {
	t.Run("locked", func(t *testing.T) {
		s, root := newTestStore(t)
		if _, err := s.OpenDevice("test"); err != nil {
			t.Fatal(err)
		}
		before := mustLoadIdentity(t, s)
		restore := blockIdentity(t, root)
		_, loadErr := s.identity.Load()
		_, openErr := s.OpenDevice("test")
		restore()
		if loadErr == nil || errors.Is(loadErr, transport.ErrNotFound) || openErr == nil {
			t.Fatalf("locked keychain: load %v, open %v", loadErr, openErr)
		}
		sameIdentity(t, mustLoadIdentity(t, s), before)
	})
	t.Run("other application", func(t *testing.T) {
		s, root := newTestStore(t)
		security(t, "add-generic-password", "-s", "com.freeair.host", "-a", "ed25519-identity-key", "-w", "private", testKeychain(root))
		if _, err := s.identity.Load(); err == nil || errors.Is(err, transport.ErrNotFound) {
			t.Fatalf("load another application's item: %v", err)
		}
		if _, err := s.OpenDevice("test"); err == nil {
			t.Fatal("opened another application's item")
		}
		checkIdentityItem(t, root)
	})
	t.Run("add over existing", func(t *testing.T) {
		s, root := newTestStore(t)
		if _, err := s.OpenDevice("test"); err != nil {
			t.Fatal(err)
		}
		before := mustLoadIdentity(t, s)
		// This store never loaded the item, so it must not overwrite it.
		if err := testIdentityStore(root, Host).Save(before); err == nil {
			t.Fatal("added over an existing identity")
		}
		sameIdentity(t, mustLoadIdentity(t, s), before)
	})
	t.Run("missing keychain", func(t *testing.T) {
		root := t.TempDir()
		s, err := openTestStore(root)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.identity.Load(); err == nil || errors.Is(err, transport.ErrNotFound) {
			t.Fatalf("load from a missing keychain: %v", err)
		}
		if _, err := s.OpenDevice("test"); err == nil {
			t.Fatal("opened a device without a keychain")
		}
		if _, err := os.Stat(testKeychain(root)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("keychain file: %v", err)
		}
	})
}

func TestRolesUseSeparateItems(t *testing.T) {
	s, root := newTestStore(t)
	if _, err := s.OpenDevice("test"); err != nil {
		t.Fatal(err)
	}
	if _, err := testIdentityStore(root, Client).Load(); !errors.Is(err, transport.ErrNotFound) {
		t.Fatalf("client loaded the host identity: %v", err)
	}
}
