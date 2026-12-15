package baseline

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"strings"
	"time"
)

const (
	recoveryOriginalID = 121
	recoveryRefreshID  = 122
	recoveryPictureLen = 1_000_000
)

// runRefresh exercises refresh requests over the existing control stream while
// a previous GOP can still complete. Its stall clock starts when the receiver
// has read the old stream header, never when the sender wrote it.
func runRefresh(ctx context.Context, scenario string, host, client *endpoint, row *result) error {
	retrySpacing := 100 * time.Millisecond
	if scenario == "retry-75ms" {
		scenario = "retry"
		retrySpacing = 75 * time.Millisecond
	}
	if !strings.Contains(" broken retry repair-first replacement-first prewrite exhausted ", " "+scenario+" ") {
		return fmt.Errorf("unknown refresh scenario %q", scenario)
	}
	row.origin = time.Now()
	row.FaultOnsetNS = 0
	requests := make(chan int64, 4)
	go func() { _ = serveRefreshControl(ctx, host, scenario, requests, row.origin) }()
	if scenario == "prewrite" {
		// The final picture is lost before any video bytes are written. The host
		// detects its own pre-write drop and emits a fresh IDR without a request.
		row.EvidenceNS = time.Since(row.origin).Nanoseconds()
		time.AfterFunc(20*time.Millisecond, func() { _ = sendRefreshPicture(ctx, host, recoveryRefreshID, false, 0) })
		p, err := receivePicture(ctx, client)
		if err != nil {
			return err
		}
		return markReplacement(row, p)
	}

	original := makePicture(recoveryOriginalID, 256<<10)
	old, err := host.conn.OpenUniStreamSync(ctx)
	if err != nil {
		return err
	}
	var hdr [12]byte
	binary.BigEndian.PutUint64(hdr[:8], original.id)
	binary.BigEndian.PutUint32(hdr[8:], uint32(len(original.data)))
	if _, err := old.Write(hdr[:]); err != nil {
		return err
	}
	if _, err := old.Write(original.data[:1024]); err != nil {
		return err
	}
	if scenario == "broken" {
		old.CancelWrite(1)
	}
	if scenario == "repair-first" || scenario == "replacement-first" {
		delay := 140 * time.Millisecond
		if scenario == "replacement-first" {
			delay = 400 * time.Millisecond
		}
		timer := time.AfterFunc(delay, func() { _, _ = old.Write(original.data[1024:]); _ = old.Close() })
		defer timer.Stop()
	}

	oldStream, err := client.conn.AcceptUniStream(ctx)
	if err != nil {
		return err
	}
	observed := make(chan int64, 1)
	readOld := make(chan pictureResult, 1)
	go func() { p, e := readPictureObserved(oldStream, observed, row.origin); readOld <- pictureResult{p, e} }()

	if scenario == "broken" {
		select {
		case got := <-readOld:
			if got.err == nil {
				return fmt.Errorf("broken GOP decoded unexpectedly")
			}
			row.EvidenceNS = time.Since(row.origin).Nanoseconds()
		case <-ctx.Done():
			return ctx.Err()
		}
	} else {
		select {
		case row.EvidenceNS = <-observed:
		case <-ctx.Done():
			return ctx.Err()
		}
		deadline := row.origin.Add(time.Duration(row.EvidenceNS) + 100*time.Millisecond)
		if d := time.Until(deadline); d > 0 {
			timer := time.NewTimer(d)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
		}

	}

	if scenario == "exhausted" {
		for n := 1; n <= 3; n++ {
			if err := sendRequest(ctx, client, requests, row); err != nil {
				return err
			}
			if n < 3 {
				waitFromRequest(row, retrySpacing)
			}
		}
		if len(row.RequestNS) > 0 {
			deadline := row.origin.Add(time.Duration(row.RequestNS[0]) + 450*time.Millisecond)
			if d := time.Until(deadline); d > 0 {
				timer := time.NewTimer(d)
				select {
				case <-ctx.Done():
					timer.Stop()
					return ctx.Err()
				case <-timer.C:
				}
			}
		}
		row.RecoveryPath = "exhausted"
		row.TeardownNS = time.Since(row.origin).Nanoseconds()
		if err := client.conn.CloseWithError(1, "retry limit"); err != nil {
			return err
		}
		return nil
	}

	// Accept replacements concurrently with the old GOP. The retry scenario
	// validates and rejects the first broken replacement before requesting again.
	started := make(chan struct{}, 2)
	replacementResult := make(chan pictureResult, 1)
	acceptReplacement := func() {
		go func() {
			in, e := client.conn.AcceptUniStream(ctx)
			var p picture
			if e == nil {
				started <- struct{}{}
				p, e = readPicture(in)
			}
			replacementResult <- pictureResult{p, e}
		}()
	}
	acceptReplacement()
	for n := 1; n <= 3; n++ {
		row.PeakPictureBytes = max(row.PeakPictureBytes, len(original.data)+recoveryPictureLen)
		if err := sendRequest(ctx, client, requests, row); err != nil {
			return err
		}
		if scenario == "retry" {
			got := <-replacementResult
			if n == 1 {
				if got.err == nil {
					return fmt.Errorf("first replacement unexpectedly succeeded")
				}
				acceptReplacement()
				if n < 3 {
					waitFromRequest(row, retrySpacing)
				}
				continue
			}
			if got.err != nil {
				return fmt.Errorf("retry replacement failed: %w", got.err)
			}
			row.RefreshCount = n
			return markReplacement(row, got.p)
		}
		row.RefreshCount = n
		if scenario == "repair-first" || scenario == "replacement-first" {
			select {
			case got := <-readOld:
				if got.err != nil {
					return fmt.Errorf("original GOP failed: %w", got.err)
				}
				if got.p.id != recoveryOriginalID {
					return fmt.Errorf("wrong repaired frame %d", got.p.id)
				}
				if scenario != "repair-first" {
					return fmt.Errorf("old GOP won unexpectedly")
				}
				select {
				case <-started:
				default:
					return fmt.Errorf("repair before replacement stream opened")
				}
				row.FirstDecodeNS = time.Since(row.origin).Nanoseconds()
				row.RecoveryPath = "repair"
			case got := <-replacementResult:
				if scenario != "replacement-first" {
					return fmt.Errorf("replacement won unexpectedly")
				}
				oldStream.CancelRead(1)
				if got.err != nil {
					return got.err
				}
				return markReplacement(row, got.p)
			case <-ctx.Done():
				return ctx.Err()
			}
		} else {
			got := <-replacementResult
			if got.err != nil {
				return got.err
			}
			return markReplacement(row, got.p)
		}
		break
	}
	row.RecoveryMS = float64(row.FirstDecodeNS-row.FaultOnsetNS) / 1e6
	return nil
}

