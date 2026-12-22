package transport

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"freeair/pkg/proto"
	"github.com/quic-go/quic-go"
)

const (
	initialPictureTimeout = 150 * time.Millisecond
	configWaitTimeout     = 100 * time.Millisecond
	readProgressTimeout   = 100 * time.Millisecond
	readHardTimeout       = 250 * time.Millisecond
	recoveryRetryDelay    = 75 * time.Millisecond
	recoveryDeadline      = 450 * time.Millisecond
	maxRecoveryAttempts   = 3
	maxGOPStreams         = 2
	maxPendingFrames      = 2
)

type recoveryState struct {
	active             bool
	attempts           int
	started            time.Time
	lastRequest        time.Time
	nextRetry          time.Time
	deadline           time.Time
	visibleReplacement bool
	reason             string
}

func (r *recoveryState) start(now time.Time, reason string) bool {
	if r.active {
		return false
	}
	r.active, r.attempts, r.started, r.lastRequest, r.nextRetry, r.deadline, r.visibleReplacement, r.reason = true, 1, now, now, now.Add(recoveryRetryDelay), now.Add(recoveryDeadline), false, reason
	return true
}
func (r *recoveryState) visible() {
	if r.active {
		r.visibleReplacement = true
		r.nextRetry = time.Time{}
	}
}
func (r *recoveryState) failed(now time.Time) {
	if r.active {
		r.visibleReplacement = false
		if r.attempts >= maxRecoveryAttempts {
			return
		}
		due := r.lastRequest.Add(recoveryRetryDelay)
		if due.Before(now) {
			due = now
		}
		r.nextRetry = due
	}
}
func (r *recoveryState) retryDue(now time.Time) bool {
	if !r.active || r.visibleReplacement || r.attempts >= maxRecoveryAttempts || r.nextRetry.IsZero() || now.Before(r.nextRetry) {
		return false
	}
	r.attempts++
	r.lastRequest = now
	if r.attempts < maxRecoveryAttempts {
		r.nextRetry = now.Add(recoveryRetryDelay)
	} else {
		r.nextRetry = time.Time{}
	}
	return true
}
func (r *recoveryState) expired(now time.Time) bool { return r.active && !now.Before(r.deadline) }
func (r *recoveryState) complete()                  { *r = recoveryState{} }

type gopReader struct {
	stream  *quic.ReceiveStream
	ctx     context.Context
	cancel  context.CancelFunc
	config  uint32
	until   time.Time
	resume  chan struct{}
	first   bool
	visible bool
	last    uint64
}

type receiveEvent struct {
	reader *gopReader
	kind   string
	config uint32
	frame  proto.Frame
	// arrival is when the complete picture was read, before any queueing.
	arrival time.Time
	err     error
}

