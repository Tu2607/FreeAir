//go:build darwin || windows

package credstore

import (
	"bufio"
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"freeair/internal/transport"
)

const (
	childEnv = "FREEAIR_CREDSTORE_CHILD"
	rootEnv  = "FREEAIR_CREDSTORE_ROOT"

	pinUpdates = 10 // per writer
)

// TestMain also runs the helper processes started by startChild.
func TestMain(m *testing.M) {
	if err := prepareProcess(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	children := map[string]func(*Store) error{"identity": childIdentity, "count": childCount, "churn": childChurn}
	run, ok := children[os.Getenv(childEnv)]
	if !ok {
		os.Exit(m.Run())
	}
	store, err := openTestStore(os.Getenv(rootEnv))
	if err == nil {
		err = run(store)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// openTestStore keeps every record under root, including the macOS keychain.
func openTestStore(root string) (*Store, error) {
	return newStore(filepath.Join(root, "FreeAir"), Host, testIdentityStore(root, Host))
}

func newTestStore(t *testing.T) (*Store, string) {
	t.Helper()
	root := t.TempDir()
	setupIdentity(t, root)
	store, err := openTestStore(root)
	if err != nil {
		t.Fatal(err)
	}
	return store, root
}

type child struct {
	cmd *exec.Cmd
	out *bufio.Reader
}

// startChild re-executes the test binary and waits until the child is ready.
func startChild(t *testing.T, root, mode string) *child {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), os.Args[0])
	cmd.Env = append(os.Environ(), childEnv+"="+mode, rootEnv+"="+root)
	cmd.Stderr = os.Stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	c := &child{cmd, bufio.NewReader(out)}
	if line := c.line(t); line != "ready" {
		t.Fatalf("child said %q", line)
	}
	return c
}

func (c *child) line(t *testing.T) string {
	t.Helper()
	line, err := c.out.ReadString('\n')
	if err != nil {
		t.Fatalf("read child output: %v", err)
	}
	return strings.TrimSpace(line)
}

func (c *child) wait(t *testing.T) {
	t.Helper()
	if err := c.cmd.Wait(); err != nil {
		t.Fatalf("child failed: %v", err)
	}
}

func testPin(n uint64) []byte {
	pin := bytes.Repeat([]byte{0xa5}, ed25519.PublicKeySize)
	binary.BigEndian.PutUint64(pin, n)
	return pin
}

func mustSwap(t *testing.T, s *Store, expected, next []byte) {
	t.Helper()
	if err := s.Pins().CompareAndSwap(expected, next); err != nil {
		t.Fatal(err)
	}
}

func fileNames(t *testing.T, dir string) string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return strings.Join(names, " ")
}

func TestPinCompareAndSwap(t *testing.T) {
	s, root := newTestStore(t)
	before := fileNames(t, filepath.Join(root, "FreeAir"))
	if _, err := s.Pins().Load(); !errors.Is(err, transport.ErrNotFound) {
		t.Fatalf("load without a pin: %v", err)
	}
	if after := fileNames(t, filepath.Join(root, "FreeAir")); after != before {
		t.Fatalf("load changed files from %q to %q", before, after)
	}
	a, b := testPin(1), testPin(2)
	mustSwap(t, s, nil, a)
	for _, expected := range [][]byte{nil, b} {
		if err := s.Pins().CompareAndSwap(expected, b); !errors.Is(err, errPinChanged) {
			t.Fatalf("swap with wrong expected value: %v", err)
		}
	}
	if err := s.Pins().CompareAndSwap(a, b[:31]); err == nil {
		t.Fatal("stored a short key")
	}
	mustSwap(t, s, a, b)

	// A new store sees the pin, as after a restart.
	again, err := openTestStore(root)
	if err != nil {
		t.Fatal(err)
	}
	if pin, err := again.Pins().Load(); err != nil || !bytes.Equal(pin, b) {
		t.Fatalf("reloaded pin %x: %v", pin, err)
	}
	mustSwap(t, again, b, nil)
	if _, err := s.Pins().Load(); !errors.Is(err, transport.ErrNotFound) {
		t.Fatalf("load after removal: %v", err)
	}
	if after := fileNames(t, filepath.Join(root, "FreeAir")); after != before {
		t.Fatalf("removal left files %q, want %q", after, before)
	}
}

