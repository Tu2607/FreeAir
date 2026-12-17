// Command freeair-host captures a Mac display as hardware HEVC Main10.
// Milestone 2 records to a local Annex-B file; streaming arrives in Milestone 4.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"freeair/internal/capture"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "freeair-host:", err)
		os.Exit(1)
	}
}

func run() error {
	dump := flag.String("dump-h265", "", "write a raw Annex-B HEVC recording to this new file")
	display := flag.Int("display", 0, "display index from --list-displays; 0 is the main display")
	resolution := flag.String("resolution", "native", "output size: native, 1080p or 720p")
	fps := flag.Int("fps", 60, "capture frame rate, 1-60")
	bitrate := flag.Int("bitrate", 100, "average bitrate in Mbps, 1-200")
	duration := flag.Duration("duration", 0, "record for this long from the first frame; 0 runs until Ctrl-C")
	list := flag.Bool("list-displays", false, "list displays and exit")
	flag.Parse()
	if flag.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", flag.Arg(0))
	}
	if *list {
		return listDisplays(os.Stdout)
	}
	if *dump == "" {
		return errors.New("--dump-h265 is required; streaming to a client arrives in Milestone 4")
	}
	height, err := parseResolution(*resolution)
	if err != nil {
		return err
	}
	if *duration < 0 {
		return errors.New("--duration must not be negative")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Create the file first so an existing recording is never overwritten
	// and no capture starts without somewhere to write.
	f, err := os.OpenFile(*dump, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("create recording: %w", err)
	}
	c, err := capture.Start(capture.Options{Display: *display, Height: height, FPS: *fps, BitrateMbps: *bitrate})
	if err != nil {
		f.Close()
		os.Remove(*dump)
		return err
	}
	w, h := c.Size()
	fmt.Fprintf(os.Stderr, "recording display %d at %dx%d, %d fps, %d Mbps to %s\n", *display, w, h, *fps, *bitrate, *dump)

	statsDone := make(chan struct{})
	statsCtx, stopStats := context.WithCancel(ctx)
	go func() {
		defer close(statsDone)
		reportStats(statsCtx, c, os.Stderr)
	}()
	frames, bytes, recErr := record(ctx, c.Next, f, *duration)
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

// reportStats prints one line per second: fps, Mbps, average encode time,
// IDRs and drops during that second.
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
		frames := s.Frames - prev.Frames
		encode := 0.0
		if frames > 0 {
			encode = float64((s.EncodeTime-prev.EncodeTime)/time.Microsecond) / float64(frames) / 1000
		}
		fmt.Fprintf(w, "%3d fps | %6.1f Mbps | encode %5.1f ms | IDR %d | drops %d\n",
			frames, float64(s.Bytes-prev.Bytes)*8/1e6, encode, s.IDRs-prev.IDRs, s.Drops-prev.Drops)
		prev = s
	}
}
