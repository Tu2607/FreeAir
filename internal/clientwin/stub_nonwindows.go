//go:build !windows

package clientwin

import "errors"

var errUnsupported = errors.New("the FreeAir client window requires Windows")

// Window is unavailable on this platform. NewWindow always fails.
type Window struct{}

func NewWindow(WindowOptions) (*Window, error) { return nil, errUnsupported }

func (*Window) Run() error { return errUnsupported }

func (*Window) OpenRenderer(vsync, integerScale bool) (Renderer, error) {
	return nil, errUnsupported
}

func (*Window) Show(width, height uint32) error { return errUnsupported }

func (*Window) SetTitle(title string) {}

func (*Window) Destroy() {}
