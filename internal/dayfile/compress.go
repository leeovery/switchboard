package dayfile

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"

	"github.com/leeovery/switchboard/internal/atomicfile"
)

const compareBuffer = 32 << 10

// The plain file is held exclusive from the read to the remove, so no line is appended between.
func (f *Files) compress(date string) error {
	path := f.path(plainFile(date))
	plain, err := openHeld(path, true, os.Open)
	if err != nil {
		return err
	}
	defer func() { _ = plain.Close() }()
	if err := f.addPlain(date, plain); err != nil {
		return err
	}
	if f.replacing != nil {
		f.replacing(plainFile(date))
	}
	return os.Remove(path)
}

// A compress stopped before it removed the plain file leaves lines in both, so only those not
// held yet are added.
func (f *Files) addPlain(date string, plain *os.File) error {
	info, err := plain.Stat()
	if err != nil {
		return err
	}
	lines := io.NewSectionReader(plain, 0, info.Size())
	path := f.path(compressedFile(date))
	compressed, err := openCompressed(path)
	if err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}
	defer compressed.close()
	held, err := compressed.holds(lines)
	if err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}
	if held == lines.Size() {
		return nil
	}
	return compressed.addMember(path, func(member io.Writer) error {
		_, err := io.Copy(member, compressed.adding(lines, held))
		return err
	})
}

func (c compressedDay) addMember(path string, write func(member io.Writer) error) error {
	return atomicfile.WriteFrom(path, 0o600, func(w io.Writer) error {
		if _, err := io.Copy(w, c.written()); err != nil {
			return err
		}
		return gzipTo(w, write)
	})
}

type compressedDay struct {
	file *os.File
	// size is the file's length on disk.
	size int64
	// length is the uncompressed length of its lines.
	length int64
	// starts is where each member's lines start, past any line ending that lineStart put first.
	starts   []int64
	cutShort bool
}

func openCompressed(path string) (compressedDay, error) {
	file, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return compressedDay{}, nil
	}
	if err != nil {
		return compressedDay{}, err
	}
	c, err := measuring(file, io.Discard)
	if err != nil {
		c.close()
		return compressedDay{}, damaged(err)
	}
	return c, nil
}

func measuring(file *os.File, lines io.Writer) (compressedDay, error) {
	c := compressedDay{file: file}
	info, err := file.Stat()
	if err != nil {
		return c, err
	}
	c.size = info.Size()
	return c, c.measure(lines)
}

func (c *compressedDay) measure(to io.Writer) error {
	src := bufio.NewReader(c.written())
	members, err := gzip.NewReader(src)
	if err != nil {
		return err
	}
	var lines span
	for {
		// Reset turns multistream back on.
		members.Multistream(false)
		var member span
		if _, err := io.Copy(io.MultiWriter(&member, to), members); err != nil {
			return err
		}
		start := lines.n
		if lines.cutShort() && member.first == '\n' {
			start++
		}
		c.starts = append(c.starts, start)
		lines.add(member)
		switch err := members.Reset(src); {
		case errors.Is(err, io.EOF):
			c.length, c.cutShort = lines.n, lines.cutShort()
			return nil
		case err != nil:
			return err
		}
	}
}

func (c compressedDay) holds(plain *io.SectionReader) (int64, error) {
	return c.held(plain.Size(), func(from, n int64) (bool, error) {
		return c.endsWith(from, io.NewSectionReader(plain, 0, n))
	})
}

func (c compressedDay) holdsOf(lines, plain []byte) int64 {
	held, _ := c.held(int64(len(plain)), func(from, _ int64) (bool, error) {
		return bytes.HasPrefix(plain, lines[from:]), nil
	})
	return held
}

func (c compressedDay) held(size int64, same func(from, n int64) (bool, error)) (int64, error) {
	for _, from := range c.heldFrom(size) {
		n := c.length - from
		ok, err := same(from, n)
		if err != nil {
			return 0, err
		}
		if ok {
			return n, nil
		}
	}
	return 0, nil
}

// Longest first: the whole plain file, as after one interrupted compress, then from each
// member's start, for lines appended since. A later, shorter match can be false: a line cut short
// to a bare prefix, such as {"n":, also starts the plain file.
func (c compressedDay) heldFrom(size int64) []int64 {
	if c.file == nil || size == 0 {
		return nil
	}
	var from []int64
	if size <= c.length {
		from = append(from, c.length-size)
	}
	for _, start := range c.starts {
		if n := c.length - start; n > 0 && n < size {
			from = append(from, start)
		}
	}
	return from
}

func (c compressedDay) endsWith(from int64, want *io.SectionReader) (bool, error) {
	members, err := gzip.NewReader(bufio.NewReader(c.written()))
	if err != nil {
		return false, err
	}
	if _, err := io.CopyN(io.Discard, members, from); err != nil {
		return false, err
	}
	return sameFor(members, want, want.Size())
}

// The compressed lines must still end with the plain file's, as holds looks for that.
func (c compressedDay) adding(plain *io.SectionReader, held int64) io.Reader {
	rest := io.NewSectionReader(plain, held, plain.Size()-held)
	if held == 0 {
		return io.MultiReader(c.lineStart(), rest)
	}
	return rest
}

func (c compressedDay) lineStart() io.Reader {
	if c.cutShort {
		return strings.NewReader("\n")
	}
	return strings.NewReader("")
}

func (c compressedDay) written() io.Reader {
	if c.file == nil {
		return bytes.NewReader(nil)
	}
	return io.NewSectionReader(c.file, 0, c.size)
}

func (c compressedDay) close() {
	if c.file != nil {
		_ = c.file.Close()
	}
}

type span struct {
	n           int64
	first, last byte
}

func (s *span) Write(p []byte) (int, error) {
	if len(p) > 0 {
		s.add(span{n: int64(len(p)), first: p[0], last: p[len(p)-1]})
	}
	return len(p), nil
}

func (s *span) add(o span) {
	if o.n == 0 {
		return
	}
	if s.n == 0 {
		s.first = o.first
	}
	s.n, s.last = s.n+o.n, o.last
}

func (s span) cutShort() bool {
	return s.n > 0 && s.last != '\n'
}

func sameFor(a, b io.Reader, n int64) (bool, error) {
	bufA, bufB := make([]byte, compareBuffer), make([]byte, compareBuffer)
	for n > 0 {
		chunk := min(n, compareBuffer)
		if _, err := io.ReadFull(a, bufA[:chunk]); err != nil {
			return false, err
		}
		if _, err := io.ReadFull(b, bufB[:chunk]); err != nil {
			return false, err
		}
		if !bytes.Equal(bufA[:chunk], bufB[:chunk]) {
			return false, nil
		}
		n -= chunk
	}
	return true, nil
}

func gzipTo(w io.Writer, write func(member io.Writer) error) error {
	member := gzip.NewWriter(w)
	return errors.Join(write(member), member.Close())
}
