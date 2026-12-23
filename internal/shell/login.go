package shell

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/redact"
)

// A Runner gives no input, kills whatever the program started when ctx ends, and
// returns its output even on failure. A non-zero exit's error has an ExitCode
// method.
type Runner func(ctx context.Context, path string, args, env []string) ([]byte, error)

type exitError interface {
	error
	ExitCode() int
}

type Login struct {
	Environ []string
	Run     Runner
	// Zero means 15 seconds: startup files can take a while on a busy machine.
	Limit time.Duration
}

const defaultLimit = 15 * time.Second

// The PATH launchd gives the user's programs, so what a new terminal's shell
// starts with.
const launchdPath = "/usr/bin:/bin:/usr/sbin:/sbin"

// Startup files print banners and escape codes before these, which needn't end a
// line, and logout files and traps can print after.
const (
	startSentinel = "switchboard-asks-which-claude"
	endSentinel   = "switchboard-asked-which-claude"
)

type Kind int

const (
	Unasked Kind = iota
	// Link is switchboard's claude link.
	Link
	Other
	None
)

type Completions int

const (
	// CompletionsUntold is also a shell that can't take them: zsh before compinit,
	// and bash without bash-completion.
	CompletionsUntold Completions = iota
	CompletionsLoaded
	CompletionsMissing
)

type Answer struct {
	Kind Kind
	// "" unless Kind is Other.
	Claude string
	Front  Front
	// ConfigDir is zsh's $ZDOTDIR, else the home, and fish's configuration directory.
	// "" for bash, which isn't asked, or if the answer isn't absolute.
	ConfigDir   string
	Completions Completions
	Why         string
}

// Through reports whether claude, typed in a new terminal, goes through
// switchboard.
func (a Answer) Through() bool {
	switch a.Front.Runs {
	case TheLink:
		return true
	case APath, Else, SetsPath:
		return false
	}
	return a.Kind == Link
}

// Which starts the shell as a new terminal does, in a new terminal's environment,
// so the PATH setup runs with can't answer for it.
func (l Login) Which(ctx context.Context, link string) Answer {
	path := lookup(l.Environ, "SHELL")
	if path == "" {
		return Answer{Why: "$SHELL isn't set"}
	}
	sh, known := Of(path)
	if !known {
		return Answer{Why: "switchboard asks zsh, bash and fish alone"}
	}
	limit := cmp.Or(l.Limit, defaultLimit)
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	out, err := l.Run(ctx, path, []string{"-l", "-i", "-c", question(sh)}, loginEnv(l.Environ))
	if said, ok := between(out); ok {
		return read(sh, said, lookup(l.Environ, "HOME"), link)
	}
	return Answer{Why: why(ctx, err, limit)}
}

func question(sh Shell) string {
	is, found, config := `"$(command -v claude)"`, `"$(type -P claude)"`, `""`
	switch sh {
	case Zsh:
		found, config = `"$(whence -p claude)"`, `"${ZDOTDIR:-$HOME}"`
	case Fish:
		is = "(functions -q claude; and echo function claude; or command --search claude)"
		found, config = "(command --search claude)", "$__fish_config_dir"
	}
	return strings.Join([]string{
		`printf '%s\n' ` + startSentinel,
		`printf 'is:%s\n' ` + is,
		`printf 'path:%s\n' ` + found,
		`printf 'config:%s\n' ` + config,
		completed(sh),
		`printf '%s\n' ` + endSentinel,
	}, "; ")
}

const (
	loadedSaid  = `printf 'completions:loaded\n'`
	missingSaid = `printf 'completions:missing\n'`
)

