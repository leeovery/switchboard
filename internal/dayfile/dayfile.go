// Package dayfile keeps a file of lines for each local day, <prefix>-<date>.jsonl, compressed
// to .jsonl.gz two days after the day ends, and removed once past keeping.
package dayfile

import (
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/leeovery/switchboard/internal/filelock"
)

const (
	dateLayout  = time.DateOnly
	monthLayout = "2006-01"
	// Today's and yesterday's files are never compressed, so appends normally meet plain ones.
	compressAfter = 2
)

const Forever time.Duration = math.MaxInt64

// Files are safe for concurrent use. Across processes, as when a draining router overlaps a new
// one, appends, rewrites and compresses take the plain file's flock, so no line goes to a file
// being replaced.
type Files struct {
	Dir    string
	Prefix string
	// Name is what logs call the files.
	Name string
	// LineMax is in bytes, the line ending included. A longer line is skipped.
	LineMax int
	Logger  *slog.Logger
	// Key tells an import which lines are the same. Nil makes each line its own.
	Key func(line []byte) []byte

	// mu is read-locked to read or append, and write-locked to change the files any other way, so
	// a reader sees at worst a last line cut short.
	mu     sync.RWMutex
	warned filesWarned
	// opened, rewriting, replacing, link and repairing are nil outside tests.
	opened    func(dayFile)
	rewriting func(dayFile)
	replacing func(dayFile)
	link      func(oldname, newname string) error
	repairing func(io.Reader) io.Reader
}

// Lines are lines to append, keyed by the local date they're filed under.
type Lines map[string][]byte

// Add takes a line with no line ending.
func (l Lines) Add(at time.Time, line []byte) {
	date := DateOf(at)
	l[date] = append(append(l[date], line...), '\n')
}

func DateOf(t time.Time) string {
	return CivilOf(t).Format(dateLayout)
}

// Civil returns a date as midnight UTC, where every day has 24 hours, for counting days.
func Civil(date string) (time.Time, bool) {
	day, err := time.Parse(dateLayout, date)
	return day, err == nil
}

func CivilOf(t time.Time) time.Time {
	return civilIn(t, time.Local)
}

func civilIn(t time.Time, loc *time.Location) time.Time {
	y, m, d := t.In(loc).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

func DaysBetween(from, to time.Time, loc *time.Location) int {
	return int(civilIn(to, loc).Sub(civilIn(from, loc)) / (24 * time.Hour))
}

// MonthOf returns the month as 2026-10.
func MonthOf(day time.Time) string {
	return day.Format(monthLayout)
}

func MonthStart(month string) (time.Time, bool) {
	first, err := time.Parse(monthLayout, month)
	return first, err == nil
}

// Day returns a local day's first instant and the next day's.
func Day(date string) (start, end time.Time, ok bool) {
	return dayIn(date, time.Local)
}

type Bounds struct {
	Start, End time.Time
}

func DayBounds(date string) (Bounds, bool) {
	start, end, ok := Day(date)
	return Bounds{Start: start, End: end}, ok
}

// Holds includes Start and excludes End.
func (b Bounds) Holds(t time.Time) bool {
	return !t.Before(b.Start) && t.Before(b.End)
}

func (b Bounds) FileDates() []string {
	return Dates(b.Start, b.Start)
}

func dayIn(date string, loc *time.Location) (start, end time.Time, ok bool) {
	day, ok := Civil(date)
	if !ok {
		return time.Time{}, time.Time{}, false
	}
	y, m, d := day.Date()
	noon := time.Date(y, m, d, 12, 0, 0, 0, loc)
	return DayStart(noon, 0), DayStart(noon, 1), true
}

// DayStart returns a day's first instant, which isn't midnight where summer time skips it.
func DayStart(t time.Time, days int) time.Time {
	y, m, d := noon(t).AddDate(0, 0, days).Date()
	return firstRead(y, m, d, 0, 0, t.Location())
}

// TimeOfDay returns the first reading of a time the clocks read twice, and the instant they
// jumped for a time they skipped.
func TimeOfDay(t time.Time, hour, minute int) time.Time {
	y, m, d := t.Date()
	return firstRead(y, m, d, hour, minute, t.Location())
}

func firstRead(y int, m time.Month, d, hour, minute int, loc *time.Location) time.Time {
	asked := time.Date(y, m, d, hour, minute, 0, 0, time.UTC)
	t := time.Date(y, m, d, hour, minute, 0, 0, loc)
	began, ended := t.ZoneBounds()
	switch read := reading(t); {
	case read.Before(asked):
		// time.Date puts a skipped time in the zone before west of UTC, which ended at the jump.
		return ended
	case read.After(asked):
		// East of UTC it puts it in the zone after, which began at the jump.
		return began
	}
	// East of UTC, time.Date picks the second of a repeated time.
	if before := began.Add(-time.Nanosecond); !reading(before).Before(asked) {
		_, was := before.Zone()
		return asked.Add(-time.Duration(was) * time.Second).In(loc)
	}
	return t
}

func reading(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), time.UTC)
}

