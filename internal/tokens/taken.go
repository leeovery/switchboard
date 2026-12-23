package tokens

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/atomicfile"
	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/logs"
	"github.com/leeovery/switchboard/internal/redact"
)

var logger = logs.For("tokens")

// An account's id can't hold a '.', so no token file is named with takenExt.
const takenExt = ".taken"

// The token's year runs on past lastYear, and RFC 3339 has only four-digit years.
const (
	firstYear = 1
	lastYear  = 9998
)

const mostTaken = 8

var ErrUnrecorded = errors.New("no record of when the token was taken")

type taking struct {
	taken time.Time
	sum   string
}

// record is when each of an account's latest tokens was taken, the latest given first. Its file
// holds two lines a token, the last newline optional:
//
//	taken 2026-10-27T09:30:00Z
//	sha256 <the token's hash, in lowercase hex>
type record []taking

// Sum is the token's SHA-256 hash in hex, which tells it from another without holding it.
func (t Token) Sum() string {
	s := sha256.Sum256([]byte(t.Reveal()))
	return hex.EncodeToString(s[:])
}

func (r record) of(sum string) (time.Time, bool) {
	i := slices.IndexFunc(r, func(t taking) bool { return t.sum == sum })
	if i < 0 {
		return time.Time{}, false
	}
	return r[i].taken, true
}

// A token given again moves to the front and keeps the earlier of its two dates.
func (r record) with(sum string, taken time.Time) record {
	if had, ok := r.of(sum); ok && had.Before(taken) {
		taken = had
	}
	others := slices.DeleteFunc(slices.Clone(r), func(t taking) bool { return t.sum == sum })
	next := append(record{{taken: taken.UTC(), sum: sum}}, others...)
	return next[:min(len(next), mostTaken)]
}

func (r record) bytes() []byte {
	var b []byte
	for _, t := range r {
		b = fmt.Appendf(b, "taken %s\nsha256 %s\n", t.taken.Format(time.RFC3339), t.sum)
	}
	return b
}

func parseRecord(data []byte) (record, bool) {
	lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	if len(lines)%2 != 0 || len(lines) > 2*mostTaken {
		return nil, false
	}
	var r record
	for i := 0; i < len(lines); i += 2 {
		t, ok := parseTaking(lines[i], lines[i+1])
		if _, twice := r.of(t.sum); !ok || twice {
			return nil, false
		}
		r = append(r, t)
	}
	return r, true
}

func parseTaking(taken, hashed string) (taking, bool) {
	at, isTaken := strings.CutPrefix(taken, "taken ")
	s, isSum := strings.CutPrefix(hashed, "sha256 ")
	t, err := time.Parse(time.RFC3339, at)
	if !isTaken || !isSum || err != nil || !takeable(t) || !isSum256(s) {
		return taking{}, false
	}
	return taking{taken: t.UTC(), sum: s}, true
}

func takeable(t time.Time) bool {
	year := t.UTC().Year()
	return !t.IsZero() && year >= firstYear && year <= lastYear
}

// A replaceable record is one that writing the token again replaces. One that couldn't be read at
// all isn't, and is left.
type replaceable struct{ error }

// An unreplaceable file at a record's path is never written over or removed, as it may be a
// token's only copy. Its error never quotes it.
type unreplaceable struct{ error }

const mostRead = 1 << 20

func (r replaceable) Unwrap() error { return r.error }

func isSum256(s string) bool {
	return len(s) == 2*sha256.Size && !strings.ContainsFunc(s, func(r rune) bool {
		return (r < '0' || r > '9') && (r < 'a' || r > 'f')
	})
}

func (s Store) takenPath(id string) string {
	return s.Path(id) + takenExt
}

// Taken fails with ErrUnrecorded if there's no record. Its errors never quote one, and not knowing
// the date never makes a token unusable.
func (s Store) Taken(id string, token Token) (time.Time, error) {
	r, err := s.readTaken(id)
	if err != nil {
		return time.Time{}, err
	}
	taken, ok := r.of(token.Sum())
	if !ok {
		return time.Time{}, fmt.Errorf("the record %s is of other tokens", s.takenPath(id))
	}
	return taken, nil
}

