package transport

import (
	"bytes"
	"context"
	"sync/atomic"
	"testing"
	"time"

	"freeair/pkg/proto"
	"github.com/quic-go/quic-go"
)

type receivedFrame struct {
	config uint32
	id     uint64
}

func receiverHarness(t *testing.T, hold func(proto.SessionConfig, proto.Frame) error) (*quic.Conn, *quic.Conn, context.Context, context.CancelFunc, *testDecoder, <-chan receivedFrame, <-chan proto.RequestIDR, chan<- proto.SessionConfig) {
	t.Helper()
	serverDevice, clientDevice := paired(t)
	server, client := connectPeers(t, serverDevice, clientDevice)
	ctx, cancel := context.WithCancel(t.Context())
	decoded := make(chan receivedFrame, 8)
	requests := make(chan proto.RequestIDR, 8)
	decoder := &testDecoder{decode: func(cfg proto.SessionConfig, frame proto.Frame) error {
		if hold != nil {
			if err := hold(cfg, frame); err != nil {
				return err
			}
		}
		select {
		case decoded <- receivedFrame{cfg.ConfigID, frame.FrameID}:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}}
	configs := make(chan proto.SessionConfig, 2)
	done := make(chan error, 1)
	go func() {
		done <- receive(ctx, client, initialConfig, configs, decoder, new(atomic.Uint32), func(req proto.RequestIDR) { requests <- req })
	}()
	t.Cleanup(func() {
		cancel()
		_ = client.CloseWithError(0, "test finished")
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Error("receiver did not stop")
		}
	})
	return server, client, ctx, cancel, decoder, decoded, requests, configs
}

