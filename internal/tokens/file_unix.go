//go:build unix

package tokens

import (
	"io/fs"
	"os"
	"syscall"
)

// Non-blocking, as opening a pipe would otherwise wait for a writer.
const openFlags = os.O_RDONLY | syscall.O_NONBLOCK

const tightenFlags = openFlags | syscall.O_NOFOLLOW

func owner(info fs.FileInfo) (int, bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return int(st.Uid), true
}

func links(info fs.FileInfo) (uint64, bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return uint64(st.Nlink), true
}
