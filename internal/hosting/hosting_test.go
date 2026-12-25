package hosting

import (
	"errors"
	"io"
	"runtime"
	"testing"

	"freeair/internal/capture"
	"freeair/internal/credstore"
)

// The storage folder and the path of the login Keychain are in a temporary
// directory, so nothing here can reach the real ones.
func TestOpenErrors(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "AppData"} {
		t.Setenv(name, dir)
	}
	store, err := credstore.Open(credstore.Host)
	if err != nil {
		t.Fatal(err)
	}
	_, err = Open(t.Context(), store, Options{Capture: capture.Options{FPS: 60, BitrateMbps: 100}, Log: io.Discard})
	if !errors.Is(err, ErrNotPaired) {
		t.Errorf("Open without a pairing: %v", err)
	}
	if runtime.GOOS != "darwin" {
		return
	}
	var identity *IdentityError
	if _, err := OpenDevice(store); !errors.As(err, &identity) || err.Error() != identity.Err.Error() {
		t.Errorf("OpenDevice without a Keychain: %v", err)
	}
}
