package discovery

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	identityFile      = "device-id"
	pairingFile       = "pairing-id"
	systemPairingFile = "system-pairing-id"
	groupIDFile       = "group-id"
	// receiverKeyFile holds the hex-encoded, DPAPI-protected Ed25519 seed.
	// It replaced discovery-public-key, which had no private key.
	receiverKeyFile = "receiver-key"
)

// Identity holds the public identifiers advertised by this receiver.
type Identity struct {
	DeviceID        string
	PairingID       string
	SystemPairingID string
	GroupID         string
	PublicKey       string             // hex Ed25519 public key advertised as pk
	ReceiverKey     ed25519.PrivateKey // signs pairing messages; never logged
}

// LoadIdentity loads or creates the current user's discovery identifiers.
func LoadIdentity() (Identity, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return Identity{}, fmt.Errorf("locate user configuration directory: %w", err)
	}
	return loadIdentity(dir)
}

func loadIdentity(configDir string) (Identity, error) {
	id, err := deviceID(configDir)
	if err != nil {
		return Identity{}, err
	}
	pi, err := pairingID(configDir)
	if err != nil {
		return Identity{}, err
	}
	psi, err := systemPairingID(configDir)
	if err != nil {
		return Identity{}, err
	}
	gid, err := persistentIdentity(configDir, groupIDFile, "group ID", newPairingID, validPairingID)
	if err != nil {
		return Identity{}, err
	}
	stored, err := persistentIdentity(configDir, receiverKeyFile, "receiver key", newReceiverKey, func(v string) bool { return receiverKey(v) != nil })
	if err != nil {
		return Identity{}, err
	}
	key := receiverKey(stored)
	return Identity{DeviceID: id, PairingID: pi, SystemPairingID: psi, GroupID: gid, PublicKey: hex.EncodeToString(key.Public().(ed25519.PublicKey)), ReceiverKey: key}, nil
}

func newReceiverKey() (string, error) {
	seed := make([]byte, ed25519.SeedSize)
	if _, err := rand.Read(seed); err != nil {
		return "", err
	}
	blob, err := protect(seed)
	clear(seed)
	if err != nil {
		return "", fmt.Errorf("protect receiver key: %w", err)
	}
	return hex.EncodeToString(blob), nil
}

// receiverKey decodes and unprotects a stored key, or returns nil.
func receiverKey(stored string) ed25519.PrivateKey {
	blob, err := hex.DecodeString(stored)
	if err != nil || len(blob) == 0 || len(blob) > 4096 {
		return nil
	}
	seed, err := unprotect(blob)
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil
	}
	defer clear(seed)
	return ed25519.NewKeyFromSeed(seed)
}

func validDiscoveryPublicKey(value string) bool {
	if len(value) != ed25519.PublicKeySize*2 || strings.ToLower(value) != value {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func deviceID(configDir string) (string, error) {
	return persistentIdentity(configDir, identityFile, "device ID", newDeviceID, validDeviceID)
}

func pairingID(configDir string) (string, error) {
	return persistentIdentity(configDir, pairingFile, "pairing ID", newPairingID, validPairingID)
}

func systemPairingID(configDir string) (string, error) {
	return persistentIdentity(configDir, systemPairingFile, "system pairing ID", newPairingID, validPairingID)
}

func persistentIdentity(configDir, filename, label string, generate func() (string, error), validate func(string) bool) (string, error) {
	dir := filepath.Join(configDir, "FreeAir")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", fmt.Errorf("create identity directory: %w", err)
	}
	path := filepath.Join(dir, filename)
	read := func() (string, error) { return readStoredIdentity(path, label, validate) }
	if existing, err := read(); err == nil {
		return existing, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}

	candidate, err := generate()
	if err != nil {
		return "", fmt.Errorf("generate %s: %w", label, err)
	}
	file, err := os.CreateTemp(dir, "."+filename+"-*")
	if err != nil {
		return "", fmt.Errorf("create temporary %s: %w", label, err)
	}
	tempPath := file.Name()
	defer os.Remove(tempPath)
	if err := file.Chmod(0600); err != nil {
		file.Close()
		return "", fmt.Errorf("secure temporary %s: %w", label, err)
	}
	if _, err := file.WriteString(candidate + "\n"); err != nil {
		file.Close()
		return "", fmt.Errorf("write %s: %w", label, err)
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return "", fmt.Errorf("sync %s: %w", label, err)
	}
	if err := file.Close(); err != nil {
		return "", fmt.Errorf("close %s: %w", label, err)
	}
	// Linking publishes the complete file atomically without replacing another
	// process's identity if two first launches race.
	if err := os.Link(tempPath, path); err != nil {
		if errors.Is(err, os.ErrExist) {
			return read()
		}
		return "", fmt.Errorf("persist %s: %w", label, err)
	}
	return candidate, nil
}

func readStoredIdentity(path, label string, validate func(string) bool) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read %s: %w", label, err)
	}
	id := string(data)
	if filepath.Base(path) == identityFile {
		id = strings.ToUpper(strings.TrimSpace(id))
	} else if line, ok := strings.CutSuffix(id, "\n"); ok {
		id = strings.TrimSuffix(line, "\r")
	}
	if !validate(id) {
		return "", fmt.Errorf("stored %s is invalid", label)
	}
	return id, nil
}

func newDeviceID() (string, error) {
	var mac [6]byte
	if _, err := rand.Read(mac[:]); err != nil {
		return "", err
	}
	mac[0] = mac[0]&0xfe | 0x02 // locally administered, unicast
	return strings.ToUpper(hex.EncodeToString(mac[:])), nil
}

func newPairingID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

func validPairingID(id string) bool {
	if len(id) != 36 || id[8] != '-' || id[13] != '-' || id[18] != '-' || id[23] != '-' || id[14] != '4' || (id[19] != '8' && id[19] != '9' && id[19] != 'a' && id[19] != 'b') {
		return false
	}
	for i, c := range id {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			continue
		}
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}
