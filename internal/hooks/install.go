package hooks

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
	// PutRight is an entry corrected, moved or added beside others of
	// switchboard's, or its duplicates removed.
	PutRight
	// Absent is no entry of switchboard's, so nothing written.
	Absent
)

const newFileMode fs.FileMode = 0o644

// Claude Code writes its settings whenever it likes.
const restarts = 3

var errChanged = errors.New("changed since it was read")

var readFile = os.ReadFile

var bom = []byte("\xef\xbb\xbf")

// Install puts switchboard's hooks in Claude Code's settings, or puts them right,
// one the user took out included, leaving every other setting and hook as it was.
func (f Files) Install(switchboard string) (Outcome, error) {
	if name := filepath.Base(switchboard); name != binaryName {
		return InPlace, fmt.Errorf("switchboard is running as %s here, so the hooks aren't installed: run setup as %s", name, binaryName)
	}
	var outcome Outcome
	err := f.edit("the hooks were written into it", "run setup again", func(settings *object) (bool, error) {
		var err error
		outcome, err = place(settings, func(string) (string, bool) { return switchboard, true })
		return outcome != InPlace, err
	})
	if err != nil {
		return InPlace, err
	}
	placed, err := f.placed()
	if err != nil {
		logger.Warn("can't read which hooks switchboard placed before, so noting them afresh", "error", err)
	}
	f.notePlaced(placed)
	return outcome, nil
}

// Refresh puts the hooks installed right, each still running the switchboard it
// names, and adds those new to this version. One the user took out stays out,
// and with none installed it does nothing.
func (f Files) Refresh() (Outcome, error) {
	placed, err := f.placed()
	if err != nil {
		return InPlace, err
	}
	var outcome Outcome
	err = f.edit("the hooks were brought up to date", "the router tries again as it next starts", func(settings *object) (bool, error) {
		var err error
		outcome, err = refresh(settings, placed)
		return outcome == PutRight, err
	})
	if err != nil {
		return InPlace, err
	}
	if outcome != Absent {
		f.notePlaced(placed)
	}
	return outcome, nil
}

func (f Files) Uninstall() (bool, error) {
	var removed bool
	err := f.edit("the hooks were taken out of it", "run switchboard uninstall again", func(settings *object) (bool, error) {
		var err error
		removed, err = remove(settings)
		return removed, err
	})
	if err != nil {
		return false, err
	}
	return removed, f.removeRecord()
}

func (f Files) edit(doing, instead string, change func(*object) (bool, error)) error {
	target, err := atomicfile.Target(f.Settings)
	if err != nil {
		return fmt.Errorf("follow %s: %w", f.Settings, err)
	}
	err = rewrite(target, change)
	switch {
	case errors.Is(err, errChanged):
		return fmt.Errorf("%s kept changing as %s, so it's left as it is: %s", f.Settings, doing, instead)
	case err != nil:
		return fmt.Errorf("%s: %w", f.Settings, err)
	}
	return nil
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
