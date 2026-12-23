package dayfile

import (
	"bufio"
	"compress/flate"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/atomicfile"
)

const (
	mostAside   = 100
	asideSuffix = ".damaged"
)

// ErrDamaged is wrapped by a read of a compressed file that's damaged, not one the file system
// failed to read.
var ErrDamaged = errors.New("the file is damaged")

type damage struct {
	error
}

func (d damage) Unwrap() error {
	return d.error
}

func (damage) Is(target error) bool {
	return target == ErrDamaged
}

// An I/O error isn't the file's own damage, and is worth trying again. An empty file reads as
// io.EOF.
func corrupt(err error) bool {
	var inflate flate.CorruptInputError
	return errors.Is(err, gzip.ErrHeader) || errors.Is(err, gzip.ErrChecksum) || errors.As(err, &inflate) ||
		errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF)
}

func damaged(err error) error {
	if err != nil && corrupt(err) {
		return damage{err}
	}
	return err
}

type damageTold struct {
	r io.Reader
}

func (d damageTold) Read(p []byte) (int, error) {
	n, err := d.r.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		err = damaged(err)
	}
	return n, err
}

// The damaged file is set aside under a name the files don't list, for anyone who'd recover more
// of it.
func (f *Files) repairHeld(date string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	path := f.path(compressedFile(date))
	tmp, err := atomicfile.Stage(path, 0o600, func(w io.Writer) error { return f.wholeLinesOf(path, w) })
	if err != nil {
		return fmt.Errorf("repair %s: %w", compressedFile(date).name(f.Prefix), err)
	}
	aside, err := f.asideFor(path)
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		return fmt.Errorf("repair %s: %w", compressedFile(date).name(f.Prefix), errors.Join(err, os.Remove(tmp)))
	}
	f.Logger.Warn("a day's compressed file was damaged; it's set aside, and its lines before the damage kept", "file", compressedFile(date).name(f.Prefix), "aside", filepath.Base(aside))
	return nil
}

// Each member is rewritten as its own, as an interrupted compress is found by where members
// start. Nothing after the damaged member is read, as there's no telling where the next starts.
func (f *Files) wholeLinesOf(path string, w io.Writer) error {
	src, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = src.Close() }()
	var r io.Reader = src
	if f.repairing != nil {
		r = f.repairing(src)
	}
	in := bufio.NewReader(r)
	members, err := gzip.NewReader(in)
	if err != nil {
		if !corrupt(err) {
			return err
		}
		return gzipTo(w, func(io.Writer) error { return nil })
	}
	for {
		members.Multistream(false)
		var read error
		err := gzipTo(w, func(member io.Writer) error {
			read = copyMember(member, members)
			return ignoreCorrupt(read)
		})
		if err != nil || read != nil {
			return err
		}
		switch err := members.Reset(in); {
		case errors.Is(err, io.EOF):
			return nil
		case err != nil:
			return ignoreCorrupt(err)
		}
	}
}

// A last line cut off by the damage is kept if it's whole JSON, as readers take a last line with
// no ending.
func copyMember(w io.Writer, r io.Reader) error {
	in := bufio.NewReader(r)
	for {
		line, err := in.ReadBytes('\n')
		ended := errors.Is(err, io.EOF)
		switch {
		case err == nil || ended:
		case corrupt(err) && json.Valid(line):
			line = append(line, '\n')
		default:
			return err
		}
		if _, werr := w.Write(line); werr != nil || ended {
			return werr
		}
		if err != nil {
			return err
		}
	}
}

func ignoreCorrupt(err error) error {
	if corrupt(err) {
		return nil
	}
	return err
}

// A repair stopped part way has already made the link, so the same file under a name is reused.
func (f *Files) asideFor(path string) (string, error) {
	for n := 1; n <= mostAside; n++ {
		aside := path + asideSuffix
		if n > 1 {
			aside = fmt.Sprintf("%s-%d", aside, n)
		}
		err := f.setAside(path, aside)
		switch {
		case err == nil:
			return aside, nil
		case !errors.Is(err, fs.ErrExist):
			return "", err
		case sameFile(path, aside):
			return aside, nil
		}
	}
	return "", fmt.Errorf("%d damaged files of the day are set aside already", mostAside)
}

// A file system with no hard links, such as FAT, refuses with ENOTSUP or EPERM, and gets a copy.
func (f *Files) setAside(path, aside string) error {
	link := f.link
	if link == nil {
		link = os.Link
	}
	err := link(path, aside)
	if !errors.Is(err, errors.ErrUnsupported) && !errors.Is(err, fs.ErrPermission) {
		return err
	}
	return copyAside(path, aside)
}

func copyAside(path, aside string) error {
	src, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = src.Close() }()
	dst, err := os.OpenFile(aside, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(dst, src)
	if err = errors.Join(err, dst.Close()); err != nil {
		return errors.Join(err, os.Remove(aside))
	}
	return nil
}

func (f *Files) asideOf(name string) (string, time.Time, bool) {
	held, after, ok := strings.CutLast(name, asideSuffix)
	if !ok || !asideNumbered(after) {
		return "", time.Time{}, false
	}
	file, day, ok := f.named(held)
	return file.date, day, ok && file.compressed
}

func asideNumbered(after string) bool {
	digits, dashed := strings.CutPrefix(after, "-")
	return after == "" || dashed && digits != "" && strings.Trim(digits, "0123456789") == ""
}

func sameFile(a, b string) bool {
	infoA, errA := os.Lstat(a)
	infoB, errB := os.Lstat(b)
	return errA == nil && errB == nil && os.SameFile(infoA, infoB)
}
