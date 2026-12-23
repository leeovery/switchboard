package testguard

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Programs that drive the real launchd, desktop or tmux server, and Claude
// Code.
var stubbed = []string{"claude", "launchctl", "open", "osascript", "tmux"}

type stubs struct {
	dir    string
	record string
}

func writeStubs(dir, record string) (stubs, error) {
	if err := os.Mkdir(dir, 0o700); err != nil {
		return stubs{}, fmt.Errorf("create the stubs' directory: %w", err)
	}
	for _, name := range stubbed {
		script := fmt.Sprintf("#!/bin/sh\nprintf '%%s\\n' \"%s $*\" >> %s\nexit 1\n", name, shellQuote(record))
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o700); err != nil {
			return stubs{}, fmt.Errorf("write the %s stub: %w", name, err)
		}
	}
	return stubs{dir: dir, record: record}, nil
}

func (s stubs) runs() []string {
	data, err := os.ReadFile(s.record)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return []string{fmt.Sprintf("can't tell which stubs ran: %v", err)}
	}
	var runs []string
	for line := range strings.Lines(string(data)) {
		runs = append(runs, "ran "+strings.TrimSpace(line))
	}
	return runs
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
