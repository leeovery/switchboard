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

	"github.com/leeovery/switchboard/internal/atomicfile"
)

const rewriteTries = 5

// Before and After are both zero if the day has no files, and alike if nothing changed.
type Rewritten struct {
	Changed       bool
	Before, After DayStat
}

// Rewrite replaces each of a day's lines with what rewrite makes of it. Appends, prunes and
// compresses go on meanwhile, and no line appended is lost.
func (f *Files) Rewrite(date string, rewrite func(line []byte) []byte) (Rewritten, error) {
	for range rewriteTries {
		r, settled, err := f.rewriteOnce(date, rewrite)
		if errors.Is(err, ErrDamaged) {
			// Repaired first, or the damaged file's lines would be left unrewritten.
			r, settled, err = Rewritten{}, false, f.repairHeld(date)
		}
		if err != nil {
			return Rewritten{}, fmt.Errorf("rewrite the %s of %s: %w", f.Name, date, err)
		}
		if settled {
			return r, nil
		}
	}
	return Rewritten{}, fmt.Errorf("rewrite the %s of %s: its files kept changing as they were rewritten", f.Name, date)
}

func (f *Files) rewriteOnce(date string, rewrite func([]byte) []byte) (Rewritten, bool, error) {
	look, err := f.Stat(date)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return Rewritten{}, true, nil
	case err != nil:
		return Rewritten{}, false, err
	case !look.PlainModified.IsZero() && !look.CompressedModified.IsZero():
		// Compressed first: a stop between two renames would leave one file rewritten and one
		// not, which the next compress would take for lines it doesn't hold.
		return Rewritten{}, false, f.compressHeld(date)
	}
	file := plainFile(date)
	if look.PlainModified.IsZero() {
		file = compressedFile(date)
	}
	staged, err := f.stageRewrite(file, rewrite)
	if errors.Is(err, fs.ErrNotExist) {
		return Rewritten{}, false, nil
	}
	if err != nil {
		return Rewritten{}, false, err
	}
	defer staged.discard()
	if f.rewriting != nil {
		f.rewriting(file)
	}
	return f.finishRewrite(date, file, staged, rewrite)
}

func (f *Files) compressHeld(date string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.compress(date); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// end is how far src was read: a plain file's last whole line, or a compressed file's size.
type stagedRewrite struct {
	src     *os.File
	info    fs.FileInfo
	end     int64
	tmp     string
	changed bool
}

func (f *Files) stageRewrite(file dayFile, rewrite func([]byte) []byte) (*stagedRewrite, error) {
	src, err := os.Open(f.path(file))
	if err != nil {
		return nil, err
	}
	info, err := src.Stat()
	if err != nil {
		_ = src.Close()
		return nil, err
	}
	s := &stagedRewrite{src: src, info: info}
	if s.tmp, err = atomicfile.Stage(f.path(file), 0o600, func(w io.Writer) error { return s.write(file, w, rewrite) }); err != nil {
		_ = src.Close()
		return nil, err
	}
	return s, nil
}

func (s *stagedRewrite) write(file dayFile, w io.Writer, rewrite func([]byte) []byte) error {
	if !file.compressed {
		var err error
		s.end, s.changed, err = rewriteLines(bufio.NewReader(s.src), w, rewrite, false)
		return err
	}
	s.end = s.info.Size()
	members, err := gzip.NewReader(bufio.NewReader(s.src))
	if err != nil {
		return damaged(err)
	}
	return gzipTo(w, func(member io.Writer) error {
		var err error
		_, s.changed, err = rewriteLines(damageTold{members}, member, rewrite, true)
		return err
	})
}

// A plain file stays held exclusive until discard closes it, so nothing is appended between the
// check and the rename.
func (f *Files) finishRewrite(date string, file dayFile, s *stagedRewrite, rewrite func([]byte) []byte) (Rewritten, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !file.compressed {
		holdAcross(s.src, true)
	}
	before, err := f.statHeld(date)
	if err != nil {
		return Rewritten{}, false, ignoreGone(err)
	}
	if !s.current(file, before) {
		return Rewritten{}, false, nil
	}
	if !file.compressed {
		if err := s.catchUp(before.PlainSize, rewrite); err != nil {
			return Rewritten{}, false, err
		}
	}
	if !s.changed {
		return Rewritten{Before: before, After: before}, true, nil
	}
	if f.replacing != nil && !file.compressed {
		f.replacing(file)
	}
	if err := os.Rename(s.tmp, f.path(file)); err != nil {
		return Rewritten{}, false, err
	}
	s.tmp = ""
	after, err := f.statHeld(date)
	if err != nil {
		return Rewritten{}, false, err
	}
	return Rewritten{Changed: true, Before: before, After: after}, true, nil
}

func (s *stagedRewrite) current(file dayFile, look DayStat) bool {
	now, err := os.Stat(s.src.Name())
	if err != nil || !os.SameFile(s.info, now) {
		return false
	}
	if file.compressed {
		return look.PlainModified.IsZero() && now.Size() == s.info.Size() && now.ModTime().Equal(s.info.ModTime())
	}
	return look.CompressedModified.IsZero() && now.Size() >= s.end
}

func (s *stagedRewrite) catchUp(size int64, rewrite func([]byte) []byte) error {
	if size == s.end {
		return nil
	}
	tmp, err := os.OpenFile(s.tmp, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		return err
	}
	buffered := bufio.NewWriter(tmp)
	_, changed, err := rewriteLines(io.NewSectionReader(s.src, s.end, size-s.end), buffered, rewrite, true)
	if err == nil {
		err = buffered.Flush()
	}
	if err == nil {
		err = tmp.Sync()
	}
	s.changed = s.changed || changed
	return errors.Join(err, tmp.Close())
}

func (s *stagedRewrite) discard() {
	_ = s.src.Close()
	if s.tmp != "" {
		_ = os.Remove(s.tmp)
	}
}

// The caller holds mu.
func (f *Files) statHeld(date string) (DayStat, error) {
	plain, err := f.stat(plainFile(date))
	if err != nil {
		return DayStat{}, err
	}
	compressed, err := f.stat(compressedFile(date))
	switch {
	case err != nil:
		return DayStat{}, err
	case plain == nil && compressed == nil:
		return DayStat{}, f.noLines(date)
	}
	var s DayStat
	if plain != nil {
		s.PlainSize, s.PlainModified = plain.Size(), plain.ModTime()
	}
	if compressed != nil {
		s.CompressedSize, s.CompressedModified = compressed.Size(), compressed.ModTime()
	}
	return s, nil
}

func ignoreGone(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// A last line with no ending is taken only if whole is set, and written without one.
func rewriteLines(src io.Reader, dst io.Writer, rewrite func([]byte) []byte, whole bool) (took int64, changed bool, err error) {
	r := bufio.NewReader(src)
	for {
		line, readErr := r.ReadBytes('\n')
		ended := len(line) > 0 && line[len(line)-1] == '\n'
		if len(line) > 0 && (ended || whole) {
			content := bytes.TrimSuffix(line, lineEnding)
			out := rewrite(content)
			changed = changed || !bytes.Equal(out, content)
			if _, err := dst.Write(out); err != nil {
				return took, changed, err
			}
			if ended {
				if _, err := dst.Write(lineEnding); err != nil {
					return took, changed, err
				}
			}
			took += int64(len(line))
		}
		switch {
		case errors.Is(readErr, io.EOF):
			return took, changed, nil
		case readErr != nil:
			return took, changed, readErr
		}
	}
}
