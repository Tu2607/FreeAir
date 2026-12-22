//go:build !darwin && !windows

package pairing

// discardTyped does nothing on platforms that FreeAir only builds for tests.
func discardTyped(uintptr) error { return nil }
