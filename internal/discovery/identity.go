package discovery

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const identityFile = "device-id"

// DeviceID returns a persistent, synthetic per-user identifier. It never
// reads a physical network adapter address.
func DeviceID() (string, error) {
	configDir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("locate user configuration directory: %w", err)
	}
	return deviceID(configDir)
}

func deviceID(configDir string) (string, error) {
	dir := filepath.Join(configDir, "FreeAir")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", fmt.Errorf("create identity directory: %w", err)
	}
	path := filepath.Join(dir, identityFile)
	if existing, err := readIdentity(path); err == nil {
		return existing, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}

	var mac [6]byte
	if _, err := rand.Read(mac[:]); err != nil {
		return "", fmt.Errorf("generate device ID: %w", err)
	}
	mac[0] = mac[0]&0xfe | 0x02 // locally administered, unicast
	candidate := strings.ToUpper(hex.EncodeToString(mac[:]))
	file, err := os.CreateTemp(dir, ".device-id-*")
	if err != nil {
		return "", fmt.Errorf("create temporary device ID: %w", err)
	}
	tempPath := file.Name()
	defer os.Remove(tempPath)
	if err := file.Chmod(0600); err != nil {
		file.Close()
		return "", fmt.Errorf("secure temporary device ID: %w", err)
	}
	if _, err := file.WriteString(candidate + "\n"); err != nil {
		file.Close()
		return "", fmt.Errorf("write device ID: %w", err)
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return "", fmt.Errorf("sync device ID: %w", err)
	}
	if err := file.Close(); err != nil {
		return "", fmt.Errorf("close device ID: %w", err)
	}
	// Linking publishes the complete file atomically without replacing another
	// process's identity if two first launches race.
	if err := os.Link(tempPath, path); err != nil {
		if errors.Is(err, os.ErrExist) {
			return readIdentity(path)
		}
		return "", fmt.Errorf("persist device ID: %w", err)
	}
	return candidate, nil
}

func readIdentity(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read device ID: %w", err)
	}
	id := strings.TrimSpace(string(data))
	if !validDeviceID(id) {
		return "", fmt.Errorf("stored device ID is invalid")
	}
	return strings.ToUpper(id), nil
}
