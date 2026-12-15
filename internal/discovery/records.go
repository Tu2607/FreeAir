package discovery

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Service describes the DNS-SD data needed to advertise one service.
type Service struct {
	Instance string
	Type     string
	Port     uint16
	TXT      map[string]string
}

const airPlayType = "_airplay._tcp"

// Advertised capability values. Diagnostic builds may override them with
// -ldflags "-X freeair/internal/discovery.featuresTXT=... -X ...flagsTXT=...".
var (
	featuresTXT = "0x7F8AD0,0x38BCB46"
	flagsTXT    = "0x244"
)

// Records constructs the AirPlay discovery advertisement.
func Records(name string, identity Identity, port uint16) ([]Service, error) {
	if err := validateName(name); err != nil {
		return nil, err
	}
	id, pi, psi := identity.DeviceID, identity.PairingID, identity.SystemPairingID
	if !validDeviceID(id) {
		return nil, fmt.Errorf("invalid device ID: expected 12 hexadecimal characters")
	}
	if !validPairingID(pi) {
		return nil, fmt.Errorf("invalid pairing ID: expected a lowercase UUIDv4")
	}
	if !validPairingID(psi) {
		return nil, fmt.Errorf("invalid system pairing ID: expected a lowercase UUIDv4")
	}
	if psi == pi {
		return nil, fmt.Errorf("system pairing ID must differ from pairing ID")
	}
	if port == 0 {
		return nil, fmt.Errorf("port must be nonzero")
	}
	if !validPairingID(identity.GroupID) || identity.GroupID == pi || identity.GroupID == psi {
		return nil, fmt.Errorf("invalid or colliding group ID")
	}
	if !validDiscoveryPublicKey(identity.PublicKey) {
		return nil, fmt.Errorf("invalid discovery public key")
	}
	airplayTXT := map[string]string{
		"deviceid":  colonDeviceID(strings.ToUpper(id)),
		"pi":        pi,
		"psi":       psi,
		"gid":       identity.GroupID,
		"pk":        identity.PublicKey,
		"model":     "FreeAir1,1",
		"features":  featuresTXT,
		"flags":     flagsTXT,
		"srcvers":   "377.25.06",
		"protovers": "1.1",
		"acl":       "0",
		"gcgl":      "0",
		"rsf":       "0x3",
	}
	return []Service{{Instance: name, Type: airPlayType, Port: port, TXT: airplayTXT}}, nil
}

func colonDeviceID(id string) string {
	var out strings.Builder
	out.Grow(17)
	for i := 0; i < len(id); i += 2 {
		if i != 0 {
			out.WriteByte(':')
		}
		out.WriteString(id[i : i+2])
	}
	return out.String()
}

func validateName(name string) error {
	if name == "" || !utf8.ValidString(name) {
		return fmt.Errorf("name must be nonempty valid UTF-8")
	}
	if strings.TrimSpace(name) != name {
		return fmt.Errorf("name cannot start or end with whitespace")
	}
	if len(name) > 63 {
		return fmt.Errorf("name exceeds the 63-byte AirPlay instance limit")
	}
	for _, r := range name {
		if r == '.' || r == '\\' || unicode.IsControl(r) {
			return fmt.Errorf("name contains a disallowed character")
		}
	}
	return nil
}

func validDeviceID(id string) bool {
	if len(id) != 12 {
		return false
	}
	for _, c := range id {
		if !(c >= '0' && c <= '9' || c >= 'A' && c <= 'F' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}
