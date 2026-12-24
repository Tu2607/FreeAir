package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/netip"
	"strings"
	"testing"
	"testing/synctest"
	"time"
	"unicode"

	"freeair/internal/capture"
	"freeair/internal/credstore"
	"freeair/internal/transport"
	"github.com/quic-go/quic-go"
)

func parseArgs(args string) (options, error) {
	fs := flag.NewFlagSet("freeair-host", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return parse(fs, strings.Fields(args))
}

func TestParseModes(t *testing.T) {
	addr := netip.MustParseAddrPort("192.168.1.50:50000")
	native := capture.Options{FPS: 60, BitrateMbps: 100}
	for args, want := range map[string]options{
		"--listen 192.168.1.50:50000": {mode: modeStream, listen: addr, capture: native},
		"--listen 192.168.1.50:50000 --display 1 --resolution 720p --fps 60 --bitrate 40 --verbose": {
			mode: modeStream, listen: addr, verbose: true, fpsSet: true,
			capture: capture.Options{Display: 1, Height: 720, FPS: 60, BitrateMbps: 40}},
		"--listen 192.168.1.50:50000 --pair --verbose": {mode: modePair, listen: addr, verbose: true, capture: native},
		"--forget":                         {mode: modeForget, capture: native},
		"--dump-h265 a.h265 --duration 5s": {mode: modeDump, dump: "a.h265", duration: 5 * time.Second, capture: native},
		"--list-displays":                  {mode: modeList, capture: native},
		"--stand-in-resolution status":     {mode: modeStandIn, standIn: "status", capture: native},
		"--stand-in-resolution 1440p":      {mode: modeStandIn, standIn: "1440p", capture: native},
		"--stand-in-resolution reset":      {mode: modeStandIn, standIn: "reset", capture: native},
	} {
		if got, err := parseArgs(args); err != nil || got != want {
			t.Errorf("%s:\n got %+v, %v\nwant %+v", args, got, err, want)
		}
	}
}

func TestParseRejects(t *testing.T) {
	const listen = "--listen 192.168.1.50:50000 "
	for args, want := range map[string]string{
		"":                                           "choose one of",
		"--fps 30":                                   "choose one of",
		listen + "extra":                             "unexpected argument",
		listen + "--forget":                          "cannot be combined",
		listen + "--dump-h265 a":                     "cannot be combined",
		listen + "--list-displays":                   "cannot be combined",
		"--pair --forget":                            "cannot be combined",
		"--dump-h265 a --list-displays":              "cannot be combined",
		"--stand-in-resolution":                      "needs an argument",
		"--stand-in-resolution 1080p":                "must be status, 1440p or reset",
		"--stand-in-resolution nope":                 "must be status, 1440p or reset",
		"--stand-in-resolution status --verbose":     "cannot be used with",
		"--stand-in-resolution status --display 0":   "cannot be used with",
		"--stand-in-resolution status --duration 1s": "cannot be used with",
		"--stand-in-resolution status --listen 192.168.1.50:50000": "cannot be combined",
		"--stand-in-resolution status --forget":                    "cannot be combined",
		"--stand-in-resolution=":                                   "must be status, 1440p or reset",
		"--stand-in-resolution status --stand-in-resolution reset": "may only be specified once",
		"--pair":                              "--listen needs",
		listen + "--pair --fps 30":            "--fps cannot be used with --pair",
		listen + "--duration 5s":              "--duration cannot be used with --listen",
		"--forget --verbose":                  "--verbose cannot be used with --forget",
		"--dump-h265 a --verbose":             "--verbose cannot be used with --dump-h265",
		"--dump-h265 a --duration -1s":        "must not be negative",
		listen + "--fps 0":                    "fps must be",
		listen + "--fps 61":                   "fps must be",
		listen + "--bitrate 201":              "bitrate must be",
		listen + "--display -1":               "display index",
		listen + "--resolution 4k":            "--resolution must be",
		"--listen 192.168.1.50":               "IP address and a port",
		"--listen :50000":                     "IP address and a port",
		"--listen my-mac.local:50000":         "IP address and a port",
		"--listen 0.0.0.0:50000":              "expose every network",
		"--listen [::]:50000":                 "expose every network",
		"--listen 8.8.8.8:50000":              "not a private LAN address",
		"--listen 127.0.0.1:50000":            "not a private LAN address",
		"--listen 192.168.1.50:0":             "port other than 0",
		"--listen [::ffff:192.168.1.50]:5000": "plain IPv4 or IPv6",
		"--listen [fd00::1%en0]:50000":        "without a zone",
		"--listen 0.0.0.0:50000 --pair":       "expose every network",
	} {
		if _, err := parseArgs(args); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: error %v, want %q", args, err, want)
		}
	}
}