type pictureResult struct {
	p   picture
	err error
}

func readPictureObserved(r io.Reader, observed chan<- int64, origin time.Time) (picture, error) {
	var h [12]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return picture{}, err
	}
	id := binary.BigEndian.Uint64(h[:8])
	n := binary.BigEndian.Uint32(h[8:])
	if n == 0 || n > maxPictureBytes {
		return picture{}, fmt.Errorf("invalid picture size %d", n)
	}
	select {
	case observed <- time.Since(origin).Nanoseconds():
	default:
	}
	b := make([]byte, int(n))
	if _, err := io.ReadFull(r, b); err != nil {
		return picture{}, err
	}
	if err := verifyPicture(id, b); err != nil {
		return picture{}, err
	}
	return picture{id, b}, nil
}

func sendRequest(ctx context.Context, client *endpoint, receipts <-chan int64, row *result) error {
	row.RequestNS = append(row.RequestNS, time.Since(row.origin).Nanoseconds())
	row.RefreshCount = len(row.RequestNS)
	msg := make([]byte, 11)
	binary.BigEndian.PutUint32(msg[:4], 7)
	copy(msg[4:7], "IDR")
	binary.BigEndian.PutUint32(msg[7:], recoveryRefreshID)
	if _, err := client.control.Write(msg); err != nil {
		return err
	}
	select {
	case r := <-receipts:
		row.ReceiptNS = append(row.ReceiptNS, r)
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func waitFromRequest(row *result, interval time.Duration) {
	n := len(row.RequestNS)
	if n == 0 {
		return
	}
	deadline := row.origin.Add(time.Duration(row.RequestNS[n-1]) + interval)
	if d := time.Until(deadline); d > 0 {
		time.Sleep(d)
	}
}

func markReplacement(row *result, p picture) error {
	if p.id != recoveryRefreshID {
		return fmt.Errorf("replacement frame %d, expected newer frame %d", p.id, recoveryRefreshID)
	}
	if len(p.data) != recoveryPictureLen {
		return fmt.Errorf("replacement size %d, expected %d", len(p.data), recoveryPictureLen)
	}
	row.FirstDecodeNS = time.Since(row.origin).Nanoseconds()
	row.RecoveryPath = "replacement"
	row.RecoveryMS = float64(row.FirstDecodeNS-row.FaultOnsetNS) / 1e6
	return nil
}

func receivePicture(ctx context.Context, client *endpoint) (picture, error) {
	in, err := client.conn.AcceptUniStream(ctx)
	if err != nil {
		return picture{}, err
	}
	return readPicture(in)
}

func sendRefreshPicture(ctx context.Context, host *endpoint, id uint64, broken bool, partialDelay time.Duration) error {
	out, err := host.conn.OpenUniStreamSync(ctx)
	if err != nil {
		return err
	}
	p := makePicture(id, recoveryPictureLen)
	if broken || partialDelay > 0 {
		var h [12]byte
		binary.BigEndian.PutUint64(h[:8], p.id)
		binary.BigEndian.PutUint32(h[8:], uint32(len(p.data)))
		_, err = out.Write(h[:])
		if err == nil {
			_, err = out.Write(p.data[:1024])
		}
		if err != nil {
			return err
		}
		if broken {
			out.CancelWrite(1)
			return nil
		}
		if partialDelay > 0 {
			timer := time.NewTimer(partialDelay)
			select {
			case <-ctx.Done():
				timer.Stop()
				out.CancelWrite(1)
				return ctx.Err()
			case <-timer.C:
			}
		}
		if _, err = out.Write(p.data[1024:]); err != nil {
			return err
		}
		return out.Close()
	}
	err = writePicture(out, p)
	closeErr := out.Close()
	if err != nil {
		return err
	}
	return closeErr
}

func serveRefreshControl(ctx context.Context, host *endpoint, scenario string, receipts chan<- int64, origin time.Time) error {
	var received int
	for {
		var h [4]byte
		if _, err := io.ReadFull(host.control, h[:]); err != nil {
			return err
		}
		n := binary.BigEndian.Uint32(h[:])
		if n > 64<<10 {
			return fmt.Errorf("control message too large: %d", n)
		}
		payload := make([]byte, n)
		if _, err := io.ReadFull(host.control, payload); err != nil {
			return err
		}
		if len(payload) < 3 || string(payload[:3]) != "IDR" {
			continue
		}
		received++
		select {
		case receipts <- time.Since(origin).Nanoseconds():
		case <-ctx.Done():
			return ctx.Err()
		}
		broken := scenario == "retry" && received == 1
		respond := scenario != "exhausted"
		delay := 20 * time.Millisecond
		partialDelay := time.Duration(0)
		if scenario == "retry" && received == 1 {
			delay = 10 * time.Millisecond
		}
		if scenario == "repair-first" {
			delay = 0
			partialDelay = 200 * time.Millisecond
		}
		if !respond {
			continue
		}
		go func(bad bool, d, partial time.Duration) {
			timer := time.NewTimer(d)
			defer timer.Stop()
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}
			_ = sendRefreshPicture(ctx, host, recoveryRefreshID, bad, partial)
		}(broken, delay, partialDelay)
	}
}
