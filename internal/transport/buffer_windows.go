//go:build windows

package transport

import "syscall"

func socketOption(fd uintptr, opt int) (int, error) {
	return syscall.GetsockoptInt(syscall.Handle(fd), syscall.SOL_SOCKET, opt)
}
