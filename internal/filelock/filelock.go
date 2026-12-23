// Package filelock owns switchboard's flock locks. A lock goes when its file
// closes, so never remove a locked file: remade, it could be locked twice.
// Outside Unix nothing is locked, and every lock reports taken.
package filelock

import "os"

// Take locks the file at path, creating it if missing, and waits if another
// holds it. unlock may be called more than once.
func Take(path string) (unlock func(), err error) {
	f, err := open(path)
	if err != nil {
		return nil, err
	}
	if err := Lock(f); err != nil {
		_ = f.Close()
		return nil, err
	}
	return closer(f), nil
}

func TryTake(path string) (unlock func(), ok bool, err error) {
	f, err := open(path)
	if err != nil {
		return nil, false, err
	}
	taken, err := TryLock(f)
	if err != nil || !taken {
		_ = f.Close()
		return nil, false, err
	}
	return closer(f), true, nil
}

func open(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|os.O_CREATE, 0o600)
}

func closer(f *os.File) func() {
	return func() { _ = f.Close() }
}
