package testguard

import (
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

var (
	configDir       = filepath.Join(".config", "switchboard")
	stateDir        = filepath.Join(".local", "state", "switchboard")
	dataDir         = filepath.Join(".local", "share", "switchboard")
	launchAgentsDir = filepath.Join("Library", "LaunchAgents")
	claudeDir       = ".claude"
	themesDir       = "themes"
	tokensDir       = "tokens"
	skillDir        = filepath.Join("skills", "switchboard")
)

const claudeLink = "claude"

type watcher interface {
	changes() []string
}

type watchers []watcher

// The themes directory is inside the config's unless it's a link, so a change
// can show twice.
func (ws watchers) changes() []string {
	var lines []string
	for _, w := range ws {
		for _, line := range w.changes() {
			if !slices.Contains(lines, line) {
				lines = append(lines, line)
			}
		}
	}
	return lines
}

// Nothing live writes what's watched as it runs, bar updaters and upgrades, so
// a change is a test's. A live router does write its state, so of that only the
// state directory appearing, or a change to a token file, counts.
func watchReal(home string, getenv func(string) string) watchers {
	var ws watchers
	for _, p := range slices.Concat(configPlaces(home, getenv), themesPlaces(home, getenv)) {
		ws = append(ws, watchContents(p, nil, followed))
	}
	for _, p := range statePlaces(home, getenv) {
		if !exists(p.path) {
			ws = append(ws, absence{p})
			continue
		}
		ws = append(ws, watchContents(p.in(tokensDir), nil, followed))
	}
	if home != "" {
		ws = append(ws, watchContents(inHome(home, launchAgentsDir), mentionsSwitchboard, followed))
	}
	for _, p := range slices.Concat(skillPlaces(home, getenv), startupPlaces(home, getenv)) {
		ws = append(ws, watchContents(p, nil, followed))
	}
	for _, p := range slices.Concat(dataPlaces(home, getenv), claudeLinkPlaces(getenv)) {
		ws = append(ws, watchContents(p, nil, asItIs))
	}
	return ws
}

// A relative file or directory names none testguard can know.
func configPlaces(home string, getenv func(string) string) []place {
	var places []place
	if home != "" {
		places = append(places, inHome(home, configDir))
	}
	if file := getenv("SWITCHBOARD_CONFIG"); filepath.IsAbs(file) {
		places = append(places, named(file))
	}
	if dir := getenv("XDG_CONFIG_HOME"); filepath.IsAbs(dir) {
		places = append(places, named(filepath.Join(dir, "switchboard")))
	}
	return places
}

func themesPlaces(home string, getenv func(string) string) []place {
	var places []place
	if home != "" {
		places = append(places, inHome(home, filepath.Join(configDir, themesDir)))
	}
	if dir := getenv("SWITCHBOARD_THEMES_DIR"); filepath.IsAbs(dir) {
		places = append(places, named(dir))
	}
	if dir := getenv("XDG_CONFIG_HOME"); filepath.IsAbs(dir) {
		places = append(places, named(filepath.Join(dir, "switchboard", themesDir)))
	}
	return places
}

func stateDirs(home string, getenv func(string) string) []string {
	var dirs []string
	for _, p := range statePlaces(home, getenv) {
		dirs = append(dirs, p.path)
	}
	return dirs
}

func statePlaces(home string, getenv func(string) string) []place {
	var places []place
	if home != "" {
		places = append(places, inHome(home, stateDir))
	}
	if dir := getenv("XDG_STATE_HOME"); filepath.IsAbs(dir) {
		places = append(places, named(filepath.Join(dir, "switchboard")))
	}
	return places
}

func skillPlaces(home string, getenv func(string) string) []place {
	var places []place
	if home != "" {
		places = append(places, inHome(home, filepath.Join(claudeDir, skillDir)))
	}
	if dir := getenv("CLAUDE_CONFIG_DIR"); filepath.IsAbs(dir) {
		places = append(places, named(filepath.Join(dir, skillDir)))
	}
	return places
}

func dataPlaces(home string, getenv func(string) string) []place {
	var places []place
	for _, name := range []string{"bin", "shell", "Switchboard.app", ".Switchboard.app.sum"} {
		if home != "" {
			places = append(places, inHome(home, filepath.Join(dataDir, name)))
		}
		if dir := getenv("XDG_DATA_HOME"); filepath.IsAbs(dir) {
			places = append(places, named(filepath.Join(dir, "switchboard", name)))
		}
	}
	return places
}

var startupFiles = []string{".zshrc", ".bash_profile", ".bash_login", ".profile", filepath.Join(".config", "fish", "config.fish")}

func startupPlaces(home string, getenv func(string) string) []place {
	var places []place
	if home != "" {
		for _, file := range startupFiles {
			places = append(places, inHome(home, file))
		}
	}
	if dir := getenv("ZDOTDIR"); filepath.IsAbs(dir) {
		places = append(places, named(filepath.Join(dir, ".zshrc")))
	}
	if dir := getenv("XDG_CONFIG_HOME"); filepath.IsAbs(dir) {
		places = append(places, named(filepath.Join(dir, "fish", "config.fish")))
	}
	return places
}

func claudeLinkPlaces(getenv func(string) string) []place {
	var places []place
	for _, dir := range filepath.SplitList(getenv("PATH")) {
		if !filepath.IsAbs(dir) {
			continue
		}
		p := inDir(dir, claudeLink)
		if !slices.ContainsFunc(places, func(q place) bool { return q.path == p.path }) {
			places = append(places, p)
		}
	}
	return places
}

// path has its symlinks resolved as the tests began, so a link changed since
// changes nothing.
type place struct {
	path  string
	shown string
}

// name isn't resolved, as it may itself be a link to watch.
func inDir(dir, name string) place {
	return place{path: filepath.Join(resolve(dir), name), shown: filepath.ToSlash(filepath.Join(dir, name))}
}

func inHome(home, dir string) place {
	return place{path: resolve(filepath.Join(home, dir)), shown: "~/" + filepath.ToSlash(dir)}
}

func named(where string) place {
	return place{path: resolve(where), shown: filepath.ToSlash(where)}
}

func (p place) in(name string) place {
	return place{path: resolve(filepath.Join(p.path, name)), shown: path.Join(p.shown, filepath.ToSlash(name))}
}

type contents struct {
	place
	keep   func(name string) bool
	note   func(path string) (entry, bool)
	before snapshot
}

func watchContents(p place, keep func(name string) bool, note func(path string) (entry, bool)) contents {
	c := contents{place: p, keep: keep, note: note}
	c.before = c.take()
	return c
}

func (c contents) changes() []string {
	return diff(c.before, c.take())
}

func (c contents) take() snapshot {
	s := make(snapshot)
	_ = filepath.WalkDir(c.path, func(p string, _ fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		e, ok := c.note(p)
		if !ok {
			return nil
		}
		rel, _ := filepath.Rel(c.path, p)
		if shown := path.Join(c.shown, filepath.ToSlash(rel)); c.keep == nil || c.keep(shown) {
			s[shown] = e
		}
		return nil
	})
	return s
}

// A config kept elsewhere, as with dotfiles, and linked in is still the real
// one.
func followed(path string) (entry, bool) {
	info, err := os.Stat(path)
	if err != nil {
		return entry{}, false
	}
	return entry{stat: statOf(info)}, true
}

// A link's own times don't count: Claude Code's updater makes its link again
// even to where it led.
func asItIs(path string) (entry, bool) {
	info, err := os.Lstat(path)
	if err != nil {
		return entry{}, false
	}
	if info.Mode().Type() != fs.ModeSymlink {
		return entry{stat: statOf(info)}, true
	}
	target, _ := os.Readlink(path)
	led, _ := followed(path)
	return entry{kind: fs.ModeSymlink, target: target, leads: led.stat}, true
}

// Other programs add and change their own LaunchAgents as they please.
func mentionsSwitchboard(name string) bool {
	return strings.Contains(strings.ToLower(path.Base(name)), "switchboard")
}

type absence struct {
	place
}

func (a absence) changes() []string {
	if !exists(a.path) {
		return nil
	}
	return []string{"the real " + a.shown + " appeared"}
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

type snapshot map[string]entry

// leads is zero for a link that leads nowhere.
type entry struct {
	stat
	target string
	leads  stat
}

type stat struct {
	kind    fs.FileMode
	size    int64
	modTime int64
}

func statOf(info fs.FileInfo) stat {
	return stat{kind: info.Mode().Type(), size: info.Size(), modTime: info.ModTime().UnixNano()}
}

func diff(before, after snapshot) []string {
	paths := make(map[string]bool)
	for p := range before {
		paths[p] = true
	}
	for p := range after {
		paths[p] = true
	}
	var lines []string
	for _, p := range slices.Sorted(maps.Keys(paths)) {
		was, wasThere := before[p]
		is, isThere := after[p]
		switch {
		case !wasThere:
			lines = append(lines, "the real "+p+" was created")
		case !isThere:
			lines = append(lines, "the real "+p+" was removed")
		case was != is:
			lines = append(lines, "the real "+p+" was modified")
		}
	}
	return lines
}
