// Package hosting streams a display to the paired viewer. The command-line host
// and the Mac app share it.
package hosting

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"strings"
	"time"

	"freeair/internal/capture"
	"freeair/internal/credstore"
	"freeair/internal/transport"
)

// ErrNotPaired means that no viewer is paired yet.
var ErrNotPaired = errors.New("no viewer is paired")

// IdentityError means that this Mac's own key could not be used, for example
// because the user denied access to the Keychain.
type IdentityError struct{ Err error }

func (e *IdentityError) Error() string { return e.Err.Error() }
func (e *IdentityError) Unwrap() error { return e.Err }

// Options configures a Host.
type Options struct {
	Capture capture.Options
	FPSSet  bool      // refuse viewers that ask for another frame rate
	Log     io.Writer // session events and statistics
	// Resized, if set, receives the picture size when a session is ready and
	// again after each display change. It must not block.
	Resized func(width, height int)
}

// Host has passed every check and can start streaming.
type Host struct {
	Viewer        []byte // public key of the paired viewer
	Display       capture.Display
	Width, Height int // of the picture

	options Options
	device  *transport.Device
}

// Open checks the pairing, the Screen Recording permission and the display, and
// then loads the device key. The cheap checks come first, because macOS may ask
// for Keychain access. It stops between two checks once ctx has ended. Never
// call it during a stream: listing displays can freeze the picture.
func Open(ctx context.Context, store *credstore.Store, o Options) (*Host, error) {
	h := &Host{options: o}
	var err error
	if h.Viewer, err = store.Pins().Load(); errors.Is(err, transport.ErrNotFound) {
		return nil, ErrNotPaired
	} else if err != nil {
		return nil, err
	}
	if h.Display, h.Width, h.Height, err = capture.Preflight(o.Capture); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if h.device, err = OpenDevice(store); err != nil {
		return nil, err
	}
	return h, nil
}

// OpenDevice loads this Mac's identity. Any error is an *IdentityError.
func OpenDevice(store *credstore.Store) (*transport.Device, error) {
	device, err := store.OpenDevice(deviceName())
	if err != nil {
		return nil, &IdentityError{err}
	}
	return device, nil
}

// Serve streams to the paired viewer until ctx ends. report is described at
// transport.Device.Serve.
func (h *Host) Serve(ctx context.Context, addr netip.AddrPort, report func(transport.Buffers, error)) error {
	src := &source{options: keepDisplay(h.options.Capture, h.Display), fpsSet: h.options.FPSSet, start: startCapture,
		displays: capture.Displays, locked: capture.ScreenLocked, log: h.options.Log, resized: h.options.Resized}
	return h.device.Serve(ctx, addr, src, report)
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

// Describe names a display for the log.
func Describe(d capture.Display) string {
	if d.Main {
		return fmt.Sprintf("main display (ID %d)", d.ID)
	}
	return fmt.Sprintf("display ID %d", d.ID)
}

// StatsLine describes the second between two snapshots: fps, Mbps, average
// encode time, IDRs and drops.
func StatsLine(prev, s capture.Stats) string {
	frames := s.Frames - prev.Frames
	encode := 0.0
	if frames > 0 {
		encode = float64((s.EncodeTime-prev.EncodeTime)/time.Microsecond) / float64(frames) / 1000
	}
	return fmt.Sprintf("%3d fps | %6.1f Mbps | encode %5.1f ms | IDR %d | drops %d",
		frames, float64(s.Bytes-prev.Bytes)*8/1e6, encode, s.IDRs-prev.IDRs, s.Drops-prev.Drops)
}

// deviceName is the hint shown to the other device during pairing.
func deviceName() string {
	name, _ := os.Hostname() // transport names the device if this is empty
	return strings.ToValidUTF8(name[:min(len(name), 64)], "")
}
