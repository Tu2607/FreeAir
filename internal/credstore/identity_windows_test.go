package credstore

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"

	"freeair/internal/transport"
)

const identityFiles = "host-identity.json host-identity.lock host-peer.lock"

func prepareProcess() error { return nil }

func setupIdentity(*testing.T, string) {}

func testIdentityStore(root string, role Role) transport.IdentityStore {
	return &dpapiStore{path: filepath.Join(root, "FreeAir", string(role)+"-identity.json")}
}

func identityPath(root string) string {
	return filepath.Join(root, "FreeAir", "host-identity.json")
}

// blockIdentity blocks the temporary file with a directory that is not empty.
func blockIdentity(t *testing.T, root string) (restore func()) {
	t.Helper()
	tmp := identityPath(root) + ".tmp"
	if err := os.MkdirAll(filepath.Join(tmp, "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	return func() {
		t.Helper()
		if err := os.RemoveAll(tmp); err != nil {
			t.Fatal(err)
		}
	}
}

func writeRawIdentity(t *testing.T, root string, data []byte) {
	t.Helper()
	if err := os.WriteFile(identityPath(root), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func checkIdentityItem(*testing.T, string) {}

func TestDPAPIRejectsChangedData(t *testing.T) {
	secret := []byte("not a real key")
	protected, err := protect(secret)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := unprotect(protected); err != nil || string(got) != string(secret) {
		t.Fatalf("round trip %q: %v", got, err)
	}
	protected[len(protected)-1] ^= 1
	for _, data := range [][]byte{protected, protected[:len(protected)/2], nil} {
		if _, err := unprotect(data); err == nil {
			t.Fatalf("decrypted %d damaged bytes", len(data))
		}
	}
}

// The DACL is checked as text too, independently of checkAccess.
func TestStorageACLs(t *testing.T) {
	s, root := newTestStore(t)
	if _, err := s.OpenDevice("test"); err != nil {
		t.Fatal(err)
	}
	mustSwap(t, s, nil, testPin(1))
	mustSwap(t, s, testPin(1), testPin(2)) // Replacement keeps the ACL.
	dir := filepath.Join(root, "FreeAir")
	for _, path := range []string{dir, s.pins.path, s.pins.lock, s.identityLock, identityPath(root)} {
		if err := checkAccess(path, path == dir); err != nil {
			t.Error(err)
		}
		sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
		if err != nil {
			t.Fatal(err)
		}
		acl := sd.String()
		if strings.Count(acl, "(A;") != 2 || strings.Count(acl, "(") != 2 || strings.Count(acl, ";FA;") != 2 || !strings.Contains(acl, ";;;SY)") {
			t.Errorf("%s has ACL %s", path, acl)
		}
		if path == dir && !strings.HasPrefix(acl, "D:P") {
			t.Errorf("%s inherits access: %s", path, acl)
		}
	}
}

func TestUnsafeStorageIsRejected(t *testing.T) {
	grantEveryone := func(t *testing.T, path string) {
		t.Helper()
		if out, err := exec.Command("icacls", path, "/grant", "*S-1-1-0:R").CombinedOutput(); err != nil {
			t.Fatalf("icacls: %v\n%s", err, out)
		}
	}
	t.Run("inherited directory", func(t *testing.T) {
		root := t.TempDir()
		if err := os.Mkdir(filepath.Join(root, "FreeAir"), 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := openTestStore(root); err == nil {
			t.Fatal("accepted a directory with inherited access")
		}
	})
	t.Run("shared directory", func(t *testing.T) {
		_, root := newTestStore(t)
		grantEveryone(t, filepath.Join(root, "FreeAir"))
		if _, err := openTestStore(root); err == nil {
			t.Fatal("accepted a directory that others can read")
		}
	})
	t.Run("shared files", func(t *testing.T) {
		s, root := newTestStore(t)
		if _, err := s.OpenDevice("test"); err != nil {
			t.Fatal(err)
		}
		mustSwap(t, s, nil, testPin(1))
		grantEveryone(t, s.pins.path)
		if _, err := s.Pins().Load(); err == nil || errors.Is(err, transport.ErrNotFound) {
			t.Fatalf("load a shared pin: %v", err)
		}
		grantEveryone(t, identityPath(root))
		if _, err := s.identity.Load(); err == nil || errors.Is(err, transport.ErrNotFound) {
			t.Fatalf("load a shared identity: %v", err)
		}
	})
}
