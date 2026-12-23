package status

import (
	"path"
	"strings"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/prose"
)

// project is the repository run found, "" on a line from before run told one.
// Then dir is read, a worktree Claude Code made counting as its repository.
func ProjectOf(project, dir string) string {
	if project != "" {
		return cleaned(project)
	}
	dir = cleaned(dir)
	if repo, ok := worktreeRepository(dir); ok {
		return repo
	}
	return dir
}

// path.Clean gives "." for "".
func cleaned(p string) string {
	if p == "" {
		return ""
	}
	return path.Clean(p)
}

func worktreeRepository(dir string) (string, bool) {
	parent, name := path.Split(dir)
	if name == "" {
		return "", false
	}
	repo, ok := strings.CutSuffix(strings.TrimSuffix(parent, "/"), "/"+claude.WorktreesDir)
	return repo, ok && repo != ""
}

// WorktreeName is the innermost, if one worktree is made inside another's.
func WorktreeName(dir string) (string, bool) {
	dir = cleaned(dir)
	within := "/" + claude.WorktreesDir + "/"
	at := strings.LastIndex(dir, within)
	if at <= 0 {
		return "", false
	}
	name, _, _ := strings.Cut(dir[at+len(within):], "/")
	return name, name != ""
}

// ProjectNames gives each its path's last part, and as many of its parents as
// tell it apart, keyed by its cleaned path. Two that differ only past the cut
// still show alike.
func ProjectNames(projects []string, cells int) map[string]string {
	parts := make(map[string]int, len(projects))
	for _, p := range projects {
		if p = cleaned(p); p != "" {
			parts[p] = 1
		}
	}
	setApart(parts)
	names := make(map[string]string, len(parts))
	for p, n := range parts {
		names[p] = prose.Cut(shownName(p, n), cells)
	}
	return names
}

func setApart(parts map[string]int) {
	for grown := true; grown; {
		grown = false
		for _, shared := range sharing(parts) {
			for _, p := range shared {
				if _, whole := lastParts(p, parts[p]); len(shared) > 1 && !whole {
					parts[p]++
					grown = true
				}
			}
		}
	}
}

func sharing(parts map[string]int) map[string][]string {
	byName := make(map[string][]string, len(parts))
	for p, n := range parts {
		name := shownName(p, n)
		byName[name] = append(byName[name], p)
	}
	return byName
}

func shownName(p string, n int) string {
	name, _ := lastParts(p, n)
	return prose.Clean(name)
}

func lastParts(p string, n int) (string, bool) {
	at := len(p)
	for range n {
		if at = strings.LastIndexByte(p[:at], '/'); at < 0 {
			return p, true
		}
	}
	if name := p[at+1:]; name != "" {
		return name, false
	}
	return p, true
}
