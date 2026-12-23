//go:build !unix

package filelock

import "os"

func TakeDir(string) (unlock func()) {
	return func() {}
}

func Lock(*os.File) error {
	return nil
}

func LockShared(*os.File) error {
	return nil
}

func TryLock(*os.File) (bool, error) {
	return true, nil
}
