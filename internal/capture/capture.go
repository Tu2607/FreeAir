// Package capture records one Mac display as hardware-encoded HEVC Main10.
package capture

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"freeair/pkg/proto"
)

// MaxWidth and MaxHeight bound every output, matching the pkg/proto
// negotiation limits.
const (
	MaxWidth  = 2560
	MaxHeight = 1440
)

const (
	maxQueued = 2 // encoded frames waiting for the consumer
	maxFree   = 4 // released payload buffers kept for reuse

	maxListWait = 10 * time.Second // for macOS to list the displays

	// Encoder statuses besides VideoToolbox errors. The values match capture_darwin.h.
	statusDropped  = 1 // the encoder skipped a frame
	statusNoData   = 2 // an encoded sample had no readable data
	statusTooLarge = 3 // an encoded sample exceeded proto.MaxPictureBytes
)

var (
	// ErrClosed is returned by Next after Close.
	ErrClosed = errors.New("capture: closed")
	// ErrDisplayLost means that macOS stopped capture because the display is
	// gone, for example when a monitor is switched to another device.
	ErrDisplayLost = errors.New("capture: the display was disconnected")
	// ErrNoMainDisplay means that macOS lists no main display at the moment.
	ErrNoMainDisplay = errors.New("capture: no main display found")
	// ErrNoPermission means that macOS does not let this program record the screen.
	ErrNoPermission = errors.New("capture: Screen Recording permission is required. Allow it for the terminal that runs FreeAir in " +
		"System Settings > Privacy & Security > Screen & System Audio Recording, then restart the terminal")
	// ErrAboveLimit means that the display has more pixels than a session supports.
	ErrAboveLimit = fmt.Errorf("above the %dx%d limit", MaxWidth, MaxHeight)
)

// stopError explains why the platform stopped capture. displayLost comes from
// the macOS error code, never from the message.
func stopError(message string, displayLost bool) error {
	if displayLost {
		return fmt.Errorf("%w: %s", ErrDisplayLost, message)
	}
	return errors.New("capture: " + message)
}

// Options selects the display and encoding settings. Height 0 keeps the
// display's native pixels; 1080 and 720 request an explicit downscale.
type Options struct {
	Display     int    // index from Displays; 0 is only ever the main display
	DisplayID   uint32 // if set, selects this display and Display is ignored
	Height      int
	FPS         int
	BitrateMbps int
}

// Validate checks the option ranges without looking at a display.
func (o Options) Validate() error {
	switch {
	case o.Display < 0:
		return errors.New("capture: display index must not be negative")
	case o.Height != 0 && o.Height != 1080 && o.Height != 720:
		return errors.New("capture: resolution must be native, 1080p or 720p")
	case o.FPS < 1 || o.FPS > 60:
		return errors.New("capture: fps must be between 1 and 60")
	case o.BitrateMbps < 1 || o.BitrateMbps > 200:
		return errors.New("capture: bitrate must be between 1 and 200 Mbps")
	}
	return nil
}

// output finds the selected display and its encoded size. scale is described at
// outputSize.
func (o Options) output(ds []Display) (d Display, w, h int, scale bool, err error) {
	i := o.Display
	if i == 0 && o.DisplayID == 0 && (len(ds) == 0 || !ds[0].Main) {
		// The first display in the list could be any other screen.
		return d, 0, 0, false, fmt.Errorf("%w; --list-displays shows %d other display(s)", ErrNoMainDisplay, len(ds))
	}
	if o.DisplayID != 0 {
		i = slices.IndexFunc(ds, func(d Display) bool { return d.ID == o.DisplayID })
		if i < 0 {
			return d, 0, 0, false, fmt.Errorf("capture: the selected display (ID %d) is no longer available; check --list-displays and restart with a new --display", o.DisplayID)
		}
	}
	if i >= len(ds) {
		return d, 0, 0, false, fmt.Errorf("capture: display %d not found; --list-displays shows %d display(s)", i, len(ds))
	}
	d = ds[i]
	w, h, scale, err = outputSize(d.Width, d.Height, o.Height)
	return d, w, h, scale, err
}

