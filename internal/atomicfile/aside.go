package atomicfile

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	asideMark = ".corrupt-"
	keptAside = 3
)

// SetAside renames the file at path, found corrupt, to
// <path>.corrupt-<Unix seconds>, and returns that, or "" if it couldn't. It can
// also return both a path and the error of removing older ones.
func SetAside(path string, now time.Time) (string, error) {
	aside := fmt.Sprintf("%s%s%d", path, asideMark, now.Unix())
	if err := os.Rename(path, aside); err != nil {
		return "", err
	}
	return aside, removeOlderAside(path, aside)
}

type setAside struct {
	name string
	at   int64
}

// kept survives whatever the others' times say: a clock once set ahead dates
// them after now.
func removeOlderAside(path, kept string) error {
	dir := filepath.Dir(path)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	prefix := filepath.Base(path) + asideMark
	var aside []setAside
	for _, e := range entries {
		if at, ok := asideAt(e, prefix); ok && e.Name() != filepath.Base(kept) {
			aside = append(aside, setAside{name: e.Name(), at: at})
		}
	}
	slices.SortFunc(aside, func(a, b setAside) int { return cmp.Compare(b.at, a.at) })
	var errs []error
	for _, older := range aside[min(keptAside-1, len(aside)):] {
		if err := os.Remove(filepath.Join(dir, older.name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func asideAt(e fs.DirEntry, prefix string) (int64, bool) {
	stamp, ok := strings.CutPrefix(e.Name(), prefix)
	if !ok || e.IsDir() {
		return 0, false
	}
	at, err := strconv.ParseInt(stamp, 10, 64)
	return at, err == nil
}
