package shell

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/leeovery/switchboard/internal/atomicfile"
)

// Ends switchboard's line. Lines already in startup files are found by it.
const mark = "# switchboard"

const homeVariable = "$HOME/"

// Line ends with a status of 0 where initFile isn't there, as the last line of
// .zshrc sets the first prompt's status.
func Line(sh Shell, initFile, home string) string {
	quote := doubleQuoted(sh)
	written := quote(initFile)
	if rel, err := filepath.Rel(home, initFile); home != "" && err == nil && filepath.IsLocal(rel) {
		written = homeVariable + quote(filepath.ToSlash(rel))
	}
	if sh == Fish {
		return fmt.Sprintf(`if test -r "%[1]s"; source "%[1]s"; end  %[2]s`, written, mark)
	}
	return fmt.Sprintf(`if [ -r "%[1]s" ]; then . "%[1]s"; fi  %[2]s`, written, mark)
}

var (
	posixLine = regexp.MustCompile(`^\s*if \[ -r "((?:[^"\\]|\\.)*)" \]; then \. "((?:[^"\\]|\\.)*)"; fi\s+` + mark + `\s*$`)
	fishLine  = regexp.MustCompile(`^\s*if test -r "((?:[^"\\]|\\.)*)"; source "((?:[^"\\]|\\.)*)"; end\s+` + mark + `\s*$`)
)

var escaped = regexp.MustCompile(`\\(.)`)

// Only a line of the exact shape counts, so one of the user's own is never taken
// for switchboard's and removed.
func sources(sh Shell, line, home string) string {
	shape := posixLine
	if sh == Fish {
		shape = fishLine
	}
	m := shape.FindStringSubmatch(line)
	if m == nil || m[1] != m[2] || !strings.HasSuffix(m[1], "switchboard/shell/init."+string(sh)) {
		return ""
	}
	written, fromHome := strings.CutPrefix(m[1], homeVariable)
	path := escaped.ReplaceAllString(written, "$1")
	if fromHome {
		return filepath.Join(home, path)
	}
	return path
}

// A login bash reads only the first it finds of its three. configDir is as the
// shell said, never setup's ZDOTDIR, which can be an editor terminal's own.
func StartupFile(sh Shell, home, configDir string) string {
	switch sh {
	case Zsh:
		return filepath.Join(absolute(configDir, home), ".zshrc")
	case Fish:
		return filepath.Join(absolute(configDir, filepath.Join(home, ".config", "fish")), "config.fish")
	}
	for _, name := range []string{".bash_profile", ".bash_login", ".profile"} {
		if path := filepath.Join(home, name); there(path) {
			return path
		}
	}
	return filepath.Join(home, ".bash_profile")
}

// StartupFiles returns every file the line may be in: the bash file that was first
// when setup ran may not be now.
func StartupFiles(sh Shell, home, configDir string) []string {
	if sh == Bash {
		return []string{filepath.Join(home, ".bash_profile"), filepath.Join(home, ".bash_login"), filepath.Join(home, ".profile")}
	}
	return slices.Compact([]string{StartupFile(sh, home, configDir), StartupFile(sh, home, "")})
}

// SaysWhere reports whether only the shell can say where sh reads its startup
// file.
func SaysWhere(sh Shell) bool {
	return sh == Zsh || sh == Fish
}

// RivalStartupFile returns ~/.zshrc if a new terminal may read it in place of
// file, else "". The shell is asked once its startup files have run, so a ZDOTDIR
// exported in .zshrc or after isn't where a new terminal looks.
func RivalStartupFile(sh Shell, home, file string) string {
	usual := filepath.Join(home, ".zshrc")
	if sh != Zsh || file == usual || there(file) || !there(usual) {
		return ""
	}
	return usual
}

func there(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func absolute(dir, otherwise string) string {
	if filepath.IsAbs(dir) {
		return dir
	}
	return otherwise
}

type Found struct {
	// "" if there's no line.
	Sources string
	// Nothing but blank lines and comments follows it.
	Last bool
}

func FindLine(sh Shell, file, home string) (Found, error) {
	data, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return Found{}, nil
	}
	if err != nil {
		return Found{}, fmt.Errorf("read %s: %w", file, err)
	}
	var found Found
	for line := range strings.Lines(string(data)) {
		if path := sources(sh, line, home); path != "" && found.Sources == "" {
			found = Found{Sources: path, Last: true}
			continue
		}
		if text := strings.TrimSpace(line); text != "" && !strings.HasPrefix(text, "#") {
			found.Last = false
		}
	}
	return found, nil
}

type LineRemoval struct {
	Removed bool
	// An indented copy was found, and left.
	Indented bool
}

