// Package atomicfile writes files whole or not at all: each is written beside
// where it goes, synced, then renamed into place. One found corrupt is set
// aside.
package atomicfile

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const maxLinks = 40

// Target returns where writing to path leads, through any links, which needn't
// exist yet. Write renames over a link at path, so write to a linked file at
// its target.
func Target(path string) (string, error) {
	named := path
	followed := false
	for range maxLinks {
		info, err := os.Lstat(path)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return reached(named, path, followed)
		case err != nil:
			return "", err
		case info.Mode()&fs.ModeSymlink == 0:
			return reached(named, path, followed)
		}
		dest, err := os.Readlink(path)
		if err != nil {
			return "", err
		}
		if !filepath.IsAbs(dest) {
			// The system reads a relative link from the link's directory. filepath.Join
			// would clean it, taking a ".." back through a linked directory, where the
			// system goes back from where that link leads.
			dir, _ := split(path)
			dest = dir + string(filepath.Separator) + dest
		}
		path, followed = dest, true
	}
	return "", fmt.Errorf("%s: too many links", named)
}

func reached(named, path string, followed bool) (string, error) {
	clean, err := resolved(path)
	switch {
	case err != nil:
		return "", fmt.Errorf("%s: %w", named, err)
	case followed:
		return clean, nil
	}
	return path, nil
}

// resolved follows the links in path's directory as far as it exists. A ".."
// after a missing directory is an error: the system would go no further.
func resolved(path string) (string, error) {
	dir, rest := split(path)
	for {
		followed, err := filepath.EvalSymlinks(dir)
		if err == nil {
			parts := strings.Split(rest, string(filepath.Separator))
			if slices.Contains(parts[1:], "..") {
				return "", fmt.Errorf("leads back out of %s, which isn't there", filepath.Join(followed, parts[0]))
			}
			return filepath.Join(followed, rest), nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		parent, name := split(dir)
		if parent == dir {
			return path, nil
		}
		dir, rest = parent, name+string(filepath.Separator)+rest
	}
}

// filepath.Split would leave the directory's trailing separator, and
// filepath.Dir would clean it.
func split(path string) (dir, base string) {
	i := strings.LastIndexByte(path, filepath.Separator)
	switch {
	case i < 0:
		return ".", path
	case i == 0:
		return string(filepath.Separator), path[1:]
	}
	return path[:i], path[i+1:]
}

func Write(path string, data []byte, perm fs.FileMode) error {
	return WriteFrom(path, perm, func(w io.Writer) error {
		_, err := w.Write(data)
		return err
	})
}

func WriteFrom(path string, perm fs.FileMode, write func(w io.Writer) error) error {
	return WriteChecked(path, perm, write, func() error { return nil })
}

// WriteChecked is WriteFrom, but calls check just before the rename, so a
// caller can refuse to replace a file changed since it read it.
func WriteChecked(path string, perm fs.FileMode, write func(w io.Writer) error, check func() error) error {
	return writeBeside(path, perm, write, func(string) error { return check() })
}

// WriteModified is WriteFrom, the file given that modification time before the
// rename, so it's never found whole with another.
func WriteModified(path string, perm fs.FileMode, modified time.Time, write func(w io.Writer) error) error {
	return writeBeside(path, perm, write, func(tmp string) error { return os.Chtimes(tmp, time.Time{}, modified) })
}

// StageModified is Stage, the file given that modification time.
func StageModified(path string, perm fs.FileMode, modified time.Time, write func(w io.Writer) error) (string, error) {
	return stage(path, perm, write, func(tmp string) error { return os.Chtimes(tmp, time.Time{}, modified) })
}

// Stage writes a hidden file beside path and returns it, for the caller to
// rename into place or remove. On failure it leaves nothing.
func Stage(path string, perm fs.FileMode, write func(w io.Writer) error) (string, error) {
	return stage(path, perm, write, func(string) error { return nil })
}

// Leftovers lists the files written beside path and never renamed or removed,
// staged ones included.
func Leftovers(path string) ([]string, error) {
	dir := filepath.Dir(path)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var found []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasPrefix(e.Name(), besidePrefix(path)) {
			found = append(found, filepath.Join(dir, e.Name()))
		}
	}
	return found, nil
}

// LeftoverOf returns the file that name was written beside, if Write or Stage
// made it: hidden, with os.CreateTemp's digits last. Other hidden files, such
// as iCloud Drive's .<name>.icloud, aren't switchboard's.
func LeftoverOf(name string) (string, bool) {
	rest, hidden := strings.CutPrefix(name, ".")
	i := strings.LastIndexByte(rest, '.')
	if !hidden || i <= 0 || i == len(rest)-1 || strings.Trim(rest[i+1:], "0123456789") != "" {
		return "", false
	}
	return rest[:i], true
}

func besidePrefix(path string) string {
	return "." + filepath.Base(path) + "."
}

func writeBeside(path string, perm fs.FileMode, write func(w io.Writer) error, before func(tmp string) error) error {
	tmp, err := stage(path, perm, write, before)
	if err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func stage(path string, perm fs.FileMode, write func(w io.Writer) error, before func(tmp string) error) (_ string, err error) {
	tmp, err := os.CreateTemp(filepath.Dir(path), besidePrefix(path)+"*")
	if err != nil {
		return "", err
	}
	defer func() {
		if err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
		}
	}()
	if err = tmp.Chmod(perm); err != nil {
		return "", err
	}
	buffered := bufio.NewWriter(tmp)
	if err = write(buffered); err != nil {
		return "", err
	}
	if err = buffered.Flush(); err != nil {
		return "", err
	}
	if err = tmp.Sync(); err != nil {
		return "", err
	}
	if err = tmp.Close(); err != nil {
		return "", err
	}
	if err = before(tmp.Name()); err != nil {
		return "", err
	}
	return tmp.Name(), nil
}
