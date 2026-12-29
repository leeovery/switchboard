package hooks

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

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

var (
	errChanged  = errors.New("changed since it was read")
	errReadOnly = errors.New("it's read-only, so it's left as it is")
)

var readFile = os.ReadFile

// Install puts switchboard's hooks in Claude Code's settings, or puts them right,
// one the user took out included, leaving every other setting and hook as it was.
// Where it can't in every event, the error is a *LeftOutError.
func (f Files) Install(switchboard string) (Outcome, error) {
	if name := filepath.Base(switchboard); name != binaryName {
		return InPlace, fmt.Errorf("switchboard is running as %s here, so the hooks aren't installed: run setup as %s", name, binaryName)
	}
	var outcome Outcome
	var unread []string
	err := f.edit("the hooks were written into it", "run setup again", func(s *settings) (bool, error) {
		outcome, unread = place(s, func(string) (string, bool) { return switchboard, true }), s.unread
		return outcome != InPlace, nil
	})
	if err != nil {
		return InPlace, err
	}
	placed, err := f.placed()
	if err != nil {
		logger.Warn("can't read which hooks switchboard placed before, so noting them afresh", "error", err)
	}
	f.notePlaced(placed, unread)
	switch len(unread) {
	case 0:
		return outcome, nil
	case len(events):
		return InPlace, fmt.Errorf("%s: hooks.%s: %w", f.Settings, strings.Join(unread, ", hooks."), errNotArray)
	}
	return outcome, &LeftOutError{Events: unread}
}

// LeftOutError is the events of the user's that hold no array, left alone, with
// the hooks of the others in place.
type LeftOutError struct {
	Events []string
}

func (e *LeftOutError) Error() string {
	return "in place but for " + strings.Join(e.Events, " and ") + ", left alone: " + errNotArray.Error()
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
	var unread []string
	err = f.edit("the hooks were brought up to date", "the router tries again as it next starts", func(s *settings) (bool, error) {
		outcome, unread = refresh(s, placed), s.unread
		if outcome == PutRight && s.readOnly() {
			return false, errReadOnly
		}
		return outcome == PutRight, nil
	})
	if err != nil || outcome == Absent {
		return outcome, err
	}
	if len(unread) > 0 {
		logger.Warn("left out the hooks of events Claude Code's settings hold no array for", "path", f.Settings, "events", unread)
	}
	f.notePlaced(placed, unread)
	return outcome, nil
}

func (f Files) Uninstall() (bool, error) {
	var removed bool
	err := f.edit("the hooks were taken out of it", "run switchboard uninstall again", func(s *settings) (bool, error) {
		removed = remove(s)
		return removed, nil
	})
	if err != nil {
		return false, err
	}
	return removed, f.removeRecord()
}

func (f Files) edit(doing, instead string, change func(*settings) (bool, error)) error {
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

func rewrite(target string, change func(*settings) (bool, error)) error {
	for range restarts + 1 {
		if err := rewriteOnce(target, change); !errors.Is(err, errChanged) {
			return err
		}
	}
	return errChanged
}

func rewriteOnce(target string, change func(*settings) (bool, error)) error {
	read, mode, err := readSettings(target)
	if err != nil {
		return err
	}
	s, err := parseSettings(read, mode)
	if err != nil {
		return err
	}
	changed, err := change(&s)
	if err != nil || !changed {
		return err
	}
	written, err := s.encode()
	if err != nil {
		return fmt.Errorf("write Claude Code's settings: %w", err)
	}
	return writeSettings(target, written, mode, read)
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

func writeSettings(path string, written []byte, mode fs.FileMode, read []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create Claude Code's config directory: %w", err)
	}
	var reread error
	err := atomicfile.WriteChecked(path, mode, func(w io.Writer) error {
		_, err := w.Write(written)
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
