package transport

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"freeair/internal/baseline"
	"freeair/pkg/proto"
)

// Keep performance gates out of the instrumented race suite. The short
// default trial still uses the production codec, sender and decoder path.
func TestReplay(t *testing.T) {
	full := os.Getenv("FREEAIR_REPLAY") == "1"
	n := 1
	if full {
		n = 30
	}
	for _, kind := range []string{"steady", "middle", "tail", "blackout50", "blackout200"} {
		t.Run(kind, func(t *testing.T) {
			if kind == "steady" {
				replay(t, kind, full)
				return
			}
			times := make([]time.Duration, n)
			unconfirmed := 0
			for i := range times {
				// A loss fault can land on a non-video datagram, such as a
				// path MTU probe. Report such trials separately and repeat
				// them rather than count an unconfirmed injection.
				for attempt := 1; ; attempt++ {
					confirmed := true
					t.Run(fmt.Sprintf("%d/%d", i+1, attempt), func(t *testing.T) {
						times[i], confirmed = replay(t, kind, full)
					})
					if t.Failed() {
						return
					}
					if confirmed {
						break
					}
					unconfirmed++
					if attempt == maxReplayAttempts {
						t.Fatalf("trial %d: fault unconfirmed after %d attempts", i+1, attempt)
					}
				}
			}
			if unconfirmed > 0 {
				t.Logf("%s repeated %d trials with unconfirmed injection", kind, unconfirmed)
			}
			slices.Sort(times)
			p95 := times[(95*n+99)/100-1]
			t.Logf("%s n=%d median=%v p95=%v max=%v", kind, n, (times[(n-1)/2]+times[n/2])/2, p95, times[n-1])
			if full && p95 > 250*time.Millisecond {
				t.Errorf("recovery target missed")
			}
		})
	}
}

const maxReplayAttempts = 5