func TestCorruptPinFailsClosed(t *testing.T) {
	for _, size := range []int{0, 31, 33} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			s, _ := newTestStore(t)
			corrupt := bytes.Repeat([]byte{7}, size)
			if err := os.WriteFile(s.pins.path, corrupt, 0o600); err != nil {
				t.Fatal(err)
			}
			_, loadErr := s.Pins().Load()
			_, forgetErr := s.Forget()
			_, openErr := s.OpenDevice("test")
			for name, err := range map[string]error{
				"load": loadErr, "forget": forgetErr, "open": openErr,
				"swap": s.Pins().CompareAndSwap(nil, testPin(1)),
			} {
				if err == nil || errors.Is(err, transport.ErrNotFound) || !strings.Contains(err.Error(), s.pins.path) {
					t.Errorf("%s: error %v does not name the file", name, err)
				}
			}
			if data, err := os.ReadFile(s.pins.path); err != nil || !bytes.Equal(data, corrupt) {
				t.Fatalf("corrupt pin was changed: %v", err)
			}
		})
	}
}

func TestFailedPinWriteKeepsPrevious(t *testing.T) {
	s, _ := newTestStore(t)
	mustSwap(t, s, nil, testPin(1))
	// A directory that is not empty blocks the temporary file.
	if err := os.MkdirAll(filepath.Join(s.pins.path+".tmp", "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := s.Pins().CompareAndSwap(testPin(1), testPin(2)); err == nil {
		t.Fatal("blocked write reported success")
	}
	if pin, err := s.Pins().Load(); err != nil || !bytes.Equal(pin, testPin(1)) {
		t.Fatalf("pin after failed write %x: %v", pin, err)
	}
}

func TestMissingLockFailsClosed(t *testing.T) {
	s, _ := newTestStore(t)
	mustSwap(t, s, nil, testPin(1))
	for _, path := range []string{s.pins.lock, s.identityLock} {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Pins().Load(); err == nil || errors.Is(err, transport.ErrNotFound) {
		t.Fatalf("load without its lock file: %v", err)
	}
	if _, err := s.OpenDevice("test"); err == nil {
		t.Fatal("opened the identity without its lock file")
	}
	if _, err := os.Stat(s.pins.lock); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("load recreated the lock file: %v", err)
	}
}

// countUp increments the number in the pin, retrying when another writer wins.
func countUp(s *Store) error {
	for done := 0; done < pinUpdates; {
		current, err := s.Pins().Load()
		var n uint64
		if err == nil {
			n = binary.BigEndian.Uint64(current)
		} else if !errors.Is(err, transport.ErrNotFound) {
			return err
		}
		err = s.Pins().CompareAndSwap(current, testPin(n+1))
		if err == nil {
			done++
		} else if !errors.Is(err, errPinChanged) {
			return err
		}
	}
	return nil
}

func childCount(s *Store) error {
	fmt.Println("ready")
	return countUp(s)
}

// Every successful swap adds one, so a lost update shows up in the total.
func TestConcurrentPinUpdates(t *testing.T) {
	s, root := newTestStore(t)
	const processes, goroutines = 3, 3
	var children []*child
	// Hold the lock until every child is ready so that they compete.
	err := withLock(s.pins.lock, true, func() error {
		for range processes {
			children = append(children, startChild(t, root, "count"))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range goroutines {
		wg.Go(func() {
			if err := countUp(s); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	for _, c := range children {
		c.wait(t)
	}
	want := testPin((processes + goroutines) * pinUpdates)
	if pin, err := s.Pins().Load(); err != nil || !bytes.Equal(pin, want) {
		t.Fatalf("final pin %x, want %x: %v", pin, want, err)
	}
}

// childChurn replaces the pin until it is killed.
func childChurn(s *Store) error {
	fmt.Println("ready")
	for {
		for _, swap := range [][2][]byte{{testPin(1), testPin(2)}, {testPin(2), testPin(1)}} {
			if err := s.Pins().CompareAndSwap(swap[0], swap[1]); err != nil {
				return err
			}
		}
	}
}

func TestKilledWriterLeavesUsablePin(t *testing.T) {
	s, root := newTestStore(t)
	mustSwap(t, s, nil, testPin(1))
	c := startChild(t, root, "churn")
	var pin []byte
	for i := 0; i < 50 || bytes.Equal(pin, testPin(1)); i++ { // Stop only once a replacement was seen.
		var err error
		if pin, err = s.Pins().Load(); err != nil {
			t.Fatalf("load during replacement: %v", err)
		}
	}
	if err := c.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	c.cmd.Wait()
	// Simulate the worst leftover, a partly written temporary file.
	if err := os.WriteFile(s.pins.path+".tmp", []byte("partial"), 0o600); err != nil {
		t.Fatal(err)
	}
	pin, err := s.Pins().Load()
	if err != nil || !bytes.Equal(pin, testPin(1)) && !bytes.Equal(pin, testPin(2)) {
		t.Fatalf("pin after kill %x: %v", pin, err)
	}
	mustSwap(t, s, pin, testPin(3))
}

func TestForgetKeepsIdentity(t *testing.T) {
	s, _ := newTestStore(t)
	if _, err := s.OpenDevice("test"); err != nil {
		t.Fatal(err)
	}
	before := mustLoadIdentity(t, s)
	mustSwap(t, s, nil, testPin(1))
	if removed, err := s.Forget(); !removed || err != nil {
		t.Fatalf("forget a pin: %v, %v", removed, err)
	}
	if removed, err := s.Forget(); removed || err != nil {
		t.Fatalf("forget nothing: %v, %v", removed, err)
	}
	sameIdentity(t, mustLoadIdentity(t, s), before)
}

func TestOpen(t *testing.T) {
	if _, err := Open("../host"); err == nil {
		t.Fatal("accepted an unknown role")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("AppData", home)
	for _, role := range []Role{Host, Client} {
		s, err := Open(role)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(s.pins.path, home) || filepath.Base(s.pins.path) != string(role)+"-peer.pin" {
			t.Fatalf("pin path %s", s.pins.path)
		}
		if removed, err := s.Forget(); removed || err != nil {
			t.Fatalf("forget with nothing paired: %v, %v", removed, err)
		}
	}
}

func mustLoadIdentity(t *testing.T, s *Store) transport.IdentityRecord {
	t.Helper()
	record, err := s.identity.Load()
	if err != nil {
		t.Fatal(err)
	}
	return record
}

func sameIdentity(t *testing.T, got, want transport.IdentityRecord) {
	t.Helper()
	if !got.PrivateKey.Equal(want.PrivateKey) || !bytes.Equal(got.CertificateDER, want.CertificateDER) {
		t.Fatal("stored identity changed")
	}
}

func TestIdentityPersistsAndRenews(t *testing.T) {
	s, root := newTestStore(t)
	if _, err := s.identity.Load(); !errors.Is(err, transport.ErrNotFound) {
		t.Fatalf("load an absent identity: %v", err)
	}
	s.now = func() time.Time { return time.Now().Add(-340 * 24 * time.Hour) }
	if _, err := s.OpenDevice("test"); err != nil {
		t.Fatal(err)
	}
	old := mustLoadIdentity(t, s)
	checkIdentityFiles(t, root, old.PrivateKey)

	// A restart within the validity period changes nothing.
	again, err := openTestStore(root)
	if err != nil {
		t.Fatal(err)
	}
	again.now = s.now
	if _, err := again.OpenDevice("test"); err != nil {
		t.Fatal(err)
	}
	sameIdentity(t, mustLoadIdentity(t, again), old)

	// Today the certificate has 25 days left, so it is renewed with the same key.
	again.now = nil
	if _, err := again.OpenDevice("test"); err != nil {
		t.Fatal(err)
	}
	renewed := mustLoadIdentity(t, again)
	if !renewed.PrivateKey.Equal(old.PrivateKey) || bytes.Equal(renewed.CertificateDER, old.CertificateDER) {
		t.Fatal("renewal must keep the key and replace the certificate")
	}
	checkIdentityFiles(t, root, old.PrivateKey)

	restore := blockIdentity(t, root)
	if err := again.identity.Save(old); err == nil {
		t.Fatal("blocked renewal reported success")
	}
	restore()
	sameIdentity(t, mustLoadIdentity(t, again), renewed)
}

// checkIdentityFiles searches everything on disk for the private key.
func checkIdentityFiles(t *testing.T, root string, key ed25519.PrivateKey) {
	t.Helper()
	encoded := base64.StdEncoding.EncodeToString(key[:30])
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		if bytes.Contains(data, key.Seed()) || bytes.Contains(data, []byte(encoded)) {
			t.Errorf("%s contains the private key", path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := fileNames(t, filepath.Join(root, "FreeAir")); got != identityFiles {
		t.Fatalf("storage directory has %q, want %q", got, identityFiles)
	}
	checkIdentityItem(t, root)
}

func TestCorruptIdentityIsNeverReplaced(t *testing.T) {
	s, root := newTestStore(t)
	if _, err := s.OpenDevice("test"); err != nil {
		t.Fatal(err)
	}
	good := mustLoadIdentity(t, s)
	_, otherKey, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	mismatched := transport.IdentityRecord{PrivateKey: otherKey, CertificateDER: good.CertificateDER}
	if err := s.identity.Save(mismatched); err != nil {
		t.Fatal(err)
	}
	if _, err := s.OpenDevice("test"); err == nil {
		t.Fatal("accepted a key that does not match its certificate")
	}
	sameIdentity(t, mustLoadIdentity(t, s), mismatched)

	writeRawIdentity(t, root, []byte("damaged"))
	for range 2 { // A replacement would make the second attempt succeed.
		if _, err := s.OpenDevice("test"); err == nil {
			t.Fatal("accepted a damaged identity")
		}
	}
	if _, err := s.identity.Load(); err == nil || errors.Is(err, transport.ErrNotFound) {
		t.Fatalf("load a damaged identity: %v", err)
	}
}

type failingIdentity struct{ transport.IdentityStore }

func (failingIdentity) Load() (transport.IdentityRecord, error) {
	return transport.IdentityRecord{}, errors.New("no access")
}

func TestFailedInitializationReleasesLock(t *testing.T) {
	s, _ := newTestStore(t)
	working := s.identity
	s.identity = failingIdentity{working}
	if _, err := s.OpenDevice("test"); err == nil {
		t.Fatal("opened a device without its identity")
	}
	s.identity = working
	done := make(chan error, 1)
	go func() {
		_, err := s.OpenDevice("test")
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("failed initialization kept the lock")
	}
}

type countingIdentity struct {
	transport.IdentityStore
	saves int
}

func (c *countingIdentity) Save(record transport.IdentityRecord) error {
	c.saves++
	return c.IdentityStore.Save(record)
}

func childIdentity(s *Store) error {
	counter := &countingIdentity{IdentityStore: s.identity}
	s.identity = counter
	fmt.Println("ready")
	if _, err := s.OpenDevice("test"); err != nil {
		return err
	}
	record, err := s.identity.Load()
	if err != nil {
		return err
	}
	fmt.Printf("%x %d\n", record.PrivateKey.Public(), counter.saves)
	return nil
}

// Two processes start together, first with no identity and then with one that
// is due for renewal. Exactly one of them may write each time.
func TestProcessesShareOneIdentity(t *testing.T) {
	race := func(t *testing.T, s *Store, root string) string {
		t.Helper()
		var children []*child
		err := withLock(s.identityLock, true, func() error {
			for range 2 {
				children = append(children, startChild(t, root, "identity"))
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		var keys [2]string
		total := 0
		for i, c := range children {
			var saves int
			if _, err := fmt.Sscan(c.line(t), &keys[i], &saves); err != nil {
				t.Fatal(err)
			}
			total += saves
			c.wait(t)
		}
		if keys[0] != keys[1] || total != 1 {
			t.Fatalf("keys %v after %d saves, want one key and one save", keys, total)
		}
		if stored := fmt.Sprintf("%x", mustLoadIdentity(t, s).PrivateKey.Public()); stored != keys[0] {
			t.Fatalf("restart loads %s, want %s", stored, keys[0])
		}
		return keys[0]
	}
	t.Run("create", func(t *testing.T) {
		s, root := newTestStore(t)
		race(t, s, root)
	})
	t.Run("renew", func(t *testing.T) {
		s, root := newTestStore(t)
		s.now = func() time.Time { return time.Now().Add(-340 * 24 * time.Hour) }
		if _, err := s.OpenDevice("test"); err != nil {
			t.Fatal(err)
		}
		want := fmt.Sprintf("%x", mustLoadIdentity(t, s).PrivateKey.Public())
		if got := race(t, s, root); got != want {
			t.Fatalf("renewal changed the key from %s to %s", want, got)
		}
	})
}
