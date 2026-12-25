package settings

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSaveAndLoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), "client-settings.json")
	want := Settings{Address: "192.168.1.50", Port: 5000, BufferFrames: 0, BitrateMbps: 25, Fullscreen: false}
	if err := Save(path, want); err != nil {
		t.Fatal(err)
	}
	if got := Load(path); got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	if err := Save(filepath.Join(t.TempDir(), "missing", "x.json"), want); err == nil {
		t.Fatal("Save created a directory")
	}
}

func TestLoadFallsBackToDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if got := Load(path); got != Defaults() {
		t.Fatalf("missing file: %+v", got)
	}
	want := Settings{Port: 50000, BufferFrames: 1, BitrateMbps: 100, Fullscreen: true}
	for name, data := range map[string]string{
		"empty":        "",
		"not JSON":     "port=5000",
		"cut short":    `{"address":"192.168.1.50","port":5000`,
		"wrong type":   `{"address":"192.168.1.50","port":"5000"}`,
		"null":         "null",
		"no fields":    "{}",
		"low port":     `{"port":1023}`,
		"high port":    `{"port":65536}`,
		"buffer":       `{"buffer_frames":3}`,
		"negative":     `{"buffer_frames":-1,"port":-5}`,
		"bitrate":      `{"bitrate_mbps":200}`,
		"no bitrate":   `{"bitrate_mbps":0}`,
		"public":       `{"address":"8.8.8.8"}`,
		"not a number": `{"address":"mac.local"}`,
	} {
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := Load(path); got != want {
			t.Errorf("%s: got %+v, want the defaults", name, got)
		}
	}

	// One bad value does not discard the others. A file from before a setting
	// existed gives its default.
	if err := os.WriteFile(path, []byte(`{"address":"10.0.0.2","port":80,"buffer_frames":2,"fullscreen":false}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, want := Load(path), (Settings{Address: "10.0.0.2", Port: 50000, BufferFrames: 2, BitrateMbps: 100}); got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestParsePort(t *testing.T) {
	for text, want := range map[string]uint16{"1024": 1024, " 50000 ": 50000, "65535": 65535} {
		if got, err := ParsePort(text); err != nil || got != want {
			t.Errorf("%q: got %d, %v", text, got, err)
		}
	}
	for _, text := range []string{"", "0", "80", "1023", "65536", "-1", "+5000", "5000x", "5 000", "0x1388", "50000.0", "port"} {
		if got, err := ParsePort(text); err == nil {
			t.Errorf("%q: accepted as %d", text, got)
		}
	}
}

func TestParseAddress(t *testing.T) {
	for _, text := range []string{"192.168.1.50", " 10.0.0.2 ", "172.16.0.1", "fd00::1"} {
		if _, err := ParseAddress(text); err != nil {
			t.Errorf("%q: %v", text, err)
		}
	}
	for _, text := range []string{"", "0.0.0.0", "127.0.0.1", "169.254.1.1", "8.8.8.8", "172.32.0.1", "::1",
		"fe80::1%en0", "fd00::1%en0", "::ffff:192.168.1.50", "192.168.1.50:50000", "mac.local", "192.168.1"} {
		if got, err := ParseAddress(text); err == nil {
			t.Errorf("%q: accepted as %v", text, got)
		}
	}
}
