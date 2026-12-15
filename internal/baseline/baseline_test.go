package baseline

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	quic "github.com/quic-go/quic-go"
)

type result struct {
	TeardownNS, CloseNS, ReconnectNS                       int64
	origin                                                 time.Time
	Scenario                                               string
	Trial                                                  int
	RecoveryPath                                           string
	RecoveryMS, StreamSeconds, MaxRecordMS                 float64
	RefreshCount, PeakRelayBytes, PeakPictureBytes         int
	FaultOnsetNS, RelayReopenNS, EvidenceNS, FirstDecodeNS int64
	RequestNS, ReceiptNS                                   []int64
	Drops                                                  uint64
	Lost                                                   []StreamRange
}

func TestBaseline(t *testing.T) {
	if os.Getenv("FREEAIR_BASELINE") != "1" {
		t.Skip("opt-in experiment")
	}
	n := 30
	if s := os.Getenv("FREEAIR_TRIALS"); s != "" {
		v, e := strconv.Atoi(s)
		if e != nil || v < 1 {
			t.Fatal("invalid trials")
		}
		n = v
	}
	for _, s := range strings.Fields("healthy large-picture drop-middle drop-final blackout-50ms blackout-200ms control-refresh large-refresh idle-refresh broken retry retry-75ms repair-first replacement-first prewrite exhausted") {
		t.Run(s, func(t *testing.T) {
			count := n
			if s == "idle-refresh" || s == "healthy" || s == "control-refresh" || strings.HasPrefix(s, "large") {
				count = 1
			}
			for i := 1; i <= count; i++ {
				row := result{Scenario: s, Trial: i, origin: time.Now()}
				if err := trial(t, &row); err != nil {
					t.Fatalf("trial %d: %v", i, err)
				}
				if err := json.NewEncoder(os.Stdout).Encode(row); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func trial(t *testing.T, r *result) error {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	relay, e := NewRelay(RelayConfig{BandwidthBPS: 1e9, OneWayDelay: time.Millisecond, QueueBytes: 8 << 20})
	if e != nil {
		return e
	}
	defer relay.Close()
	s := r.Scenario
	fault := strings.HasPrefix(s, "drop-") || strings.HasPrefix(s, "blackout-")
	dir := ""
	if fault {
		dir = t.TempDir()
	}
	ids, e := newIdentities()
	if e != nil {
		return e
	}
	h, c, closeAll, e := connect(ctx, relay, dir, ids)
	if e != nil {
		return e
	}
	stop := context.AfterFunc(ctx, func() { h.conn.CloseWithError(1, "timeout") })
	defer stop()
	defer func() {
		if closeAll != nil {
			closeAll()
		}
	}()
	go statusPings(ctx, c.control)
	control := s == "healthy" || s == "control-refresh"
	large := strings.HasPrefix(s, "large")
	frames := 120
	if control {
		frames = 3600
	}
	if control || large || fault || s == "idle-refresh" {
		go io.Copy(io.Discard, h.control)
	}
	if e = motion(ctx, h, c, frames, r); e != nil {
		return e
	}
	switch {
	case s == "idle-refresh":
	case control:
		time.Sleep(2 * time.Second)
	case large:
		p := makePicture(121, maxPictureBytes)
		start := time.Now()
		if e = sendGOP(ctx, h, c, p.id, p, r); e != nil {
			return e
		}
		r.RecoveryMS = float64(time.Since(start)) / 1e6
		r.PeakPictureBytes = len(p.data)
	case fault:
		if e = loss(ctx, relay, h, c, r); e != nil {
			return e
		}
	default:
		if e = runRefresh(ctx, s, h, c, r); e != nil {
			return e
		}
	}
	// The harness holds at most one source and one replacement per endpoint.
	if r.PeakPictureBytes > maxPictureStore-maxPictureBytes {
		return fmt.Errorf("replacement reserve exhausted")
	}
	stats := relay.Stats()
	r.PeakRelayBytes = stats.PeakQueuedBytes
	if stats.QueueOverflows+stats.WriteErrors != 0 {
		return fmt.Errorf("invalid relay stats %+v", stats)
	}
	closeAll()
	closeAll = nil
	if s == "exhausted" {
		r.CloseNS = time.Since(r.origin).Nanoseconds() - r.TeardownNS
		fresh, err := NewRelay(relay.cfg)
		if err != nil {
			return err
		}
		defer fresh.Close()
		begin := time.Now()
		server, client, finish, err := connect(ctx, fresh, "", ids)
		if err != nil {
			return err
		}
		defer finish()
		r.ReconnectNS = time.Since(begin).Nanoseconds()
		if server.conn.ConnectionState().TLS.DidResume || client.conn.ConnectionState().TLS.DidResume {
			return fmt.Errorf("unexpected TLS resumption")
		}
	}
	if fault {
		return prove(dir, r)
	}
	return nil
}

// Drain the FIN so the sender can open the next GOP.
func finish(in *quic.ReceiveStream) error {
	var b [1]byte
	if _, e := in.Read(b[:]); e != io.EOF {
		return fmt.Errorf("expected stream end, got %v", e)
	}
	return nil
}

func motion(ctx context.Context, h, c *endpoint, n int, r *result) error {
	start := time.Now()

	for base := 0; base < n; base += 300 {
		out, e := h.conn.OpenUniStreamSync(ctx)
		if e != nil {
			return e
		}
		var in *quic.ReceiveStream
		for i := base; i < min(base+300, n); i++ {
			size := 205686
			if i == base {
				size = 1000000
			}
			p := makePicture(uint64(i+1), size)
			r.PeakPictureBytes = max(r.PeakPictureBytes, len(p.data))
			time.Sleep(time.Until(start.Add(time.Duration(i) * time.Second / 60)))
			begin := time.Now()
			done := make(chan error, 1)
			go func() { done <- writePicture(out, p) }()
			if in == nil {
				in, e = c.conn.AcceptUniStream(ctx)
				if e != nil {
					return e
				}
			}
			got, e := controlledRead(in, c, r)
			if e != nil {
				return e
			}
			if got.id != p.id {
				return fmt.Errorf("wrong frame %d", got.id)
			}
			if e = <-done; e != nil {
				return e
			}
			r.MaxRecordMS = max(r.MaxRecordMS, float64(time.Since(begin))/1e6)
		}
		if r.Scenario == "idle-refresh" {
			// Keep the final GOP open while the decoder awaits the next header.
			pending := make(chan error, 1)
			go func() { _, err := controlledRead(in, c, r); pending <- err }()
			time.Sleep(2 * time.Second)
			if err := out.Close(); err != nil {
				return err
			}
			if err := <-pending; err != io.EOF {
				return fmt.Errorf("idle read: %v", err)
			}
			continue
		}
		if e = out.Close(); e != nil {
			return e
		}
		if e = finish(in); e != nil {
			return e
		}
	}
	time.Sleep(time.Until(start.Add(time.Duration(n) * time.Second / 60)))
	r.StreamSeconds = time.Since(start).Seconds()
	return nil
}

func loss(ctx context.Context, relay *Relay, h, c *endpoint, r *result) error {
	out, e := h.conn.OpenUniStreamSync(ctx)
	if e != nil {
		return e
	}
	p := makePicture(121, 1000000)
	var hdr [12]byte
	binary.BigEndian.PutUint64(hdr[:8], p.id)
	binary.BigEndian.PutUint32(hdr[8:], uint32(len(p.data)))
	var in *quic.ReceiveStream
	var received []byte
	cut := 0
	if strings.HasPrefix(r.Scenario, "drop") {
		received = make([]byte, len(p.data))
		cut = len(p.data) / 2
		if r.Scenario == "drop-final" {
			cut = len(p.data) - 400
		}
		done := make(chan error, 1)
		go func() {
			_, err := out.Write(hdr[:])
			if err == nil {
				_, err = out.Write(p.data[:cut])
			}
			done <- err
		}()
		in, e = c.conn.AcceptUniStream(ctx)
		if e != nil {
			return e
		}
		r.EvidenceNS = time.Since(r.origin).Nanoseconds()
		var b [12]byte
		if _, e = io.ReadFull(in, b[:]); e != nil || hdr != b {
			return fmt.Errorf("header mismatch %v", e)
		}
		if _, e = io.ReadFull(in, received[:cut]); e != nil {
			return e
		}
		if e = <-done; e != nil {
			return e
		}
		relay.SetFault(Fault{DropFinal: true, MinDropBytes: 400})
	} else {
		d := 50 * time.Millisecond
		if r.Scenario == "blackout-200ms" {
			d = 200 * time.Millisecond
		}
		relay.SetFault(Fault{Blackout: true, BlackoutFor: d})
	}
	done := make(chan error, 1)
	go func() {
		var err error
		if cut == 0 {
			err = writePicture(out, p)
		} else {
			_, err = out.Write(p.data[cut:])
		}
		if err == nil {
			err = out.Close()
		}
		done <- err
	}()
	if cut == 0 {
		in, e = c.conn.AcceptUniStream(ctx)
		if e != nil {
			return e
		}
		r.EvidenceNS = time.Since(r.origin).Nanoseconds()
		got, err := readPicture(in)
		if err != nil {
			return err
		}
		if got.id != 121 {
			return fmt.Errorf("wrong ID")
		}
	} else {
		if _, e = io.ReadFull(in, received[cut:]); e != nil {
			return e
		}
		if e = verifyPicture(p.id, received); e != nil {
			return e
		}
	}
	decoded := time.Now()
	if e = <-done; e != nil {
		return e
	}
	if e = finish(in); e != nil {
		return e
	}
	st := relay.Stats()
	r.Drops = st.DroppedDatagrams
	onset, reopen := st.DroppedAt, st.DroppedAt
	if cut == 0 {
		onset = st.FaultOnsetAt
		reopen = st.BlackoutReopenedAt
		if r.EvidenceNS < reopen.Sub(r.origin).Nanoseconds() {
			return fmt.Errorf("visible before reopening")
		}
	}
	if r.Drops == 0 || (cut != 0 && r.Drops != 1) || decoded.Before(reopen) {
		return fmt.Errorf("invalid fault %+v", st)
	}
	r.FaultOnsetNS = onset.Sub(r.origin).Nanoseconds()
	r.RelayReopenNS = reopen.Sub(r.origin).Nanoseconds()
	r.FirstDecodeNS = decoded.Sub(r.origin).Nanoseconds()
	r.RecoveryMS = float64(decoded.Sub(reopen)) / 1e6
	r.RecoveryPath = "repair"
	return nil
}

func prove(dir string, r *result) error {
	open := func(side string) (*os.File, error) {
		paths, e := filepath.Glob(filepath.Join(dir, "*_"+side+".sqlog"))
		if e != nil || len(paths) != 1 {
			return nil, fmt.Errorf("missing %s trace", side)
		}
		return os.Open(paths[0])
	}
	a, e := open("server")
	if e != nil {
		return e
	}
	defer a.Close()
	b, e := open("client")
	if e != nil {
		return e
	}
	defer b.Close()
	ev, e := CompareQlog(a, b)
	if e != nil {
		return e
	}
	if len(ev.MissingStreamRanges) > 0 {
		return fmt.Errorf("unrepaired ranges %v", ev.MissingStreamRanges)
	}
	for _, v := range ev.DroppedStreamRanges {
		if v.StreamID == 7 {
			r.Lost = append(r.Lost, v)
		}
	}
	for _, v := range r.Lost {
		switch r.Scenario {
		case "drop-middle":
			if v.Start == 500012 && v.End > 500012 {
				return nil
			}
		case "drop-final":
			if v.Start == 999612 && v.End == 1000012 {
				return nil
			}
		default:
			if v.Start == 0 {
				return nil
			}
		}
	}
	return fmt.Errorf("qlog did not confirm target loss: %v", r.Lost)
}
func sendGOP(ctx context.Context, host, client *endpoint, id uint64, p picture, trial ...*result) error {
	stream, err := host.conn.OpenUniStreamSync(ctx)
	if err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- writePicture(stream, p); _ = stream.Close() }()
	in, err := client.conn.AcceptUniStream(ctx)
	if err != nil {
		return err
	}
	var row *result
	if len(trial) > 0 {
		row = trial[0]
	}
	got, err := controlledRead(in, client, row)
	if err != nil {
		return err
	}
	if got.id != id {
		return fmt.Errorf("got frame %d, expected %d", got.id, id)
	}
	return <-done
}
func statusPings(ctx context.Context, stream *quic.Stream) {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			_, _ = stream.Write([]byte{0, 0, 0, 2, 'O', 'K'})
		}
	}
}

// A control run fails on the first false refresh. Arm only while a record
// is visible, so an idle interval can never expire a pending timer.
func controlledRead(in *quic.ReceiveStream, c *endpoint, r *result) (picture, error) {
	if r == nil || !strings.HasSuffix(r.Scenario, "-refresh") {
		return readPicture(in)
	}
	var first [1]byte
	if _, err := io.ReadFull(in, first[:]); err != nil {
		return picture{}, err
	}
	fired := make(chan struct{})
	timer := time.AfterFunc(100*time.Millisecond, func() {
		defer close(fired)
		_, _ = c.control.Write([]byte{0, 0, 0, 3, 'I', 'D', 'R'})
	})
	p, err := readPicture(io.MultiReader(bytes.NewReader(first[:]), in))
	if !timer.Stop() {
		<-fired
		r.RefreshCount++
		return picture{}, fmt.Errorf("unexpected healthy refresh on frame %d", p.id)
	}
	return p, err
}
