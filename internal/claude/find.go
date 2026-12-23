package claude

import (
	"cmp"
	"debug/buildinfo"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Passes over switchboard itself, the claude link or any other build, or
// starting it would find claude again forever. PATH comes first; the install
// paths stand in for a PATH as short as a LaunchAgent's.
func Find(pathList string, installPaths []string, executable func() (string, error)) (string, error) {
	return FindAfter("", pathList, installPaths, executable)
}

// after is for a switchboard started again in place of the claude it started, as
// by a wrapper named claude: it must look past that one. If after isn't among
// the places, as when the wrapper changes PATH, all are searched.
func FindAfter(after, pathList string, installPaths []string, executable func() (string, error)) (string, error) {
	self, err := describeSelf(executable)
	if err != nil {
		return "", fmt.Errorf("can't find claude: can't tell it from switchboard's own link: %w", err)
	}
	paths := candidates(pathList, installPaths)
	// What to blame if nothing is found.
	var passed string
	if i := slices.Index(paths, after); i >= 0 {
		paths, passed = paths[i+1:], after+", which leads back to switchboard"
	}
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil || !isProgram(info) {
			continue
		}
		switchboard := self.passedOver(path, info)
		if switchboard == "" {
			return path, nil
		}
		passed = cmp.Or(passed, switchboard)
	}
	what := "claude"
	if passed != "" {
		what += " past " + passed
	}
	return "", &NotFoundError{message: fmt.Sprintf("can't find %s: it isn't on PATH, nor at %s", what, strings.Join(installPaths, ", "))}
}

type NotFoundError struct {
	message string
}

func (e *NotFoundError) Error() string {
	return e.message
}

type thisSwitchboard struct {
	// Links followed.
	info os.FileInfo
	// "" if it can't be read.
	main string
}

func describeSelf(executable func() (string, error)) (thisSwitchboard, error) {
	path, err := executable()
	if err != nil {
		return thisSwitchboard{}, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return thisSwitchboard{}, err
	}
	return thisSwitchboard{info: info, main: mainPackage(path)}, nil
}

func (s thisSwitchboard) passedOver(path string, info os.FileInfo) string {
	switch {
	case os.SameFile(info, s.info):
		return "switchboard's own link"
	case s.main != "" && mainPackage(path) == s.main:
		return "another switchboard, at " + path
	}
	return ""
}

// "" for a program that isn't Go's, such as a script.
func mainPackage(path string) string {
	info, err := buildinfo.ReadFile(path)
	if err != nil {
		return ""
	}
	return info.Path
}

// Each path once, so FindAfter never comes to the one it passed again.
func candidates(pathList string, installPaths []string) []string {
	var paths []string
	for _, path := range slices.Concat(onPath(pathList), installPaths) {
		if !slices.Contains(paths, path) {
			paths = append(paths, path)
		}
	}
	return paths
}

func ThroughSwitchboard(pathList string, executable func() (string, error)) (bool, error) {
	self, err := describeSelf(executable)
	if err != nil {
		return false, err
	}
	for _, path := range onPath(pathList) {
		if info, err := os.Stat(path); err == nil && isProgram(info) {
			return self.passedOver(path, info) != "", nil
		}
	}
	return false, nil
}

func onPath(pathList string) []string {
	var paths []string
	for _, dir := range filepath.SplitList(pathList) {
		// A relative directory, "" included, means wherever switchboard was started;
		// exec.LookPath refuses those too.
		if filepath.IsAbs(dir) {
			paths = append(paths, filepath.Join(dir, Command))
		}
	}
	return paths
}

func isProgram(info os.FileInfo) bool {
	return info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0
}

func InstallPaths(home string) []string {
	paths := []string{
		filepath.Join(home, ".local", "bin", "claude"),
		"/opt/homebrew/bin/claude",
		"/usr/local/bin/claude",
		filepath.Join(home, ".claude", "local", "claude"),
	}
	// Without a home directory these would resolve against the working directory.
	return slices.DeleteFunc(paths, func(path string) bool { return !filepath.IsAbs(path) })
}
