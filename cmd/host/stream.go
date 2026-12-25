package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"freeair/internal/credstore"
	"freeair/internal/hosting"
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
	host, err := hosting.Open(context.Background(), store, hosting.Options{Capture: o.capture, FPSSet: o.fpsSet, Log: os.Stderr})
	if errors.Is(err, hosting.ErrNotPaired) {
		return fmt.Errorf("no viewer is paired; run freeair-host --listen %s --pair first", o.listen)
	}
	if err != nil {
		return err
	}
	if o.verbose {
		fingerprint, err := transport.Fingerprint(host.Viewer)
		if err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "Paired viewer fingerprint (SHA-256 SPKI): %s\n", fingerprint)
	}
	fmt.Fprintf(os.Stderr, "%s will stream at %dx%d\n", hosting.Describe(host.Display), host.Width, host.Height)

	ctx, stop := interruptible()
	defer stop()
	err = host.Serve(ctx, o.listen, reporter(os.Stderr, o.listen.String()))
	if ctx.Err() != nil {
		return nil
	}
	return err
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
	device, err := hosting.OpenDevice(store)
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
