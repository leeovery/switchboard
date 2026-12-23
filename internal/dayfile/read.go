package dayfile

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/leeovery/switchboard/internal/linescan"
)

// Newest passes over days after tomorrow, whose files a clock set ahead named.
func (f *Files) Newest(now time.Time, n int) []string {
	dates, err := f.dates(func(l listed) bool { return !afterTomorrow(l.day, now) })
	if err != nil {
		f.Logger.Warn("can't read the "+f.Name, "dir", f.Dir, "error", err)
	}
	return dates[max(len(dates)-n, 0):]
}

func (f *Files) All() ([]string, error) {
	return f.dates(func(listed) bool { return true })
}

// Compressed returns only the days with a regular compressed file, as export writes one.
func (f *Files) Compressed() ([]string, error) {
	return f.dates(func(l listed) bool { return l.file.compressed && l.entry.Type().IsRegular() })
}

func (f *Files) CompressedDate(name string) (string, bool) {
	file, _, ok := f.named(name)
	return file.date, ok && file.compressed
}

type listed struct {
	file  dayFile
	day   time.Time
	entry fs.DirEntry
}

func (f *Files) dates(keep func(listed) bool) ([]string, error) {
	entries, err := f.List()
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, nil
	case err != nil:
		return nil, err
	}
	var dates []string
	for _, e := range entries {
		if file, day, ok := f.named(e.Name()); ok && keep(listed{file: file, day: day, entry: e}) {
			dates = append(dates, file.date)
		}
	}
	slices.Sort(dates)
	return slices.Compact(dates), nil
}

// List holds off pruning, so it never lists a prune half done.
func (f *Files) List() ([]fs.DirEntry, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return os.ReadDir(f.Dir)
}

func afterTomorrow(day, now time.Time) bool {
	return day.After(DayStart(now.Local(), 1))
}

// Dates includes a day either side of from and to.
func Dates(from, to time.Time) []string {
	return datesFrom(datesBounds(from, to))
}

func DatesBounds(from, to time.Time) (first, last string) {
	f, l := datesBounds(from, to)
	return f.Format(dateLayout), l.Format(dateLayout)
}

// A change of time zone can file a line under the date either side of its own.
func datesBounds(from, to time.Time) (first, last time.Time) {
	return noon(from.Local()).AddDate(0, 0, -1), noon(to.Local()).AddDate(0, 0, 1)
}

// Span returns each date from first's to last's, without the extra days Dates adds.
func Span(first, last time.Time) []string {
	return datesFrom(first.Local(), last.Local())
}

// Days are stepped from noon: where clocks change at midnight, a step from midnight can land on
// a date twice and drop the last.
func datesFrom(first, last time.Time) []string {
	end := noon(last.In(first.Location()))
	var dates []string
	for day := noon(first); !day.After(end); day = day.AddDate(0, 0, 1) {
		dates = append(dates, day.Format(dateLayout))
	}
	return dates
}

func noon(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 12, 0, 0, 0, t.Location())
}

// Read hands take lines oldest first by at, across days, until it returns false. dates must be
// oldest first, and decode mustn't keep the line. unread counts lines too long or not decoded.
func Read[T any](f *Files, dates []string, decode func(line []byte) (T, bool), at func(T) time.Time, keep, take func(T) bool,
	faults *Faults) (unread int) {
	return ReadDated(f, dates, undated(decode), at, keep, take, faults)
}

// ReadDated also hands decode the date of the file holding the line, which may be a day off.
func ReadDated[T any](f *Files, dates []string, decode func(date string, line []byte) (T, bool), at func(T) time.Time, keep, take func(T) bool,
	faults *Faults) (unread int) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	lines := inOrder[T]{at: at, keep: keep, take: take}
	unread, more := readFiled(f, dates, decode, lines.hold, func(date string) bool {
		// No later date's file holds a line from before this date.
		start, _, ok := Day(date)
		return !ok || lines.handOn(start)
	}, faults)
	if more {
		lines.handOnAll()
	}
	return unread
}

// ReadFiled doesn't order by time: it's for files that hold lines from any time before their
// day, which Read would hand on too early. read is called after each day's lines.
func ReadFiled[T any](f *Files, dates []string, decode func(line []byte) (T, bool), take func(T) bool, read func(date string) bool) (unread int) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	unread, _ = readFiled(f, dates, undated(decode), take, read, nil)
	return unread
}

func undated[T any](decode func(line []byte) (T, bool)) func(date string, line []byte) (T, bool) {
	return func(_ string, line []byte) (T, bool) { return decode(line) }
}

