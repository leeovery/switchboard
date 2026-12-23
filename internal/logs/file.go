package logs

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"sync"

	"github.com/leeovery/switchboard/internal/filelock"
)

const (
	maxSize = 10 << 20
	keep    = 5

	dirMode  = 0o700
	fileMode = 0o600
)

// Several processes can share a log, so each record goes out in one appending write. Nothing is
// buffered, so a record is safe even if the process then execs or exits.
type logFile struct {
	path    string
	maxSize int64
	keep    int

	mu     sync.Mutex
	file   *os.File
	closed bool
}

func openFile(dir string, role Role) (*logFile, error) {
	if !filepath.IsAbs(dir) {
		return nil, fmt.Errorf("log directory %q isn't an absolute path", dir)
	}
	return openLog(role.Path(dir), maxSize, keep)
}

func MakeDir(dir string) error {
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return fmt.Errorf("create the log directory: %w", err)
	}
	return nil
}

func openLog(path string, maxSize int64, keep int) (*logFile, error) {
	if err := MakeDir(filepath.Dir(path)); err != nil {
		return nil, err
	}
	l := &logFile{path: path, maxSize: maxSize, keep: keep}
	file, err := l.open()
	if err != nil {
		return nil, err
	}
	l.file = file
	return l, nil
}

func (l *logFile) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return 0, os.ErrClosed
	}
	if err := l.makeRoom(int64(len(p))); err != nil {
		return 0, err
	}
	return l.file.Write(p)
}

func (l *logFile) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.closed = true
	return l.file.Close()
}

// An empty log takes a record of any size.
func (l *logFile) makeRoom(n int64) error {
	info, err := l.file.Stat()
	if err != nil || !l.isAtPath(info) {
		if err := l.reopen(); err != nil {
			return err
		}
		if info, err = l.file.Stat(); err != nil {
			return fmt.Errorf("write log: %w", err)
		}
	}
	if info.Size() > 0 && info.Size()+n > l.maxSize {
		l.roll(info)
		return l.reopen()
	}
	return nil
}

func (l *logFile) isAtPath(info os.FileInfo) bool {
	named, err := os.Stat(l.path)
	return err == nil && os.SameFile(info, named)
}

// On failure the open file stays, for the next write to try again.
func (l *logFile) reopen() error {
	file, err := l.open()
	if err != nil {
		return err
	}
	_ = l.file.Close()
	l.file = file
	return nil
}

func (l *logFile) open() (*os.File, error) {
	if info, err := os.Stat(l.path); err == nil && info.Size() >= l.maxSize {
		l.roll(info)
	}
	file, err := os.OpenFile(l.path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, fileMode)
	if err != nil {
		return nil, fmt.Errorf("open log: %w", err)
	}
	return file, nil
}

// Processes take turns under a lock on the directory, as two at once can rename one's new log
// over the other's rolled one. A log that can't be rolled is written past its cap.
func (l *logFile) roll(full os.FileInfo) {
	unlock := filelock.TakeDir(filepath.Dir(l.path))
	defer unlock()
	if named, err := os.Stat(l.path); err != nil || !os.SameFile(named, full) {
		return
	}
	for n := l.keep - 1; n > 0; n-- {
		_ = os.Rename(rotated(l.path, n), rotated(l.path, n+1))
	}
	_ = os.Rename(l.path, rotated(l.path, 1))
}

func rotated(path string, n int) string {
	return path + "." + strconv.Itoa(n)
}

// tee, unlike io.MultiWriter, writes to every writer even when one fails.
type tee []io.Writer

func (t tee) Write(p []byte) (int, error) {
	var errs []error
	for _, w := range t {
		if _, err := w.Write(p); err != nil {
			errs = append(errs, err)
		}
	}
	return len(p), errors.Join(errs...)
}
