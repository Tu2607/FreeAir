package credstore

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"freeair/internal/transport"
)

func TestStorageModes(t *testing.T) {
	s, root := newTestStore(t)
	mustSwap(t, s, nil, testPin(1))
	dir := filepath.Join(root, "FreeAir")
	for path, want := range map[string]os.FileMode{
		dir: os.ModeDir | 0o700, s.pins.path: 0o600, s.pins.lock: 0o600, s.identityLock: 0o600,
	} {
		if info, err := os.Lstat(path); err != nil || info.Mode() != want {
			t.Errorf("%s has mode %v, want %v (%v)", path, info.Mode(), want, err)
		}
	}
}

func TestUnsafeStorageIsRejected(t *testing.T) {
	t.Run("shared directory", func(t *testing.T) {
		_, root := newTestStore(t)
		if err := os.Chmod(filepath.Join(root, "FreeAir"), 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := openTestStore(root); err == nil {
			t.Fatal("accepted a directory that others can read")
		}
	})
	t.Run("linked directory", func(t *testing.T) {
		root := t.TempDir()
		if err := os.Symlink(t.TempDir(), filepath.Join(root, "FreeAir")); err != nil {
			t.Fatal(err)
		}
		if _, err := openTestStore(root); err == nil {
			t.Fatal("accepted a symbolic link")
		}
	})
	t.Run("pin file", func(t *testing.T) {
		s, _ := newTestStore(t)
		mustSwap(t, s, nil, testPin(1))
		for _, mode := range []os.FileMode{0o644, 0o000} { // Shared, then unreadable.
			if err := os.Chmod(s.pins.path, mode); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Pins().Load(); err == nil || errors.Is(err, transport.ErrNotFound) {
				t.Fatalf("load with mode %04o: %v", mode, err)
			}
		}
	})
}
