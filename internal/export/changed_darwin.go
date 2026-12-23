//go:build darwin

package export

import (
	"io/fs"
	"syscall"
	"time"
)

// changed is the later of ctime and birthtime, as setting a file's modified time
// back takes one of them with it. APFS moves the birthtime back and ctime on to
// now. On FAT and exFAT, macOS gives the modified time as the ctime, and the
// birthtime stays when the file was made.
func changed(info fs.FileInfo) time.Time {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return info.ModTime()
	}
	ctime, born := time.Unix(st.Ctimespec.Unix()), time.Unix(st.Birthtimespec.Unix())
	if born.After(ctime) {
		return born
	}
	return ctime
}
