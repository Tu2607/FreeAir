package transport

import "errors"

const (
	closeNormal         = 0
	closeBusy           = 1
	closeRendererFailed = 2
)

var (
	// ErrHostBusy means the host refused this viewer. It may still be ending
	// a previous session whose close was lost.
	ErrHostBusy = errors.New("transport: host is busy with another session")
	// ErrCleanupPending reports that a session has ended while its source is
	// still finishing native work. New viewers are refused until it completes.
	ErrCleanupPending = errors.New("transport: session ended; source cleanup is still pending")
)

// FatalError ends a session without recovery or retry. A Decoder returns it
// from Decode. A failure outside Decode cancels View's context with it as the
// cause. The wrapped diagnostic stays local and is never sent to the peer.
type FatalError struct{ Err error }

func (e *FatalError) Error() string { return e.Err.Error() }
func (e *FatalError) Unwrap() error { return e.Err }
