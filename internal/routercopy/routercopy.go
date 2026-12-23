// Package routercopy keeps the router's own copy of switchboard, which the
// LaunchAgent runs. macOS keeps what the user allows against a binary's path,
// and Homebrew moves each version, so the copy's path never changes.
package routercopy

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/leeovery/switchboard/internal/atomicfile"
	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/filelock"
)

// FromFlag names serve's flag for the binary the router upgrades from, as
// service install was run by it, such as Homebrew's link.
const FromFlag = "from"

const (
	name = "switchboard"
	// Named like a file written beside the copy, so RemoveLeftovers removes one a
	// router left.
	nextName = "." + name + ".next"
	// Not named like a leftover, so RemoveLeftovers never removes it.
	lockName             = ".lock"
	fileMode fs.FileMode = 0o755
	dirMode  fs.FileMode = 0o700
)

type Copy struct {
	path string
}

func Find(getenv func(string) string, homeDir func() (string, error)) (Copy, error) {
	dir, err := config.RouterDir(getenv, homeDir)
	if err != nil {
		return Copy{}, err
	}
	return Copy{path: filepath.Join(dir, name)}, nil
}

func At(path string) Copy {
	return Copy{path: path}
}

func (c Copy) Path() string {
	return c.path
}

func (c Copy) dir() string {
	return filepath.Dir(c.path)
}

func (c Copy) Make(binary string) error {
	staged, err := c.Stage(binary)
	if err != nil {
		return err
	}
	return staged.Commit()
}

type Staged struct {
	path, over string
	from       fs.FileInfo
}

func (s Staged) Path() string {
	return s.path
}

// From is the file that was opened to be copied. A link can move on just before
// that, so a caller checks it's the file it meant.
func (s Staged) From() fs.FileInfo {
	return s.from
}

// Commit renames over the copy. Never write into the copy instead: macOS
// remembers a signed binary by its file, and kills one changed in place.
func (s Staged) Commit() error {
	if err := os.Rename(s.path, s.over); err != nil {
		_ = os.Remove(s.path)
		return fmt.Errorf("put the copy of switchboard in place of the router's, %s: %w", s.over, err)
	}
	return nil
}

func (s Staged) Discard() error {
	if err := os.Remove(s.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove the copy of switchboard staged beside the router's: %w", err)
	}
	return nil
}

// Stage copies binary to a hidden file beside the copy, keeping its
// modification time, which Matches compares.
func (c Copy) Stage(binary string) (Staged, error) {
	staged, err := c.stage(binary)
	if err != nil {
		return Staged{}, fmt.Errorf("copy %s beside the router's copy, %s: %w", binary, c.path, err)
	}
	return staged, nil
}

// StageNext is Stage at one unchanging name, as macOS keeps what it allows a
// binary run there against its path. Renaming to it keeps it whole, but
// callers must not stage two at once.
func (c Copy) StageNext(binary string) (Staged, error) {
	staged, err := c.Stage(binary)
	if err != nil {
		return Staged{}, err
	}
	next := filepath.Join(c.dir(), nextName)
	if err := os.Rename(staged.path, next); err != nil {
		_ = os.Remove(staged.path)
		return Staged{}, fmt.Errorf("copy %s beside the router's copy, %s: %w", binary, c.path, err)
	}
	staged.path = next
	return staged, nil
}

func (c Copy) stage(binary string) (Staged, error) {
	source, err := os.Open(binary)
	if err != nil {
		return Staged{}, err
	}
	defer func() { _ = source.Close() }()
	info, err := source.Stat()
	if err != nil {
		return Staged{}, err
	}
	if !info.Mode().IsRegular() {
		return Staged{}, fmt.Errorf("%s isn't a file", binary)
	}
	if err := c.makeDir(); err != nil {
		return Staged{}, err
	}
	staged, err := atomicfile.StageModified(c.path, fileMode, info.ModTime(), func(w io.Writer) error {
		_, err := io.Copy(w, source)
		return err
	})
	if err != nil {
		return Staged{}, err
	}
	return Staged{path: staged, over: c.path, from: info}, nil
}

