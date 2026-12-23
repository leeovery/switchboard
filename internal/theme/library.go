package theme

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/leeovery/switchboard/internal/atomicfile"
	"github.com/leeovery/switchboard/internal/logs"
)

var logger = logs.For("theme")

// Library reads the themes directory, its top level alone, afresh each time, so an edit shows
// without a restart.
type Library struct {
	// "" for no themes directory.
	dir  string
	mu   sync.Mutex
	told map[string]bool
}

func NewLibrary(dir string) *Library {
	return &Library{dir: dir, told: make(map[string]bool)}
}

// Load matches a file's name exactly, however the file system matches names.
func (l *Library) Load(slug string) (Theme, error) {
	if !ValidSlug(slug) {
		return Theme{}, &Problem{Reason: badName, Detail: fmt.Sprintf("%q can't name a theme", slug)}
	}
	if t, ok := Builtin(slug); ok {
		return t, nil
	}
	if l.dir == "" {
		return Theme{}, &Problem{Reason: notFound}
	}
	files, err := l.files()
	if err != nil {
		return Theme{}, &Problem{Reason: unreadable, Detail: err.Error(), Err: err}
	}
	name := slug + fileExt
	i := slices.IndexFunc(files, func(path string) bool { return filepath.Base(path) == name })
	if i < 0 {
		return Theme{}, &Problem{Reason: notFound, Detail: "no " + name + " in " + l.dir}
	}
	t, p := readFile(files[i], slug)
	if p != nil {
		return Theme{}, p
	}
	return t, nil
}

func (l *Library) Pair(c Choice) Pair {
	return c.pair(func(slug string) (Theme, bool) {
		t, err := l.Load(slug)
		if err != nil {
			l.tell("a chosen theme doesn't load, so its default stands in", "theme", slug, "error", err)
			return Theme{}, false
		}
		return t, true
	})
}

type Listing struct {
	Entries []Entry
	Problem error
}

type Entry struct {
	// Name is the slug, or the file's name if it gives none, or a built-in's.
	Name string
	// Slug is "" for a file that gives none, or a built-in's.
	Slug    string
	Theme   Theme
	Problem *Problem
}

func (l *Library) List() Listing {
	var listing Listing
	for _, t := range Builtins() {
		listing.Entries = append(listing.Entries, Entry{Name: t.Slug, Slug: t.Slug, Theme: t})
	}
	files, err := l.files()
	if err != nil {
		listing.Problem = err
		l.tell("can't read the themes directory", "dir", l.dir, "error", err)
	}
	for _, path := range files {
		e := l.entry(path)
		if e.Problem != nil {
			l.tell("a theme doesn't load", "path", path, "error", e.Problem)
		}
		listing.Entries = append(listing.Entries, e)
	}
	sortEntries(listing.Entries)
	return listing
}

// Dot files are editors' and macOS's, such as .#lake.theme and ._lake.theme. Only regular files
// are read, as reading a FIFO or a device may never end. A link leading nowhere is listed.
func (l *Library) files() ([]string, error) {
	if l.dir == "" {
		return nil, nil
	}
	dirEntries, err := os.ReadDir(l.dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	var paths []string
	for _, d := range dirEntries {
		name := d.Name()
		if strings.HasPrefix(name, ".") || !strings.EqualFold(filepath.Ext(name), fileExt) {
			continue
		}
		path := filepath.Join(l.dir, name)
		if info, err := os.Stat(path); err == nil && !info.Mode().IsRegular() {
			continue
		}
		paths = append(paths, path)
	}
	return paths, err
}

func (l *Library) entry(path string) Entry {
	name := filepath.Base(path)
	slug, ok := strings.CutSuffix(name, fileExt)
	switch {
	case !ok || !ValidSlug(slug):
		return Entry{Name: name, Problem: &Problem{Reason: badName, Detail: "a theme file is named <slug>.theme, its slug lower-case letters, digits and hyphens"}}
	case isBuiltin(slug):
		return reserved(slug)
	}
	t, p := readFile(path, slug)
	return Entry{Name: slug, Slug: slug, Theme: t, Problem: p}
}

func FileEntry(t Theme) Entry {
	if isBuiltin(t.Slug) {
		return reserved(t.Slug)
	}
	return Entry{Name: t.Slug, Slug: t.Slug, Theme: t}
}

func reserved(slug string) Entry {
	return Entry{Name: slug + fileExt, Problem: &Problem{Reason: reservedName, Detail: slug + " is a built-in theme's"}}
}

func (l Listing) Pair(c Choice) Pair {
	return c.pair(func(slug string) (Theme, bool) {
		i := slices.IndexFunc(l.Entries, func(e Entry) bool { return e.Slug == slug && e.Problem == nil })
		if i < 0 {
			return Theme{}, false
		}
		return l.Entries[i].Theme, true
	})
}

// Rows adds each theme the choice names that isn't listed, so it still shows with its badge.
func (l Listing) Rows(c Choice) []Entry {
	rows := slices.Clone(l.Entries)
	for _, slug := range c.Named() {
		if slices.ContainsFunc(rows, func(e Entry) bool { return e.Slug == slug }) {
			continue
		}
		missing := Entry{Name: slug, Slug: slug, Problem: &Problem{Reason: notFound}}
		switch {
		case !ValidSlug(slug):
			missing.Problem = &Problem{Reason: badName}
		case l.Problem != nil:
			missing.Problem = &Problem{Reason: unreadable}
		}
		rows = append(rows, missing)
	}
	sortEntries(rows)
	return rows
}

func sortEntries(entries []Entry) {
	slices.SortStableFunc(entries, func(a, b Entry) int {
		return cmp.Or(cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), strings.Compare(a.Name, b.Name))
	})
}

func (l *Library) tell(msg string, args ...any) {
	key := fmt.Sprint(append([]any{msg}, args...)...)
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.told[key] {
		return
	}
	l.told[key] = true
	logger.Warn(msg, args...)
}

func isBuiltin(slug string) bool {
	_, ok := builtins[slug]
	return ok
}

func ReadFile(path string) (Theme, error) {
	t, p := readFile(path, strings.TrimSuffix(filepath.Base(path), fileExt))
	if p != nil {
		return Theme{}, p
	}
	return t, nil
}

func readFile(path, slug string) (Theme, *Problem) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Theme{}, &Problem{Reason: unreadable, Detail: err.Error(), Err: err}
	}
	return parse(slug, data)
}

// RemoveFiles removes only theme files, then the directory if empty, as a directory the
// environment names may hold other things of the user's.
func (l *Library) RemoveFiles() (int, error) {
	files, err := l.files()
	if err != nil {
		return 0, fmt.Errorf("read the themes directory: %w", err)
	}
	removed := 0
	var errs []error
	for _, path := range files {
		if err := os.Remove(path); err != nil {
			errs = append(errs, fmt.Errorf("remove the theme %s: %w", path, err))
			continue
		}
		removed++
	}
	if l.dir != "" {
		if _, err := atomicfile.RemoveIfEmpty(l.dir); err != nil {
			errs = append(errs, fmt.Errorf("remove the themes directory: %w", err))
		}
	}
	return removed, errors.Join(errs...)
}