func TestStandInDispatchIsolation(t *testing.T) {
	called := 0
	runner := func(command string, _ io.Reader, _ io.Writer) error {
		called++
		if command != "status" {
			t.Fatalf("stand-in command = %q", command)
		}
		return nil
	}

	o, err := parseArgs("--stand-in-resolution status")
	if err != nil {
		t.Fatal(err)
	}
	if err := runWithStandIn(o, runner); err != nil {
		t.Fatal(err)
	}
	if called != 1 {
		t.Fatalf("stand-in runner called %d times", called)
	}

	useTempConfig(t)
	o, err = parseArgs("--listen 192.168.1.50:50000")
	if err != nil {
		t.Fatal(err)
	}
	if err := runWithStandIn(o, runner); err == nil || !strings.Contains(err.Error(), "--pair first") {
		t.Fatalf("stream without pairing: %v", err)
	}
	if called != 1 {
		t.Fatalf("stream invoked stand-in runner; calls = %d", called)
	}
}

// useTempConfig moves the pin store, and the path of the login Keychain, into a
// temporary directory. Any Keychain access fails there.
func useTempConfig(t *testing.T) *credstore.Store {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "AppData"} {
		t.Setenv(name, dir)
	}
	store, err := credstore.Open(credstore.Host)
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func TestForget(t *testing.T) {
	store := useTempConfig(t)
	if err := store.Pins().CompareAndSwap(nil, make([]byte, 32)); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Removed the paired viewer", "No viewer was paired"} {
		var out bytes.Buffer
		if err := forget(&out); err != nil || !strings.Contains(out.String(), want) {
			t.Fatalf("forget printed %q, %v, want %q", out.String(), err, want)
		}
		if _, err := store.Pins().Load(); !errors.Is(err, transport.ErrNotFound) {
			t.Fatalf("pin after forget: %v", err)
		}
	}
}

func TestStreamNeedsPairedViewer(t *testing.T) {
	useTempConfig(t)
	o, err := parseArgs("--listen 192.168.1.50:50000")
	if err != nil {
		t.Fatal(err)
	}
	if err = run(o); err == nil || !strings.Contains(err.Error(), "--listen 192.168.1.50:50000 --pair first") {
		t.Fatalf("stream without a pin: %v", err)
	}
}

func TestReporter(t *testing.T) {
	remote := func(code quic.ApplicationErrorCode) error {
		return fmt.Errorf("read: %w", &quic.ApplicationError{Remote: true, ErrorCode: code, ErrorMessage: "\x1b[2Jpeer text"})
	}
	var out bytes.Buffer
	report := reporter(&out, "192.168.1.50:50000")
	report(transport.Buffers{Read: 8 << 20, Write: 4 << 20}, nil)
	for _, tt := range []struct {
		err  error
		want string
	}{
		{nil, "session ended; still listening"},
		{transport.ErrCleanupPending, "still stopping capture"},
		{context.Canceled, "session stopped\n"},
		{transport.ErrUntrustedPeer, "no longer paired; still listening"},
		{remote(0), "viewer disconnected (code 0); still listening"},
		{remote(2), "the viewer's renderer failed"},
		{&quic.IdleTimeoutError{}, "lost contact with the viewer"},
		{errors.New("bad \x1b[2J\nfake line"), "session failed: bad  [2J fake line; still listening"},
	} {
		before := out.Len()
		report(transport.Buffers{}, tt.err)
		if got := out.String()[before:]; !strings.Contains(got, tt.want) || strings.Count(got, "\n") != 1 {
			t.Errorf("%v: printed %q, want %q", tt.err, got, tt.want)
		}
	}
	if !strings.HasPrefix(out.String(), "listening on 192.168.1.50:50000; UDP buffers: receive 8192 KiB, send 4096 KiB") {
		t.Errorf("startup line: %q", out.String())
	}
	if strings.Contains(out.String(), "peer text") || strings.ContainsFunc(out.String(), func(r rune) bool { return r != '\n' && !unicode.IsPrint(r) }) {
		t.Errorf("peer text or control characters printed: %q", out.String())
	}
}

func TestPairError(t *testing.T) {
	other := errors.New("bind failed")
	for _, tt := range []struct {
		err  error
		want string
	}{
		{transport.ErrKeyReplacement, "run freeair-host --forget first"},
		{transport.ErrApprovalRejected, "not approved"},
		{context.DeadlineExceeded, "timed out"},
		{other, "bind failed"},
	} {
		if err := pairError(tt.err); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("pairError(%v) = %v, want %q", tt.err, err, tt.want)
		}
	}
	if err := pairError(nil); err != nil {
		t.Error(err)
	}
}

func TestDurationStartsAtFirstFrame(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		calls := 0
		next := func(ctx context.Context) (capture.Frame, error) {
			calls++
			switch calls {
			case 1:
				time.Sleep(3 * time.Second)
				if err := ctx.Err(); err != nil {
					t.Fatal(err)
				}
				return capture.Frame{IDR: true, Payload: []byte("I")}, nil
			case 2:
				time.Sleep(time.Second)
				return capture.Frame{Payload: []byte("P")}, nil
			default:
				<-ctx.Done() // desktop goes idle
				return capture.Frame{}, ctx.Err()
			}
		}
		var out bytes.Buffer
		n, _, err := record(t.Context(), next, &out, 2*time.Second)
		if err != nil || n != 2 || out.String() != "IP" || time.Since(start) != 5*time.Second {
			t.Fatalf("recorded %d frames %q in %v: %v", n, out.String(), time.Since(start), err)
		}
	})
}
