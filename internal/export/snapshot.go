package export

import (
	"bufio"
	"cmp"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"

	"github.com/leeovery/switchboard/internal/dayfile"
)

const headerRead = 256

var lineEnding = []byte{'\n'}

// stat was taken before the lines are read, so a line appended meanwhile is
// written by the next export.
func (d dayLines) snapshot(date string, stat dayfile.DayStat) (outcome, error) {
	dst, mark := d.dst.CompressedPath(date), markOf(stat)
	if snapshotted(dst, mark) {
		return asItWas, nil
	}
	var read, written error
	err := writeFile(dst, stat.PlainModified, d.mkdir, func(w io.Writer) error {
		if d.wrap != nil {
			w = d.wrap(w)
		}
		read, written = d.snapshotTo(w, date, mark)
		return cmp.Or(written, read)
	})
	switch {
	case written != nil || err != nil && read == nil:
		return asItWas, err
	case errors.Is(read, fs.ErrNotExist):
		return gone, nil
	case read != nil:
		return asItWas, unreadable{read}
	}
	return wrote, nil
}

func (d dayLines) snapshotTo(w io.Writer, date, mark string) (read, written error) {
	member := gzip.NewWriter(w)
	member.Comment = mark
	_, _, read = dayfile.ReadDay(d.src, date, jsonLine, func(line []byte) bool {
		if _, written = member.Write(line); written == nil {
			_, written = member.Write(lineEnding)
		}
		return written == nil
	})
	if written == nil {
		written = member.Close()
	}
	return read, written
}

// To the nanosecond, which the folder's file system needn't keep.
func markOf(stat dayfile.DayStat) string {
	return fmt.Sprintf("switchboard plain %d %d", stat.PlainSize, stat.PlainModified.UnixNano())
}

// Read in small pieces, as a file in a synced folder may be fetched as it's read.
func snapshotted(path, mark string) bool {
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer func() { _ = file.Close() }()
	header, err := gzip.NewReader(bufio.NewReaderSize(file, headerRead))
	return err == nil && header.Comment == mark
}

// A line that isn't JSON is one still being written, which the next export takes
// whole.
func jsonLine(line []byte) ([]byte, bool) {
	return line, json.Valid(line)
}