func endOf(start time.Time) time.Time {
	return DayStart(start, 1)
}

func (f *Files) Append(lines Lines) error {
	f.mu.RLock()
	defer f.mu.RUnlock()
	if err := os.MkdirAll(f.Dir, 0o700); err != nil {
		return err
	}
	for date, day := range lines {
		if err := appendLines(f.path(plainFile(date)), day); err != nil {
			return err
		}
	}
	return nil
}

// One write, so the lines land whole at the end of an O_APPEND file.
func appendLines(path string, lines []byte) error {
	return appendWith(path, func(w io.Writer) error {
		_, err := w.Write(lines)
		return err
	})
}

// A line a crash or power cut left unfinished is ended first, or the next line would run on from
// it and neither would read.
func appendWith(path string, write func(w io.Writer) error) error {
	file, err := openHeld(path, false, openToAppend)
	if err != nil {
		return err
	}
	err = endCutShort(file)
	if err == nil {
		err = write(file)
	}
	return errors.Join(err, file.Close())
}

func openToAppend(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDWR|os.O_APPEND|os.O_CREATE, 0o600)
}

const holdTries = 5

var errKeptReplaced = errors.New("it kept being replaced or removed as it was opened to be held")

// openHeld reopens the file if another process renamed or removed it before the lock was taken.
func openHeld(path string, exclusive bool, open func(path string) (*os.File, error)) (*os.File, error) {
	for range holdTries {
		file, err := open(path)
		if err != nil {
			return nil, err
		}
		holdAcross(file, exclusive)
		if stillAt(file, path) {
			return file, nil
		}
		_ = file.Close()
	}
	return nil, &fs.PathError{Op: "open", Path: path, Err: errKeptReplaced}
}

// holdAcross waits for the flock, and carries on without one on a file system with no locks.
func holdAcross(file *os.File, exclusive bool) {
	if exclusive {
		_ = filelock.Lock(file)
		return
	}
	_ = filelock.LockShared(file)
}

func stillAt(file *os.File, path string) bool {
	held, err := file.Stat()
	if err != nil {
		return false
	}
	now, err := os.Stat(path)
	return err == nil && os.SameFile(held, now)
}

func endCutShort(file *os.File) error {
	info, err := file.Stat()
	if err != nil || info.Size() == 0 {
		return err
	}
	var last [1]byte
	if _, err := file.ReadAt(last[:], info.Size()-1); err != nil || !cutShort(last[:]) {
		return err
	}
	_, err = file.Write([]byte{'\n'})
	return err
}

func cutShort(lines []byte) bool {
	return len(lines) > 0 && lines[len(lines)-1] != '\n'
}

func (f *Files) makePrivate() {
	err := os.MkdirAll(f.Dir, 0o700)
	if err == nil {
		err = os.Chmod(f.Dir, 0o700)
	}
	if err != nil {
		f.Logger.Warn("can't make the "+f.Name+" private", "dir", f.Dir, "error", err)
	}
}

// The compressed file holds a gzip member for each time lines were added to it.
type dayFile struct {
	date       string
	compressed bool
}

func plainFile(date string) dayFile {
	return dayFile{date: date}
}

