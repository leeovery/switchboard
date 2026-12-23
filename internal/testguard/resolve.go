package testguard

import (
	"path/filepath"
	"strings"
)

// resolve follows path's symlinks as far as it exists. The rest isn't cleaned
// first: a ".." after a link leaves where the link leads.
func resolve(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	dir, name := filepath.Split(path)
	parent := strings.TrimSuffix(dir, string(filepath.Separator))
	if parent == "" {
		return path
	}
	return filepath.Join(resolve(parent), name)
}

func within(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && filepath.IsLocal(rel)
}
