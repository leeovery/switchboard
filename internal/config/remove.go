package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// Reads the export folder whatever else in the file is wrong.
func ExportFolderOf(path string, homeDir func() (string, error)) (string, error) {
	var only struct {
		Export fileExport `toml:"export"`
	}
	if err := decodeOnly(path, &only); err != nil {
		return "", err
	}
	export, err := parseExport(only.Export.Dir)
	if err != nil {
		return "", invalid(path, err)
	}
	return export.Folder(homeDir)
}

// File and Themes are "" if they're in Dir.
type Places struct {
	Dir, File, Themes string
}

func PlacesOf(getenv func(string) string, homeDir func() (string, error), file string) (Places, error) {
	dir, err := Dir(getenv, homeDir)
	if err != nil {
		return Places{}, err
	}
	themes, err := ThemesDir(getenv, homeDir)
	if err != nil {
		return Places{}, err
	}
	places := Places{Dir: dir}
	if !holds(dir, file) {
		places.File = file
	}
	if !holds(dir, themes) {
		places.Themes = themes
	}
	return places, nil
}

type Removal int

const (
	NotThere Removal = iota
	Removed
	// KeptFor: removed but for the folder kept and the way to it.
	KeptFor
	// The directory is the folder kept, left whole.
	Kept
)

// keep is matched by what each path is, not by its name. A dir that's a link is
// removed alone, never what it leads to.
func RemoveAll(dir, keep string) (Removal, error) {
	info, err := os.Lstat(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return NotThere, nil
	case err != nil:
		return NotThere, fmt.Errorf("look at %s: %w", dir, err)
	case info.Mode()&fs.ModeSymlink == 0 && sameFile(dir, keep):
		return Kept, nil
	case info.Mode()&fs.ModeSymlink == 0 && holds(dir, keep):
		kept, err := removeAllBut(dir, keep)
		if kept || err != nil || !missing(keep) {
			return KeptFor, err
		}
	}
	if err := os.RemoveAll(dir); err != nil {
		return Removed, fmt.Errorf("remove %s: %w", dir, err)
	}
	return Removed, nil
}

func RemoveFile(path string) (Removal, error) {
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return NotThere, nil
	case err != nil:
		return NotThere, fmt.Errorf("look at %s: %w", path, err)
	case info.IsDir():
		return NotThere, fmt.Errorf("%s is a directory, not a config file, so it's left alone", path)
	}
	if err := os.Remove(path); err != nil {
		return NotThere, fmt.Errorf("remove %s: %w", path, err)
	}
	return Removed, nil
}

func removeAllBut(dir, keep string) (bool, error) {
	if sameFile(dir, keep) {
		return true, nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false, fmt.Errorf("read %s: %w", dir, err)
	}
	kept := false
	var errs []error
	for _, e := range entries {
		path := filepath.Join(dir, e.Name())
		if e.IsDir() && holds(path, keep) {
			in, err := removeAllBut(path, keep)
			kept = kept || in
			errs = append(errs, err)
			continue
		}
		if err := os.RemoveAll(path); err != nil {
			errs = append(errs, fmt.Errorf("remove %s: %w", path, err))
		}
	}
	return kept, errors.Join(errs...)
}

// Compares files too, so a path through a link, or in another case on macOS, is
// found. "" is in nothing.
func holds(dir, path string) bool {
	if path == "" {
		return false
	}
	if rel, err := filepath.Rel(dir, path); err == nil && filepath.IsLocal(rel) {
		return true
	}
	at, err := os.Stat(dir)
	if err != nil {
		return false
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		resolved = filepath.Clean(path)
	}
	for p := resolved; ; p = filepath.Dir(p) {
		if info, err := os.Stat(p); err == nil && os.SameFile(at, info) {
			return true
		}
		if filepath.Dir(p) == p {
			return false
		}
	}
}

func missing(path string) bool {
	_, err := os.Stat(path)
	return errors.Is(err, fs.ErrNotExist)
}

func sameFile(a, b string) bool {
	ai, err := os.Stat(a)
	if err != nil {
		return false
	}
	bi, err := os.Stat(b)
	return err == nil && os.SameFile(ai, bi)
}