func compressedFile(date string) dayFile {
	return dayFile{date: date, compressed: true}
}

func (d dayFile) name(prefix string) string {
	name := prefix + "-" + d.date + ".jsonl"
	if d.compressed {
		name += ".gz"
	}
	return name
}

func (f *Files) path(file dayFile) string {
	return filepath.Join(f.Dir, file.name(f.Prefix))
}

func (f *Files) CompressedPath(date string) string {
	return f.path(compressedFile(date))
}

func (f *Files) DateOf(name string) (string, bool) {
	file, _, ok := f.named(name)
	return file.date, ok
}

func (f *Files) named(name string) (dayFile, time.Time, bool) {
	date, ok := strings.CutPrefix(name, f.Prefix+"-")
	date, compressed := strings.CutSuffix(date, ".gz")
	date, dated := strings.CutSuffix(date, ".jsonl")
	if !ok || !dated {
		return dayFile{}, time.Time{}, false
	}
	day, _, ok := Day(date)
	if !ok {
		return dayFile{}, time.Time{}, false
	}
	return dayFile{date: date, compressed: compressed}, day, true
}

// spared is called with mu held, so it must not call back into f.
func (f *Files) prune(now time.Time, keep time.Duration, spared func(date string) bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	entries, err := os.ReadDir(f.Dir)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			f.Logger.Warn("can't prune the "+f.Name, "dir", f.Dir, "error", err)
		}
		return
	}
	isSpared := func(date string) bool { return spared != nil && spared(date) }
	for _, e := range entries {
		if file, day, ok := f.named(e.Name()); ok {
			f.tend(file, day, now, keep, isSpared(file.date))
		} else if date, day, ok := f.asideOf(e.Name()); ok && !isSpared(date) && pastKeepingAt(day, now, keep) {
			f.remove(e.Name())
		}
	}
}

// A file dated after tomorrow stays until past keeping, as it may be the clock that's wrong.
func (f *Files) tend(file dayFile, day, now time.Time, keep time.Duration, spared bool) {
	switch {
	case !spared && pastKeepingAt(day, now, keep):
		f.remove(file.name(f.Prefix))
	case doneWithAt(day, now) && !file.compressed:
		if err := f.compress(file.date); err != nil {
			f.Logger.Warn("can't compress the "+f.Name, "file", file.name(f.Prefix), "error", err)
		}
	}
}

func (f *Files) remove(name string) {
	if err := os.Remove(filepath.Join(f.Dir, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		f.Logger.Warn("can't prune the "+f.Name, "file", name, "error", err)
	}
}

func doneWith(day time.Time) time.Time {
	return DayStart(endOf(day), compressAfter)
}

func doneWithAt(day, now time.Time) bool {
	return !now.Before(doneWith(day))
}

func pastKeepingAt(day, now time.Time, keep time.Duration) bool {
	return keep != Forever && !now.Before(pastKeeping(day, keep))
}

// Part of a day rounds up, so files are never kept for less than keep.
func pastKeeping(day time.Time, keep time.Duration) time.Time {
	return DayStart(endOf(day), keptDays(keep))
}

func keptDays(keep time.Duration) int {
	const whole = 24 * time.Hour
	days := keep / whole
	if keep%whole > 0 {
		days++
	}
	return int(days)
}

// KeptUntil returns false if keep is Forever, which has no last day.
func KeptUntil(date string, keep time.Duration) (string, bool) {
	return keptUntilIn(date, keep, time.Local)
}

func keptUntilIn(date string, keep time.Duration, loc *time.Location) (string, bool) {
	day, _, ok := dayIn(date, loc)
	if !ok || keep == Forever {
		return "", false
	}
	return pastKeeping(day, keep).Add(-time.Nanosecond).In(loc).Format(dateLayout), true
}

func OldestKept(now time.Time, keep time.Duration) (time.Time, bool) {
	return oldestKeptIn(now, keep, time.Local)
}

func oldestKeptIn(now time.Time, keep time.Duration, loc *time.Location) (time.Time, bool) {
	if keep == Forever {
		return time.Time{}, false
	}
	return DayStart(now.In(loc), -keptDays(keep)), true
}
