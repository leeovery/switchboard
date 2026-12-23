package claude

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const (
	worktreeFlag      = "--worktree"
	worktreeFlagShort = "-w"
)

// As Claude Code 2.1.327 takes a worktree's name: "/"-separated segments, at most
// worktreeNameMost characters in all, joined by "+" for the folder, so
// feature/auth is made in feature+auth.
var (
	worktreeSegment  = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
	worktreeReserved = []string{".", "..", ".git"}
)

const (
	worktreeNameMost = 64
	worktreeJoin     = "+"
)

// The last -w or --worktree before "--" wins. Its name is optional, so the next
// argument counts only if it doesn't start with "-". Without a name Claude Code
// makes one up; a pull request's number or address makes pr-<number>, not
// reported here.
func WorktreeArg(args []string) (folder string, ok bool) {
	var name string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			break
		}
		if value, given := strings.CutPrefix(arg, worktreeFlag+"="); given {
			name, ok = value, true
			continue
		}
		if arg != worktreeFlag && arg != worktreeFlagShort {
			continue
		}
		name, ok = "", true
		if i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
			i++
			name = args[i]
		}
	}
	if !ok {
		return "", false
	}
	return worktreeFolder(name)
}

func worktreeFolder(name string) (string, bool) {
	if name == "" || len(name) > worktreeNameMost {
		return "", false
	}
	segments := strings.Split(name, "/")
	for _, s := range segments {
		if !worktreeSegment.MatchString(s) || slices.Contains(worktreeReserved, s) {
			return "", false
		}
	}
	return strings.Join(segments, worktreeJoin), true
}

func WorktreePath(root, folder string) string {
	return filepath.Join(root, WorktreesDir, folder)
}
