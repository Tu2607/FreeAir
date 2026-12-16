//go:build !darwin

package capture

import "errors"

var errUnsupported = errors.New("capture: screen capture requires macOS")

// Displays is available only on macOS.
func Displays() ([]Display, error) { return nil, errUnsupported }

// Start is available only on macOS.
func Start(Options) (*Capturer, error) { return nil, errUnsupported }
