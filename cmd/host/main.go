// Command freeair-host streams a Mac display to one paired viewer as hardware
// HEVC Main10. It can also record to a local Annex-B file.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/netip"
	"os"
	"os/signal"
	"slices"
	"syscall"
	"time"

	"freeair/internal/capture"
	"freeair/internal/pairing"
	"freeair/internal/standin"
)

func main() {
	o, err := parse(flag.CommandLine, os.Args[1:])
	if err == nil {
		err = run(o)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "freeair-host:", pairing.Printable(err.Error()))
		os.Exit(1)
	}
}

// Each mode is named after the flag that selects it.
const (
	modeStream  = "listen"
	modePair    = "pair"
	modeForget  = "forget"
	modeDump    = "dump-h265"
	modeList    = "list-displays"
	modeStandIn = "stand-in-resolution"
)

// modeFlags lists the other flags that each mode accepts. --list-displays
// ignores the recording flags.
var modeFlags = map[string][]string{
	modeStream:  {"display", "resolution", "fps", "bitrate", "verbose"},
	modePair:    {"listen", "verbose"},
	modeForget:  nil,
	modeDump:    {"display", "resolution", "fps", "bitrate", "duration"},
	modeList:    {"display", "resolution", "fps", "bitrate", "duration"},
	modeStandIn: nil,
}

type options struct {
	mode     string
	listen   netip.AddrPort
	dump     string
	duration time.Duration
	verbose  bool
	capture  capture.Options
	fpsSet   bool // --fps was given, so a viewer must ask for the same rate
	standIn  string
}

func parse(fs *flag.FlagSet, args []string) (options, error) {
	var o options
	listen := fs.String(modeStream, "", "stream to the paired viewer from this private address and UDP port")
	pair := fs.Bool(modePair, false, "with --listen, approve one viewer within 60 seconds, then exit")
	forget := fs.Bool(modeForget, false, "remove the paired viewer and exit")
	fs.StringVar(&o.dump, modeDump, "", "write a raw Annex-B HEVC recording to this new file")
	list := fs.Bool(modeList, false, "list displays and exit")
	fs.Func(modeStandIn, "show or change the system-wide stand-in display resolution: status, 1440p or reset", func(value string) error {
		if o.standIn != "" {
			return errors.New("--stand-in-resolution may only be specified once")
		}
		switch value {
		case "status", "1440p", "reset":
			o.standIn = value
			return nil
		default:
			return errors.New("--stand-in-resolution must be status, 1440p or reset")
		}
	})
	fs.IntVar(&o.capture.Display, "display", 0, "display index from --list-displays; 0 is the main display")
	resolution := fs.String("resolution", "native", "output size: native, 1080p or 720p")
	fs.IntVar(&o.capture.FPS, "fps", 60, "capture frame rate, 1-60; streaming follows the viewer unless this is set")
	fs.IntVar(&o.capture.BitrateMbps, "bitrate", 100, "average bitrate in Mbps, 1-200; a viewer may ask for less")
	fs.DurationVar(&o.duration, "duration", 0, "record for this long from the first frame; 0 runs until Ctrl-C")
	fs.BoolVar(&o.verbose, "verbose", false, "show device fingerprints")
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	if fs.NArg() > 0 {
		return o, fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}

	var modes []string
	if *pair {
		modes = append(modes, modePair)
	} else if *listen != "" {
		modes = append(modes, modeStream)
	}
	if *forget {
		modes = append(modes, modeForget)
	}
	if o.dump != "" {
		modes = append(modes, modeDump)
	}
	if *list {
		modes = append(modes, modeList)
	}
	if o.standIn != "" {
		modes = append(modes, modeStandIn)
	}
	switch len(modes) {
	case 0:
		return o, errors.New("choose one of --listen, --forget, --dump-h265, --list-displays or --stand-in-resolution")
	case 1:
		o.mode = modes[0]
	default:
		return o, fmt.Errorf("--%s and --%s cannot be combined", modes[0], modes[1])
	}
	var err error
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "fps" {
			o.fpsSet = true
		}
		if err == nil && f.Name != o.mode && !slices.Contains(modeFlags[o.mode], f.Name) {
			err = fmt.Errorf("--%s cannot be used with --%s", f.Name, o.mode)
		}
	})
	if err != nil {
		return o, err
	}

	if o.mode == modeStream || o.mode == modePair {
		if o.listen, err = parseListen(*listen); err != nil {
			return o, err
		}
	}
	if o.mode == modeStream || o.mode == modeDump {
		if o.capture.Height, err = parseResolution(*resolution); err != nil {
			return o, err
		}
		if err = o.capture.Validate(); err != nil {
			return o, err
		}
	}
	if o.mode == modeDump && o.duration < 0 {
		return o, errors.New("--duration must not be negative")
	}
	return o, nil
}

