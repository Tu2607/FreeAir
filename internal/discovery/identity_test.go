package discovery

import (
	"os"
	"path/filepath"
	"regexp"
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