func (s Store) readTaken(id string) (record, error) {
	r, _, err := s.readRecord(id, false)
	return r, err
}

// readable allows a record others can read but not write, reporting it exposed. The contents are
// checked for a token before ownership and mode, so a token is never called replaceable.
func (s Store) readRecord(id string, readable bool) (r record, exposed bool, err error) {
	path := s.takenPath(id)
	var info fs.FileInfo
	data, err := readChecked(path, "the record of when the token was taken", mostRead, func(i fs.FileInfo) error {
		info = i
		if !i.Mode().IsRegular() {
			return replaceable{fmt.Errorf("the record %s isn't a file", path)}
		}
		return nil
	})
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, false, ErrUnrecorded
	case err != nil:
		return nil, false, unopened(path, err)
	case len(data) > mostRead:
		return nil, false, unreplaceable{fmt.Errorf("the record %s holds over %d bytes, too many to tell it holds no token", path, mostRead)}
	}
	r, ok := parseRecord(data)
	if !ok && redact.HoldsToken(string(data)) {
		return nil, false, unreplaceable{fmt.Errorf("the record %s holds a token, not when tokens were taken", path)}
	}
	if err := s.checkRecord(path, info, readable); err != nil {
		return nil, false, err
	}
	if !ok {
		return nil, false, replaceable{fmt.Errorf("the record %s isn't one of when tokens were taken", path)}
	}
	return r, info.Mode().Perm()&shared != 0, nil
}

func (s Store) checkRecord(path string, info fs.FileInfo, readable bool) error {
	mode := info.Mode()
	exposed := mode.Perm() & shared
	if readable {
		exposed &= 0o022
	}
	switch {
	case !s.owns(info):
		return replaceable{fmt.Errorf("the record %s is another user's", path)}
	case exposed != 0:
		return replaceable{fmt.Errorf("other users can %s the record %s (mode %04o)", access(mode.Perm()&shared), path, mode.Perm())}
	}
	return nil
}

// A file that can't be read, such as one root wrote, may hold a token, so it's left.
func unopened(path string, err error) error {
	if _, ok := errors.AsType[replaceable](err); ok {
		return err
	}
	if info, statErr := os.Stat(path); statErr == nil && !info.Mode().IsRegular() {
		return replaceable{fmt.Errorf("the record %s isn't a file", path)}
	}
	return err
}

// The tokens directory's lock must be held, so no write loses another's. Through a link,
// writeTaken writes only over what reads as a record, or it could replace another of the user's
// files, such as a token.
func (s Store) writeTaken(id string, token Token, taken time.Time) error {
	if !takeable(taken) {
		return fmt.Errorf("a record can't say a token was taken at %s, so it's left as it is", taken.UTC().Format(time.RFC3339))
	}
	path := s.takenPath(id)
	target, linked, err := recordTarget(path)
	if err != nil {
		return err
	}
	s.tightenRecord(path)
	was, exposed, err := s.readRecord(id, true)
	if err := leaveFor(path, linked, err); err != nil {
		return err
	}
	next := was.with(token.Sum(), taken)
	if !exposed && bytes.Equal(next.bytes(), was.bytes()) {
		return nil
	}
	if err := s.kept(id, path, target); err != nil {
		return err
	}
	return atomicfile.Write(target, next.bytes(), 0o600)
}

// kept refuses a target that's any account's token file or another's record, or that another's
// link leads to. The account's own entry is matched ignoring case, as a file system may.
func (s Store) kept(id, path, target string) error {
	info, err := os.Stat(target)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("the record %s couldn't be looked at, so it's left as it is: %w", path, err)
	}
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return fmt.Errorf("the tokens directory couldn't be read, so the record %s is left as it is: %w", path, err)
	}
	own, _ := os.Lstat(path)
	for _, e := range entries {
		other, record := strings.CutSuffix(e.Name(), takenExt)
		at := filepath.Join(s.dir, e.Name())
		if config.CheckID(other) != nil || record && strings.EqualFold(other, id) && isFile(at, own) || !leadsTo(at, target, info) {
			continue
		}
		what := other + "'s token file"
		if record {
			what = other + "'s record"
		}
		if info == nil {
			return fmt.Errorf("the record %s is where %s leads, so it's left as it is", path, what)
		}
		return fmt.Errorf("the record %s is %s too, so it's left as it is", path, what)
	}
	return nil
}

