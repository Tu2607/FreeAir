//go:build freeair_001e || freeair_001f

package discovery

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
)

const (
	groupIDFile            = "group-id"
	discoveryPublicKeyFile = "discovery-public-key"
)

func LoadFullRecordIdentity() (FullRecordIdentity, error) {
	configDir, err := os.UserConfigDir()
	if err != nil {
		return FullRecordIdentity{}, fmt.Errorf("locate user configuration directory: %w", err)
	}
	return loadFullRecordIdentity(configDir)
}

func loadFullRecordIdentity(configDir string) (FullRecordIdentity, error) {
	gid, err := persistentIdentity(configDir, groupIDFile, "group ID", newPairingID, validPairingID)
	if err != nil {
		return FullRecordIdentity{}, err
	}
	key, err := persistentIdentity(configDir, discoveryPublicKeyFile, "discovery public key", newDiscoveryPublicKey, validDiscoveryPublicKey)
	if err != nil {
		return FullRecordIdentity{}, err
	}
	return FullRecordIdentity{GroupID: gid, PublicKey: key}, nil
}

func newDiscoveryPublicKey() (string, error) {
	publicKey, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(publicKey), nil
}

func validDiscoveryPublicKey(value string) bool {
	if len(value) != ed25519.PublicKeySize*2 || strings.ToLower(value) != value {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}
