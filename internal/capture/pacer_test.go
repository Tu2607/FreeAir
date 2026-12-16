package capture

import "testing"

func TestPacerNewestCaptureWins(t *testing.T) {
	var p pacer
	want := []struct{ event, action int }{
		{eventCaptured, actionSubmit},
		{eventCaptured, actionSubmit},
		{eventCaptured, actionNone}, // the encoder is full
		{eventCaptured, actionNone}, // replaces the pending capture
		{eventEncoded, actionSubmit},
		{eventEncoded, actionNone}, // nothing newer is pending
		{eventEncoded, actionNone},
		{eventEncoded, actionNone}, // extra outputs never underflow
	}
	for i, w := range want {
		if got := p.handle(w.event); got != w.action {
			t.Fatalf("step %d: event %d gave action %d, want %d", i, w.event, got, w.action)
		}
	}
	if p.inFlight != 0 {
		t.Fatalf("inFlight = %d", p.inFlight)
	}
}

func TestPacerRefreshWhileIdle(t *testing.T) {
	var p pacer
	p.handle(eventCaptured)
	p.handle(eventEncoded)
	if got := p.handle(eventRefresh); got != actionSubmitIDR {
		t.Fatalf("idle refresh gave %d", got)
	}
	if got := p.handle(eventEncoded); got != actionNone {
		t.Fatalf("refresh was submitted twice: %d", got)
	}
}

func TestPacerRefreshCoalesces(t *testing.T) {
	var p pacer
	p.handle(eventCaptured)
	p.handle(eventCaptured)
	for i := 0; i < 3; i++ {
		if got := p.handle(eventRefresh); got != actionNone {
			t.Fatalf("refresh %d submitted while the encoder was full", i)
		}
	}
	if got := p.handle(eventEncoded); got != actionSubmitIDR {
		t.Fatalf("coalesced refresh gave %d", got)
	}
	if got := p.handle(eventEncoded); got != actionNone {
		t.Fatalf("coalesced refresh was submitted twice: %d", got)
	}
}

func TestPacerRefreshBeforeCapture(t *testing.T) {
	var p pacer
	if got := p.handle(eventRefresh); got != actionNone {
		t.Fatalf("refresh without a capture gave %d", got)
	}
	if got := p.handle(eventCaptured); got != actionSubmitIDR {
		t.Fatalf("first capture after a refresh gave %d", got)
	}
}

func TestPacerNewCaptureCarriesPendingRefresh(t *testing.T) {
	var p pacer
	p.handle(eventCaptured)
	p.handle(eventCaptured)
	p.handle(eventRefresh)
	p.handle(eventCaptured) // newer capture replaces the held one
	if got := p.handle(eventEncoded); got != actionSubmitIDR {
		t.Fatalf("pending refresh lost on a newer capture: %d", got)
	}
}

func TestPacerBound(t *testing.T) {
	var p pacer
	events := []int{eventCaptured, eventRefresh, eventEncoded}
	for i := 0; i < 10000; i++ {
		p.handle(events[(i*7+i/3)%3])
		if p.inFlight > maxInFlight || p.inFlight < 0 {
			t.Fatalf("step %d: inFlight = %d", i, p.inFlight)
		}
	}
}
