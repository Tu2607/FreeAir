package pairing

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"unicode"

	"freeair/internal/transport"
)

var candidate = transport.Candidate{
	Name:             "Desk PC",
	Address:          &net.UDPAddr{IP: net.IPv4(192, 168, 1, 20), Port: 51000},
	LocalFingerprint: "local-fingerprint",
	Fingerprint:      "peer-fingerprint",
}

func TestAnswers(t *testing.T) {
	for input, want := range map[string]bool{
		"y\n": true, "Y\n": true, "yes\n": true, "YES\r\n": true, " y \n": true,
		"\n": false, "n\n": false, "no\n": false, "yep\n": false, "y y\n": false, "\ny\n": false,
		"": false, "y": false, // end of input before a complete line
		strings.Repeat(" ", maxAnswer) + "y\n": false,
	} {
		got, err := Prompt(strings.NewReader(input), io.Discard, false)(t.Context(), candidate)
		if err != nil || got != want {
			t.Errorf("answer %.20q: %v, %v, want %v", input, got, err, want)
		}
	}
}

func TestReadAndWriteErrorsReject(t *testing.T) {
	broken := errors.New("broken terminal")
	in, typed := io.Pipe()
	typed.CloseWithError(broken)
	if ok, err := Prompt(in, io.Discard, false)(t.Context(), candidate); ok || !errors.Is(err, broken) {
		t.Fatalf("read error: %v, %v", ok, err)
	}
	screen, out := io.Pipe()
	screen.CloseWithError(broken)
	if ok, err := Prompt(strings.NewReader("y\n"), out, false)(t.Context(), candidate); ok || !errors.Is(err, broken) {
		t.Fatalf("write error: %v, %v", ok, err)
	}
}

func TestCancelWhileWaiting(t *testing.T) {
	in, typed := io.Pipe()
	defer typed.Close()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		ok, err := Prompt(in, io.Discard, false)(ctx, candidate)
		if ok {
			err = errors.New("approved")
		}
		done <- err
	}()
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func show(t *testing.T, c transport.Candidate, verbose bool) string {
	t.Helper()
	var out bytes.Buffer
	if ok, err := Prompt(strings.NewReader("\n"), &out, verbose)(t.Context(), c); ok || err != nil {
		t.Fatal(ok, err)
	}
	return out.String()
}

func TestOutput(t *testing.T) {
	const local, peer = "Local fingerprint (SHA-256 SPKI): local-fingerprint\n", "Peer fingerprint  (SHA-256 SPKI): peer-fingerprint\n"
	plain := show(t, candidate, false)
	if strings.Contains(plain, "-fingerprint") || !strings.Contains(plain, "--verbose") {
		t.Errorf("standard prompt:\n%s", plain)
	}
	verbose := show(t, candidate, true)
	if !strings.Contains(verbose, local) || !strings.Contains(verbose, peer) {
		t.Errorf("verbose prompt:\n%s", verbose)
	}
	for _, text := range []string{plain, verbose} {
		if !strings.Contains(text, `"Desk PC"`) || !strings.Contains(text, "192.168.1.20:51000") || !strings.HasSuffix(text, "Approve this device? [y/N]: ") {
			t.Errorf("prompt:\n%s", text)
		}
	}
	unnamed := candidate
	unnamed.Name = ""
	if text := show(t, unnamed, false); strings.Contains(text, "Name:") {
		t.Errorf("empty name shown:\n%s", text)
	}
}

func TestDetails(t *testing.T) {
	text := Details(candidate, "This Mac", "The PC")
	for _, want := range []string{`"Desk PC" (chosen by the device, not verified)`, "192.168.1.20:51000",
		"This Mac:\nlocal-fingerprint\n", "The PC:\npeer-fingerprint\n"} {
		if !strings.Contains(text, want) {
			t.Errorf("%q is missing from:\n%s", want, text)
		}
	}
	hostile := candidate
	hostile.Name = "x\nThis Mac:\nfake" + string([]rune{0x202e}) + strings.Repeat("x", 10000)
	got := Details(hostile, "This Mac", "The PC")
	if strings.Count(got, "\n") != strings.Count(text, "\n") || len(got) > 1000 || strings.ContainsRune(got, 0x202e) {
		t.Errorf("name added lines, was not bounded or kept control characters:\n%q", got)
	}
	unnamed := candidate
	unnamed.Name = ""
	if text := Details(unnamed, "This Mac", "The PC"); !strings.Contains(text, "Name: not given") {
		t.Errorf("empty name:\n%s", text)
	}
}

func TestHostileName(t *testing.T) {
	want := strings.Count(show(t, candidate, false), "\n")
	hostile := candidate
	// Escape sequences, fake lines, a right-to-left override, a C1 control,
	// quotes, invalid UTF-8 and excessive length.
	hostile.Name = "\x1b[2J\x07\r\nPeer fingerprint: fake\n" + string([]rune{0x202e, 0x9b}) + "\"\xff" + strings.Repeat("x", 10000)
	text := show(t, hostile, false)
	if strings.Count(text, "\n") != want || len(text) > 1000 {
		t.Fatalf("name added lines or was not bounded:\n%q", text)
	}
	for _, r := range text {
		if r != '\n' && !unicode.IsPrint(r) {
			t.Fatalf("unprintable %U reached the terminal", r)
		}
	}
}
