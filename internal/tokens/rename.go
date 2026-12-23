package tokens

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/leeovery/switchboard/internal/filelock"
)

// Give makes to's token file a link to from's, so a router going by either id finds the token, and
// a write by either reaches one file, until Drop renames from's onto to. The record stays from's
// till then.
func (s Store) Give(from, to string) error {
	defer filelock.TakeDir(s.dir)()
	if err := give(s.Path(from), s.Path(to)); err != nil {
		return fmt.Errorf("give %s's token file to %s: %w", from, to, err)
	}
	return nil
}

// Drop moves from's token file and record onto to's names. If to's file is no longer the link Give
// made, from's are left. A record to already has is kept, being of a token written since.
func (s Store) Drop(from, to string) error {
	defer filelock.TakeDir(s.dir)()
	moved, err := drop(s.Path(from), s.Path(to))
	if err == nil && moved {
		err = dropRecord(s.takenPath(from), s.takenPath(to))
	}
	if err != nil {
		return fmt.Errorf("move %s's token file onto %s: %w", from, to, err)
	}
	if !moved {
		logger.Warn("left the token file of an account's former id, as its id has one of its own", "id", to, "former", from)
	}
	return nil
}

func give(from, to string) error {
	if there, err := present(from); err != nil || !there {
		return err
	}
	if linked(from, to) {
		return nil
	}
	tmp := filepath.Join(filepath.Dir(to), "."+filepath.Base(to)+".given")
	_ = os.Remove(tmp)
	if err := os.Symlink(filepath.Base(from), tmp); err != nil {
		return err
	}
	if err := os.Rename(tmp, to); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func drop(from, to string) (bool, error) {
	if there, err := present(from); err != nil || !there {
		return err == nil, err
	}
	if !linked(from, to) {
		return false, nil
	}
	if err := os.Rename(from, to); err != nil {
		return false, err
	}
	return true, nil
}

func dropRecord(from, to string) error {
	there, err := present(to)
	switch {
	case err != nil:
		return err
	case there:
		err = os.Remove(from)
	default:
		err = os.Rename(from, to)
	}
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

func present(path string) (bool, error) {
	_, err := os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	case err != nil:
		return false, err
	}
	return true, nil
}

func linked(from, to string) bool {
	dest, err := os.Readlink(to)
	return err == nil && dest == filepath.Base(from)
}
