package dayfile

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/leeovery/switchboard/internal/atomicfile"
	"github.com/leeovery/switchboard/internal/linescan"
)

var lineEnding = []byte{'\n'}

type Taken int

const (
	Added Taken = iota + 1
	Merged
	PastKeep
)

// Imported's zero value is a day that brought nothing in. Lines is set only for a Merged day.
type Imported struct {
	Taken Taken
	Lines int
}

// Import takes in a file of gzipped lines, as export writes a day's.
func (w *Writer[T]) Import(ctx context.Context, date, staged string) (Imported, error) {
	return w.ImportThen(ctx, date, staged, func(Imported) error { return nil })
}

// ImportThen runs then after the import, as one piece of work on Run's goroutine, so the Writer
// does nothing between them. Other goroutines aren't held off.
func (w *Writer[T]) ImportThen(ctx context.Context, date, staged string, then func(Imported) error) (Imported, error) {
	return w.ImportHolding(ctx, date, staged, nil, then)
}

// held is locked on Run's goroutine around the import and then, so nothing that holds it may
// wait on the Writer.
func (w *Writer[T]) ImportHolding(ctx context.Context, date, staged string, held sync.Locker, then func(Imported) error) (Imported, error) {
	day, _, ok := Day(date)
	if !ok {
		return Imported{}, fmt.Errorf("can't import %s: %q isn't a date", staged, date)
	}
	var imported Imported
	var took, did error
	if done := w.Do(ctx, func() {
		if held != nil {
			held.Lock()
			defer held.Unlock()
		}
		if imported, took = w.files.take(stagedDay{date: date, day: day, path: staged}, w.now(), w.keep); took == nil {
			did = then(imported)
		}
	}); done != nil {
		return Imported{}, done
	}
	switch {
	case took != nil:
		return Imported{}, fmt.Errorf("import the %s of %s: %w", w.files.Name, date, took)
	case did != nil:
		return Imported{}, did
	}
	return imported, nil
}

type stagedDay struct {
	date string
	day  time.Time
	path string
}

func (f *Files) take(s stagedDay, now time.Time, keep time.Duration) (Imported, error) {
	if pastKeepingAt(s.day, now, keep) {
		return Imported{Taken: PastKeep}, nil
	}
	held, err := f.heldLines(s.date)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return f.add(s, now)
	case err != nil:
		return Imported{}, err
	}
	return f.merge(s, held)
}

// A compressed file that doesn't read can't take another member, so the day is passed over and
// the rest of an import goes on.
func (f *Files) merge(s stagedDay, held lineCounts) (Imported, error) {
	stat, err := f.Stat(s.date)
	if err != nil {
		return Imported{}, err
	}
	to := f.addingMember(s.date)
	if !stat.PlainModified.IsZero() {
		to = f.appending(s.date)
	}
	added, err := f.addLines(s.path, held, to)
	if u, ok := errors.AsType[heldUnread](err); ok {
		f.Logger.Warn("can't import into a day of the "+f.Name+" whose own compressed file doesn't read; it's passed over", "day", s.date, "error", u.error)
		return Imported{}, nil
	}
	if err != nil {
		return Imported{}, err
	}
	return Imported{Taken: Merged, Lines: added}, nil
}

type heldUnread struct{ error }

func (f *Files) add(s stagedDay, now time.Time) (Imported, error) {
	if doneWithAt(s.day, now) {
		copied, err := f.copyIn(s)
		if err != nil {
			return Imported{}, err
		}
		if copied {
			return Imported{Taken: Added}, nil
		}
	}
	added, err := f.addLines(s.path, make(lineCounts), f.appending(s.date))
	if err != nil || added == 0 {
		return Imported{}, err
	}
	return Imported{Taken: Added}, nil
}