func isFile(path string, own fs.FileInfo) bool {
	info, err := os.Lstat(path)
	return own != nil && err == nil && os.SameFile(info, own)
}

func leadsTo(at, target string, info fs.FileInfo) bool {
	if info != nil {
		o, err := os.Stat(at)
		return err == nil && os.SameFile(info, o)
	}
	l, err := os.Lstat(at)
	if err != nil || l.Mode()&fs.ModeSymlink == 0 {
		return false
	}
	to, err := atomicfile.Target(at)
	return err == nil && sameName(to, target)
}

// Names are compared ignoring case, as a file system may not tell them apart.
func sameName(a, b string) bool {
	if !strings.EqualFold(filepath.Base(a), filepath.Base(b)) {
		return false
	}
	ad, err := os.Stat(filepath.Dir(a))
	if err != nil {
		return false
	}
	bd, err := os.Stat(filepath.Dir(b))
	return err == nil && os.SameFile(ad, bd)
}

func recordTarget(path string) (target string, linked bool, err error) {
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return path, false, nil
	case err != nil:
		return "", false, err
	case info.Mode()&fs.ModeSymlink == 0:
		return path, false, nil
	}
	target, err = atomicfile.Target(path)
	return target, true, err
}

func leaveFor(path string, linked bool, err error) error {
	_, left := errors.AsType[unreplaceable](err)
	switch {
	case err == nil:
		return nil
	case linked:
		return fmt.Errorf("the record %s is a link to what isn't a record of the user's that others can't write, so it's left as it is: %w", path, err)
	case !mustLeave(err):
		return nil
	case left:
		return fmt.Errorf("%w, so it's left as it is", err)
	}
	return fmt.Errorf("the record couldn't be read, so it's left as it is: %w", err)
}

func mustLeave(err error) bool {
	_, replace := errors.AsType[replaceable](err)
	return err != nil && !replace && !errors.Is(err, ErrUnrecorded)
}

func (s Store) tightenRecords() {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		logger.Debug("couldn't look for records of when tokens were taken", "error", err)
		return
	}
	for _, e := range entries {
		if id, ok := strings.CutSuffix(e.Name(), takenExt); ok && config.CheckID(id) == nil {
			s.tightenRecord(filepath.Join(s.dir, e.Name()))
		}
	}
}

// Only a file of the user's, by one name, that others can read but not write, is made private:
// nothing but the user can have changed it.
func (s Store) tightenRecord(path string) {
	f, err := os.OpenFile(path, tightenFlags, 0)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || !s.owns(info) {
		return
	}
	perm := info.Mode().Perm()
	if n, ok := links(info); !ok || n != 1 || perm&shared == 0 || perm&0o022 != 0 {
		return
	}
	if err := f.Chmod(perm &^ shared); err != nil {
		logger.Debug("couldn't make the record of when the token was taken private", "path", path, "error", err)
		return
	}
	logger.Info("made the record of when the token was taken private", "path", path, "was", fmt.Sprintf("%04o", perm))
}

// A directory in the record's place is left, as is a file that may hold a token.
func (s Store) forgetTaken(id string) {
	path := s.takenPath(id)
	info, err := os.Lstat(path)
	if err != nil || info.IsDir() {
		return
	}
	if info.Mode().IsRegular() {
		if _, _, err := s.readRecord(id, true); mustLeave(err) {
			logger.Warn("left what's where the record of when the token was taken goes", "account", id, "error", err)
			return
		}
	}
	s.removeRecord(id)
}

// The name at the path goes, never what a link there leads to. A failure is logged, as what's left
// may be a second name of the token removed.
func (s Store) removeRecord(id string) {
	if err := os.Remove(s.takenPath(id)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		logger.Warn("couldn't remove the record of when the token was taken", "account", id, "error", err)
	}
}
