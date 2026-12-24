//go:build !darwin

package capture

import (
	"context"
	"errors"
)

var errUnsupported = errors.New("capture: screen capture requires macOS")

// Displays is available only on macOS.
func Displays() ([]Display, error) { return nil, errUnsupported }

// ScreenLocked cannot tell on other platforms, so it reports a locked screen.
func ScreenLocked() bool { return true }

// StartContext is available only on macOS.
func StartContext(context.Context, Options) (*Capturer, error) { return nil, errUnsupported }
