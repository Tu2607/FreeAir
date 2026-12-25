//go:build !darwin || !cgo

package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Fprintln(os.Stderr, "the FreeAir host app requires macOS and cgo")
	os.Exit(1)
}
