//go:build cgo

package standin

import "errors"

// runAsAdmin is the only code in FreeAir that may ask for administrator rights.
// Only Change calls it, with one of its two constant commands. It returns
// ErrCancelled if the user closes the password prompt.
func runAsAdmin(command string) error {
	return errors.New("changing the stand-in display in the app is not available yet")
}
