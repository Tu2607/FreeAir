// Command FreeAir is the desktop app that views a Mac's screen on Windows.
package main

import (
	"os"
	"runtime"

	"golang.org/x/sys/windows"
)

// The launcher's message loop must stay on the main thread.
func init() { runtime.LockOSThread() }

func main() {
	if err := run(); err != nil {
		message := failure("FreeAir could not open its window.", err)
		windows.MessageBox(0, text(message), text("FreeAir"), windows.MB_OK|windows.MB_ICONERROR)
		os.Exit(1)
	}
}

func run() error {
	a := &app{openStore: openCredentials, missingFile: missingBesideProgram}
	fields, status := a.load()
	l, err := newLauncher(a, fields, status)
	if err != nil {
		return err
	}
	a.ui = l
	l.Show()
	return pump()
}