// Preflight checks the options, Screen Recording permission and the size
// limits without starting capture. It returns the display and the output size.
func Preflight(o Options) (d Display, width, height int, err error) {
	if err := o.Validate(); err != nil {
		return d, 0, 0, err
	}
	ds, err := Displays()
	if err != nil {
		return d, 0, 0, err
	}
	d, width, height, _, err = o.output(ds)
	return d, width, height, err
}

// Start is StartContext without a deadline or cancellation.
func Start(o Options) (*Capturer, error) { return StartContext(context.Background(), o) }

// start runs the portable part of StartContext. list waits at most limit for
// macOS. open may block past the end of ctx, since native calls cannot be
// interrupted. A capture that starts too late is closed here.
func start(ctx context.Context, o Options, list func(limit time.Duration) ([]Display, error), open func(d Display, w, h int, scale bool) (*Capturer, error)) (*Capturer, error) {
	if err := o.Validate(); err != nil {
		return nil, err
	}
	if err := ended(ctx); err != nil {
		return nil, err
	}
	limit := maxListWait
	if deadline, ok := ctx.Deadline(); ok {
		limit = min(limit, time.Until(deadline))
	}
	ds, err := list(limit)
	if ctxErr := ended(ctx); ctxErr != nil {
		return nil, ctxErr
	}
	if err != nil {
		return nil, err
	}
	d, w, h, scale, err := o.output(ds)
	if err != nil {
		return nil, err
	}
	c, err := open(d, w, h, scale)
	if ctxErr := ended(ctx); ctxErr != nil {
		if err == nil {
			c.Close()
		}
		return nil, ctxErr
	}
	if err != nil {
		return nil, err
	}
	c.display = d
	c.watchStartup()
	return c, nil
}

// ended is ctx.Err, but also reports a deadline that has passed before the
// context's own timer has run.
func ended(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if deadline, ok := ctx.Deadline(); ok && !time.Now().Before(deadline) {
		return context.DeadlineExceeded
	}
	return nil
}

// Display is a capturable display. Index 0 is the main display if macOS
// identifies one. Width and Height are physical pixels.
type Display struct {
	Index         int
	ID            uint32
	Width, Height int
	Main          bool
}

// Frame is one encoded Annex B access unit. The consumer owns Payload until
// it calls Release.
type Frame struct {
	Payload   []byte
	PTSMicros uint64 // capture time relative to the first frame
	IDR       bool   // starts with VPS, SPS and PPS
	OnRelease func() // reclaims Payload; consumers call Release instead
}

// Release returns the payload buffer for reuse. It is safe to call more than
// once and from any goroutine, and it never blocks.
func (f Frame) Release() {
	if f.OnRelease != nil {
		f.OnRelease()
	}
}

// Stats are cumulative counters since Start.
type Stats struct {
	Frames     uint64        // frames queued for the consumer
	IDRs       uint64        // IDR frames among them
	Bytes      uint64        // payload bytes among them
	Drops      uint64        // frames skipped by the encoder or dropped for size or backpressure
	EncodeTime time.Duration // total encoder time of the queued frames
}

// Capturer delivers encoded frames from one display. The platform bridge
// feeds it through deliver and fail.
type Capturer struct {
	display       Display
	width, height int
	refresh       func() // requests a forced IDR of the latest capture
	stop          func() // stops the bridge and unregisters callbacks

	pace pacer // used only from the bridge's pipeline queue

	frames      chan Frame
	free        chan []byte
	done        chan struct{}
	needRefresh atomic.Bool
	closeOnce   sync.Once

	mu       sync.Mutex
	err      error
	startup  *time.Timer
	broken   bool // drop dependent frames until the next IDR
	havePTS  bool
	basePTS  int64
	lastPTS  int64
	stats    Stats
	doneSent bool
}