// replay runs one trial. It reports false when qlog shows the fault did not
// hit the targeted video bytes.
func replay(t *testing.T, kind string, full bool) (time.Duration, bool) {
	t.Helper()
	a, b := paired(t)
	h, c := loopSocket(t), loopSocket(t)
	ctx, cancel := context.WithTimeout(t.Context(), 80*time.Second)
	defer cancel()
	relay, err := baseline.NewRelay(baseline.RelayConfig{BandwidthBPS: 1e9, OneWayDelay: time.Millisecond, QueueBytes: 8 << 20})
	if err != nil {
		t.Fatal(err)
	}
	defer relay.Close()
	if err := relay.SetHostAddr(h.udp.LocalAddr()); err != nil {
		t.Fatal(err)
	}
	hc, cc := quicConfig(true, false), quicConfig(false, false)
	dir := ""
	if kind != "steady" {
		dir = t.TempDir()
		hc.Tracer = baseline.QlogTracer(dir)
		cc.Tracer = baseline.QlogTracer(dir)
	}
	l, err := a.listen(h, false, hc)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	client, err := b.dial(ctx, c, relay.ClientAddr().(*net.UDPAddr).AddrPort(), false, cc)
	if err != nil {
		t.Fatal(err)
	}
	server, err := l.Accept(ctx)
	if err != nil {
		t.Fatal(err)
	}
	count := 6
	if full {
		count = 120
		if kind == "steady" {
			count = 3600
		}
	}
	idr, delta, tail := accessUnit(1_000_000, true), accessUnit(205686, false), accessUnit(380, false)
	// Payloads are immutable throughout the trial. Encode each frame's ID
	// in its timestamp as well, to detect any mismatched records.
	payload := func(i int) []byte {
		if i == count+1 {
			if kind == "tail" {
				return tail
			}
			return idr
		}
		if (i-1)%300 == 0 {
			return idr
		}
		return delta
	}
	type completion struct {
		id int
		at time.Time
	}
	decoded := make(chan completion, 4)
	decoder := &testDecoder{decode: func(cfg proto.SessionConfig, f proto.Frame) error {
		if f.PTSMicros != f.FrameID*16667 || !bytes.Equal(payload(int(f.FrameID)), f.Payload) {
			return fmt.Errorf("bad payload %d", f.FrameID)
		}
		select {
		case decoded <- completion{int(f.FrameID), time.Now()}:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}}
	var elapsed time.Duration
	src := producer(func(ctx context.Context, s *Sender, refresh <-chan struct{}, reports <-chan proto.Status) error {
		start := time.Now()
		send := func(i int) error {
			return s.Send(ctx, initialConfig, proto.Frame{FrameID: uint64(i), PTSMicros: uint64(i) * 16667, Payload: payload(i)}, nil)
		}
		wait := func(i int) (time.Time, error) {
			select {
			case got := <-decoded:
				if got.id != i {
					return time.Time{}, fmt.Errorf("got %d want %d", got.id, i)
				}
				return got.at, nil
			case <-refresh:
				return time.Time{}, fmt.Errorf("unexpected refresh at frame %d", i)
			case <-ctx.Done():
				return time.Time{}, ctx.Err()
			case <-time.After(2 * time.Second):
				return time.Time{}, fmt.Errorf("missing frame %d", i)
			}
		}
		for i := 1; i <= count; i++ {
			time.Sleep(time.Until(start.Add(time.Duration(i-1) * time.Second / 60)))
			if err := send(i); err != nil {
				return err
			}
			if _, err := wait(i); err != nil {
				return err
			}
		}
		time.Sleep(time.Until(start.Add(time.Duration(count) * time.Second / 60)))
		if kind == "steady" {
			elapsed = time.Since(start)
			if full && elapsed > 61*time.Second {
				return fmt.Errorf("throughput below budget: %v", elapsed)
			}
		} else {
			var fault baseline.Fault
			switch kind {
			case "middle":
				fault = baseline.Fault{DropFinal: true, MinDropBytes: 400, AfterHostBytes: 500000}
			case "tail":
				fault = baseline.Fault{DropFinal: true, MinDropBytes: 380}
			case "blackout50":
				fault = baseline.Fault{Blackout: true, BlackoutFor: 50 * time.Millisecond}
			case "blackout200":
				fault = baseline.Fault{Blackout: true, BlackoutFor: 200 * time.Millisecond}
			}
			relay.SetFault(fault)
			if err := send(count + 1); err != nil {
				return err
			}
			at, err := wait(count + 1)
			if err != nil {
				return err
			}
			stats := relay.Stats()
			restored := stats.DroppedAt
			if fault.Blackout {
				restored = stats.BlackoutReopenedAt
			}
			elapsed = at.Sub(restored)
			if stats.DroppedDatagrams == 0 || elapsed < 0 {
				return fmt.Errorf("invalid fault %+v", stats)
			}
		}
		idle := 120 * time.Millisecond
		if kind == "steady" {
			idle = 2 * time.Second
		}
		select {
		case <-refresh:
			return fmt.Errorf("idle refresh")
		case <-time.After(idle):
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	done := make(chan error, 1)
	go func() { done <- b.view(ctx, client, testHello, decoder) }()
	e := a.host(ctx, server, src, func() {})
	cancel()
	v := <-done
	if e != nil {
		t.Fatalf("host %v, viewer %v", e, v)
	}
	stats := relay.Stats()
	if stats.QueueOverflows+stats.WriteErrors != 0 {
		t.Fatal(stats)
	}
	if dir != "" && !verifyLoss(t, dir, kind, count) {
		return elapsed, false
	}
	if kind == "steady" {
		t.Logf("frames=%d duration=%v peak relay=%d buffers=%+v", count, elapsed, stats.PeakQueuedBytes, h.buffers)
	}
	return elapsed, true
}

// verifyLoss fails the test on unrepaired video and reports whether the
// expected video range was dropped.
func verifyLoss(t *testing.T, dir, kind string, count int) bool {
	t.Helper()
	open := func(side string) *os.File {
		names, err := filepath.Glob(filepath.Join(dir, "*_"+side+".sqlog"))
		if err != nil || len(names) != 1 {
			t.Fatalf("missing %s trace", side)
		}
		f, err := os.Open(names[0])
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { f.Close() })
		return f
	}
	e, err := baseline.CompareQlog(open("server"), open("client"))
	if err != nil {
		t.Fatal(err)
	}
	if len(e.MissingStreamRanges) > 0 {
		t.Fatal("unrepaired video", e.MissingStreamRanges)
	}
	for _, r := range e.DroppedStreamRanges {
		switch kind {
		case "tail":
			end := int64(4 + 20*count + 1000000 + (count-1)*205686 + 400)
			if r.StreamID == 3 && r.End == end {
				return true
			}
		case "middle":
			if r.StreamID == 7 && r.Start > 400000 && r.End < 600000 {
				return true
			}
		default:
			if r.StreamID == 7 && r.Start == 0 {
				return true
			}
		}
	}
	t.Logf("expected %s loss, saw %v", kind, e.DroppedStreamRanges)
	return false
}
