//go:build !darwin || !cgo

package standin

import "errors"

func readSettings() (settings, error) {
	return settings{}, errors.New("stand-in settings require macOS and cgo")
}
func currentDisplay() (string, string, string) { return "unknown", "unknown", "unknown" }
func runAsAdmin(string) error                  { return errors.New("stand-in settings require macOS and cgo") }
