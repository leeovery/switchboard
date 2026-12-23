//go:build darwin

package backdrop

import "golang.org/x/sys/unix"

// fread is FREAD of <sys/fcntl.h>, which x/sys doesn't name: with it TIOCFLUSH
// flushes input alone, as tcflush's TCIFLUSH does.
const fread = 0x1

func dropTyped(fd uintptr) error {
	return unix.IoctlSetPointerInt(int(fd), unix.TIOCFLUSH, fread)
}