// The caller holds f.mu.
func readFiled[T any](f *Files, dates []string, decode func(date string, line []byte) (T, bool), take func(T) bool, read func(date string) bool,
	faults *Faults) (unread int, more bool) {
	taking := func(v T) bool {
		more = take(v)
		return more
	}
	for _, date := range dates {
		opened, failed := f.openDay(date)
		for _, e := range failed {
			f.warn("can't read the "+f.Name, e.file, e.err)
		}
		if len(failed) > 0 || len(opened) == 0 && faults.listing(date) {
			faults.note(date)
		}
		more = true
		_, skipped := readOpened(f, opened, func(line []byte) (T, bool) { return decode(date, line) }, taking)
		unread += skipped
		if !more || !read(date) {
			return unread, false
		}
	}
	return unread, true
}

// ReadDay reads what it can before failing, with ErrDamaged if a compressed file isn't gzip, and
// fs.ErrNotExist if the day has no files.
func ReadDay[T any](f *Files, date string, decode func(line []byte) (T, bool), take func(T) bool) (lines, unread int, err error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	opened, failed := f.openDay(date)
	if len(opened) == 0 && len(failed) == 0 {
		return 0, 0, f.noLines(date)
	}
	lines, unread = readOpened(f, opened, decode, take)
	return lines, unread, f.failure(failed)
}

func (f *Files) noLines(date string) error {
	return fmt.Errorf("the %s holds no lines of %s: %w", f.Name, date, fs.ErrNotExist)
}

func (f *Files) Count(date string) (int, error) {
	lines, _, err := ReadDay(f, date, func([]byte) (struct{}, bool) { return struct{}{}, true }, func(struct{}) bool { return true })
	return lines, err
}

// The sizes change whenever the day's lines do, however coarse the file system's times. A
// missing file has size 0 and a zero time.
type DayStat struct {
	PlainSize, CompressedSize         int64
	PlainModified, CompressedModified time.Time
}

// Stat fails with fs.ErrNotExist if the day has neither file.
func (f *Files) Stat(date string) (DayStat, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return f.statHeld(date)
}

// stat returns nil and no error for a file that isn't there.
func (f *Files) stat(file dayFile) (fs.FileInfo, error) {
	info, err := os.Stat(f.path(file))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return info, err
}

// readOpened closes the files.
func readOpened[T any](f *Files, opened []openFile, decode func(line []byte) (T, bool), take func(T) bool) (lines, unread int) {
	defer closeAll(opened)
	var read tally
	taking := decoding(&read, decode, take)
	for _, file := range opened {
		handed, long, more := f.readFile(file, taking)
		read.add(handed, long)
		if !more {
			break
		}
	}
	return read.counts()
}

type tally struct {
	handed, long, undecoded int
}

func (t *tally) add(handed, long int) {
	t.handed += handed
	t.long += long
}

func (t *tally) counts() (lines, unread int) {
	return t.handed + t.long, t.long + t.undecoded
}

func decoding[T any](t *tally, decode func(line []byte) (T, bool), take func(T) bool) func(line []byte) bool {
	return func(line []byte) bool {
		v, ok := decode(line)
		if !ok {
			t.undecoded++
			return true
		}
		return take(v)
	}
}

func (f *Files) readFile(file openFile, take func(line []byte) bool) (handed, long int, more bool) {
	lines := linescan.New(file, f.LineMax)
	for lines.Scan() {
		handed++
		if !take(lines.Bytes()) {
			return handed, lines.Long(), false
		}
	}
	f.readEnded(file.dayFile, lines.Err())
	return handed, lines.Long(), true
}

func (f *Files) readEnded(file dayFile, err error) {
	if err != nil {
		f.warn(f.Name+" read short", file, err)
		return
	}
	f.warned.forget(file.name(f.Prefix))
}

// Faults are the days a read couldn't read but a later one may: a file failed to open, or had
// gone since an earlier listing. A short or damaged file is no fault, as it reads no better later.
type Faults struct {
	listed func(date string) bool
	dates  map[string]bool
}

// listed reports the dates a listing taken before the read gave, and may be nil.
func NewFaults(listed func(date string) bool) *Faults {
	return &Faults{listed: listed}
}

func (f *Faults) Any(dates []string) bool {
	return f != nil && slices.ContainsFunc(dates, func(date string) bool { return f.dates[date] })
}

func (f *Faults) listing(date string) bool {
	return f != nil && f.listed != nil && f.listed(date)
}

func (f *Faults) note(date string) {
	if f == nil {
		return
	}
	if f.dates == nil {
		f.dates = make(map[string]bool)
	}
	f.dates[date] = true
}

type inOrder[T any] struct {
	at         func(T) time.Time
	keep, take func(T) bool
	held       []T
}

func (o *inOrder[T]) hold(v T) bool {
	if o.keep(v) {
		o.held = append(o.held, v)
	}
	return true
}