// zsh's compdef records a completion in _comps. switchboard's file loads bash's
// only with bash-completion and outside POSIX mode, so only then are they missing.
func completed(sh Shell) string {
	switch sh {
	case Zsh:
		return "if (( ${+_comps[switchboard]} )); then " + loadedSaid + "; elif (( ${+functions[compdef]} )); then " + missingSaid + "; fi"
	case Fish:
		return "if complete -c switchboard | string length -q; " + loadedSaid + "; else; " + missingSaid + "; end"
	}
	return "if complete -p switchboard >/dev/null 2>&1; then " + loadedSaid + "; elif declare -F _get_comp_words_by_ref >/dev/null 2>&1 && ! shopt -oq posix; then " + missingSaid + "; fi"
}

func loginEnv(environ []string) []string {
	env := []string{"PATH=" + launchdPath}
	for _, kv := range environ {
		if key, _, _ := strings.Cut(kv, "="); slices.Contains(carried, key) || strings.HasPrefix(key, "LC_") {
			env = append(env, kv)
		}
	}
	return env
}

// TMUX: a startup file that starts tmux where it's unset would start it in the
// shell's place. Not ZDOTDIR: an editor's terminal points it at a directory of
// its own, which a new terminal never reads.
var carried = []string{"HOME", "USER", "LOGNAME", "SHELL", "TMPDIR", "TERM", "TMUX", "LANG"}

func lookup(environ []string, key string) string {
	for _, kv := range environ {
		if k, v, _ := strings.Cut(kv, "="); k == key {
			return v
		}
	}
	return ""
}

type answers map[string]string

// A startup file's hooks print escape sequences, even inside the answers, such as
// a prompt's marks before each command.
var escapes = regexp.MustCompile(`\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b\[[0-?]*[ -/]*[@-~]|\x1b[@-Z\\-_]`)

func between(out []byte) (answers, bool) {
	text := escapes.ReplaceAllString(strings.ReplaceAll(string(out), "\r", ""), "")
	at := strings.LastIndex(text, startSentinel+"\n")
	if at < 0 {
		return nil, false
	}
	text, _, ended := strings.Cut(text[at+len(startSentinel)+1:], endSentinel+"\n")
	if !ended {
		return nil, false
	}
	said := make(answers)
	for line := range strings.Lines(text) {
		name, value, ok := strings.Cut(strings.TrimSuffix(line, "\n"), ":")
		if _, given := said[name]; ok && !given {
			said[name] = strings.TrimSpace(value)
		}
	}
	return said, true
}

func read(sh Shell, said answers, home, link string) Answer {
	found := said["path"]
	if found != "" && !filepath.IsAbs(found) {
		return Answer{Why: fmt.Sprintf("it answered %q for the claude on its PATH, which isn't a path", redact.Text(found))}
	}
	a := Answer{Front: readFront(sh, said["is"], home, link)}
	if dir := said["config"]; filepath.IsAbs(dir) {
		a.ConfigDir = dir
	}
	a.Completions = map[string]Completions{"loaded": CompletionsLoaded, "missing": CompletionsMissing}[said["completions"]]
	switch {
	case found == "":
		a.Kind = None
	case sameFile(found, link):
		a.Kind = Link
	default:
		a.Kind, a.Claude = Other, redact.Text(found)
	}
	return a
}

// The last link isn't followed, so another link that leads to switchboard isn't
// taken for the claude link.
func sameFile(a, b string) bool {
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	ai, err := os.Lstat(a)
	if err != nil {
		return false
	}
	bi, err := os.Lstat(b)
	return err == nil && os.SameFile(ai, bi)
}

const mayNeedATerminal = ": a startup file may start something that needs a terminal, such as tmux"

func why(ctx context.Context, err error, limit time.Duration) string {
	exit, exited := errors.AsType[exitError](err)
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return "it didn't answer within " + prose.Span(limit)
	case ctx.Err() != nil:
		return ctx.Err().Error()
	case exited:
		return fmt.Sprintf("it exited with status %d without answering%s", exit.ExitCode(), mayNeedATerminal)
	case err != nil:
		return redact.Text(err.Error())
	}
	return "it exited without answering" + mayNeedATerminal
}