// parseListen accepts one private address and a port. Transport enforces the
// same rule; this explains what to change.
func parseListen(s string) (netip.AddrPort, error) {
	addr, err := netip.ParseAddrPort(s)
	ip := addr.Addr()
	switch {
	case err != nil:
		return addr, fmt.Errorf("--listen needs this Mac's IP address and a port, such as 192.168.1.50:50000, not %q", s)
	case ip.Is4In6() || ip.Zone() != "":
		return addr, fmt.Errorf("--listen %s must be a plain IPv4 or IPv6 address without a zone", addr)
	case ip.IsUnspecified():
		return addr, fmt.Errorf("--listen %s would expose every network; use this Mac's private address, such as 192.168.1.50", addr)
	case !ip.IsPrivate():
		return addr, fmt.Errorf("--listen %s is not a private LAN address; use this Mac's address on the local network, such as 192.168.1.50", addr)
	case addr.Port() == 0:
		return addr, fmt.Errorf("--listen %s needs a port other than 0, such as 50000", addr)
	}
	return addr, nil
}

func run(o options) error {
	return runWithStandIn(o, standin.Run)
}

func runWithStandIn(o options, runStandIn func(string, io.Reader, io.Writer) error) error {
	switch o.mode {
	case modeStream:
		return stream(o)
	case modePair:
		return pair(o)
	case modeForget:
		return forget(os.Stdout)
	case modeList:
		return listDisplays(os.Stdout)
	case modeStandIn:
		return runStandIn(o.standIn, os.Stdin, os.Stdout)
	default:
		return dump(o)
	}
}

func dump(o options) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Create the file first so an existing recording is never overwritten
	// and no capture starts without somewhere to write.
	f, err := os.OpenFile(o.dump, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("create recording: %w", err)
	}
	c, err := capture.Start(o.capture)
	if err != nil {
		f.Close()
		os.Remove(o.dump)
		return err
	}
	w, h := c.Size()
	fmt.Fprintf(os.Stderr, "recording display %d at %dx%d, %d fps, %d Mbps to %s\n", o.capture.Display, w, h, o.capture.FPS, o.capture.BitrateMbps, o.dump)

	statsDone := make(chan struct{})
	statsCtx, stopStats := context.WithCancel(ctx)
	go func() {
		defer close(statsDone)
		reportStats(statsCtx, c, os.Stderr)
	}()
	frames, bytes, recErr := record(ctx, c.Next, f, o.duration)
	stopStats()
	<-statsDone
	c.Close()
	if err := f.Close(); recErr == nil {
		recErr = err
	}
	fmt.Fprintf(os.Stderr, "wrote %d frames, %.1f MB; %d dropped\n", frames, float64(bytes)/1e6, c.Stats().Drops)
	return recErr
}

func parseResolution(s string) (int, error) {
	switch s {
	case "native":
		return 0, nil
	case "1080p":
		return 1080, nil
	case "720p":
		return 720, nil
	}
	return 0, fmt.Errorf("--resolution must be native, 1080p or 720p, not %q", s)
}

func listDisplays(w io.Writer) error {
	ds, err := capture.Displays()
	if err != nil {
		return err
	}
	fmt.Fprintln(w, "index  display id  pixels")
	for _, d := range ds {
		main := ""
		if d.Main {
			main = "  main"
		}
		fmt.Fprintf(w, "%5d  %10d  %dx%d%s\n", d.Index, d.ID, d.Width, d.Height, main)
	}
	return nil
}

// record writes frames until the context ends or capture fails. It returns
// the frames and bytes written.
func record(ctx context.Context, next func(context.Context) (capture.Frame, error), f io.Writer, duration time.Duration) (frames, bytes int, err error) {
	w := bufio.NewWriterSize(f, 1<<20)
	for {
		fr, err := next(ctx)
		if err != nil {
			flushErr := w.Flush()
			if ctx.Err() != nil {
				return frames, bytes, flushErr
			}
			return frames, bytes, err
		}
		if frames == 0 && duration > 0 {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, duration)
			defer cancel()
		}
		n, err := w.Write(fr.Payload)
		fr.Release()
		bytes += n
		if err != nil {
			return frames, bytes, fmt.Errorf("write recording: %w", err)
		}
		frames++
	}
}

// reportStats prints one line of statistics per second.
func reportStats(ctx context.Context, c *capture.Capturer, w io.Writer) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	prev := c.Stats()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		s := c.Stats()
		fmt.Fprintln(w, statsLine(prev, s))
		prev = s
	}
}

// statsLine describes the second between two snapshots: fps, Mbps, average
// encode time, IDRs and drops.
func statsLine(prev, s capture.Stats) string {
	frames := s.Frames - prev.Frames
	encode := 0.0
	if frames > 0 {
		encode = float64((s.EncodeTime-prev.EncodeTime)/time.Microsecond) / float64(frames) / 1000
	}
	return fmt.Sprintf("%3d fps | %6.1f Mbps | encode %5.1f ms | IDR %d | drops %d",
		frames, float64(s.Bytes-prev.Bytes)*8/1e6, encode, s.IDRs-prev.IDRs, s.Drops-prev.Drops)
}
