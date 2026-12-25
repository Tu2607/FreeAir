package clientwin

import (
	"fmt"

	"freeair/internal/transport"
)

// This file holds the parts of the native bindings that make no Windows calls,
// so their tests run on every platform.

// Values from renderer_api.h.
const (
	codecHEVC           = 1
	resultSkipped       = 1
	resultRecoverable   = -1
	rendererErrorLength = 512
)

// rendererConfig has the exact layout of RendererConfig in renderer_api.h.
type rendererConfig struct {
	width        uint32
	height       uint32
	codecID      uint32
	bitDepth     uint32
	vsync        uint32 // always 0; only renderer_smoke uses vsync
	integerScale uint32
}

// resultError converts a renderer result code. Only the recoverable code
// yields a plain error; every other negative code is fatal.
func resultError(operation string, code int32, detail string) error {
	if code >= 0 {
		return nil
	}
	err := fmt.Errorf("renderer %s failed (%d): %s", operation, code, detail)
	if code == resultRecoverable {
		return err
	}
	return &transport.FatalError{Err: err}
}

// WindowOptions configures NewWindow. Both callbacks are required. They run on
// the UI thread and must not block.
type WindowOptions struct {
	Title      string
	Fullscreen bool
	// TakeFocus moves the keyboard to the window when it first appears. Windows
	// does not always do so if another thread of this process has the window in
	// front.
	TakeFocus bool
	// Redraw reports that the picture must be drawn again after a resize or
	// paint. It may be called before NewWindow returns.
	Redraw func()
	// Close reports Esc or a close request. The window stays until Destroy.
	Close func()
}

// rect has the layout of a Win32 RECT, in physical pixels.
type rect struct {
	left, top, right, bottom int32
}

// fitWindow shrinks and moves window as little as needed to lie inside work.
func fitWindow(work, window rect) rect {
	width := min(window.right-window.left, work.right-work.left)
	height := min(window.bottom-window.top, work.bottom-work.top)
	left := max(work.left, min(window.left, work.right-width))
	top := max(work.top, min(window.top, work.bottom-height))
	return rect{left, top, left + width, top + height}
}