// Each reader owns at most one picture until the decoder acknowledges it.
// Stream credit stays with that reader even if FIN has already arrived. depth
// always holds the queued pictures plus the one inside Decode.
func receive(parent context.Context, conn *quic.Conn, initial proto.SessionConfig, configs <-chan proto.SessionConfig, decoder Decoder, depth *atomic.Uint32, request func(proto.RequestIDR)) error {
	if conn == nil || decoder == nil || initial.ConfigID != 1 {
		return errors.New("invalid receiver arguments")
	}
	ctx, cancel := context.WithCancel(parent)
	var wg sync.WaitGroup
	readers := map[quic.StreamID]*gopReader{}
	events := make(chan receiveEvent)
	accepted := make(chan *quic.ReceiveStream)
	defer func() {
		cancel()
		for _, r := range readers {
			r.stream.CancelRead(0)
		}
		wg.Wait()
		depth.Store(0)
	}()
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			in, err := conn.AcceptUniStream(ctx)
			if err != nil {
				return
			}
			select {
			case accepted <- in:
			case <-ctx.Done():
				in.CancelRead(0)
				in.ReleaseStreamCredit()
				return
			}
		}
	}()
	active := initial
	var pending proto.SessionConfig
	var last uint64
	var committed quic.StreamID
	var recovering recoveryState
	var replacement *gopReader
	var stalled *gopReader
	firstDeadline := time.Now().Add(initialPictureTimeout)
	var queue []receiveEvent
	var decoding bool
	retire := func(r *gopReader) {
		// Only a live replacement can suppress retries. Preserve the original
		// request spacing, attempt count and recovery deadline on retirement.
		if r == replacement {
			replacement = nil
			recovering.failed(time.Now())
		}
		delete(readers, r.stream.StreamID())
		r.cancel()
		r.stream.CancelRead(0)
		for i, e := range queue {
			if e.reader == r {
				queue[i] = receiveEvent{}
				queue = append(queue[:i], queue[i+1:]...)
				break
			}
		}
	}
	ask := func() {
		if request != nil {
			request(proto.RequestIDR{LastCompleteFrameID: last, Reason: recovering.reason})
		}
	}
	viableReplacement := func(exclude *gopReader) *gopReader {
		var best *gopReader
		for _, cand := range readers {
			if cand == exclude || !cand.first || !cand.visible {
				continue
			}
			if exclude != nil && cand.stream.StreamID() <= exclude.stream.StreamID() {
				continue
			}
			if best == nil || cand.stream.StreamID() > best.stream.StreamID() {
				best = cand
			}
		}
		return best
	}
	recoverFrom := func(r *gopReader, reason string) {
		if cand := viableReplacement(r); cand != nil {
			if recovering.active {
				replacement = cand
				recovering.visible()
			}
			return
		}
		if recovering.start(time.Now(), reason) {
			stalled = r
			ask()
		} else if r != nil && replacement == r {
			replacement = nil
			recovering.failed(time.Now())
		}
	}
	for {
		if !decoding && len(queue) > 0 {
			ev := queue[0]
			queue[0] = receiveEvent{}
			queue = queue[1:]
			r := ev.reader
			if ev.frame.FrameID <= last || r.stream.StreamID() < committed {
				retire(r)
				continue
			}
			cfg := active
			if r.config != active.ConfigID {
				cfg = pending
			}
			if cfg.ConfigID != r.config {
				retire(r)
				recoverFrom(r, "unknown_configuration")
				continue
			}
			decoding = true
			wg.Add(1)
			go func() {
				defer wg.Done()
				err := decoder.Decode(ctx, cfg, ev.frame, ev.arrival)
				select {
				case events <- receiveEvent{kind: "decoded", reader: r, frame: proto.Frame{FrameID: ev.frame.FrameID}, err: err}:
				case <-ctx.Done():
				}
			}()
		}
		// A finished decode and the start of the next one update depth together.
		waiting := uint32(len(queue))
		if decoding {
			waiting++
		}
		depth.Store(waiting)
		next := firstDeadline
		earlier := func(d time.Time) {
			if !d.IsZero() && (next.IsZero() || d.Before(next)) {
				next = d
			}
		}
		for _, r := range readers {
			earlier(r.until)
		}
		earlier(recovering.nextRetry)
		earlier(recovering.deadline)
		var timer *time.Timer
		var tick <-chan time.Time
		if !next.IsZero() {
			timer = time.NewTimer(time.Until(next))
			tick = timer.C
		}
		select {
		case <-ctx.Done():
			if timer != nil {
				timer.Stop()
			}
			return ctx.Err()
		case <-conn.Context().Done():
			if timer != nil {
				timer.Stop()
			}
			return context.Cause(conn.Context())
		case <-tick:
			now := time.Now()
			if !firstDeadline.IsZero() && !now.Before(firstDeadline) {
				firstDeadline = time.Time{}
				recoverFrom(nil, "initial_picture_timeout")
			}
			for _, r := range readers {
				if !r.until.IsZero() && !now.Before(r.until) {
					retire(r)
					recoverFrom(r, "unknown_configuration")
				}
			}
			if recovering.expired(now) {
				return errors.New("recovery deadline exceeded")
			}
			if recovering.retryDue(now) {
				ask()
			}
		case cfg, ok := <-configs:
			if timer != nil {
				timer.Stop()
			}
			if !ok {
				configs = nil
				continue
			}
			expected := active.ConfigID + 1
			if pending.ConfigID != 0 {
				expected = pending.ConfigID + 1
			}
			if cfg.ConfigID == 0 || cfg.ConfigID != expected {
				return fmt.Errorf("invalid or overlapping configuration %d", cfg.ConfigID)
			}
			if pending.ConfigID != 0 {
				superseded := pending.ConfigID
				for _, r := range readers {
					if r.config == superseded {
						retire(r)
					}
				}
			}
			pending = cfg
			for _, r := range readers {
				if r.config == cfg.ConfigID && !r.until.IsZero() {
					r.until = time.Time{}
					r.resume <- struct{}{}
				}
			}
		case in := <-accepted:
			if timer != nil {
				timer.Stop()
			}
			if len(readers) >= maxGOPStreams {
				in.CancelRead(1)
				in.ReleaseStreamCredit()
				return errors.New("GOP credit exceeded")
			}
			rctx, stop := context.WithCancel(ctx)
			r := &gopReader{ctx: rctx, cancel: stop, stream: in, resume: make(chan struct{}, 1), first: true}
			readers[in.StreamID()] = r
			wg.Add(1)
			go func() { defer wg.Done(); r.run(events) }()
		case ev := <-events:
			if timer != nil {
				timer.Stop()
			}
			r := ev.reader
			id := r.stream.StreamID()
			if ev.kind == "decoded" {
				decoding = false
				// Fatal even if the picture came from a retired stream.
				var fatal *FatalError
				if errors.As(ev.err, &fatal) {
					return ev.err
				}
			}
			if readers[id] != r {
				continue
			}
			switch ev.kind {
			case "header":
				r.config = ev.config
				if r.config == active.ConfigID || r.config == pending.ConfigID {
					r.resume <- struct{}{}
				} else {
					r.until = time.Now().Add(configWaitTimeout)
				}
			case "visible":
				firstDeadline = time.Time{}
				r.visible = true
				if recovering.active && r.first && (stalled == nil || r.stream.StreamID() > stalled.stream.StreamID()) {
					replacement = r
					recovering.visible()
				}
			case "stall":
				recoverFrom(r, "stream_stalled")
			case "end":
				retire(r)
				if r.first || ev.err != io.EOF {
					recoverFrom(r, "stream_failed")
				}
			case "frame":
				f := ev.frame
				if r.first && !proto.IsGOPStart(f.Payload) || !r.first && (f.FrameID != r.last+1 || proto.IsIDR(f.Payload)) {
					retire(r)
					recoverFrom(r, "invalid_frame_chain")
					continue
				}
				if len(queue) >= maxPendingFrames {
					return errors.New("decoder queue full")
				}
				queue = append(queue, ev)
			case "decoded":
				if ev.err != nil {
					retire(r)
					recoverFrom(r, "decode_failed")
					continue
				}
				last = ev.frame.FrameID
				if r.first {
					committed = id
					if r.config == pending.ConfigID {
						active = pending
						pending = proto.SessionConfig{}
					}
					for prev, old := range readers {
						if prev < id {
							retire(old)
						}
					}
				}
				if r.first || r == stalled {
					recovering.complete()
					replacement = nil
					stalled = nil
				}
				r.first = false
				r.last = last
				r.resume <- struct{}{}
			}
		}
	}
}

