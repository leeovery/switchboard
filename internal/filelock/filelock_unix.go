//go:build unix

package filelock

import (
	"errors"
	"io/fs"
	"os"
	"syscall"
)

// TakeDir locks the directory dir, waiting if another holds it. If it can't, it
// carries on unlocked, so the caller can't assume it holds anything.
func TakeDir(dir string) (unlock func()) {
	d, err := os.Open(dir)
	if err != nil {
		return func() {}
	}
	if err := Lock(d); err != nil {
		_ = d.Close()
		return func() {}
	}
	return closer(d)
}

func Lock(f *os.File) error {
	return flock(f, syscall.LOCK_EX)
}

func LockShared(f *os.File) error {
	return flock(f, syscall.LOCK_SH)
}

func TryLock(f *os.File) (bool, error) {
	err := flock(f, syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return false, nil
	}
	return err == nil, err
}

func flock(f *os.File, how int) error {
	if err := retried(syscall.Flock, int(f.Fd()), how); err != nil {
		return &fs.PathError{Op: "flock", Path: f.Name(), Err: err}
	}
	return nil
}

func retried(lock func(fd, how int) error, fd, how int) error {
	for {
		if err := lock(fd, how); !errors.Is(err, syscall.EINTR) {
			return err
		}
	}
}