func newCapturer(width, height int, refresh, stop func()) *Capturer {
	return &Capturer{
		width: width, height: height, refresh: refresh, stop: stop,
		frames: make(chan Frame, maxQueued),
		free:   make(chan []byte, maxFree),
		done:   make(chan struct{}),
	}
}

// watchStartup bounds the wait for usable output even if the platform never
// reports startup completion. A frame or failure may already have arrived.
func (c *Capturer) watchStartup() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.havePTS || c.doneSent {
		return
	}
	c.startup = time.AfterFunc(10*time.Second, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if !c.havePTS {
			c.finishLocked(errors.New("capture: no encoded frame within 10 s of requesting capture"))
		}
	})
}

// Size returns the encoded width and height.
func (c *Capturer) Size() (width, height int) { return c.width, c.height }

// Refresh asks for a forced IDR of the latest capture, even while the
// desktop is idle. Requests coalesce while the encoder is busy.
func (c *Capturer) Refresh() {
	if c.refresh != nil {
		c.refresh()
	}
}

// Display returns the captured display.
func (c *Capturer) Display() Display { return c.display }

// Stats returns the cumulative counters.
func (c *Capturer) Stats() Stats {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stats
}

// Next returns the next encoded frame. The first frame is an IDR. It returns
// the capture error after a failure and ErrClosed after Close.
// An already cancelled context leaves queued frames for a later read or Close.
func (c *Capturer) Next(ctx context.Context) (Frame, error) {
	if err := ctx.Err(); err != nil {
		return Frame{}, err
	}
	select {
	case f := <-c.frames:
		return c.took(f), nil
	default:
	}
	select {
	case f := <-c.frames:
		return c.took(f), nil
	case <-c.done:
		c.mu.Lock()
		defer c.mu.Unlock()
		return Frame{}, c.err
	case <-ctx.Done():
		return Frame{}, ctx.Err()
	}
}

// took runs a refresh deferred by an overflow once the queue has room.
func (c *Capturer) took(f Frame) Frame {
	if c.needRefresh.CompareAndSwap(true, false) {
		c.Refresh()
	}
	return f
}

// Close stops capture and encoding and releases queued frames. Frames
// already returned by Next stay valid until released.
func (c *Capturer) Close() error {
	c.closeOnce.Do(func() {
		c.mu.Lock()
		c.finishLocked(ErrClosed)
		c.mu.Unlock()
		if c.stop != nil {
			c.stop()
		}
		for {
			select {
			case f := <-c.frames:
				f.Release()
			default:
				return
			}
		}
	})
	return nil
}

// fail records the first capture error and wakes Next.
func (c *Capturer) fail(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.finishLocked(err)
}

func (c *Capturer) finishLocked(err error) {
	if !c.doneSent {
		if c.startup != nil {
			c.startup.Stop()
		}
		c.err, c.doneSent = err, true
		close(c.done)
	}
}

