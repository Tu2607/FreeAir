package baseline

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"sync"

	"github.com/quic-go/quic-go"
	_ "github.com/quic-go/quic-go/qlog"
	"github.com/quic-go/quic-go/qlogwriter"
)

type flushCloser struct {
	f    *os.File
	w    *bufio.Writer
	once sync.Once
	err  error
}

func (w *flushCloser) Write(p []byte) (int, error) { return w.w.Write(p) }
func (w *flushCloser) Close() error {
	w.once.Do(func() {
		w.err = w.w.Flush()
		if e := w.f.Close(); w.err == nil {
			w.err = e
		}
	})
	return w.err
}

// QlogTracer returns a quic-go tracer that writes one <connection>_<side>.sqlog
// file per connection. The caller owns the directory and should remove trial
// output only after extracting evidence.
func QlogTracer(dir string) func(context.Context, bool, quic.ConnectionID) qlogwriter.Trace {
	return func(_ context.Context, client bool, id quic.ConnectionID) qlogwriter.Trace {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil
		}
		side := "server"
		if client {
			side = "client"
		}
		f, err := os.OpenFile(filepath.Join(dir, fmt.Sprintf("%s_%s.sqlog", id, side)), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
		if err != nil {
			return nil
		}
		seq := qlogwriter.NewConnectionFileSeq(&flushCloser{f: f, w: bufio.NewWriter(f)}, client, id)
		go seq.Run()
		return seq
	}
}

type qlogRecord struct {
	Name string `json:"name"`
	Data struct {
		Header struct {
			PacketType   string `json:"packet_type"`
			PacketNumber int64  `json:"packet_number"`
		} `json:"header"`
		Frames []struct {
			Type     string `json:"frame_type"`
			StreamID int64  `json:"stream_id"`
			Offset   int64  `json:"offset"`
			Length   int64  `json:"length"`
		} `json:"frames"`
	} `json:"data"`
}
type streamRange struct{ stream, start, end int64 }

// QlogComparison correlates sender packet numbers against the receiver's
// packet numbers and reports stream ranges never observed at the receiver.
// Packet-number gaps remain evidence of lost UDP datagrams even when a PTO
// repairs their stream bytes before qlog emits packet_lost.
type QlogComparison struct {
	SentPackets, ReceivedPackets           int
	MissingPacketNumbers                   []string
	SentStreamRanges, ReceivedStreamRanges int
	DroppedStreamRanges                    []StreamRange
	MissingStreamRanges                    []StreamRange
}
type StreamRange struct{ StreamID, Start, End int64 }

func readQlog(r io.Reader, visit func(qlogRecord)) error {
	s := bufio.NewScanner(r)
	s.Buffer(make([]byte, 4096), 4<<20)
	for s.Scan() {
		line := s.Text()
		if len(line) > 0 && line[0] == '\x1e' {
			line = line[1:]
		}
		var rec qlogRecord
		if json.Unmarshal([]byte(line), &rec) == nil {
			visit(rec)
		}
	}
	return s.Err()
}

// CompareQlog compares the host sender trace with the client receiver trace.
// It uses packet numbers to detect dropped datagrams, independent of loss
// declaration timing, and stream offsets to detect unrepaired byte ranges.
func CompareQlog(sender, receiver io.Reader) (QlogComparison, error) {
	var out QlogComparison
	type packetKey struct {
		typ    string
		number int64
	}
	sentPK := map[packetKey]bool{}
	recvPK := map[packetKey]bool{}
	packetRanges := map[packetKey][]StreamRange{}
	var sentRanges, recvRanges []StreamRange
	collect := func(r io.Reader, sent bool) error {
		return readQlog(r, func(rec qlogRecord) {
			if rec.Name != "transport:packet_sent" && rec.Name != "transport:packet_received" {
				return
			}
			key := packetKey{rec.Data.Header.PacketType, rec.Data.Header.PacketNumber}
			if sent {
				if rec.Name != "transport:packet_sent" {
					return
				}
				sentPK[key] = true
				for _, f := range rec.Data.Frames {
					if f.Type == "stream" && f.Length > 0 {
						rg := StreamRange{f.StreamID, f.Offset, f.Offset + f.Length}
						sentRanges = append(sentRanges, rg)
						packetRanges[key] = append(packetRanges[key], rg)
					}
				}
			} else {
				if rec.Name != "transport:packet_received" {
					return
				}
				recvPK[key] = true
				for _, f := range rec.Data.Frames {
					if f.Type == "stream" && f.Length > 0 {
						recvRanges = append(recvRanges, StreamRange{f.StreamID, f.Offset, f.Offset + f.Length})
					}
				}
			}
		})
	}
	if err := collect(sender, true); err != nil {
		return out, err
	}
	if err := collect(receiver, false); err != nil {
		return out, err
	}
	out.SentPackets = len(sentPK)
	out.ReceivedPackets = len(recvPK)
	for k := range sentPK {
		if !recvPK[k] {
			out.MissingPacketNumbers = append(out.MissingPacketNumbers, fmt.Sprintf("%s:%d", k.typ, k.number))
			out.DroppedStreamRanges = append(out.DroppedStreamRanges, packetRanges[k]...)
		}
	}
	sort.Strings(out.MissingPacketNumbers)
	out.SentStreamRanges = len(sentRanges)
	out.ReceivedStreamRanges = len(recvRanges)
	merged := mergeStreamRanges(recvRanges)
	for _, sr := range sentRanges {
		if !rangeCovered(sr, merged) {
			out.MissingStreamRanges = append(out.MissingStreamRanges, sr)
		}
	}
	out.DroppedStreamRanges = mergeStreamRanges(out.DroppedStreamRanges)
	return out, nil
}
func mergeStreamRanges(in []StreamRange) []StreamRange {
	if len(in) == 0 {
		return nil
	}
	ranges := append([]StreamRange(nil), in...)
	sort.Slice(ranges, func(i, j int) bool {
		if ranges[i].StreamID != ranges[j].StreamID {
			return ranges[i].StreamID < ranges[j].StreamID
		}
		if ranges[i].Start != ranges[j].Start {
			return ranges[i].Start < ranges[j].Start
		}
		return ranges[i].End < ranges[j].End
	})
	out := ranges[:1]
	for _, r := range ranges[1:] {
		last := &out[len(out)-1]
		if last.StreamID == r.StreamID && r.Start <= last.End {
			if r.End > last.End {
				last.End = r.End
			}
		} else {
			out = append(out, r)
		}
	}
	return out
}
func rangeCovered(target StreamRange, have []StreamRange) bool {
	i := sort.Search(len(have), func(i int) bool {
		return have[i].StreamID > target.StreamID || (have[i].StreamID == target.StreamID && have[i].End > target.Start)
	})
	if i >= len(have) {
		return false
	}
	r := have[i]
	return r.StreamID == target.StreamID && r.Start <= target.Start && r.End >= target.End
}
