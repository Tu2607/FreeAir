package baseline

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestQlogTraceIntegration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	r, err := NewRelay(RelayConfig{BandwidthBPS: 1_000_000_000, OneWayDelay: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	dir := t.TempDir()
	host, client, cleanup, err := startEndpoints(ctx, r, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	if err := sendGOP(ctx, host, client, 1, makePicture(1, 4096)); err != nil {
		t.Fatal(err)
	}
	cleanup()
	time.Sleep(20 * time.Millisecond)
	var sent, received *os.File
	files, err := filepath.Glob(filepath.Join(dir, "*.sqlog"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range files {
		f, e := os.Open(name)
		if e != nil {
			t.Fatal(e)
		}
		if strings.HasSuffix(name, "_server.sqlog") {
			sent = f
		} else if strings.HasSuffix(name, "_client.sqlog") {
			received = f
		} else {
			f.Close()
		}
	}
	if sent == nil || received == nil {
		t.Fatalf("missing host/client qlog files: %v", files)
	}
	defer sent.Close()
	defer received.Close()
	c, err := CompareQlog(sent, received)
	if err != nil {
		t.Fatal(err)
	}
	if c.SentPackets == 0 || c.ReceivedPackets == 0 || c.SentStreamRanges == 0 || c.ReceivedStreamRanges == 0 {
		t.Fatalf("qlog comparison did not find real packet and stream records: %+v", c)
	}
}
