//go:build !darwin

package export

import (
	"io/fs"
	"time"
)

func changed(info fs.FileInfo) time.Time {
	return info.ModTime()
}