func (r *gopReader) run(events chan<- receiveEvent) {
	defer r.stream.ReleaseStreamCredit()
	emit := func(ev receiveEvent) bool {
		ev.reader = r
		select {
		case events <- ev:
			return true
		case <-r.ctx.Done():
			return false
		}
	}
	wait := func() bool {
		select {
		case <-r.resume:
			return true
		case <-r.ctx.Done():
			return false
		}
	}
	// A new stream must supply its configuration and first picture. Only
	// silence between complete pictures is a legitimate idle interval.
	_ = r.stream.SetReadDeadline(time.Now().Add(readProgressTimeout))
	cfg, err := proto.ReadStreamHeader(r.stream)
	if err != nil {
		emit(receiveEvent{kind: "end", err: err})
		return
	}
	if !emit(receiveEvent{kind: "header", config: cfg}) || !wait() {
		return
	}
	for first := true; ; first = false {
		reader := progressReader{stream: r.stream, emit: emit}
		deadline := time.Time{}
		if first {
			deadline = time.Now().Add(initialPictureTimeout)
		}
		_ = r.stream.SetReadDeadline(deadline)
		frame, err := proto.ReadFrame(&reader)
		if err != nil {
			emit(receiveEvent{kind: "end", err: err})
			return
		}
		if !emit(receiveEvent{kind: "frame", frame: frame, arrival: time.Now()}) || !wait() {
			return
		}
	}
}

// On inactivity request a replacement, but allow the original to repair
// within the remaining absolute budget. New bytes cannot extend that cap.
type progressReader struct {
	stream  *quic.ReceiveStream
	emit    func(receiveEvent) bool
	hard    time.Time
	stalled bool
}

func (r *progressReader) Read(p []byte) (int, error) {
	n, err := r.stream.Read(p)
	now := time.Now()
	if !r.hard.IsZero() && !now.Before(r.hard) {
		return 0, os.ErrDeadlineExceeded
	}
	if n == 0 && errors.Is(err, os.ErrDeadlineExceeded) && !r.stalled && !r.hard.IsZero() {
		r.stalled = true
		if !r.emit(receiveEvent{kind: "stall"}) {
			return 0, context.Canceled
		}
		_ = r.stream.SetReadDeadline(r.hard)
		return r.Read(p)
	}
	if n > 0 {
		if r.hard.IsZero() {
			r.hard = now.Add(readHardTimeout)
			if !r.emit(receiveEvent{kind: "visible"}) {
				return 0, context.Canceled
			}
		}
		deadline := now.Add(readProgressTimeout)
		if r.stalled || r.hard.Before(deadline) {
			deadline = r.hard
		}
		_ = r.stream.SetReadDeadline(deadline)
	}
	return n, err
}
