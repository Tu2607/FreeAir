package pairing

import "golang.org/x/sys/windows"

// discardTyped drops unread console input. Other kinds of input keep theirs.
func discardTyped(fd uintptr) error {
	var mode uint32
	if windows.GetConsoleMode(windows.Handle(fd), &mode) != nil {
		return nil // not a console
	}
	return windows.FlushConsoleInputBuffer(windows.Handle(fd))
}
