//go:build unix

package cli

import (
	"errors"
	"fmt"
	"io"
	"syscall"
	"unsafe"

	"github.com/charmbracelet/x/term"
)

// tty is opened afresh, so that O_NONBLOCK doesn't change the descriptor stdin
// shares with the shell.
type tty struct {
	fd int
}

func openConsole() (console, func(), error) {
	fd, err := syscall.Open("/dev/tty", syscall.O_RDWR|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, nil, fmt.Errorf("open the terminal: %w", err)
	}
	return tty{fd: fd}, func() { _ = syscall.Close(fd) }, nil
}

// A background process is stopped if it reads the terminal or changes its mode.
func (t tty) Foreground() bool {
	var group int32
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(t.fd), uintptr(syscall.TIOCGPGRP), uintptr(unsafe.Pointer(&group))); errno != 0 {
		return false
	}
	return int(group) == syscall.Getpgrp()
}

func (t tty) Raw() (func(), error) {
	state, err := term.MakeRaw(uintptr(t.fd))
	if err != nil {
		return nil, fmt.Errorf("put the terminal in raw mode: %w", err)
	}
	return func() { _ = term.Restore(uintptr(t.fd), state) }, nil
}

func (t tty) Write(p []byte) (int, error) {
	n, err := syscall.Write(t.fd, p)
	if err != nil {
		return 0, fmt.Errorf("write to the terminal: %w", err)
	}
	return n, nil
}

func (t tty) ReadNow(p []byte) (int, error) {
	n, err := syscall.Read(t.fd, p)
	switch {
	case errors.Is(err, syscall.EAGAIN), errors.Is(err, syscall.EINTR):
		return 0, nil
	case err != nil:
		return 0, fmt.Errorf("read the terminal: %w", err)
	case n == 0:
		return 0, io.EOF
	}
	return n, nil
}
