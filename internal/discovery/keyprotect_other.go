//go:build !windows

package discovery

// FreeAir runs only on Windows. On other systems the receiver key is stored
// unprotected so the portable identity tests can run.
func protect(data []byte) ([]byte, error)   { return append([]byte(nil), data...), nil }
func unprotect(data []byte) ([]byte, error) { return append([]byte(nil), data...), nil }
