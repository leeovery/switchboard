package launch

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// FindProject returns the project a session started in dir runs in: its
// repository, the main one for a linked worktree, or dir itself if it's in
// none. It also reports whether dir is in a repository. It runs no git.
func FindProject(dir string) (string, bool) {
	if dir == "" {
		return "", false
	}
	if project, found := repositoryWalked(dir, repositoryAt); found {
		// RepositoryOf's walk would meet this .git too, or a bare repository
		// nearer, so dir is in a repository either way.
		return project, true
	}
	_, inRepository := RepositoryOf(dir)
	return filepath.Clean(dir), inRepository
}

// RepositoryOf returns the project of the repository dir is in. Unlike
// FindProject it counts bare repositories too, so the folder a removed worktree
// was kept in still gives the worktree's project.
func RepositoryOf(dir string) (string, bool) {
	if dir == "" {
		return "", false
	}
	return repositoryWalked(dir, repositoryMarkedAt)
}

// marks returns "" for a repository that can't be found, which ends the search.
func repositoryWalked(dir string, marks func(at string) (string, bool)) (string, bool) {
	dir = filepath.Clean(dir)
	for _, from := range resolvedFirst(dir) {
		if repo, held := nearestUp(from, marks); held {
			if repo == "" {
				return "", false
			}
			return walkedTo(dir, repo), true
		}
	}
	return "", false
}

func nearestUp(from string, read func(at string) (string, bool)) (string, bool) {
	for at := from; ; at = filepath.Dir(at) {
		if found, ok := read(at); ok {
			return found, true
		}
		if filepath.Dir(at) == at {
			return "", false
		}
	}
}

func repositoryMarkedAt(at string) (string, bool) {
	if isBare(at) || isBare(filepath.Join(at, bareLayout)) {
		return at, true
	}
	return repositoryAt(at)
}

// Resolved first, so a link into a repository counts as in it. Then as given,
// so a link inside a repository that leads out of every one counts as in it
// too.
func resolvedFirst(dir string) []string {
	if real := resolvedPath(dir); real != dir {
		return []string{real, dir}
	}
	return []string{dir}
}

func resolvedPath(path string) string {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	return path
}

// "" and true mean a .git that leads to no repository.
func repositoryAt(at string) (string, bool) {
	if _, err := os.Stat(filepath.Join(at, ".git")); errors.Is(err, fs.ErrNotExist) {
		return "", false
	}
	switch linked, kind := worktreeAt(at, ""); kind {
	case worktreeLinked:
		return projectOf(linked), true
	case worktreeLost:
		return "", true
	}
	return at, true
}

const bareLayout = ".bare"

// In a .bare layout the project is the folder holding .bare, as projects are
// named by their folders and every one would be called .bare.
func projectOf(w Linked) string {
	if holder := filepath.Dir(w.Place); w.Bare && filepath.Base(w.Place) == bareLayout && inside(resolvedPath(w.Root), holder) {
		return holder
	}
	return w.Place
}

func inside(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && filepath.IsLocal(rel)
}

// repo has every link resolved. walkedTo gives it by the path dir was given by,
// if that goes through it.
func walkedTo(dir, repo string) string {
	ups := upsOf(repo)
	for at := dir; ; at = filepath.Dir(at) {
		if rest, ok := below(at, ups); ok {
			return filepath.Join(at, rest)
		}
		if filepath.Dir(at) == at {
			return repo
		}
	}
}

type up struct {
	info fs.FileInfo
	rest string
}

func upsOf(path string) []up {
	var ups []up
	for at, rest := path, ""; ; at, rest = filepath.Dir(at), filepath.Join(filepath.Base(at), rest) {
		if info, err := os.Stat(at); err == nil {
			ups = append(ups, up{info: info, rest: rest})
		}
		if filepath.Dir(at) == at {
			return ups
		}
	}
}

func below(at string, ups []up) (string, bool) {
	info, err := os.Stat(at)
	if err != nil {
		return "", false
	}
	for _, u := range ups {
		if os.SameFile(info, u.info) {
			return u.rest, true
		}
	}
	return "", false
}
