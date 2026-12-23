// Package tokens keeps each account's token in a file of its own, which counts only while it's
// the user's and no one else can read or write it.
package tokens

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/leeovery/switchboard/internal/atomicfile"
	"github.com/leeovery/switchboard/internal/filelock"
)

const (
	dirName = "tokens"
	maxFile = 4 << 10
	// shared are the permission bits that let others read or write.
	shared  fs.FileMode = 0o066
	private fs.FileMode = 0o700
)

// Store is <state dir>/tokens/<id> for each account, with its record beside it, <id>.taken.
// config keeps an id a plain file name.
type Store struct {
	dir string
	uid int
}

func NewStore(stateDir string, uid int) Store {
	return Store{dir: filepath.Join(stateDir, dirName), uid: uid}
}

func (s Store) Path(id string) string {
	return filepath.Join(s.dir, id)
}

// Read's error wraps ErrMissing if the file is missing or blank, and ErrEmpty too if it's blank.
func (s Store) Read(id string) (Token, error) {
	path := s.Path(id)
	data, err := s.readPrivate(path)
	if err != nil {
		return Token{}, err
	}
	token, err := parse(data)
	switch {
	case errors.Is(err, ErrMissing):
		return Token{}, fmt.Errorf("%w: write it to %s, which is empty", ErrEmpty, path)
	case err != nil:
		return Token{}, fmt.Errorf("the token file %s holds more than a token: write the token alone to it", path)
	}
	return token, nil
}

func (s Store) readPrivate(path string) ([]byte, error) {
	data, err := readChecked(path, "the token file", maxFile, func(info fs.FileInfo) error { return s.checkPrivate(path, info) })
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%w: write it to %s", ErrMissing, path)
	}
	return data, err
}

// check is given the file that's open, so swapping what's at path can't get past it.
func readChecked(path, what string, most int64, check func(fs.FileInfo) error) ([]byte, error) {
	f, err := os.OpenFile(path, openFlags, 0)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", what, err)
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", what, err)
	}
	if err := check(info); err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(f, most+1))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", what, err)
	}
	return data, nil
}

func (s Store) checkPrivate(path string, info fs.FileInfo) error {
	mode := info.Mode()
	if !mode.IsRegular() {
		return fmt.Errorf("the token file %s isn't a file: replace it with one holding the token", path)
	}
	if !s.owns(info) {
		return fmt.Errorf("the token file %s is another user's: replace it with one of your own", path)
	}
	if exposed := mode.Perm() & shared; exposed != 0 {
		return fmt.Errorf("other users can %s the token file (mode %04o): chmod 600 %s", access(exposed), mode.Perm(), path)
	}
	return nil
}

func (s Store) owns(info fs.FileInfo) bool {
	uid, ok := owner(info)
	return ok && uid == s.uid
}

func access(exposed fs.FileMode) string {
	read, write := exposed&0o044 != 0, exposed&0o022 != 0
	switch {
	case read && write:
		return "read and write"
	case read:
		return "read"
	default:
		return "write"
	}
}

func parse(data []byte) (Token, error) {
	if len(data) > maxFile {
		return Token{}, ErrNotAToken
	}
	return Parse(string(data))
}

// Write writes through a link rather than replacing it, and is synced, as a token lost to a crash
// takes a new setup token to replace. Failing to record the date is only logged. The token and
// record are written under the directory's lock, which Remove takes too, so the two at once can't
// leave a record of a removed account.
func (s Store) Write(id string, token Token, taken time.Time) error {
	if err := s.keepPrivate(); err != nil {
		return err
	}
	defer filelock.TakeDir(s.dir)()
	target, err := atomicfile.Target(s.Path(id))
	if err != nil {
		return fmt.Errorf("write the token file: %w", err)
	}
	if err := atomicfile.Write(target, []byte(token.Reveal()+"\n"), 0o600); err != nil {
		return fmt.Errorf("write the token file: %w", err)
	}
	if err := s.writeTaken(id, token, taken); err != nil {
		logger.Warn("couldn't record when the token was taken", "account", id, "error", err)
	}
	return nil
}

