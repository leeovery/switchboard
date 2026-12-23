//go:build !unix

package tokens

import (
	"io/fs"
	"os"
)

const openFlags = os.O_RDONLY

const tightenFlags = openFlags

// Only Unix says who owns a file, so elsewhere no token file counts as the user's.
func owner(fs.FileInfo) (int, bool) {
	return 0, false
}

func links(fs.FileInfo) (uint64, bool) {
	return 0, false
}
