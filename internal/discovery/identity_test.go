package discovery

import (
	"crypto/ed25519"
	"encoding/hex"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
)

func TestDeviceIDPersistsSyntheticID(t *testing.T) {
	configDir := t.TempDir()
	id1, err := deviceID(configDir)
	if err != nil {
		t.Fatal(err)
	}
	id2, err := deviceID(configDir)
	if err != nil {
		t.Fatal(err)
	}
	if id1 != id2 {
		t.Fatalf("IDs differ across calls: %q and %q", id1, id2)
	}
	if !regexp.MustCompile(`^[0-9A-F]{12}$`).MatchString(id1) {
		t.Fatalf("ID %q is not 12 uppercase hex characters", id1)
	}
	first, err := hexNibble(id1[:2])
	if err != nil {
		t.Fatal(err)
	}
	if first&0x03 != 0x02 {
		t.Fatalf("first octet %#02x is not locally administered unicast", first)
	}
	path := filepath.Join(configDir, "FreeAir", identityFile)
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("ID was not persisted: %v", err)
	}
}

func TestDeviceIDRejectsCorruptStoredID(t *testing.T) {
	configDir := t.TempDir()
	dir := filepath.Join(configDir, "FreeAir")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, identityFile), []byte("physical-mac\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := deviceID(configDir); err == nil {
		t.Fatal("corrupt stored ID unexpectedly succeeded")
	}
}

func hexNibble(pair string) (byte, error) {
	var value byte
	for _, c := range pair {
		value <<= 4
		switch {
		case c >= '0' && c <= '9':
			value |= byte(c - '0')
		case c >= 'A' && c <= 'F':
			value |= byte(c-'A') + 10
		default:
			return 0, os.ErrInvalid
		}
	}
	return value, nil
}

func TestPairingIDPersistsAndPreservesDeviceID(t *testing.T) {
	configDir := t.TempDir()
	device, err := deviceID(configDir)
	if err != nil {
		t.Fatal(err)
	}
	id, err := pairingID(configDir)
	if err != nil {
		t.Fatal(err)
	}
	if !validPairingID(id) {
		t.Fatalf("Pairing ID %q is not lowercase UUIDv4", id)
	}
	if id[14] != '4' {
		t.Fatalf("version nibble is %q", id[14])
	}
	if got := id[19]; !strings.ContainsRune("89ab", rune(got)) {
		t.Fatalf("invalid variant nibble %q", got)
	}
	if again, err := pairingID(configDir); err != nil || again != id {
		t.Fatalf("pairing ID did not persist: %q, %v", again, err)
	}
	if got, err := deviceID(configDir); err != nil || got != device {
		t.Fatalf("device ID changed: %q, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(configDir, "FreeAir", pairingFile)); err != nil {
		t.Fatalf("pairing ID was not persisted: %v", err)
	}
}

func TestPairingIDConcurrentCreation(t *testing.T) {
	configDir := t.TempDir()
	const workers = 32
	ids := make(chan string, workers)
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			id, err := pairingID(configDir)
			if err != nil {
				errs <- err
				return
			}
			ids <- id
		}()
	}
	wg.Wait()
	close(ids)
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	var first string
	for id := range ids {
		if first == "" {
			first = id
		}
		if id != first {
			t.Fatalf("concurrent calls returned different IDs: %q and %q", first, id)
		}
	}
	if first == "" || !validPairingID(first) {
		t.Fatalf("invalid result %q", first)
	}
}

