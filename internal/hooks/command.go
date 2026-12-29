package hooks

import (
	"path/filepath"
	"regexp"
	"strings"
)

// Up to 1.7, hook alone printed its help and succeeded, which Claude Code would
// give Claude. An older switchboard refuses a word it doesn't know.
const subcommand = "hook claude-code"

// Another version's command may put more words after hook.
var tail = regexp.MustCompile(`^ hook( [\w./=-]+)* \|\| true$`)

const binaryName = "switchboard"

// The [ -x ] test keeps the hook succeeding once switchboard is removed.
func Command(switchboard string) string {
	quoted := shellQuoted(switchboard)
	return "[ -x " + quoted + " ] && " + quoted + " " + subcommand + " || true"
}

func shellQuoted(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// pathIn returns the switchboard a command of ours runs. It takes only the shape
// Command gives, so a user's hook that merely mentions switchboard isn't ours.
func pathIn(command string) (string, bool) {
	rest, ok := strings.CutPrefix(command, "[ -x ")
	if !ok {
		return "", false
	}
	guarded, rest, ok := cutQuoted(rest)
	if !ok {
		return "", false
	}
	if rest, ok = strings.CutPrefix(rest, " ] && "); !ok {
		return "", false
	}
	run, rest, ok := cutQuoted(rest)
	ours := ok && run == guarded && filepath.Base(run) == binaryName && tail.MatchString(rest)
	return run, ours
}

func cutQuoted(s string) (word, rest string, ok bool) {
	var b strings.Builder
	for {
		inside, ok := strings.CutPrefix(s, "'")
		if !ok {
			return "", "", false
		}
		part, after, ok := strings.Cut(inside, "'")
		if !ok {
			return "", "", false
		}
		b.WriteString(part)
		if s, ok = strings.CutPrefix(after, `\'`); !ok {
			return b.String(), after, true
		}
		b.WriteByte('\'')
	}
}
