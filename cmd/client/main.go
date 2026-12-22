// Command freeair-client views a FreeAir host's screen on Windows.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/netip"
	"os"
	"os/signal"
	"runtime"
	"syscall"

	"freeair/internal/clientwin"
	"freeair/internal/credstore"
	"freeair/internal/pairing"
	"freeair/internal/transport"
	"freeair/pkg/proto"
)

// The window's message loop must stay on the main thread.
func init() { runtime.LockOSThread() }

func main() {
	err := run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
	switch {
	case err == nil, errors.Is(err, flag.ErrHelp):
	default:
		fmt.Fprintln(os.Stderr, "freeair-client:", pairing.Printable(err.Error()))
		os.Exit(1)
	}
}

type options struct {
	addr         netip.AddrPort
	pair         bool
	forget       bool
	verbose      bool
	bufferFrames int
	fullscreen   bool
	vsync        bool
	integerScale bool
	titleStats   bool
	fps          int
	bitrate      int
}

// parseOptions accepts exactly one mode: streaming, --pair or --forget.
func parseOptions(args []string, usage io.Writer) (options, error) {
	var o options
	fs := flag.NewFlagSet("freeair-client", flag.ContinueOnError)
	fs.SetOutput(usage)
	host := fs.String("host", "", "host `address`, as private-ip:port")
	fs.BoolVar(&o.pair, "pair", false, "pair with the host, then exit")
	fs.BoolVar(&o.forget, "forget", false, "remove the paired host, then exit")
	fs.BoolVar(&o.verbose, "verbose", false, "show full key fingerprints while pairing")
	fs.IntVar(&o.bufferFrames, "buffer-frames", 1, "playback delay in frames, 0-2")
	fs.BoolVar(&o.fullscreen, "fullscreen", false, "start in borderless fullscreen")
	fs.BoolVar(&o.vsync, "vsync", false,
		"wait for vertical sync; on displays at or below 60 Hz this can add steadily growing delay")
	fs.BoolVar(&o.integerScale, "integer-scale", true, "show the picture pixel for pixel when it fits")
	fs.BoolVar(&o.titleStats, "title-stats", true, "show statistics in the window title")
	fs.IntVar(&o.fps, "fps", 60, "requested frame rate, 1-60")
	fs.IntVar(&o.bitrate, "bitrate", 100, "requested bitrate in Mbps, 1-200")
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	if fs.NArg() > 0 {
		return o, fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}

	set := map[string]bool{}
	var streaming string // a streaming-only flag that was given
	fs.Visit(func(f *flag.Flag) {
		set[f.Name] = true
		switch f.Name {
		case "host", "pair", "forget", "verbose":
		default:
			streaming = f.Name
		}
	})
	switch {
	case o.pair && o.forget:
		return o, errors.New("--pair and --forget cannot be combined")
	case (o.pair || o.forget) && streaming != "":
		return o, fmt.Errorf("--%s applies only to streaming", streaming)
	case o.forget && set["host"]:
		return o, errors.New("--forget does not take --host")
	case o.forget:
		return o, nil
	case *host == "":
		return o, errors.New("--host is required")
	}

	addr, err := netip.ParseAddrPort(*host)
	if err != nil || !addr.Addr().IsPrivate() || addr.Addr().Zone() != "" || addr.Port() == 0 {
		return o, fmt.Errorf("--host %q must be a private IP address and port, such as 192.168.1.50:50000", *host)
	}
	o.addr = addr
	switch {
	case o.bufferFrames < 0 || o.bufferFrames > 2:
		return o, errors.New("--buffer-frames must be 0, 1 or 2")
	case o.fps < 1 || o.fps > 60:
		return o, errors.New("--fps must be from 1 to 60")
	case o.bitrate < 1 || o.bitrate > 200:
		return o, errors.New("--bitrate must be from 1 to 200")
	}
	return o, nil
}

func run(args []string, in io.Reader, out, usage io.Writer) error {
	o, err := parseOptions(args, usage)
	if err != nil {
		return err
	}
	store, err := credstore.Open(credstore.Client)
	if err != nil {
		return err
	}
	if o.forget {
		removed, err := store.Forget()
		if err != nil {
			return err
		}
		if removed {
			fmt.Fprintln(out, "forgot the paired host")
		} else {
			fmt.Fprintln(out, "no host is paired")
		}
		return nil
	}
	if !o.pair {
		if _, err := store.Pins().Load(); errors.Is(err, transport.ErrNotFound) {
			return errors.New("no host is paired; run with --host <ip:port> --pair first")
		} else if err != nil {
			return err
		}
	}
	name, err := os.Hostname()
	if err != nil {
		name = "freeair-client"
	}
	device, err := store.OpenDevice(name)
	if err != nil {
		return err
	}
	if o.pair {
		return pair(o, device, in, out)
	}

	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(signals)
	go func() {
		select {
		case <-signals:
			signal.Stop(signals) // a second Ctrl-C ends a stuck teardown
			cancel(errUserQuit)
		case <-ctx.Done():
		}
	}()

	hello := proto.Hello{Codec: "hevc", Chroma: "420-10bit", FPS: uint32(o.fps), BitrateMbps: uint32(o.bitrate)}
	return stream(ctx, cancel, o, backend{
		newWindow: func(w clientwin.WindowOptions) (window, error) {
			created, err := clientwin.NewWindow(w)
			if err != nil {
				return nil, err
			}
			return created, nil
		},
		newPlayer: func(open func() (clientwin.Renderer, error), p clientwin.PlayerOptions) (player, error) {
			created, err := clientwin.NewPlayer(open, p)
			if err != nil {
				return nil, err
			}
			return created, nil
		},
		view: func(ctx context.Context, decoder transport.Decoder) error {
			fmt.Fprintf(out, "connecting to %s; the window opens with the first picture\n", o.addr)
			_, err := device.View(ctx, o.addr, hello, decoder)
			return err
		},
		out: out,
	})
}

func pair(o options, device *transport.Device, in io.Reader, out io.Writer) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	fmt.Fprintf(out, "pairing with %s\n", o.addr)
	if err := device.PairClient(ctx, o.addr, pairing.Prompt(in, out, o.verbose)); err != nil {
		if errors.Is(err, transport.ErrKeyReplacement) {
			return fmt.Errorf("%w; run freeair-client --forget first, then pair again", err)
		}
		return fmt.Errorf("pair: %w", err)
	}
	fmt.Fprintln(out, "paired; once the host has approved too, run again without --pair")
	return nil
}
