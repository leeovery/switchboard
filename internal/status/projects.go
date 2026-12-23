package status

import (
	"cmp"
	"io/fs"
	"path"
	"strings"
	"sync"

	"github.com/leeovery/switchboard/internal/claude"
)

// TemporaryFolders isn't a path, so no project can have it.
const TemporaryFolders = "temporary folders"

var temporaryRoots = []string{"/tmp", "/private/tmp", "/var/folders", "/private/var/folders"}

type ProjectsConfig struct {
	// The filesystem from its root, as os.DirFS("/") gives it. Required.
	Root    fs.FS
	Home    string
	TempDir string
	// Claude Code names its scratch root by it.
	UID int
	// nil reads a directory as ProjectOf does.
	Find func(dir string) (string, bool)
	// nil means no directory is in a repository.
	Repository func(dir string) (string, bool)
}

// Projects reads a path in a Claude Code scratchpad as the project its slug
// names, or that of the repository around it if the folder has gone. A
// temporary folder reads as TemporaryFolders, and any other path takes its
// folders' own case, as macOS ignores case. Each path is decoded once and kept,
// so a folder gone since keeps its project. The zero value reads as ProjectOf
// does.
type Projects struct {
	read *projectsRead
}

type projectsRead struct {
	ProjectsConfig
	temporary           []string
	paths, slugs, cases readOnce[string]
	listed              readOnce[[]fs.DirEntry]
	holds               readOnce[bool]
}

type readOnce[V any] struct {
	mu   sync.Mutex
	read map[string]V
}

func NewProjects(c ProjectsConfig) Projects {
	c.Home = strings.TrimSuffix(cleaned(c.Home), "/")
	r := &projectsRead{
		ProjectsConfig: c, temporary: temporaryRoots,
		paths: readOnce[string]{read: make(map[string]string)}, slugs: readOnce[string]{read: make(map[string]string)},
		cases: readOnce[string]{read: make(map[string]string)}, listed: readOnce[[]fs.DirEntry]{read: make(map[string][]fs.DirEntry)},
		holds: readOnce[bool]{read: make(map[string]bool)},
	}
	if dir := strings.TrimSuffix(cleaned(c.TempDir), "/"); dir != "" && !r.homeOrAbove(dir) {
		r.temporary = append([]string{dir}, temporaryRoots...)
	}
	return Projects{read: r}
}

func (p Projects) Of(project, dir string) string {
	at := ProjectOf(project, dir)
	if p.read == nil || at == "" {
		return at
	}
	return p.read.paths.of(at, p.read.project)
}

// read runs without the lock, as it can ask for another key of the same o. Two
// goroutines may both read a key, and get the same.
func (o *readOnce[V]) of(key string, read func(string) V) V {
	o.mu.Lock()
	got, ok := o.read[key]
	o.mu.Unlock()
	if ok {
		return got
	}
	got = read(key)
	o.mu.Lock()
	o.read[key] = got
	o.mu.Unlock()
	return got
}

func (r *projectsRead) project(at string) string {
	if slug, ok := claude.ScratchpadSlug(at); ok {
		return r.slugs.of(slug, r.slugged)
	}
	return r.settled(at)
}

func (r *projectsRead) slugged(slug string) string {
	named := claude.SlugDir(r.Root, slug)
	if named.Dir == "" || r.aboveHome(named.Dir) {
		return TemporaryFolders
	}
	if named.Whole {
		return r.settled(r.shown(r.find(named.Dir)))
	}
	project, ok := r.repository(named.Dir)
	if !ok {
		return TemporaryFolders
	}
	return r.settled(r.shown(cleaned(project)))
}

func (r *projectsRead) settled(at string) string {
	whole := r.whole(at)
	if _, ok := claude.ScratchpadSlug(at); ok || r.isTemporary(whole) {
		return TemporaryFolders
	}
	if !path.IsAbs(whole) {
		return at
	}
	return r.shown(r.cased(whole))
}

func (r *projectsRead) find(dir string) string {
	if r.Find == nil {
		return ProjectOf("", dir)
	}
	project, _ := r.Find(dir)
	return cleaned(project)
}

func (r *projectsRead) repository(dir string) (string, bool) {
	if r.Repository == nil {
		return "", false
	}
	return r.Repository(dir)
}

func (r *projectsRead) aboveHome(dir string) bool {
	return r.Home != "" && dir != r.Home && within(r.Home, dir)
}

func (r *projectsRead) homeOrAbove(dir string) bool {
	return dir == "/" || r.Home != "" && withinFolded(r.Home, dir)
}

// The folder holding Claude Code's scratch root is temporary too, as Claude
// Code keeps its own files there. The home and those above it never are, even
// if they hold it.
func (r *projectsRead) isTemporary(at string) bool {
	for _, root := range r.temporary {
		if withinFolded(at, root) {
			return true
		}
	}
	if !path.IsAbs(at) {
		return false
	}
	scratchRoot := claude.ScratchRoot(r.UID)
	for dir := at; dir != "/"; dir = path.Dir(dir) {
		if strings.EqualFold(path.Base(dir), scratchRoot) {
			return true
		}
	}
	for dir := r.cased(at); !r.homeOrAbove(dir); dir = path.Dir(dir) {
		if r.holds.of(dir, r.holdsScratchRoot) {
			return true
		}
	}
	return false
}

func (r *projectsRead) holdsScratchRoot(dir string) bool {
	info, err := fs.Stat(r.Root, rooted(path.Join(dir, claude.ScratchRoot(r.UID))))
	return err == nil && info.IsDir()
}

// A folder named exactly wins over one that differs only in case. From the
// first folder that isn't there, the path keeps the case given.
func (r *projectsRead) cased(at string) string {
	return r.cases.of(at, func(at string) string {
		parent, name := path.Dir(at), path.Base(at)
		if parent != "/" {
			parent = r.cased(parent)
		}
		folded := ""
		for _, e := range r.listing(parent) {
			switch there := e.Name(); {
			case there == name:
				return path.Join(parent, name)
			case folded == "" && strings.EqualFold(there, name):
				folded = there
			}
		}
		return path.Join(parent, cmp.Or(folded, name))
	})
}

func (r *projectsRead) listing(dir string) []fs.DirEntry {
	return r.listed.of(dir, func(dir string) []fs.DirEntry {
		entries, _ := fs.ReadDir(r.Root, rooted(dir))
		return entries
	})
}

// fs.FS paths have no leading slash, and its root is ".".
func rooted(p string) string {
	if p == "/" {
		return "."
	}
	return strings.TrimPrefix(p, "/")
}

func (r *projectsRead) whole(p string) string {
	if rest, ok := strings.CutPrefix(p, "~"); ok && r.Home != "" && (rest == "" || rest[0] == '/') {
		return r.Home + rest
	}
	return p
}

func (r *projectsRead) shown(p string) string {
	if rest, ok := strings.CutPrefix(p, r.Home); r.Home != "" && ok && (rest == "" || rest[0] == '/') {
		return "~" + rest
	}
	return p
}

func within(p, dir string) bool {
	rest, ok := strings.CutPrefix(p, dir)
	return ok && (rest == "" || rest[0] == '/')
}

func withinFolded(p, dir string) bool {
	return len(p) >= len(dir) && strings.EqualFold(p[:len(dir)], dir) && (len(p) == len(dir) || p[len(dir)] == '/')
}
