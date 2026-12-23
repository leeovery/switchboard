package capture

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

const (
	ansiExt = ".ansi"
	textExt = ".txt"
)

// WriteFrame keeps the fixture's frame in dir as <name>.ansi and <name>.txt.
// The .ansi has no last newline, so cat on a terminal of its size doesn't
// scroll it.
func (f Fixture) WriteFrame(dir string) error {
	frame := f.Frame(f.Size)
	if err := os.WriteFile(filepath.Join(dir, f.Name+ansiExt), []byte(strings.TrimSuffix(frame, "\n")), 0o644); err != nil {
		return fmt.Errorf("write %s's colours: %w", f.Name, err)
	}
	if err := os.WriteFile(filepath.Join(dir, f.Name+textExt), []byte(Plain(frame)), 0o644); err != nil {
		return fmt.Errorf("write %s's text: %w", f.Name, err)
	}
	return nil
}

func FramesIn(dir string) ([]string, error) {
	paths, err := filepath.Glob(filepath.Join(dir, "*"+textExt))
	if err != nil {
		return nil, fmt.Errorf("list the frames in %s: %w", dir, err)
	}
	stems := make([]string, len(paths))
	for i, p := range paths {
		stems[i] = strings.TrimSuffix(filepath.Base(p), textExt)
	}
	return stems, nil
}

func Plain(frame string) string {
	lines := strings.Split(strings.TrimSuffix(frame, "\n"), "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight(ansi.Strip(line), " ")
	}
	return strings.Join(lines, "\n") + "\n"
}
