package export

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/atomicfile"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/readings"
)

// A staged file younger than this may be one that another export, run by hand
// beside the router's, is still writing.
const leftoverAge = time.Hour

// ErrNoFolder is a NoParents export finding no folder, and unable to make it.
var ErrNoFolder = errors.New("it isn't there")

// Making a disk's mount point that's already there can fail for want of the right
// to write /Volumes, so makeDir looks for it. One not mounted can't be made.
func makeDir(dir string) error {
	err := makeIn(dir)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, ErrNoFolder):
		return fmt.Errorf("%w, nor the folder it goes in", ErrNoFolder)
	}
	info, look := os.Stat(dir)
	switch {
	case look == nil && info.IsDir():
		return nil
	case errors.Is(look, fs.ErrNotExist):
		return fmt.Errorf("%w, and can't be made: %w", ErrNoFolder, err)
	}
	return err
}

// A link to nothing is never reachable, as nothing can be made in its place.
func Reachable(dir string) bool {
	for _, path := range []string{dir, filepath.Dir(dir)} {
		if _, err := os.Lstat(path); err != nil {
			continue
		}
		info, err := os.Stat(path)
		return err == nil && info.IsDir()
	}
	return false
}

func (e Exporter) making(root string) func(dir string) error {
	if !e.NoParents {
		return makeAll
	}
	return func(dir string) error { return makeBelow(root, dir) }
}

func makeAll(dir string) error {
	return os.MkdirAll(dir, 0o700)
}

func makeBelow(root, dir string) error {
	rel, err := filepath.Rel(root, dir)
	if err != nil {
		return err
	}
	for part := range strings.SplitSeq(rel, string(filepath.Separator)) {
		if part == "." {
			continue
		}
		root = filepath.Join(root, part)
		if err := makeIn(root); err != nil {
			return err
		}
	}
	return nil
}

func makeIn(path string) error {
	err := os.Mkdir(path, 0o700)
	switch {
	case err == nil, errors.Is(err, fs.ErrExist):
		return nil
	case errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("%s: %w", filepath.Dir(path), ErrNoFolder)
	}
	return err
}

func (e Exporter) removeLeftovers(folder string) []Leftover {
	var unremoved []Leftover
	for _, dir := range []string{folder, ledger.Dir(folder), readings.Dir(folder)} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if !e.leftover(entry) {
				continue
			}
			path := filepath.Join(dir, entry.Name())
			if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
				unremoved = append(unremoved, Leftover{Path: path, Err: err})
			}
		}
	}
	return unremoved
}

// Judged by changed, never the modification time, which a write sets back to its
// source's just before renaming the file into place.
func (e Exporter) leftover(entry fs.DirEntry) bool {
	if _, staged := atomicfile.LeftoverOf(entry.Name()); !staged || !entry.Type().IsRegular() {
		return false
	}
	info, err := entry.Info()
	return err == nil && e.Now().Sub(changed(info)) >= leftoverAge
}
