package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strings"
	"testing"
	"unicode"

	"freeair/internal/capture"
	"freeair/internal/hosting"
	"freeair/internal/standin"
	"freeair/internal/transport"
	"github.com/quic-go/quic-go"
)

func listenError(t *testing.T, addr *net.UDPAddr) error {
	t.Helper()
	conn, err := net.ListenUDP("udp4", addr)
	if err == nil {
		conn.Close()
		t.Fatalf("could listen on %v", addr)
	}
	return err
}

// Real socket errors, on loopback and on an address that no machine has.
func portInUse(t *testing.T) error {
	t.Helper()
	first, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	return listenError(t, first.LocalAddr().(*net.UDPAddr))
}

func addressGone(t *testing.T) error {
	t.Helper()
	return listenError(t, &net.UDPAddr{IP: net.IPv4(192, 0, 2, 1)})
}

func TestMessages(t *testing.T) {
	remote := func(code quic.ApplicationErrorCode) error {
		return fmt.Errorf("read: %w", &quic.ApplicationError{Remote: true, ErrorCode: code, ErrorMessage: "\x1b[2Jpeer text"})
	}
	other := errors.New("transport: odd \x1b[2J\nfake line; rerun freeair-client")
	sentence := regexp.MustCompile(`^([A-Z]|macOS )[^\n]*[.]$`)
	check := func(got, want string) {
		t.Helper()
		if !strings.Contains(got, want) {
			t.Errorf("got %q, want %q", got, want)
		}
		if command.MatchString(got) || strings.Contains(got, "sudo") || strings.Contains(got, "peer text") || strings.Contains(got, "terminal") {
			t.Errorf("%q names a command, a terminal or the peer's text", got)
		}
		if !sentence.MatchString(got) || strings.ContainsFunc(got, func(r rune) bool { return !unicode.IsPrint(r) }) {
			t.Errorf("%q is not one printable line of sentences", got)
		}
	}
	for _, tt := range []struct {
		err  error
		want string
	}{
		{nil, "The PC disconnected."},
		{&storageError{errors.New("credstore: unsafe storage directory")}, "folder in Application Support: unsafe storage directory."},
		{hosting.ErrNotPaired, "No PC is paired yet. Choose Pair here and on the PC."},
		{capture.ErrNoPermission, "System Settings > Privacy & Security > Screen & System Audio Recording, turn on FreeAir, then reopen it."},
		{&hosting.IdentityError{Err: errors.New("credstore: read Keychain item: User canceled the operation. (OSStatus -128)")}, "allow the access"},
		{fmt.Errorf("capture: display is 3840x2160, %w; use --resolution 1080p or 720p", capture.ErrAboveLimit), "larger than 2560 × 1440"},
		{fmt.Errorf("%w; --list-displays shows 0 other display(s)", capture.ErrNoMainDisplay), "Connect a monitor"},
		{hosting.ErrLocked, "Unlock it, then connect again from the PC."},
		{hosting.ErrNoReplacement, "no other one took over"},
		{fmt.Errorf("%w: gone", capture.ErrDisplayLost), "The display was disconnected"},
		{&hosting.DisplayConnectedError{ID: 5}, "macOS stopped recording the display."},
		{portInUse(t), "Choose another port here and on the PC."},
		{addressGone(t), "Choose another one from the list."},
		{transport.ErrCleanupPending, "in a moment"},
		{transport.ErrUntrustedPeer, "no longer paired"},
		{transport.ErrKeyReplacement, "Another device is already paired"},
		{transport.ErrApprovalRejected, "Nothing was saved."},
		{remote(0), "The PC disconnected."},
		{remote(2), "could not show the picture"},
		{&quic.IdleTimeoutError{}, "Lost contact with the PC."},
		{fmt.Errorf("source setup: %w", context.DeadlineExceeded), "took too long"},
		{other, "Something went wrong. Cause: odd  [2J fake line."},
		{errors.New("capture: an IDR exceeds 8388608 bytes; lower --bitrate"), "Cause: an IDR exceeds 8388608 bytes."},
		{errors.New("run freeair-host --forget"), "Cause: unknown."},
		{errors.New(strings.Repeat("x", 5000)), "xxx…"},
	} {
		check(message(tt.err), tt.want)
	}
	for _, tt := range []struct {
		err  error
		want string
	}{
		{nil, "Approve on the PC too, then choose Start."},
		{context.Canceled, "Pairing was cancelled. Nothing was saved."},
		{context.DeadlineExceeded, "timed out after 60 seconds. Nothing was saved."},
		{transport.ErrApprovalRejected, "not approved"},
		{portInUse(t), "Choose another port"},
		{other, "Something went wrong."},
	} {
		check(pairMessage(tt.err), tt.want)
	}
	for _, tt := range []struct {
		target standin.Kind
		err    error
		want   string
	}{
		{standin.QHD, nil, "is set to 1440p. Keep the monitor connected and restart"},
		{standin.Default, nil, "is set to the macOS default."},
		{standin.QHD, standin.ErrCancelled, "Nothing was changed."},
		{standin.QHD, standin.ErrUnknown, "changed nothing"},
		{standin.QHD, errors.Join(standin.ErrHalf, errors.New("exit status 1")), "Choose Undo"},
		{standin.QHD, errors.New("exit status 1"), "Cause: exit status 1."},
	} {
		check(standInMessage(tt.target, tt.err), tt.want)
	}
	check(errNoAddress.Error(), "Connect it to your network first.")
}
