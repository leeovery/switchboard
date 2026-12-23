package dayfile

import (
	"io"
	"slices"

	"github.com/leeovery/switchboard/internal/linescan"
)

const backStretch = 64 << 10

// ReadBack is ReadDay from the last line back. ok is false, with nothing read, if the day has a
// compressed file, and it must be read forward. decode mustn't keep the line.
func ReadBack[T any](f *Files, date string, decode func(line []byte) (T, bool), take func(T) bool) (lines, unread int, ok bool, err error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	plain, failed := f.openOne(plainFile(date), nil)
	if plain != nil {
		defer func() { _ = plain.Close() }()
	}
	size, ok, err := f.plainAlone(date, plain, failed)
	if !ok || err != nil {
		return 0, 0, ok, err
	}
	lines, unread = readBackOpened(f, plain.dayFile, plain.src, size, decode, take)
	return lines, unread, true, nil
}

// The compressed file is looked for after the plain one is opened, so a day compressed
// meanwhile is never taken for one with no files.
func (f *Files) plainAlone(date string, plain *openFile, failed []fileError) (size int64, ok bool, err error) {
	compressed, err := f.stat(compressedFile(date))
	switch {
	case compressed != nil || err != nil:
		return 0, false, nil
	case len(failed) > 0:
		return 0, true, f.failure(failed)
	case plain == nil:
		return 0, true, f.noLines(date)
	}
	info, err := plain.src.Stat()
	if err != nil {
		return 0, false, nil
	}
	return info.Size(), true, nil
}

func readBackOpened[T any](f *Files, file dayFile, r io.ReaderAt, size int64, decode func(line []byte) (T, bool), take func(T) bool) (lines, unread int) {
	var read tally
	read.add(f.readBack(file, r, size, decoding(&read, decode, take)))
	return read.counts()
}

func (f *Files) readBack(file dayFile, r io.ReaderAt, size int64, take func(line []byte) bool) (handed, long int) {
	var held stretch
	var err error
	for end := size; end > 0; {
		if end, err = held.readBefore(r, end, f.LineMax); err != nil {
			break
		}
		h, l, more := held.handBack(take)
		handed, long = handed+h, long+l
		if !more {
			return handed, long
		}
	}
	f.readEnded(file, err)
	return handed, long
}

// text holds the lines end to end, line i ending at ends[i]. passed[i] counts the lines skipped
// as too long before line i, and long all those skipped.
type stretch struct {
	text   []byte
	ends   []int
	passed []int
	long   int
}

func (s *stretch) readBefore(r io.ReaderAt, end int64, most int) (start int64, err error) {
	start, err = lastLineEnd(r, 0, max(end-backStretch, 0))
	if err != nil {
		return start, err
	}
	lines := measuredSection(r, start, end)
	if err := s.read(lines, most); err != nil {
		return start, err
	}
	if lines.short() {
		return start, io.ErrUnexpectedEOF
	}
	return start, nil
}

func (s *stretch) read(r io.Reader, most int) error {
	s.text, s.ends, s.passed = s.text[:0], s.ends[:0], s.passed[:0]
	lines := linescan.New(r, most)
	for lines.Scan() {
		s.text = append(s.text, lines.Bytes()...)
		s.ends = append(s.ends, len(s.text))
		s.passed = append(s.passed, lines.Long())
	}
	s.long = lines.Long()
	return lines.Err()
}

func (s *stretch) handBack(take func(line []byte) bool) (handed, long int, more bool) {
	after := s.long
	for i, passed := range slices.Backward(s.passed) {
		long, after = long+after-passed, passed
		handed++
		if !take(s.line(i)) {
			return handed, long, false
		}
	}
	return handed, long + after, true
}

func (s *stretch) line(i int) []byte {
	start := 0
	if i > 0 {
		start = s.ends[i-1]
	}
	return s.text[start:s.ends[i]:s.ends[i]]
}
