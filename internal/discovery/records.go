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

const (
	airPlayType = "_airplay._tcp"
)

// Records constructs the experimental AirPlay advertisement.
func Records(name, id, pi, psi string, port uint16) ([]Service, error) {
	if err := validateName(name); err != nil {
		return nil, err
	}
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
	// Bit 7 advertises mirroring for interoperability experiments. The fields
	// are intentionally minimal pending validation with native macOS discovery.
	id = strings.ToUpper(id)
	airplayTXT := map[string]string{
		"deviceid": colonDeviceID(id),
		"pi":       pi,
		"psi":      psi,
		"features": airPlayFeatures,
		"model":    "FreeAir1,1",
		"srcvers":  "1.0",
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
