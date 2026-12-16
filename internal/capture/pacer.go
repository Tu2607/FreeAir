package capture

// Pipeline events and actions. The values match capture_darwin.h.
const (
	eventCaptured = 0
	eventRefresh  = 1
	eventEncoded  = 2

	actionNone      = 0
	actionSubmit    = 1
	actionSubmitIDR = 2
)

// maxInFlight bounds the frames inside the encoder.
const maxInFlight = 2

// pacer decides when the encoder receives the latest capture. It is the
// portable part of the bounded hand-off: the platform bridge owns the capture
// buffers and calls it only from its serial pipeline queue.
//
// Only the newest capture is ever pending, so a newer capture replaces one the
// encoder has not taken yet. Refresh requests that arrive while the encoder is
// full coalesce into one forced IDR of the latest capture.
type pacer struct {
	inFlight int
	held     bool // a capture is held for re-encoding
	pending  bool // the latest capture still needs a submission
	key      bool // the next submission must be a forced IDR
}

func (p *pacer) handle(event int) int {
	switch event {
	case eventCaptured:
		p.held, p.pending = true, true
	case eventRefresh:
		p.key = true
		p.pending = p.pending || p.held
	case eventEncoded:
		if p.inFlight > 0 {
			p.inFlight--
		}
	}
	if !p.pending || p.inFlight >= maxInFlight {
		return actionNone
	}
	p.pending = false
	p.inFlight++
	if p.key {
		p.key = false
		return actionSubmitIDR
	}
	return actionSubmit
}
