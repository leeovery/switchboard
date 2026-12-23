package logs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"
	"time"
)

const pollEvery = 500 * time.Millisecond

// PollEvery returns every, or half a second if it's zero.
func PollEvery(every time.Duration) time.Duration {
	if every <= 0 {
		return pollEvery
	}
	return every
}

const tailChunk = 64 << 10

func DefaultPath(dir string) string {
	if path := RoleRouter.Path(dir); exists(path) {
		return path
	}
	return RoleCLI.Path(dir)
}

// Tail takes lines from the last rolled-over file too, if the log holds fewer than n.
func Tail(w io.Writer, path string, n int) error {
	file, err := openToRead(path)
	if err != nil {
		return err
	}
	if file == nil && !exists(rotated(path, 1)) {
		return fmt.Errorf("no log at %s", path)
	}
	defer closeFile(file)
	return writeTail(w, file, path, n)
}

// Follow is Tail, then each line added until ctx is done. It waits for a log that doesn't exist
// yet, and starts from the top of one that's replaced or shrinks.
func Follow(ctx context.Context, w io.Writer, path string, n int, every time.Duration) error {
	file, err := openToRead(path)
	if err != nil {
		return err
	}
	f := &follower{path: path, w: w, file: file}
	defer f.close()
	if err := writeTail(w, file, path, n); err != nil {
		return err
	}
	ticker := time.NewTicker(PollEvery(every))
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if err := f.poll(); err != nil {
				return err
			}
		}
	}
}

// writeTail leaves file just past the last byte it read, to follow on from.
func writeTail(w io.Writer, file *os.File, path string, n int) error {
	var lines []string
	if file != nil {
		info, err := file.Stat()
		if err != nil {
			return fmt.Errorf("read log: %w", err)
		}
		if lines, err = lastLines(file, info.Size(), n); err != nil {
			return err
		}
		if _, err := file.Seek(info.Size(), io.SeekStart); err != nil {
			return fmt.Errorf("read log: %w", err)
		}
	}
	if short := n - len(lines); short > 0 {
		older, err := lastLinesOf(rotated(path, 1), short)
		if err != nil {
			return err
		}
		lines = append(older, lines...)
	}
	_, err := io.WriteString(w, strings.Join(lines, ""))
	return err
}

func lastLinesOf(path string, n int) ([]string, error) {
	file, err := openToRead(path)
	if file == nil {
		return nil, err
	}
	defer closeFile(file)
	info, err := file.Stat()
	if err != nil {
		return nil, fmt.Errorf("read log: %w", err)
	}
	return lastLines(file, info.Size(), n)
}

func lastLines(r io.ReaderAt, size int64, n int) ([]string, error) {
	if n <= 0 {
		return nil, nil
	}
	var chunks [][]byte
	newlines := 0
	start := size
	for start > 0 && newlines <= n {
		chunk := make([]byte, min(start, tailChunk))
		start -= int64(len(chunk))
		if _, err := r.ReadAt(chunk, start); err != nil {
			return nil, fmt.Errorf("read log: %w", err)
		}
		chunks = append(chunks, chunk)
		newlines += bytes.Count(chunk, []byte("\n"))
	}
	slices.Reverse(chunks)
	lines := strings.SplitAfter(string(bytes.Join(chunks, nil)), "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	if start > 0 {
		// It began part way into the file, maybe part way into a line.
		lines = lines[1:]
	}
	return lines[max(len(lines)-n, 0):], nil
}

type follower struct {
	path string
	w    io.Writer
	// file is nil until there's a log to open.
	file *os.File
}

func (f *follower) poll() error {
	if err := f.copy(); err != nil {
		return err
	}
	named, err := os.Stat(f.path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read log: %w", err)
	}
	if f.file != nil {
		if open, err := f.file.Stat(); err == nil && os.SameFile(open, named) {
			return f.rewindIfShrunk(named.Size())
		}
	}
	return f.reopen()
}

// The open file is copied again first: records can reach it as it's replaced.
func (f *follower) reopen() error {
	file, err := openToRead(f.path)
	if file == nil {
		return err
	}
	if err := f.copy(); err != nil {
		closeFile(file)
		return err
	}
	f.close()
	f.file = file
	return f.copy()
}

func (f *follower) rewindIfShrunk(size int64) error {
	at, err := f.file.Seek(0, io.SeekCurrent)
	if err != nil {
		return fmt.Errorf("read log: %w", err)
	}
	if size >= at {
		return nil
	}
	if _, err := f.file.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("read log: %w", err)
	}
	return f.copy()
}

func (f *follower) copy() error {
	if f.file == nil {
		return nil
	}
	if _, err := io.Copy(f.w, f.file); err != nil {
		return fmt.Errorf("follow log: %w", err)
	}
	return nil
}

func (f *follower) close() {
	closeFile(f.file)
}

// openToRead returns neither file nor error when there's no such file.
func openToRead(path string) (*os.File, error) {
	file, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read log: %w", err)
	}
	return file, nil
}

func closeFile(file *os.File) {
	if file != nil {
		_ = file.Close()
	}
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
