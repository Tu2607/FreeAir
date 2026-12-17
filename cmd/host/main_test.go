package main

import (
	"bytes"
	"context"
	"testing"
	"testing/synctest"
	"time"

	"freeair/internal/capture"
)

func TestDurationStartsAtFirstFrame(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		calls := 0
		next := func(ctx context.Context) (capture.Frame, error) {
			calls++
			switch calls {
			case 1:
				time.Sleep(3 * time.Second)
				if err := ctx.Err(); err != nil {
					t.Fatal(err)
				}
				return capture.Frame{IDR: true, Payload: []byte("I")}, nil
			case 2:
				time.Sleep(time.Second)
				return capture.Frame{Payload: []byte("P")}, nil
			default:
				<-ctx.Done() // desktop goes idle
				return capture.Frame{}, ctx.Err()
			}
		}
		var out bytes.Buffer
		n, _, err := record(t.Context(), next, &out, 2*time.Second)
		if err != nil || n != 2 || out.String() != "IP" || time.Since(start) != 5*time.Second {
			t.Fatalf("recorded %d frames %q in %v: %v", n, out.String(), time.Since(start), err)
		}
	})
}
