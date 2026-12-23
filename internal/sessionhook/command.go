package sessionhook

import (
	"path/filepath"
	"strings"
)

const subcommand = "hook session-start"

const binaryName = "switchboard"

// The [ -x ] test keeps the hook succeeding once switchboard is removed.
func Command(switchboard string) string {
	quoted := shellQuoted(switchboard)
	return "[ -x " + quoted + " ] && " + quoted + " " + subcommand + " || true"
}

func shellQuoted(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// isOurCommand takes only what Command gives, so a user's hook that merely
// mentions switchboard isn't taken for ours.
func isOurCommand(command string) bool {
	rest, ok := strings.CutPrefix(command, "[ -x ")
	if !ok {
		return false
	}
	guarded, rest, ok := cutQuoted(rest)
	if !ok {
		return false
	}
	if rest, ok = strings.CutPrefix(rest, " ] && "); !ok {
		return false
	}
	run, rest, ok := cutQuoted(rest)
	return ok && rest == " "+subcommand+" || true" && run == guarded && filepath.Base(run) == binaryName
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
