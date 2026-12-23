package shell

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/leeovery/switchboard/internal/redact"
)

type Runs int

const (
	// ByName is also nothing in front at all.
	ByName Runs = iota
	Unknown
	TheLink
	APath
	Else
	// SetsPath runs claude by name on a PATH the alias sets.
	SetsPath
)

type Front struct {
	// "" if nothing's in front. Tokens are hidden in Text and Path.
	Text string
	Runs Runs
	Path string
}

func readFront(sh Shell, is, home, link string) Front {
	switch {
	case is == "" || filepath.IsAbs(is):
		return Front{}
	case is == "claude" || is == "function claude":
		// command -v gives a function by its name alone, as fish is asked to.
		return Front{Text: "function claude", Runs: Unknown}
	}
	f := Front{Text: redact.Text(is), Runs: Unknown}
	value, isAlias := strings.CutPrefix(is, "alias claude=")
	if !isAlias {
		return f
	}
	if body, ok := unquote(value); ok {
		f.Runs, f.Path = alias{sh: sh, home: home, link: link}.runs(body)
	}
	return f
}

// zsh and bash print an alias's value bare, or as single quoted strings with \'
// between them. zsh leaves out an empty string.
func unquote(value string) (string, bool) {
	if !strings.ContainsAny(value, `'"\`) {
		return value, true
	}
	var body strings.Builder
	for value != "" {
		if rest, ok := strings.CutPrefix(value, `\'`); ok {
			body.WriteByte('\'')
			value = rest
			continue
		}
		quoted, rest, ok := strings.Cut(strings.TrimPrefix(value, "'"), "'")
		if !ok || !strings.HasPrefix(value, "'") {
			return "", false
		}
		body.WriteString(quoted)
		value = rest
	}
	return body.String(), true
}

const (
	plainly        = `[A-Za-z0-9_./:@%+,=-]`
	fromHome       = `(~|\$HOME|\$\{HOME\})/`
	valueExpansion = `\$\{(?:PATH|HOME)\}|\$(?:PATH|HOME)(?:[./:@%+,=-]|$)`
)

var (
	plain      = regexp.MustCompile(`^(` + plainly + `+|` + fromHome + plainly + `*)$`)
	homePath   = regexp.MustCompile(`^` + fromHome + `(` + plainly + `*)$`)
	assignment = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*)\+?=(?:~/)?(?:` + plainly + `|` + valueExpansion + `)*$`)
)

type alias struct {
	sh         Shell
	home, link string
}

// Only plain words are read: what can't be told is Unknown.
func (a alias) runs(body string) (Runs, string) {
	ws := strings.FieldsFunc(body, func(r rune) bool { return r == ' ' || r == '\t' })
	setsPath := false
	n := 0
	for ; n < len(ws); n++ {
		m := assignment.FindStringSubmatch(ws[n])
		if m == nil {
			break
		}
		setsPath = setsPath || m[1] == "PATH" || a.sh == Zsh && m[1] == "path"
	}
	cmd := ws[n:]
	if len(cmd) > 1 && cmd[0] == "command" {
		cmd = cmd[1:]
	}
	if len(cmd) > 0 {
		if runs, path, ok := a.command(cmd[0], setsPath); ok {
			return runs, path
		}
	}
	if slices.ContainsFunc(ws, claudeToken) || slices.ContainsFunc(ws[n:], func(w string) bool { return !plain.MatchString(w) }) {
		return Unknown, ""
	}
	return Else, ""
}

// The link runs on that PATH too, as it starts claude by it.
func (a alias) command(w string, setsPath bool) (Runs, string, bool) {
	path, isPath, clean := a.path(w)
	switch {
	case (w == "claude" || w == `\claude`) && setsPath:
		return SetsPath, "", true
	case w == "claude" || w == `\claude`:
		return ByName, "", true
	case isPath && !clean:
		return Unknown, "", true
	case !isPath || filepath.Base(path) != "claude":
		return 0, "", false
	case !sameFile(path, a.link):
		return APath, redact.Text(path), true
	case setsPath:
		return SetsPath, "", true
	}
	return TheLink, "", true
}

// clean matters as the shell runs the path as written, which cleaning can change.
func (a alias) path(w string) (string, bool, bool) {
	if m := homePath.FindStringSubmatch(w); m != nil {
		return filepath.Join(a.home, m[2]), filepath.IsAbs(a.home), filepath.Clean(m[2]) == m[2]
	}
	return w, filepath.IsAbs(w) && plain.MatchString(w), filepath.Clean(w) == w
}

func claudeToken(w string) bool {
	return slices.Contains(strings.FieldsFunc(w, func(r rune) bool { return strings.ContainsRune("/=:,", r) }), "claude")
}
