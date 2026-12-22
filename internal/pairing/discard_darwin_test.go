package pairing

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// openTerminal returns both ends of a new pseudo-terminal.
func openTerminal(t *testing.T) (keyboard, terminal *os.File) {
	t.Helper()
	keyboard, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Skip("no pseudo-terminal: ", err)
	}
	t.Cleanup(func() { keyboard.Close() })
	var name [128]byte
	for _, call := range []struct{ request, argument uintptr }{
		{unix.TIOCPTYGRANT, 0}, {unix.TIOCPTYUNLK, 0}, {unix.TIOCPTYGNAME, uintptr(unsafe.Pointer(&name[0]))},
	} {
		if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, keyboard.Fd(), call.request, call.argument); errno != 0 {
			t.Fatal(errno)
		}
	}
	terminal, err = os.OpenFile(string(name[:bytes.IndexByte(name[:], 0)]), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { terminal.Close() })
	return keyboard, terminal
}

func TestAnswerTypedBeforeCandidateIsDiscarded(t *testing.T) {
	keyboard, terminal := openTerminal(t)
	if _, err := io.WriteString(keyboard, "y\n"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond) // let the terminal queue the line
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	ok, err := Prompt(terminal, io.Discard, false)(ctx, candidate)
	if ok || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("approved %v, %v", ok, err)
	}
	io.WriteString(keyboard, "\n") // release the reader left behind
}

func TestAnswerTypedAfterCandidate(t *testing.T) {
	keyboard, terminal := openTerminal(t)
	time.AfterFunc(200*time.Millisecond, func() { io.WriteString(keyboard, "y\n") })
	if ok, err := Prompt(terminal, io.Discard, false)(t.Context(), candidate); !ok || err != nil {
		t.Fatalf("approved %v, %v", ok, err)
	}
}

func TestRedirectedInputIsKept(t *testing.T) {
	path := filepath.Join(t.TempDir(), "answer")
	if err := os.WriteFile(path, []byte("y\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	in, out, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	io.WriteString(out, "y\n")
	out.Close()
	for _, f := range []*os.File{file, in} {
		if ok, err := Prompt(f, io.Discard, false)(t.Context(), candidate); !ok || err != nil {
			t.Errorf("%s: approved %v, %v", f.Name(), ok, err)
		}
	}
}