func TestPairingIDRejectsMalformedAndPreservesFile(t *testing.T) {
	configDir := t.TempDir()
	path := filepath.Join(configDir, "FreeAir", pairingFile)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	bad := []byte("550E8400-E29B-41D4-A716-446655440000\n")
	if err := os.WriteFile(path, bad, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := pairingID(configDir); err == nil {
		t.Fatal("malformed stored pairing ID unexpectedly succeeded")
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(bad) {
		t.Fatalf("malformed file changed: %q", got)
	}
}

func TestValidPairingID(t *testing.T) {
	if !validPairingID("550e8400-e29b-41d4-a716-446655440000") {
		t.Fatal("valid UUIDv4 rejected")
	}
	for _, id := range []string{
		"550E8400-E29B-41D4-A716-446655440000",
		"550e8400-e29b-11d4-a716-446655440000", // wrong version
		"550e8400-e29b-41d4-c716-446655440000", // wrong variant
		"550e8400e29b-41d4-a716-446655440000",
		"550e8400-e29b-41d4-a716-446655440000X",
	} {
		if validPairingID(id) {
			t.Errorf("invalid UUID accepted: %q", id)
		}
	}
}

func TestPairingIDLineEndings(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "FreeAir", pairingFile)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	for _, ending := range []string{"", "\n", "\r\n", "\r", " ", "\n\n"} {
		if err := os.WriteFile(path, []byte(testPairingID+ending), 0600); err != nil {
			t.Fatal(err)
		}
		got, err := pairingID(dir)
		valid := ending == "" || ending == "\n" || ending == "\r\n"
		if (err == nil) != valid || valid && got != testPairingID {
			t.Errorf("ending %q: %v", ending, err)
		}
	}
}

func TestSystemPairingIDPersistsAndPreservesOtherIdentities(t *testing.T) {
	configDir := t.TempDir()
	device, err := deviceID(configDir)
	if err != nil {
		t.Fatal(err)
	}
	pairing, err := pairingID(configDir)
	if err != nil {
		t.Fatal(err)
	}
	system, err := systemPairingID(configDir)
	if err != nil {
		t.Fatal(err)
	}
	if !validPairingID(system) || system == pairing {
		t.Fatalf("system pairing ID is invalid or not independent from pi: %q", system)
	}
	if got, err := systemPairingID(configDir); err != nil || got != system {
		t.Fatalf("system pairing ID did not persist: %q, %v", got, err)
	}
	if got, err := deviceID(configDir); err != nil || got != device {
		t.Fatalf("device ID changed: %q, %v", got, err)
	}
	if got, err := pairingID(configDir); err != nil || got != pairing {
		t.Fatalf("pairing ID changed: %q, %v", got, err)
	}
}

func TestSystemPairingIDConcurrentCreation(t *testing.T) {
	configDir := t.TempDir()
	const workers = 32
	ids := make(chan string, workers)
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			id, err := systemPairingID(configDir)
			if err != nil {
				errs <- err
				return
			}
			ids <- id
		}()
	}
	wg.Wait()
	close(ids)
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	var first string
	for id := range ids {
		if first == "" {
			first = id
		}
		if id != first {
			t.Fatalf("concurrent calls returned different system pairing IDs: %q and %q", first, id)
		}
	}
	if first == "" || !validPairingID(first) {
		t.Fatalf("invalid result %q", first)
	}
}

func TestSystemPairingIDRejectsMalformedStoredID(t *testing.T) {
	configDir := t.TempDir()
	path := filepath.Join(configDir, "FreeAir", systemPairingFile)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	bad := []byte("550E8400-E29B-41D4-A716-446655440000\n")
	if err := os.WriteFile(path, bad, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := systemPairingID(configDir); err == nil {
		t.Fatal("malformed system pairing ID unexpectedly succeeded")
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(bad) {
		t.Fatalf("malformed file changed: %q", got)
	}
}

func TestSystemPairingIDReportsStorageErrors(t *testing.T) {
	configDir := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(configDir, []byte("occupied"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := systemPairingID(configDir); err == nil {
		t.Fatal("storage error unexpectedly succeeded")
	}
	got, err := os.ReadFile(configDir)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "occupied" {
		t.Fatalf("existing file changed: %q", got)
	}
}

func TestIdentityRejectsMalformedStoredValues(t *testing.T) {
	for _, tc := range []struct{ file, value string }{
		{groupIDFile, "not-a-uuid\n"},
		{receiverKeyFile, "not-a-key\n"},
		{receiverKeyFile, "00\n"},
	} {
		root := t.TempDir()
		dir := filepath.Join(root, "FreeAir")
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, tc.file), []byte(tc.value), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := loadIdentity(root); err == nil {
			t.Errorf("accepted malformed stored %s", tc.file)
		}
	}
}

func TestIdentityPersistenceAndValidation(t *testing.T) {
	root := t.TempDir()
	first, err := loadIdentity(root)
	if err != nil {
		t.Fatal(err)
	}
	second, err := loadIdentity(root)
	if err != nil || first.PublicKey != second.PublicKey || !first.ReceiverKey.Equal(second.ReceiverKey) || first.DeviceID != second.DeviceID || first.GroupID != second.GroupID {
		t.Fatalf("identity did not persist: %#v %#v %v", first, second, err)
	}
	if !validDiscoveryPublicKey(first.PublicKey) || len(first.ReceiverKey) != ed25519.PrivateKeySize {
		t.Fatal("generated receiver key invalid")
	}
	if hex.EncodeToString(first.ReceiverKey.Public().(ed25519.PublicKey)) != first.PublicKey {
		t.Fatal("advertised key does not match the receiver key")
	}
}
