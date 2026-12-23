package logs

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
)

const outputKept = maxSize / 2

// TrimOutput cuts an output log nothing rolls over, such as launchd.log, to its newest half once
// past maxSize. It's cut in place, as the service manager holds it open. It's left alone unless
// one of held is that file.
func TrimOutput(path string, held ...io.Writer) error {
	return trimOutput(path, maxSize, outputKept, held)
}

func trimOutput(path string, most, kept int64, held []io.Writer) error {
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("trim %s: %w", path, err)
	}
	outputs := outputsTo(info, held)
	if len(outputs) == 0 || info.Size() <= most {
		return nil
	}
	if err := cutBefore(path, info.Size()-kept, info.Size()); err != nil {
		return fmt.Errorf("trim %s: %w", path, err)
	}
	return toEnd(outputs)
}

func outputsTo(info fs.FileInfo, held []io.Writer) []*os.File {
	var outputs []*os.File
	for _, w := range held {
		if f, ok := w.(*os.File); ok {
			if heldInfo, err := f.Stat(); err == nil && os.SameFile(heldInfo, info) {
				outputs = append(outputs, f)
			}
		}
	}
	return outputs
}

func cutBefore(path string, offset, size int64) (err error) {
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	from, err := lineFrom(file, offset)
	if err != nil {
		return err
	}
	if _, err := io.Copy(io.NewOffsetWriter(file, 0), io.NewSectionReader(file, from, size-from)); err != nil {
		return err
	}
	return file.Truncate(size - from)
}

// lineFrom reads from offset-1, so a line starting at offset counts.
func lineFrom(file io.ReaderAt, offset int64) (int64, error) {
	var buf [32 << 10]byte
	for at := offset - 1; ; at += int64(len(buf)) {
		n, err := file.ReadAt(buf[:], at)
		if i := bytes.IndexByte(buf[:n], '\n'); i >= 0 {
			return at + int64(i) + 1, nil
		}
		if errors.Is(err, io.EOF) {
			return offset, nil
		}
		if err != nil {
			return 0, err
		}
	}
}

// An output not opened to append would otherwise go on writing where it was, leaving a gap.
func toEnd(outputs []*os.File) error {
	var errs []error
	for _, f := range outputs {
		if _, err := f.Seek(0, io.SeekEnd); err != nil {
			errs = append(errs, fmt.Errorf("move %s to its end: %w", f.Name(), err))
		}
	}
	return errors.Join(errs...)
}
