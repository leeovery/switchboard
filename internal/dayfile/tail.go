package dayfile

import (
	"bytes"
	"io"
	"io/fs"
	"os"
)

const lookBack = 4096

// Tail reads a day's lines, then at each Read only what the plain file has gained, as lines are
// only appended to it. If the files change any other way it reads them afresh. It isn't safe for
// concurrent use.
type Tail[T any] struct {
	files  *Files
	date   string
	decode func(line []byte) (T, bool)
	// plain and compressed are nil for a file that wasn't there at the last good read. following
	// means the plain file was the day's only one, and end is just past its last whole line.
	read              bool
	plain, compressed fs.FileInfo
	following         bool
	end               int64
	whole, cut        counted
	last              T
	hasLast           bool
}

type counted struct {
	lines, unread int
}

func NewTail[T any](f *Files, date string, decode func(line []byte) (T, bool)) *Tail[T] {
	return &Tail[T]{files: f, date: date, decode: decode}
}

// Read calls afresh before it reads from the start, so the caller can drop what take was given.
// It returns false if a file couldn't be read, though what could be is still handed on.
func (t *Tail[T]) Read(afresh func(), take func(T)) bool {
	t.files.mu.RLock()
	defer t.files.mu.RUnlock()
	plain, compressed, ok := t.look()
	switch {
	case !ok:
		t.read = false
		return false
	case t.unchanged(plain, compressed):
		return true
	case t.grew(plain, compressed):
		if file, info := t.reopen(); file != nil {
			defer func() { _ = file.Close() }()
			return t.follow(file, info, take)
		}
	}
	afresh()
	return t.readAfresh(take)
}

// Lines counts the unfinished last line too.
func (t *Tail[T]) Lines() (lines, unread int) {
	return t.whole.lines + t.cut.lines, t.whole.unread + t.cut.unread
}

// Cut returns the unfinished last line, which take isn't given until it's whole.
func (t *Tail[T]) Cut() (T, bool) {
	return t.last, t.hasLast
}

func (t *Tail[T]) look() (plain, compressed fs.FileInfo, ok bool) {
	for _, file := range []dayFile{plainFile(t.date), compressedFile(t.date)} {
		info, err := t.files.stat(file)
		if err != nil {
			t.files.warn("can't read the "+t.files.Name, file, err)
			return nil, nil, false
		}
		if file.compressed {
			compressed = info
		} else {
			plain = info
		}
	}
	return plain, compressed, true
}

func (t *Tail[T]) unchanged(plain, compressed fs.FileInfo) bool {
	return t.read && SameAs(t.plain, plain) && SameAs(t.compressed, compressed)
}

func (t *Tail[T]) grew(plain, compressed fs.FileInfo) bool {
	return t.read && t.following && compressed == nil && plain != nil && os.SameFile(t.plain, plain) && plain.Size() > t.plain.Size()
}

// SameAs compares identity, size and modification time. Two nils are the same.
func SameAs(was, now fs.FileInfo) bool {
	if was == nil || now == nil {
		return was == nil && now == nil
	}
	return os.SameFile(was, now) && was.Size() == now.Size() && was.ModTime().Equal(now.ModTime())
}

func (t *Tail[T]) reopen() (*os.File, fs.FileInfo) {
	file, err := os.Open(t.files.path(plainFile(t.date)))
	if err != nil {
		return nil, nil
	}
	info, err := file.Stat()
	if err != nil || !os.SameFile(info, t.plain) || info.Size() < t.plain.Size() {
		_ = file.Close()
		return nil, nil
	}
	return file, info
}

func (t *Tail[T]) readAfresh(take func(T)) bool {
	*t = Tail[T]{files: t.files, date: t.date, decode: t.decode}
	plain, failed := t.files.openOne(plainFile(t.date), nil)
	compressed, failed := t.files.openOne(compressedFile(t.date), failed)
	plainInfo, failed := openedInfo(plain, failed)
	compressedInfo, failed := openedInfo(compressed, failed)
	if len(failed) == 0 && plain != nil && compressed == nil {
		defer func() { _ = plain.Close() }()
		return t.follow(plain.src, plainInfo, take)
	}
	for _, e := range failed {
		t.files.warn("can't read the "+t.files.Name, e.file, e.err)
	}
	lines, unread := readOpened(t.files, dayOpened(plain, compressed), t.decode, handing(take))
	t.whole = counted{lines: lines, unread: unread}
	t.read, t.plain, t.compressed = len(failed) == 0, plainInfo, compressedInfo
	return t.read
}

func openedInfo(file *openFile, failed []fileError) (fs.FileInfo, []fileError) {
	if file == nil {
		return nil, failed
	}
	info, err := file.src.Stat()
	if err != nil {
		return nil, append(failed, fileError{file: file.dayFile, err: err})
	}
	return info, failed
}

func (t *Tail[T]) follow(file io.ReaderAt, info fs.FileInfo, take func(T)) bool {
	size := info.Size()
	end, err := lastLineEnd(file, t.end, size)
	if err != nil {
		t.files.warn(t.files.Name+" read short", plainFile(t.date), err)
		t.read = false
		return false
	}
	whole := measuredSection(file, t.end, end)
	lines, unread := readOpened(t.files, []openFile{t.section(whole)}, t.decode, handing(take))
	if whole.short() {
		t.read = false
		return false
	}
	t.whole.lines, t.whole.unread = t.whole.lines+lines, t.whole.unread+unread
	t.last, t.hasLast = *new(T), false
	lines, unread = readOpened(t.files, []openFile{t.section(io.NewSectionReader(file, end, size-end))}, t.decode, func(v T) bool {
		t.last, t.hasLast = v, true
		return true
	})
	t.cut = counted{lines: lines, unread: unread}
	t.read, t.following, t.plain, t.compressed, t.end = true, true, info, nil, end
	return true
}

func (t *Tail[T]) section(r io.Reader) openFile {
	return openFile{dayFile: plainFile(t.date), ReadCloser: io.NopCloser(r)}
}

type measured struct {
	r *io.SectionReader
	n int64
}

func measuredSection(file io.ReaderAt, from, to int64) *measured {
	return &measured{r: io.NewSectionReader(file, from, to-from)}
}

func (m *measured) Read(p []byte) (int, error) {
	n, err := m.r.Read(p)
	m.n += int64(n)
	return n, err
}

// short means the file shrank under the read.
func (m *measured) short() bool {
	return m.n < m.r.Size()
}

func handing[T any](take func(T)) func(T) bool {
	return func(v T) bool {
		take(v)
		return true
	}
}

func lastLineEnd(r io.ReaderAt, from, to int64) (int64, error) {
	var buf [lookBack]byte
	for to > from {
		chunk := buf[:min(to-from, lookBack)]
		start := to - int64(len(chunk))
		if _, err := r.ReadAt(chunk, start); err != nil {
			return from, err
		}
		if i := bytes.LastIndexByte(chunk, '\n'); i >= 0 {
			return start + int64(i) + 1, nil
		}
		to = start
	}
	return from, nil
}