// deliver handles one encoder output. Status 0 carries a length-prefixed
// sample that is valid only during the call. statusDropped and
// statusTooLarge report a frame that will not be delivered; any other status
// is an encoder error.
func (c *Capturer) deliver(status int, sample []byte, nalLen int, params [][]byte, pts int64, key bool, encode time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.doneSent {
		return
	}
	switch {
	case status == statusDropped:
		// The skipped frame may be a refresh or the last update before idle.
		c.overflowLocked()
		return
	case status == statusTooLarge && key:
		c.finishLocked(fmt.Errorf("capture: an IDR exceeds %d bytes; lower --bitrate", proto.MaxPictureBytes))
		return
	case status == statusTooLarge:
		c.overflowLocked()
		return
	case status == statusNoData:
		c.finishLocked(errors.New("capture: the encoder produced an unreadable sample"))
		return
	case status != 0:
		c.finishLocked(fmt.Errorf("capture: encoder error (VideoToolbox status %d)", status))
		return
	}
	if c.broken && !key {
		c.stats.Drops++
		return
	}
	var buf []byte
	select {
	case buf = <-c.free:
	default:
	}
	out, err := appendAnnexB(buf, sample, nalLen, params)
	switch {
	case errors.Is(err, errTooLarge) && key:
		c.finishLocked(fmt.Errorf("capture: an IDR exceeds %d bytes; lower --bitrate", proto.MaxPictureBytes))
		return
	case errors.Is(err, errTooLarge):
		c.recycle(buf)
		c.overflowLocked()
		return
	case err != nil:
		c.finishLocked(err)
		return
	case key && !proto.IsGOPStart(out):
		c.finishLocked(errors.New("capture: the encoder produced an IDR without parameter sets"))
		return
	case !c.havePTS && !key:
		// No reference exists yet. Request an IDR even if capture goes idle.
		c.recycle(out)
		c.overflowLocked()
		return
	case c.havePTS && pts <= c.lastPTS:
		c.finishLocked(errors.New("capture: encoder timestamps did not increase"))
		return
	}
	if !c.havePTS {
		c.basePTS, c.havePTS = pts, true
		if c.startup != nil {
			c.startup.Stop()
		}
	}
	c.lastPTS = pts
	f := Frame{Payload: out, PTSMicros: uint64(pts - c.basePTS), IDR: key}
	f.OnRelease = c.releaser(out)
	select {
	case c.frames <- f:
		if key {
			c.broken = false
			c.stats.IDRs++
		}
		c.stats.Frames++
		c.stats.Bytes += uint64(len(out))
		c.stats.EncodeTime += encode
	default:
		c.recycle(out)
		c.overflowLocked()
	}
}

// overflowLocked handles a frame that will not reach the consumer. It drops
// the chain until a forced IDR of the latest capture arrives. The refresh starts at once if the queue has room, otherwise as
// soon as Next takes a frame.
func (c *Capturer) overflowLocked() {
	c.broken = true
	c.stats.Drops++
	c.needRefresh.Store(true)
	if len(c.frames) < cap(c.frames) && c.needRefresh.CompareAndSwap(true, false) {
		c.Refresh()
	}
}

func (c *Capturer) releaser(b []byte) func() {
	var released atomic.Bool
	return func() {
		if released.CompareAndSwap(false, true) {
			c.recycle(b)
		}
	}
}

func (c *Capturer) recycle(b []byte) {
	if b == nil {
		return
	}
	select {
	case c.free <- b[:0]:
	default:
	}
}

// outputSize returns the encoded size for a display with the given physical
// pixel size. scale reports whether ScreenCaptureKit must scale the whole
// display (scalesToFit). It never scales up and never exceeds the limits.
func outputSize(width, height, target int) (w, h int, scale bool, err error) {
	if width <= 0 || height <= 0 {
		return 0, 0, false, fmt.Errorf("capture: invalid display size %dx%d", width, height)
	}
	if target == 0 || target == height {
		if width > MaxWidth || height > MaxHeight {
			hint := ""
			if target == 0 {
				hint = "; use --resolution 1080p or 720p"
			}
			return 0, 0, false, fmt.Errorf("capture: display is %dx%d, %w%s", width, height, ErrAboveLimit, hint)
		}
		return width, height, false, nil
	}
	if target > height {
		return 0, 0, false, fmt.Errorf("capture: display is %dx%d; FreeAir does not scale up to %dp", width, height, target)
	}
	w = 2 * int(math.Round(float64(width)*float64(target)/float64(height)/2))
	if w > MaxWidth {
		return 0, 0, false, fmt.Errorf("capture: %dp output of a %dx%d display is %d pixels wide, above the %d limit", target, width, height, w, MaxWidth)
	}
	return w, target, true, nil
}