func (c Copy) makeDir() error {
	if err := os.MkdirAll(filepath.Dir(c.dir()), 0o755); err != nil {
		return err
	}
	if err := os.Mkdir(c.dir(), dirMode); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	return nil
}

// Matches reports whether the copy is of binary, by size and modification time.
// It compares bytes if only the times differ, as on a disk with coarser ones.
func (c Copy) Matches(binary string) (bool, error) {
	want, err := os.Stat(binary)
	if err != nil {
		return false, fmt.Errorf("compare the router's copy with %s: %w", binary, err)
	}
	have, err := os.Stat(c.path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("compare the router's copy with %s: %w", binary, err)
	case have.Size() != want.Size():
		return false, nil
	case have.ModTime().Equal(want.ModTime()):
		return true, nil
	}
	same, err := sameBytes(c.path, binary)
	if err != nil {
		return false, fmt.Errorf("compare the router's copy with %s: %w", binary, err)
	}
	return same, nil
}

func sameBytes(a, b string) (bool, error) {
	fa, err := os.Open(a)
	if err != nil {
		return false, err
	}
	defer func() { _ = fa.Close() }()
	fb, err := os.Open(b)
	if err != nil {
		return false, err
	}
	defer func() { _ = fb.Close() }()
	bufA, bufB := make([]byte, 64<<10), make([]byte, 64<<10)
	for {
		na, errA := io.ReadFull(fa, bufA)
		nb, errB := io.ReadFull(fb, bufB)
		if err := errors.Join(unended(errA), unended(errB)); err != nil {
			return false, err
		}
		if !bytes.Equal(bufA[:na], bufB[:nb]) {
			return false, nil
		}
		if na < len(bufA) {
			return true, nil
		}
	}
}

func unended(err error) error {
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return nil
	}
	return err
}

// Missing is false for a copy that can't be looked at.
func (c Copy) Missing() bool {
	_, err := os.Stat(c.path)
	return errors.Is(err, fs.ErrNotExist)
}

// RemoveLeftovers removes every hidden copy beside the router's, staged ones
// included.
func (c Copy) RemoveLeftovers() error {
	leftovers, err := atomicfile.Leftovers(c.path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return fmt.Errorf("find what copies cut short left beside the router's copy: %w", err)
	}
	var errs []error
	for _, leftover := range leftovers {
		if err := os.Remove(leftover); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("remove what copies cut short left beside the router's copy: %w", err)
	}
	return nil
}

// Lock is held by whoever changes the copy or the plist that runs it: service
// install, and a router moving over to the copy. It makes the directory, and
// exec lets it go. unlock may be called more than once.
func (c Copy) Lock() (unlock func(), err error) {
	path, err := c.lockPath()
	if err != nil {
		return nil, err
	}
	unlock, err = filelock.Take(path)
	if err != nil {
		return nil, fmt.Errorf("lock the router's copy: %w", err)
	}
	return unlock, nil
}

func (c Copy) TryLock() (unlock func(), ok bool, err error) {
	path, err := c.lockPath()
	if err != nil {
		return nil, false, err
	}
	unlock, ok, err = filelock.TryTake(path)
	if err != nil {
		return nil, false, fmt.Errorf("lock the router's copy: %w", err)
	}
	return unlock, ok, nil
}

func (c Copy) lockPath() (string, error) {
	if err := c.makeDir(); err != nil {
		return "", fmt.Errorf("make the router's copy's directory, %s: %w", c.dir(), err)
	}
	return filepath.Join(c.dir(), lockName), nil
}

func (c Copy) Remove() error {
	if err := os.RemoveAll(c.dir()); err != nil {
		return fmt.Errorf("remove the router's copy of switchboard: %w", err)
	}
	return nil
}
