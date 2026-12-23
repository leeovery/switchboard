package export

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/leeovery/switchboard/internal/atomicfile"
	"github.com/leeovery/switchboard/internal/dayfile"
)

type outcome int

const (
	asItWas outcome = iota
	wrote
	gone
)

// File systems may truncate a modification time: SMB to 100 nanoseconds, exFAT to
// 10 milliseconds, HFS+ and some network shares to a second.
var coarserTimes = []time.Duration{100 * time.Nanosecond, time.Microsecond, 10 * time.Millisecond, time.Second}

// A state file that can't be read has its day passed over, while a failed write
// into the folder stops the export.
type unreadable struct {
	error
}

func (u unreadable) Unwrap() error {
	return u.error
}

// looked and wrap are for tests: to prune a day between its stat and its read, and
// to fail writes.
type dayLines struct {
	src, dst *dayfile.Files
	mkdir    func(dir string) error
	looked   func(date string)
	wrap     func(io.Writer) io.Writer
}

func (d dayLines) export(date string) (outcome, error) {
	stat, err := d.src.Stat(date)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return gone, nil
	case err != nil:
		return asItWas, unreadable{err}
	}
	if d.looked != nil {
		d.looked(date)
	}
	if stat.PlainModified.IsZero() {
		return copyFile(d.src.CompressedPath(date), d.dst.CompressedPath(date), d.mkdir)
	}
	return d.snapshot(date, stat)
}

func copyFile(src, dst string, mkdir func(dir string) error) (outcome, error) {
	file, err := os.Open(src)
	if errors.Is(err, fs.ErrNotExist) {
		return gone, nil
	}
	if err != nil {
		return asItWas, unreadable{err}
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil {
		return asItWas, unreadable{err}
	}
	if was, err := os.Stat(dst); err == nil && was.Size() == info.Size() && keptAs(info.ModTime(), was.ModTime()) {
		return asItWas, nil
	}
	err = writeFile(dst, info.ModTime(), mkdir, func(w io.Writer) error {
		_, err := io.Copy(w, readFailing{file})
		return err
	})
	if err != nil {
		return asItWas, err
	}
	return wrote, nil
}

// A truncating file system keeps a time no later than it's given, and a file
// changed a second or more later truncates to a later time, so such a change is
// never taken for none.
func keptAs(modified, kept time.Time) bool {
	if kept.Equal(modified) {
		return true
	}
	for _, precision := range coarserTimes {
		if kept.Equal(kept.Truncate(precision)) && modified.Truncate(precision).Equal(kept) {
			return true
		}
	}
	return false
}

type readFailing struct {
	r io.Reader
}

func (f readFailing) Read(p []byte) (int, error) {
	n, err := f.r.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		err = unreadable{err}
	}
	return n, err
}

func writeFile(path string, modified time.Time, mkdir func(dir string) error, write func(w io.Writer) error) error {
	if err := mkdir(filepath.Dir(path)); err != nil {
		return err
	}
	return atomicfile.WriteModified(path, 0o600, modified, write)
}