func writeGOP(t *testing.T, ctx context.Context, conn *quic.Conn, config uint32, frames ...proto.Frame) {
	t.Helper()
	stream, err := conn.OpenUniStreamSync(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := proto.WriteStreamHeader(stream, config); err != nil {
		t.Fatal(err)
	}
	for _, frame := range frames {
		if err := proto.WriteFrame(stream, frame); err != nil {
			t.Fatal(err)
		}
	}
	if err := stream.Close(); err != nil {
		t.Fatal(err)
	}
}

func takeFrame(t *testing.T, ch <-chan receivedFrame) receivedFrame {
	t.Helper()
	select {
	case frame := <-ch:
		return frame
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for decode")
		return receivedFrame{}
	}
}

func takeRequest(t *testing.T, ch <-chan proto.RequestIDR) proto.RequestIDR {
	t.Helper()
	select {
	case req := <-ch:
		return req
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for refresh request")
		return proto.RequestIDR{}
	}
}

func TestReceiverWaitsForReorderedConfig(t *testing.T) {
	server, _, ctx, _, _, decoded, _, configs := receiverHarness(t, nil)
	config := initialConfig
	config.ConfigID++
	config.Width = 1920
	stream, err := server.OpenUniStreamSync(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := proto.WriteStreamHeader(stream, config.ConfigID); err != nil {
		t.Fatal(err)
	}
	if err := proto.WriteFrame(stream, proto.Frame{FrameID: 1, Payload: accessUnit(64, true)}); err != nil {
		t.Fatal(err)
	}
	select {
	case frame := <-decoded:
		t.Fatalf("decoded before config arrived: %+v", frame)
	case <-time.After(25 * time.Millisecond):
	}
	configs <- config
	if frame := takeFrame(t, decoded); frame.id != 1 || frame.config != 2 {
		t.Fatalf("decoded %+v", frame)
	}
	_ = stream
}

func TestReceiverUnknownConfigurationTimesOut(t *testing.T) {
	server, _, ctx, _, _, _, requests, _ := receiverHarness(t, nil)
	stream, err := server.OpenUniStreamSync(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := proto.WriteStreamHeader(stream, 77); err != nil {
		t.Fatal(err)
	}
	req := takeRequest(t, requests)
	if req.Reason != "unknown_configuration" {
		t.Fatalf("request reason = %q", req.Reason)
	}
}

func TestReceiverInitialPictureTimeout(t *testing.T) {
	_, _, _, _, _, _, requests, _ := receiverHarness(t, nil)
	req := takeRequest(t, requests)
	if req.Reason != "initial_picture_timeout" {
		t.Fatalf("request reason = %q", req.Reason)
	}
}

func TestReceiverPartialRecordRequestsRefresh(t *testing.T) {
	server, _, ctx, _, _, _, requests, _ := receiverHarness(t, nil)
	stream, err := server.OpenUniStreamSync(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := proto.WriteStreamHeader(stream, initialConfig.ConfigID); err != nil {
		t.Fatal(err)
	}
	// Start a frame header and leave the rest of the visible record incomplete.
	if _, err := stream.Write([]byte{0, 0, 0, 0}); err != nil {
		t.Fatal(err)
	}
	req := takeRequest(t, requests)
	if req.Reason != "stream_stalled" {
		t.Fatalf("request reason = %q", req.Reason)
	}
}

func TestReceiverNoIdleRefreshAfterPicture(t *testing.T) {
	server, _, ctx, _, _, decoded, requests, _ := receiverHarness(t, nil)
	writeGOP(t, ctx, server, initialConfig.ConfigID, proto.Frame{FrameID: 1, Payload: accessUnit(64, true)})
	if frame := takeFrame(t, decoded); frame.id != 1 {
		t.Fatalf("decoded frame %d", frame.id)
	}
	select {
	case req := <-requests:
		t.Fatalf("unexpected idle request: %+v", req)
	case <-time.After(250 * time.Millisecond):
	}
}

func TestReceiverRecoveryExhaustsAtThreeAttempts(t *testing.T) {
	server, _, ctx, _, _, _, requests, _ := receiverHarness(t, nil)
	stream, err := server.OpenUniStreamSync(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := proto.WriteStreamHeader(stream, initialConfig.ConfigID); err != nil {
		t.Fatal(err)
	}
	if err := proto.WriteFrame(stream, proto.Frame{FrameID: 1, Payload: accessUnit(64, false)}); err != nil {
		t.Fatal(err)
	}
	for attempt := 1; attempt <= maxRecoveryAttempts; attempt++ {
		req := takeRequest(t, requests)
		if req.Reason == "" {
			t.Fatalf("attempt %d has empty reason", attempt)
		}
	}
	select {
	case req := <-requests:
		t.Fatalf("unexpected fourth request: %+v", req)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestRecoveryStateTransitions(t *testing.T) {
	start := time.Unix(10, 0)
	var recovery recoveryState
	if !recovery.start(start, "stream_stalled") {
		t.Fatal("first request not started")
	}
	if recovery.start(start.Add(time.Millisecond), "decode_failed") {
		t.Fatal("duplicate request started")
	}
	if recovery.retryDue(start.Add(recoveryRetryDelay - time.Nanosecond)) {
		t.Fatal("retry before interval")
	}
	if !recovery.retryDue(start.Add(recoveryRetryDelay)) {
		t.Fatal("first retry not due")
	}
	if recovery.attempts != 2 {
		t.Fatalf("attempts = %d", recovery.attempts)
	}
	recovery.visible()
	if recovery.retryDue(start.Add(time.Second)) {
		t.Fatal("visible replacement retried")
	}
	failedAt := start.Add(recoveryRetryDelay + 20*time.Millisecond)
	recovery.failed(failedAt)
	if recovery.retryDue(start.Add(2*recoveryRetryDelay - time.Nanosecond)) {
		t.Fatal("failed replacement retried early")
	}
	if !recovery.retryDue(start.Add(2 * recoveryRetryDelay)) {
		t.Fatal("failed replacement did not retry")
	}
	if recovery.retryDue(start.Add(2 * time.Second)) {
		t.Fatal("exhausted attempts retried")
	}
	if !recovery.expired(start.Add(recoveryDeadline)) {
		t.Fatal("recovery deadline not enforced")
	}
	recovery.complete()
	if recovery.active {
		t.Fatal("completed recovery remains active")
	}
}

func TestReceiverRetriesAfterSupersededReplacement(t *testing.T) {
	decoding := make(chan struct{})
	release := make(chan struct{})
	server, _, ctx, _, _, decoded, requests, configs := receiverHarness(t, func(cfg proto.SessionConfig, _ proto.Frame) error {
		if cfg.ConfigID == 2 {
			close(decoding)
			<-release
			return context.Canceled
		}
		return nil
	})
	// Release the decoder even if the retry never arrives.
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	takeRequest(t, requests)
	cfg := initialConfig
	cfg.ConfigID = 2
	configs <- cfg
	writeGOP(t, ctx, server, 2, proto.Frame{FrameID: 1, Payload: accessUnit(128, true)})
	select {
	case <-decoding:
	case <-time.After(time.Second):
		t.Fatal("replacement never reached the decoder")
	}

	// The old IDR is visible, so its retry timer is suppressed. A config
	// change must restore that timer without waiting for another picture.
	cfg.ConfigID = 3
	configs <- cfg
	takeRequest(t, requests)
	close(release)
	writeGOP(t, ctx, server, 3, proto.Frame{FrameID: 2, Payload: accessUnit(128, true)})
	if got := takeFrame(t, decoded); got != (receivedFrame{3, 2}) {
		t.Fatalf("wrong recovery frame: %+v", got)
	}
	select {
	case req := <-requests:
		t.Fatalf("unexpected retry after recovery: %+v", req)
	case <-time.After(2 * recoveryRetryDelay):
	}
}

func TestReceiverOverlappingGOPSuppressesDuplicateRequest(t *testing.T) {
	server, _, ctx, _, _, decoded, requests, _ := receiverHarness(t, nil)
	s1, err := server.OpenUniStreamSync(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := proto.WriteStreamHeader(s1, initialConfig.ConfigID); err != nil {
		t.Fatal(err)
	}
	if err := proto.WriteFrame(s1, proto.Frame{FrameID: 1, Payload: accessUnit(64, true)}); err != nil {
		t.Fatal(err)
	}
	if frame := takeFrame(t, decoded); frame.id != 1 {
		t.Fatalf("decoded frame %d", frame.id)
	}
	// Start frame 2 on GOP 1 and leave it stalled past the 100 ms progress deadline.
	if _, err := s1.Write([]byte{0, 0, 0, 0}); err != nil {
		t.Fatal(err)
	}
	// Before GOP 1 stalls, open GOP 2 and begin streaming a replacement IDR.
	s2, err := server.OpenUniStreamSync(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := proto.WriteStreamHeader(s2, initialConfig.ConfigID); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := proto.WriteFrame(&buf, proto.Frame{FrameID: 3, Payload: accessUnit(512, true)}); err != nil {
		t.Fatal(err)
	}
	raw := buf.Bytes()
	// Make GOP 2 visible, then trickle bytes every 30 ms past GOP 1's 100 ms stall deadline.
	pos := 0
	for i := 0; i < 5; i++ {
		if _, err := s2.Write(raw[pos : pos+16]); err != nil {
			t.Fatal(err)
		}
		pos += 16
		time.Sleep(30 * time.Millisecond)
	}
	if _, err := s2.Write(raw[pos:]); err != nil {
		t.Fatal(err)
	}
	if frame := takeFrame(t, decoded); frame.id != 3 {
		t.Fatalf("decoded frame %d, want 3", frame.id)
	}
	select {
	case req := <-requests:
		t.Fatalf("unexpected recovery request while overlapping replacement progressed: %+v", req)
	case <-time.After(120 * time.Millisecond):
	}
}

func TestReceiverRecoveryCompletionOrders(t *testing.T) {
	t.Run("repair-first", func(t *testing.T) {
		server, _, ctx, _, _, decoded, requests, _ := receiverHarness(t, nil)
		s1, err := server.OpenUniStreamSync(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := proto.WriteStreamHeader(s1, initialConfig.ConfigID); err != nil {
			t.Fatal(err)
		}
		if err := proto.WriteFrame(s1, proto.Frame{FrameID: 1, Payload: accessUnit(64, true)}); err != nil {
			t.Fatal(err)
		}
		if frame := takeFrame(t, decoded); frame.id != 1 {
			t.Fatalf("decoded frame %d", frame.id)
		}
		var buf bytes.Buffer
		if err := proto.WriteFrame(&buf, proto.Frame{FrameID: 2, Payload: accessUnit(64, false)}); err != nil {
			t.Fatal(err)
		}
		raw := buf.Bytes()
		if _, err := s1.Write(raw[:4]); err != nil {
			t.Fatal(err)
		}
		if req := takeRequest(t, requests); req.Reason != "stream_stalled" {
			t.Fatalf("request reason = %q", req.Reason)
		}
		// Original GOP repairs before any replacement arrives.
		if _, err := s1.Write(raw[4:]); err != nil {
			t.Fatal(err)
		}
		if frame := takeFrame(t, decoded); frame.id != 2 {
			t.Fatalf("decoded frame %d, want 2", frame.id)
		}
		select {
		case req := <-requests:
			t.Fatalf("unexpected request after repair: %+v", req)
		case <-time.After(150 * time.Millisecond):
		}
	})

	t.Run("replacement-first", func(t *testing.T) {
		server, _, ctx, _, _, decoded, requests, _ := receiverHarness(t, nil)
		s1, err := server.OpenUniStreamSync(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := proto.WriteStreamHeader(s1, initialConfig.ConfigID); err != nil {
			t.Fatal(err)
		}
		if err := proto.WriteFrame(s1, proto.Frame{FrameID: 1, Payload: accessUnit(64, true)}); err != nil {
			t.Fatal(err)
		}
		if frame := takeFrame(t, decoded); frame.id != 1 {
			t.Fatalf("decoded frame %d", frame.id)
		}
		var buf bytes.Buffer
		if err := proto.WriteFrame(&buf, proto.Frame{FrameID: 2, Payload: accessUnit(64, false)}); err != nil {
			t.Fatal(err)
		}
		raw := buf.Bytes()
		if _, err := s1.Write(raw[:4]); err != nil {
			t.Fatal(err)
		}
		if req := takeRequest(t, requests); req.Reason != "stream_stalled" {
			t.Fatalf("request reason = %q", req.Reason)
		}
		// Replacement GOP arrives and decodes before the old GOP finishes.
		s2, err := server.OpenUniStreamSync(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := proto.WriteStreamHeader(s2, initialConfig.ConfigID); err != nil {
			t.Fatal(err)
		}
		if err := proto.WriteFrame(s2, proto.Frame{FrameID: 3, Payload: accessUnit(64, true)}); err != nil {
			t.Fatal(err)
		}
		if frame := takeFrame(t, decoded); frame.id != 3 {
			t.Fatalf("decoded frame %d, want 3", frame.id)
		}
		// Late completion on the retired old GOP must be ignored or rejected.
		_, _ = s1.Write(raw[4:])
		if err := proto.WriteFrame(s2, proto.Frame{FrameID: 4, Payload: accessUnit(64, false)}); err != nil {
			t.Fatal(err)
		}
		if frame := takeFrame(t, decoded); frame.id != 4 {
			t.Fatalf("decoded frame %d, want 4", frame.id)
		}
	})
}