// A staged file that doesn't read to its end is left to addLines: copied whole, the day would
// read short for good, as no member can follow the damage.
func (f *Files) copyIn(s stagedDay) (bool, error) {
	staged, err := openCompressed(s.path)
	if err != nil {
		return false, nil
	}
	defer staged.close()
	if staged.length == 0 {
		return false, nil
	}
	info, err := staged.file.Stat()
	if err != nil {
		return false, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := os.MkdirAll(f.Dir, 0o700); err != nil {
		return false, err
	}
	err = atomicfile.WriteModified(f.path(compressedFile(s.date)), 0o600, info.ModTime(), func(w io.Writer) error {
		_, err := io.Copy(w, staged.written())
		return err
	})
	return err == nil, err
}

// Hashes, not the lines, as a day's lines can run to tens of megabytes.
type lineCounts map[[sha256.Size]byte]int

func (c lineCounts) add(key [sha256.Size]byte) {
	c[key]++
}

func (c lineCounts) take(key [sha256.Size]byte) bool {
	if c[key] == 0 {
		return false
	}
	c[key]--
	return true
}

func (f *Files) keyOf(line []byte) [sha256.Size]byte {
	if f.Key != nil {
		line = f.Key(line)
	}
	return sha256.Sum256(line)
}

// Without returns a Key that ignores a member of a line's JSON object, leaving the other bytes
// as they were. A line that isn't one JSON object is its own key.
func Without(name string) func(line []byte) []byte {
	return func(line []byte) []byte {
		from, to, ok := memberAt(line, name)
		if !ok {
			return line
		}
		return slices.Concat(line[:from], line[to:])
	}
}

func memberAt(line []byte, name string) (from, to int64, ok bool) {
	dec := jsontext.NewDecoder(bytes.NewReader(line), jsontext.AllowDuplicateNames(true), jsontext.AllowInvalidUTF8(true))
	if open, err := dec.ReadToken(); err != nil || open.Kind() != '{' {
		return 0, 0, false
	}
	for i, prev := 0, dec.InputOffset(); dec.PeekKind() != '}'; i, prev = i+1, dec.InputOffset() {
		token, err := dec.ReadToken()
		if err != nil {
			return 0, 0, false
		}
		key := token.String()
		if _, err := dec.ReadValue(); err != nil {
			return 0, 0, false
		}
		if !ok && key == name {
			from, to, ok = prev, dec.InputOffset(), true
			if i == 0 {
				to = pastComma(line, to)
			}
		}
	}
	if _, err := dec.ReadToken(); err != nil {
		return 0, 0, false
	}
	if _, err := dec.ReadToken(); !errors.Is(err, io.EOF) {
		return 0, 0, false
	}
	return from, to, ok
}

func pastComma(line []byte, at int64) int64 {
	rest := bytes.TrimLeft(line[at:], " \t\r\n")
	if len(rest) > 0 && rest[0] == ',' {
		return int64(len(line)-len(rest)) + 1
	}
	return at
}

func (f *Files) heldLines(date string) (lineCounts, error) {
	held := make(lineCounts)
	_, _, err := ReadDay(f, date, func(line []byte) (struct{}, bool) {
		held.add(f.keyOf(line))
		return struct{}{}, true
	}, func(struct{}) bool { return true })
	return held, err
}

type sink func(write func(w io.Writer) error) error

func (f *Files) appending(date string) sink {
	return func(write func(w io.Writer) error) error {
		f.mu.RLock()
		defer f.mu.RUnlock()
		if err := os.MkdirAll(f.Dir, 0o700); err != nil {
			return err
		}
		return appendWith(f.path(plainFile(date)), func(file io.Writer) error {
			buffered := bufio.NewWriter(file)
			if err := write(buffered); err != nil {
				return err
			}
			return buffered.Flush()
		})
	}
}

func (f *Files) addingMember(date string) sink {
	return func(write func(w io.Writer) error) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		path := f.path(compressedFile(date))
		compressed, err := openCompressed(path)
		if err != nil {
			return heldUnread{fmt.Errorf("read %s: %w", path, err)}
		}
		defer compressed.close()
		return compressed.addMember(path, func(member io.Writer) error {
			if _, err := io.Copy(member, compressed.lineStart()); err != nil {
				return err
			}
			return write(member)
		})
	}
}

// A line is added as many more times as it's staged than held, as an event that changed back has
// that version written again.
func (f *Files) addLines(path string, held lineCounts, to sink) (int, error) {
	if more, err := f.anyNew(path, maps.Clone(held)); err != nil || !more {
		return 0, err
	}
	added := 0
	err := to(func(w io.Writer) error {
		var written error
		read := f.readStaged(path, func(line []byte) bool {
			if held.take(f.keyOf(line)) {
				return true
			}
			if _, written = w.Write(line); written == nil {
				_, written = w.Write(lineEnding)
			}
			if written == nil {
				added++
			}
			return written == nil
		})
		return errors.Join(read, written)
	})
	return added, err
}

func (f *Files) anyNew(path string, held lineCounts) (bool, error) {
	found := false
	err := f.readStaged(path, func(line []byte) bool {
		found = !held.take(f.keyOf(line))
		return !found
	})
	return found, err
}

// A line that isn't JSON wasn't written whole, and appended to a plain file would run into the
// next.
func (f *Files) readStaged(path string, take func(line []byte) bool) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	if err := eachJSON(file, f.LineMax, take); err != nil {
		f.Logger.Warn(f.Name+" staged to import read short", "file", path, "error", err)
	}
	return nil
}

func eachJSON(src io.Reader, most int, take func(line []byte) bool) error {
	members, err := gzip.NewReader(src)
	if err != nil {
		return err
	}
	lines := linescan.New(members, most)
	for lines.Scan() {
		if line := lines.Bytes(); json.Valid(line) && !take(line) {
			return nil
		}
	}
	return lines.Err()
}