func (o *inOrder[T]) handOn(until time.Time) bool {
	o.sort()
	ready, _ := slices.BinarySearchFunc(o.held, until, func(v T, t time.Time) int { return o.at(v).Compare(t) })
	for _, v := range o.held[:ready] {
		if !o.take(v) {
			return false
		}
	}
	o.held = slices.Delete(o.held, 0, ready)
	return true
}

func (o *inOrder[T]) handOnAll() {
	o.sort()
	for _, v := range o.held {
		if !o.take(v) {
			return
		}
	}
}

func (o *inOrder[T]) sort() {
	slices.SortStableFunc(o.held, func(a, b T) int { return o.at(a).Compare(o.at(b)) })
}

// src is nil for a file already read whole.
type openFile struct {
	dayFile
	io.ReadCloser
	src *os.File
}

type fileError struct {
	file dayFile
	err  error
}

// The plain file is opened first: a compress writes the compressed file before removing the
// plain one, and an open file still reads, so no line is missed if one runs between the opens.
func (f *Files) openDay(date string) (opened []openFile, failed []fileError) {
	plain, failed := f.openOne(plainFile(date), failed)
	compressed, failed := f.openOne(compressedFile(date), failed)
	return dayOpened(plain, compressed), failed
}

func (f *Files) openOne(file dayFile, failed []fileError) (*openFile, []fileError) {
	src, lines, err := f.open(file)
	if f.opened != nil {
		f.opened(file)
	}
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, failed
	case err != nil:
		return nil, append(failed, fileError{file: file, err: err})
	}
	return &openFile{dayFile: file, ReadCloser: lines, src: src}, failed
}

// Lines may be in both files, after a compress between the opens or one stopped before its
// remove. Then only the plain file's unheld lines follow the compressed file's. A file that
// reads short says nothing of what the two hold, so both are given.
func dayOpened(plain, compressed *openFile) []openFile {
	switch {
	case plain == nil && compressed == nil:
		return nil
	case compressed == nil:
		return []openFile{*plain}
	case plain == nil:
		return []openFile{*compressed}
	}
	plainLines := readWhole(plain)
	compressedLines, held := readHolding(compressed, plainLines.lines)
	if plainLines.err != nil || compressedLines.err != nil || held == 0 && len(plainLines.lines) > 0 {
		return []openFile{compressedLines.file(), plainLines.file()}
	}
	compressedLines.lines = append(compressedLines.lines, plainLines.lines[held:]...)
	return []openFile{compressedLines.file()}
}

func readHolding(compressed *openFile, plain []byte) (wholeFile, int64) {
	defer func() { _ = compressed.Close() }()
	var lines bytes.Buffer
	c, err := measuring(compressed.src, &lines)
	read := wholeFile{dayFile: compressed.dayFile, lines: lines.Bytes(), err: err}
	if err != nil {
		return read, 0
	}
	return read, c.holdsOf(read.lines, plain)
}

type wholeFile struct {
	dayFile
	lines []byte
	err   error
}

func readWhole(file *openFile) wholeFile {
	lines, err := io.ReadAll(file)
	_ = file.Close()
	return wholeFile{dayFile: file.dayFile, lines: lines, err: err}
}

func (w wholeFile) file() openFile {
	return openFile{dayFile: w.dayFile, ReadCloser: io.NopCloser(io.MultiReader(bytes.NewReader(w.lines), ended{w.err}))}
}

type ended struct {
	err error
}

func (e ended) Read([]byte) (int, error) {
	return 0, cmp.Or(e.err, io.EOF)
}

func closeAll(files []openFile) {
	for _, file := range files {
		_ = file.Close()
	}
}

func (f *Files) failure(failed []fileError) error {
	errs := make([]error, len(failed))
	for i, e := range failed {
		errs[i] = fmt.Errorf("read %s: %w", e.file.name(f.Prefix), e.err)
	}
	return errors.Join(errs...)
}

func (f *Files) open(file dayFile) (src *os.File, lines io.ReadCloser, err error) {
	src, err = os.Open(f.path(file))
	if err != nil {
		return nil, nil, err
	}
	if !file.compressed {
		return src, src, nil
	}
	members, err := gzip.NewReader(src)
	if err != nil {
		return nil, nil, errors.Join(damaged(err), src.Close())
	}
	return src, readCloser{Reader: members, Closer: src}, nil
}

type readCloser struct {
	io.Reader
	io.Closer
}

func (f *Files) warn(msg string, file dayFile, err error) {
	name := file.name(f.Prefix)
	if f.warned.first(name) {
		f.Logger.Warn(msg, "file", name, "error", err)
	}
}

type filesWarned struct {
	mu   sync.Mutex
	told map[string]bool
}

func (w *filesWarned) first(name string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.told[name] {
		return false
	}
	if w.told == nil {
		w.told = make(map[string]bool)
	}
	w.told[name] = true
	return true
}

func (w *filesWarned) forget(name string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.told, name)
}
