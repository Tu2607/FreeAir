// Package settings saves the choices made in the desktop apps. It holds no keys
// or passwords.
package settings

import (
	"encoding/json"
	"errors"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
)

const (
	DefaultPort = 50000
	minPort     = 1024 // lower ports can need administrator rights
	maxPort     = 65535
)

var (
	errPort    = errors.New("The port must be a number from 1024 to 65535.")
	errAddress = errors.New("Enter the Mac's address on the local network, such as 192.168.1.50.")
)

// Bitrates are the choices of the PC app in Mbps, up to the most that the Mac app
// sends.
var Bitrates = []int{25, 50, 100}

// Settings are the saved choices. The Mac app uses only the address and port.
type Settings struct {
	Address      string `json:"address"` // empty until the first use
	Port         int    `json:"port"`
	BufferFrames int    `json:"buffer_frames"`
	BitrateMbps  int    `json:"bitrate_mbps"`
	Fullscreen   bool   `json:"fullscreen"`
}

// Defaults returns the settings of a first start.
func Defaults() Settings {
	return Settings{Port: DefaultPort, BufferFrames: 1, BitrateMbps: 100, Fullscreen: true}
}

// Load reads the settings. A missing or damaged file gives the defaults, and so
// does each value that is out of range.
func Load(path string) Settings {
	defaults := Defaults()
	data, err := os.ReadFile(path)
	if err != nil {
		return defaults
	}
	s := defaults
	if json.Unmarshal(data, &s) != nil {
		return defaults
	}
	if _, err := ParseAddress(s.Address); err != nil {
		s.Address = defaults.Address
	}
	if s.Port < minPort || s.Port > maxPort {
		s.Port = defaults.Port
	}
	if s.BufferFrames < 0 || s.BufferFrames > 2 {
		s.BufferFrames = defaults.BufferFrames
	}
	if !slices.Contains(Bitrates, s.BitrateMbps) {
		s.BitrateMbps = defaults.BitrateMbps
	}
	return s
}

// Save writes the settings. The directory must exist: credstore.Open creates it
// with the right permissions.
func Save(path string, s Settings) error {
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o600)
}

// ParsePort reads a port field. The error is a sentence for the user.
func ParsePort(text string) (uint16, error) {
	port, err := strconv.ParseUint(strings.TrimSpace(text), 10, 16)
	if err != nil || port < minPort {
		return 0, errPort
	}
	return uint16(port), nil
}

// ParseAddress reads an address field. It accepts the same private addresses as
// the transport. The error is a sentence for the user.
func ParseAddress(text string) (netip.Addr, error) {
	addr, err := netip.ParseAddr(strings.TrimSpace(text))
	if err != nil || !Private(addr) {
		return netip.Addr{}, errAddress
	}
	return addr, nil
}

// Private reports whether FreeAir may listen on addr or connect to it.
func Private(addr netip.Addr) bool {
	return addr.IsPrivate() && !addr.Is4In6() && addr.Zone() == ""
}
