package sessionhook

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"unicode/utf8"

	"github.com/leeovery/switchboard/internal/atomicfile"
)

type Outcome int

const (
	InPlace Outcome = iota
	Installed
	// PutRight is the entry corrected or moved, or its duplicates removed.
	PutRight
)

const newFileMode fs.FileMode = 0o644

// Claude Code writes its settings whenever it likes.
const restarts = 3

var errChanged = errors.New("changed since it was read")

var readFile = os.ReadFile

var bom = []byte("\xef\xbb\xbf")

// Install puts switchboard's entry in the settings file at path, or puts it
// right, leaving every other setting and hook as it was.
func Install(path, switchboard string) (Outcome, error) {
	if name := filepath.Base(switchboard); name != binaryName {
		return InPlace, fmt.Errorf("switchboard is running as %s here, so the session hook isn't installed: run setup as %s", name, binaryName)
	}
	target, err := atomicfile.Target(path)
	if err != nil {
		return InPlace, fmt.Errorf("follow %s: %w", path, err)
	}
	var outcome Outcome
	err = rewrite(target, func(settings *object) (bool, error) {
		var err error
		outcome, err = place(settings, Command(switchboard))
		return outcome != InPlace, err
	})
	switch {
	case errors.Is(err, errChanged):
		return InPlace, fmt.Errorf("%s kept changing as the session hook was written into it, so it's left as it is: run setup again", path)
	case err != nil:
		return InPlace, fmt.Errorf("%s: %w", path, err)
	}
	return outcome, nil
}

func Uninstall(path string) (bool, error) {
	target, err := atomicfile.Target(path)
	if err != nil {
		return false, fmt.Errorf("follow %s: %w", path, err)
	}
	var removed bool
	err = rewrite(target, func(settings *object) (bool, error) {
		var err error
		removed, err = remove(settings)
		return removed, err
	})
	switch {
	case errors.Is(err, errChanged):
		return false, fmt.Errorf("%s kept changing as the session hook was taken out of it, so it's left as it is: run switchboard uninstall again", path)
	case err != nil:
		return false, fmt.Errorf("%s: %w", path, err)
	}
	return removed, nil
}

func rewrite(target string, change func(*object) (bool, error)) error {
	for range restarts + 1 {
		if err := rewriteOnce(target, change); !errors.Is(err, errChanged) {
			return err
		}
	}
	return errChanged
}

func rewriteOnce(target string, change func(*object) (bool, error)) error {
	read, mode, err := readSettings(target)
	if err != nil {
		return err
	}
	settings, err := parseSettings(read)
	if err != nil {
		return err
	}
	changed, err := change(&settings)
	if err != nil || !changed {
		return err
	}
	return writeSettings(target, settings, mode, read)
}

func readSettings(path string) ([]byte, fs.FileMode, error) {
	data, err := readFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, newFileMode, nil
	}
	if err != nil {
		return nil, 0, fmt.Errorf("read Claude Code's settings: %w", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, 0, fmt.Errorf("read Claude Code's settings: %w", err)
	}
	return data, info.Mode().Perm(), nil
}

func parseSettings(data []byte) (object, error) {
	if bytes.HasPrefix(data, bom) {
		return nil, errors.New("it starts with a byte order mark, which JSON doesn't allow")
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return object{}, nil
	}
	settings, err := parseObject(data)
	if err == nil {
		return settings, nil
	}
	if cutShort(data) {
		return nil, errors.New("it ends before its JSON does")
	}
	if syntax, ok := errors.AsType[*json.SyntaxError](err); ok {
		line, column := position(data, syntax.Offset)
		return nil, fmt.Errorf("line %d, column %d: %w", line, column, err)
	}
	return nil, err
}

// cutShort can't go by data's error: a bad last byte and an early end both fail
// at its end. No JSON takes a 0 byte, which fails past data's end only if all
// before it is well formed.
func cutShort(data []byte) bool {
	_, err := parseObject(append(slices.Clip(data), 0))
	syntax, ok := errors.AsType[*json.SyntaxError](err)
	return ok && syntax.Offset > int64(len(data))
}

// offset counts the bytes read, the one that failed included.
func position(data []byte, offset int64) (line, column int) {
	before := data[:max(0, min(offset-1, int64(len(data))))]
	start := bytes.LastIndexByte(before, '\n') + 1
	return bytes.Count(before, []byte{'\n'}) + 1, utf8.RuneCount(before[start:]) + 1
}

func writeSettings(path string, settings object, mode fs.FileMode, read []byte) error {
	var out bytes.Buffer
	if err := json.Indent(&out, settings.encode(), "", "  "); err != nil {
		return fmt.Errorf("write Claude Code's settings: %w", err)
	}
	out.WriteByte('\n')
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create Claude Code's config directory: %w", err)
	}
	var reread error
	err := atomicfile.WriteChecked(path, mode, func(w io.Writer) error {
		_, err := w.Write(out.Bytes())
		return err
	}, func() error {
		now, _, err := readSettings(path)
		if err != nil {
			reread = err
			return err
		}
		if !bytes.Equal(now, read) {
			return errChanged
		}
		return nil
	})
	if reread != nil {
		return reread
	}
	if err != nil && !errors.Is(err, errChanged) {
		return fmt.Errorf("write Claude Code's settings: %w", err)
	}
	return err
}
