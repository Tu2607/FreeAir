//go:build !windows

// Command FreeAir is the desktop app that views a Mac's screen on Windows.
package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Fprintln(os.Stderr, "FreeAir's viewer runs only on Windows")
	os.Exit(1)
}
