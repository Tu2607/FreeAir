package clientwin

import (
	"errors"
	"os"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The test binary has no DLL beside it. Finding the invalid one in the working
// directory would give a different error.
func TestLoadRendererIgnoresWorkingDirectory(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("win_renderer.dll", []byte("not a DLL"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadRenderer(); !errors.Is(err, windows.ERROR_MOD_NOT_FOUND) {
		t.Fatalf("got %v, want module not found", err)
	}
}

func TestWin32Layouts(t *testing.T) {
	for _, s := range []struct {
		name      string
		got, want uintptr
	}{
		{"WNDCLASSW", unsafe.Sizeof(wndClass{}), 72},
		{"MSG", unsafe.Sizeof(message{}), 48},
		{"MONITORINFO", unsafe.Sizeof(monitorInfo{}), 40},
	} {
		if s.got != s.want {
			t.Errorf("%s size = %d, want %d", s.name, s.got, s.want)
		}
	}
}