// RemoveLine leaves an indented copy, which may be the only line of a block that
// the shell couldn't read empty. It rewrites the file in place, so it keeps its
// inode, hard links, mode, owner and attributes.
func RemoveLine(sh Shell, file, home, initFile string) (LineRemoval, error) {
	target, err := atomicfile.Target(file)
	if err != nil {
		return LineRemoval{}, fmt.Errorf("follow %s: %w", file, err)
	}
	data, err := os.ReadFile(target)
	if errors.Is(err, fs.ErrNotExist) {
		return LineRemoval{}, nil
	}
	switch {
	case err != nil && target != file:
		return LineRemoval{}, fmt.Errorf("%s: %w", file, err)
	case err != nil:
		// Not wrapped: the error names the file already.
		return LineRemoval{}, err
	}
	var kept strings.Builder
	var found LineRemoval
	for line := range strings.Lines(string(data)) {
		path := sources(sh, line, home)
		switch {
		case path == "" || filepath.Clean(path) != filepath.Clean(initFile):
		case strings.TrimLeft(line, " \t") != line:
			found.Indented = true
		default:
			found.Removed = true
			continue
		}
		kept.WriteString(line)
	}
	if !found.Removed {
		return found, nil
	}
	if err := rewrite(target, []byte(kept.String()), data); err != nil {
		return LineRemoval{}, fmt.Errorf("remove switchboard's line from %s: %w", file, err)
	}
	return found, nil
}

// Variables so tests can fail them.
var (
	writeAt  = (*os.File).WriteAt
	truncate = (*os.File).Truncate
)

// rewrite writes over the file and then cuts it, so nothing of was is lost before
// text is all written, and the file stays the same file.
func rewrite(path string, text, was []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	if err = replace(f, text); err != nil {
		if back := replace(f, was); back != nil {
			err = fmt.Errorf("%w, and %s couldn't be put back as it was, so it may be damaged: %w", err, path, back)
		} else {
			err = fmt.Errorf("%w: %s is put back as it was", err, path)
		}
	}
	if closed := f.Close(); err == nil {
		err = closed
	}
	return err
}

func replace(f *os.File, text []byte) error {
	if _, err := writeAt(f, text, 0); err != nil {
		return err
	}
	return truncate(f, int64(len(text)))
}

type Lines struct {
	Removed, Indented []string
}

func RemoveLines(home, dir string, login Shell, configDir string) (Lines, error) {
	var lines Lines
	var errs []error
	for _, sh := range Shells {
		said := ""
		if sh == login {
			said = configDir
		}
		for _, file := range StartupFiles(sh, home, said) {
			found, err := RemoveLine(sh, file, home, InitFile(dir, sh))
			if err != nil {
				errs = append(errs, err)
			}
			if found.Removed {
				lines.Removed = append(lines.Removed, file)
			}
			if found.Indented {
				lines.Indented = append(lines.Indented, file)
			}
		}
	}
	return lines, errors.Join(errs...)
}

// AddLine appends at the end of file's links, as to a startup file kept with
// dotfiles, so it keeps its inode, mode and links.
func AddLine(file, line string) error {
	target, err := atomicfile.Target(file)
	if err != nil {
		return fmt.Errorf("follow %s: %w", file, err)
	}
	f, err := os.OpenFile(target, os.O_RDWR|os.O_APPEND, 0)
	switch {
	case errors.Is(err, fs.ErrNotExist) && target != file:
		return fmt.Errorf("%s is a link to %s, which isn't there", file, target)
	case errors.Is(err, fs.ErrNotExist):
		return create(file, line)
	case err != nil:
		return fmt.Errorf("open %s: %w", file, err)
	}
	have, err := io.ReadAll(f)
	if err != nil {
		_ = f.Close()
		return fmt.Errorf("read %s: %w", file, err)
	}
	if _, err := f.WriteString(before(have) + line + "\n"); err != nil {
		_ = f.Close()
		return fmt.Errorf("add to %s: %w", file, err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("add to %s: %w", file, err)
	}
	return nil
}

// A newline after a trailing backslash is escaped, which would join the added line
// to the last one.
func before(have []byte) string {
	if len(have) == 0 {
		return ""
	}
	sep := ""
	last, ended := bytes.CutSuffix(have, []byte("\n"))
	if !ended {
		sep = "\n"
	}
	if backslashes := len(last) - len(bytes.TrimRight(last, `\`)); backslashes%2 == 1 {
		sep += "\n"
	}
	return sep
}

func create(file, line string) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return fmt.Errorf("make %s's directory: %w", file, err)
	}
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return fmt.Errorf("make %s: %w", file, err)
	}
	if _, err := f.WriteString(line + "\n"); err != nil {
		_ = f.Close()
		return fmt.Errorf("add to %s: %w", file, err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("add to %s: %w", file, err)
	}
	return nil
}
