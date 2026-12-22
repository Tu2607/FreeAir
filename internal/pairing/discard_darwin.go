package pairing

import (
	"errors"

	"golang.org/x/sys/unix"
)

// discardTyped drops unread terminal input. Other kinds of input keep theirs.
func discardTyped(fd uintptr) error {
	err := unix.IoctlSetPointerInt(int(fd), unix.TIOCFLUSH, unix.TCIFLUSH)
	if errors.Is(err, unix.ENOTTY) || errors.Is(err, unix.ENODEV) || errors.Is(err, unix.ENOTSUP) {
		return nil
	}
	return err
}
