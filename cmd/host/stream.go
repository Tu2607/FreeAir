package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"freeair/internal/capture"
	"freeair/internal/credstore"
	"freeair/internal/pairing"
	"freeair/internal/transport"
	"github.com/quic-go/quic-go"
)

// interruptible ends on the first Ctrl-C. A second one stops the process even
// if native cleanup is stuck.
func interruptible() (context.Context, context.CancelFunc) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	context.AfterFunc(ctx, stop)
	return ctx, stop
}

func stream(o options) error {
	store, err := credstore.Open(credstore.Host)
	if err != nil {
		return err
	}
	// Check the cheap requirements before macOS may ask for Keychain access.
	pin, err := store.Pins().Load()
	if errors.Is(err, transport.ErrNotFound) {
		return fmt.Errorf("no viewer is paired; run freeair-host --listen %s --pair first", o.listen)
	}
	if err != nil {
		return err
	}
	display, w, h, err := capture.Preflight(o.capture)
	if err != nil {
		return err
	}
	device, err := store.OpenDevice(deviceName())
	if err != nil {
		return err
	}
	if o.verbose {
		fingerprint, err := transport.Fingerprint(pin)
		if err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "Paired viewer fingerprint (SHA-256 SPKI): %s\n", fingerprint)
	}
	fmt.Fprintf(os.Stderr, "%s will stream at %dx%d\n", describe(display), w, h)

	ctx, stop := interruptible()
	defer stop()
	src := &source{options: keepDisplay(o.capture, display), fpsSet: o.fpsSet, start: startCapture,
		displays: capture.Displays, locked: capture.ScreenLocked, log: os.Stderr}
	err = device.Serve(ctx, o.listen, src, reporter(os.Stderr, o.listen.String()))
	if ctx.Err() != nil {
		return nil
	}
	return err
}

// keepDisplay keeps every session on the screen that --display named at startup, because
// an index can mean another screen once displays change. Index 0 has no fixed
// screen: it follows the main display.
func keepDisplay(o capture.Options, d capture.Display) capture.Options {
	if o.Display != 0 {
		o.DisplayID = d.ID
	}
	return o
}

func describe(d capture.Display) string {
	if d.Main {
		return fmt.Sprintf("main display (ID %d)", d.ID)
	}
	return fmt.Sprintf("display ID %d", d.ID)
}

// reporter prints what Serve reports: first the listener, then each session.
func reporter(w io.Writer, addr string) func(transport.Buffers, error) {
	listening := false
	return func(b transport.Buffers, err error) {
		if !listening {
			listening = true
			fmt.Fprintf(w, "listening on %s; UDP buffers: receive %d KiB, send %d KiB; press Ctrl-C to stop\n", addr, b.Read>>10, b.Write>>10)
			return
		}
		fmt.Fprintln(w, sessionResult(err))
	}
}

func sessionResult(err error) string {
	const again = "; still listening"
	var closed *quic.ApplicationError
	var idle *quic.IdleTimeoutError
	switch {
	case err == nil:
		return "session ended" + again
	case errors.Is(err, transport.ErrCleanupPending):
		return "session ended, but macOS is still stopping capture; new viewers are refused as busy until it finishes"
	case errors.Is(err, context.Canceled):
		return "session stopped"
	case errors.Is(err, transport.ErrUntrustedPeer):
		return "session refused or ended because this viewer is no longer paired" + again
	case errors.As(err, &closed) && closed.Remote && closed.ErrorCode == 2:
		return "the viewer's renderer failed; the PC shows the cause. Fix it and rerun freeair-client" + again
	case errors.As(err, &closed) && closed.Remote:
		return fmt.Sprintf("viewer disconnected (code %d)", uint64(closed.ErrorCode)) + again
	case errors.As(err, &idle):
		return "lost contact with the viewer; rerun freeair-client to reconnect" + again
	}
	return "session failed: " + pairing.Printable(err.Error()) + again
}

func pair(o options) error {
	store, err := credstore.Open(credstore.Host)
	if err != nil {
		return err
	}
	device, err := store.OpenDevice(deviceName())
	if err != nil {
		return err
	}
	ctx, stop := interruptible()
	defer stop()
	fmt.Fprintf(os.Stderr, "Waiting 60 seconds for one device. On the PC run: freeair-client --host %s --pair\n", o.listen)
	err = device.PairHost(ctx, o.listen, pairing.Prompt(os.Stdin, os.Stderr, o.verbose))
	switch {
	case err == nil:
		fmt.Fprintf(os.Stderr, "Paired on this Mac. Approve on the PC too, then run: freeair-host --listen %s\n", o.listen)
	case ctx.Err() != nil:
		fmt.Fprintln(os.Stderr, "\nPairing cancelled. Nothing was saved.")
		return nil
	}
	return pairError(err)
}

func pairError(err error) error {
	switch {
	case errors.Is(err, transport.ErrKeyReplacement):
		return errors.New("another device is already paired; run freeair-host --forget first, then pair again")
	case errors.Is(err, transport.ErrApprovalRejected):
		return errors.New("the device was not approved; nothing was saved")
	case errors.Is(err, context.DeadlineExceeded):
		return errors.New("pairing timed out after 60 seconds; nothing was saved")
	}
	return err
}

// forget leaves the local identity, and so the Keychain, alone. A running host
// notices the missing pin by itself.
func forget(w io.Writer) error {
	store, err := credstore.Open(credstore.Host)
	if err != nil {
		return err
	}
	removed, err := store.Forget()
	if err != nil {
		return err
	}
	if removed {
		fmt.Fprintln(w, "Removed the paired viewer. A session in progress will stop.")
	} else {
		fmt.Fprintln(w, "No viewer was paired. Nothing was removed.")
	}
	return nil
}

// deviceName is the hint shown to the other device during pairing.
func deviceName() string {
	name, _ := os.Hostname() // transport names the device if this is empty
	return strings.ToValidUTF8(name[:min(len(name), 64)], "")
}
