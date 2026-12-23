package launch

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// A .git file or a commondir is one path, so git never writes a longer one. A
// config read in part can't be trusted, as its last settings win.
const (
	worktreeFileMost = 4096
	configMost       = 1 << 20
)

type Worktree struct {
	// Nearest first.
	Around []Linked
	// Lost is the root of the nearest linked worktree whose repository can't be
	// found or, with NoCheckout, that can't be placed. Around is then empty.
	Lost       string
	NoCheckout bool
}

// Linked is a linked worktree around a directory. Place is where that directory
// would be in the repository's main checkout or, if Bare, the bare repository's
// own directory.
type Linked struct {
	Root, Place string
	Bare        bool
}

type worktreeKind int

const (
	// No .git, or a main checkout's or a submodule's.
	worktreeNone worktreeKind = iota
	worktreeLinked
	// A .git that can't be read, or leads to no repository that can be found.
	worktreeLost
	// A worktree of a submodule, or of a repository with a separate git
	// directory: neither can be placed.
	worktreeNoCheckout
)

// FindWorktree finds every linked worktree around dir, not only the nearest, as
// a clone or submodule inside a worktree is placed by the worktree. It runs no
// git.
func FindWorktree(dir string) Worktree {
	if dir == "" {
		return Worktree{}
	}
	var w Worktree
	for at, rest := filepath.Clean(dir), ""; ; at, rest = filepath.Dir(at), filepath.Join(filepath.Base(at), rest) {
		switch linked, kind := worktreeAt(at, rest); kind {
		case worktreeLinked:
			w.Around = append(w.Around, linked)
		case worktreeLost, worktreeNoCheckout:
			return Worktree{Lost: at, NoCheckout: kind == worktreeNoCheckout}
		}
		if filepath.Dir(at) == at {
			return w
		}
	}
}

// rest is the path below at to place in the repository.
func worktreeAt(at, rest string) (Linked, worktreeKind) {
	info, err := os.Stat(filepath.Join(at, ".git"))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return Linked{}, worktreeNone
	case err != nil:
		return Linked{}, worktreeLost
	case info.IsDir():
		return Linked{}, worktreeNone
	}
	gitDir, ok := gitPath(at, ".git", "gitdir: ")
	if !ok || !isDirectory(gitDir) {
		return Linked{}, worktreeLost
	}
	if _, err := os.Stat(filepath.Join(gitDir, "commondir")); errors.Is(err, fs.ErrNotExist) {
		return Linked{}, worktreeNone
	}
	common, ok := gitPath(gitDir, "commondir", "")
	switch {
	case !ok || !isDirectory(common):
		return Linked{}, worktreeLost
	case filepath.Base(common) == ".git":
		return Linked{Root: at, Place: filepath.Join(filepath.Dir(common), rest)}, worktreeLinked
	case isBare(common):
		return Linked{Root: at, Place: common, Bare: true}, worktreeLinked
	}
	return Linked{}, worktreeNoCheckout
}

// git reads a relative path from dir's real path, every link resolved.
func gitPath(dir, name, prefix string) (string, bool) {
	data, read := readHead(filepath.Join(dir, name), worktreeFileMost)
	named, ok := strings.CutPrefix(strings.TrimRight(string(data), "\r\n"), prefix)
	if !read || len(data) > worktreeFileMost || !ok || named == "" {
		return "", false
	}
	if filepath.IsAbs(named) {
		return filepath.Clean(named), true
	}
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	return filepath.Join(dir, named), true
}

// With extensions.worktreeConfig on, git keeps core.bare in config.worktree.
// git dies on a config.worktree it can't read, so that counts as not bare.
func isBare(common string) bool {
	config, ok := readConfig(filepath.Join(common, "config"))
	if !ok {
		return false
	}
	bare, _ := configBool(config, "core", "bare")
	perWorktree, _ := configBool(config, "extensions", "worktreeConfig")
	path := filepath.Join(common, "config.worktree")
	if _, err := os.Stat(path); !perWorktree || errors.Is(err, fs.ErrNotExist) {
		return bare
	}
	worktree, ok := readConfig(path)
	if !ok {
		return false
	}
	if moved, set := configBool(worktree, "core", "bare"); set {
		bare = moved
	}
	return bare
}

func readConfig(path string) ([]byte, bool) {
	data, ok := readHead(path, configMost)
	return data, ok && len(data) <= configMost
}

// git reads a key with no value as true, and the last setting wins.
func configBool(data []byte, section, key string) (value, set bool) {
	at := ""
	for line := range strings.Lines(string(data)) {
		line, _, _ = strings.Cut(strings.TrimSpace(line), "#")
		line, _, _ = strings.Cut(line, ";")
		name, said, valued := strings.Cut(line, "=")
		switch {
		case strings.HasPrefix(line, "["):
			at, _, _ = strings.Cut(line[1:], "]")
		case strings.EqualFold(strings.TrimSpace(at), section) && strings.EqualFold(strings.TrimSpace(name), key):
			said = strings.ToLower(strings.TrimSpace(said))
			value, set = !valued || said == "true" || said == "yes" || said == "on" || said == "1", true
		}
	}
	return value, set
}

// readHead reads a byte more than most, so the caller can tell the file is
// longer. Only regular files are opened, as opening a pipe would wait.
func readHead(path string, most int64) ([]byte, bool) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, false
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer func() { _ = file.Close() }()
	data, err := io.ReadAll(io.LimitReader(file, most+1))
	return data, err == nil
}

func isDirectory(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
