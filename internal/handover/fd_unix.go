//go:build unix

package handover

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

// dup's copies are left open across exec. f is read through SyscallConn
// because Fd would put the socket in blocking mode.
func dupForExec(f *os.File) (int, error) {
	raw, err := f.SyscallConn()
	if err != nil {
		return 0, err
	}
	fd, dupErr := -1, error(nil)
	if err := raw.Control(func(s uintptr) { fd, dupErr = syscall.Dup(int(s)) }); err != nil {
		return 0, err
	}
	return fd, dupErr
}

// macOS's getsockopt doesn't say whether a socket listens, so an unconnected
// stream socket passes for a listener.
func listening(fd int) error {
	kind, err := syscall.GetsockoptInt(fd, syscall.SOL_SOCKET, syscall.SO_TYPE)
	switch {
	case err != nil:
		return fmt.Errorf("not a socket: %w", err)
	case kind != syscall.SOCK_STREAM:
		return errors.New("not a stream socket")
	}
	if _, err := syscall.Getpeername(fd); !errors.Is(err, syscall.ENOTCONN) {
		return errors.New("a connected socket, not a listener")
	}
	return nil
}

func closeFD(fd int) {
	_ = syscall.Close(fd)
}

func keepFromExec(fd int) {
	syscall.CloseOnExec(fd)
}
