package claude

import (
	"cmp"
	"io/fs"
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/leeovery/switchboard/internal/prose"
)

// claude-<uid>, within Claude Code's temporary directory.
const scratchRootPrefix = "claude-"

// <root>/<slug>/<session id>/scratchpad
const scratchpadName = "scratchpad"

func ScratchRoot(uid int) string {
	return scratchRootPrefix + strconv.Itoa(uid)
}

// Claude Code replaces each UTF-16 unit, so a character beyond the Basic
// Multilingual Plane is "--". It names its folders in ~/.claude/projects this way.
func Slug(dir string) string {
	var slug strings.Builder
	slug.Grow(len(dir))
	for _, r := range dir {
		switch {
		case isAlphanumeric(r):
			slug.WriteRune(r)
		case utf16.RuneLen(r) == 2:
			slug.WriteString("--")
		default:
			slug.WriteByte('-')
		}
	}
	return slug.String()
}

func isAlphanumeric(r rune) bool {
	return 'a' <= r && r <= 'z' || 'A' <= r && r <= 'Z' || isDigit(r)
}

func isDigit(r rune) bool {
	return '0' <= r && r <= '9'
}

// p may be cut from the front, as a long line is, with claude-<uid> cut short or
// away after an ellipsis. A session started in another's scratchpad gives the
// outermost directory's slug, so nothing need exist.
func ScratchpadSlug(p string) (string, bool) {
	parts := strings.Split(p, "/")
	for i := 3; i < len(parts); i++ {
		if parts[i] == scratchpadName && sessionID.MatchString(parts[i-1]) && parts[i-2] != "" && isScratchRootAt(parts, i-3) {
			return outermost(parts[i-2]), true
		}
	}
	return "", false
}

const sessionIDShape = `[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}`

var (
	sessionID      = regexp.MustCompile(`^` + sessionIDShape + `$`)
	scratchpadSlug = regexp.MustCompile(`^.*?` + scratchRootPrefix + `[0-9]+-(-.*)-` + sessionIDShape + `-` + scratchpadName + `(?:-.*)?$`)
)

func outermost(slug string) string {
	for {
		in := scratchpadSlug.FindStringSubmatch(slug)
		if in == nil {
			return slug
		}
		slug = in[1]
	}
}

func isScratchRootAt(parts []string, i int) bool {
	if i > 0 {
		uid, ok := strings.CutPrefix(parts[i], scratchRootPrefix)
		return ok && uid != "" && strings.TrimFunc(uid, isDigit) == ""
	}
	left, ok := strings.CutPrefix(parts[0], prose.Ellipsis)
	if !ok || left == "" {
		return ok
	}
	named := strings.TrimRightFunc(left, isDigit)
	return named != left && strings.HasSuffix(scratchRootPrefix, named)
}

type SlugMatch struct {
	Dir   string
	Whole bool
}

// A directory since gone names the one that held it. A slug is matched as cased,
// else case folded, as on a volume that ignores case a session can start in a
// folder named in another case. Links aren't followed.
func SlugDir(fsys fs.FS, slug string) SlugMatch {
	var found named
	for walk := []string{"."}; len(walk) > 0; {
		dir := walk[len(walk)-1]
		walk = walk[:len(walk)-1]
		entries, err := fs.ReadDir(fsys, dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			at := named{dir: "/" + path.Join(dir, e.Name())}
			if own := Slug(at.dir); begins(slug, own) {
				at.slugged, at.cased = len(own), slug[:len(own)] == own
				found = deeper(found, at)
				walk = append(walk, at.dir[1:])
			}
		}
	}
	return SlugMatch{Dir: found.dir, Whole: found.dir != "" && found.slugged == len(slug)}
}

func begins(slug, own string) bool {
	return len(own) <= len(slug) && strings.EqualFold(slug[:len(own)], own) && (len(own) == len(slug) || slug[len(own)] == '-')
}

type named struct {
	dir     string
	slugged int
	cased   bool
}

func deeper(found, at named) named {
	if found.dir == "" {
		return at
	}
	more := cmp.Or(cmp.Compare(at.slugged, found.slugged), compareTrue(at.cased, found.cased),
		cmp.Compare(strings.Count(at.dir, "/"), strings.Count(found.dir, "/")), strings.Compare(found.dir, at.dir))
	if more > 0 {
		return at
	}
	return found
}

func compareTrue(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return 1
	}
	return -1
}