func (s Store) keepPrivate() error {
	if err := os.MkdirAll(s.dir, private); err != nil {
		return fmt.Errorf("create the tokens directory: %w", err)
	}
	if err := os.Chmod(s.dir, private); err != nil {
		return fmt.Errorf("make the tokens directory private: %w", err)
	}
	return nil
}

func (s Store) Dir() string {
	return s.dir
}

// Tighten makes the tokens directory and its records private. It never makes the directory.
func (s Store) Tighten() (was fs.FileMode, tightened bool, err error) {
	info, err := os.Stat(s.dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return 0, false, nil
	case err != nil:
		return 0, false, fmt.Errorf("make the tokens directory private: %w", err)
	case !info.IsDir():
		return 0, false, fmt.Errorf("the tokens directory %s isn't a directory: remove it, and write the tokens again", s.dir)
	}
	was = info.Mode().Perm()
	tightened = was != private
	if tightened {
		if err := os.Chmod(s.dir, private); err != nil {
			return was, false, fmt.Errorf("make the tokens directory private: %w", err)
		}
	}
	s.tightenRecords()
	return was, tightened, nil
}

type Removed struct {
	File bool
	// LinkedTo is "" if the token file wasn't a link.
	LinkedTo string
	// LinkedToGone means the name LinkedTo gives was the record's path, a second name of the token
	// file, and went with it.
	LinkedToGone bool
}

// Remove leaves what a link leads to, which is kept elsewhere and isn't switchboard's to delete.
// A file at the record's path that's the token's only copy is left too.
func (s Store) Remove(id string) (Removed, error) {
	defer filelock.TakeDir(s.dir)()
	// Judged first, as it can't be once the token file is gone.
	at := s.tokenAtRecord(id)
	removed, err := s.removeToken(id)
	if err != nil {
		return Removed{}, err
	}
	switch at {
	case onlyName:
	case uncounted:
		logger.Warn("left what's where the record of when the token was taken goes", "account", id,
			"error", "it's the token file's, by a number of names that can't be told, so it may be its only copy")
	case secondName:
		s.removeRecord(id)
		removed.LinkedToGone = removed.LinkedTo != "" && gone(removed.LinkedTo)
	default:
		s.forgetTaken(id)
	}
	return removed, nil
}

type tokenAt int

const (
	notTokens tokenAt = iota
	onlyName
	secondName
	uncounted
)

func (s Store) tokenAtRecord(id string) tokenAt {
	record, err := os.Lstat(s.takenPath(id))
	if err != nil || !record.Mode().IsRegular() {
		return notTokens
	}
	token, err := os.Stat(s.Path(id))
	if err != nil || !os.SameFile(record, token) {
		return notTokens
	}
	switch n, ok := links(record); {
	case !ok:
		return uncounted
	case n == 1:
		return onlyName
	}
	return secondName
}

func gone(path string) bool {
	_, err := os.Lstat(path)
	return errors.Is(err, fs.ErrNotExist)
}

func (s Store) removeToken(id string) (Removed, error) {
	path := s.Path(id)
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return Removed{}, nil
	case err != nil:
		return Removed{}, fmt.Errorf("remove the token file: %w", err)
	}
	removed := Removed{File: true}
	if info.Mode()&fs.ModeSymlink != 0 {
		removed.LinkedTo = linkedTo(path)
	}
	if err := os.Remove(path); err != nil {
		return Removed{}, fmt.Errorf("remove the token file: %w", err)
	}
	return removed, nil
}

func linkedTo(path string) string {
	if target, err := atomicfile.Target(path); err == nil {
		return target
	}
	target, _ := os.Readlink(path)
	return target
}
