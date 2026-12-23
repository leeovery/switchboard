package export

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/leeovery/switchboard/internal/identity"
	"github.com/leeovery/switchboard/internal/ledger"
)

var (
	ErrUnread     = errors.New("its export.json doesn't read")
	ErrNoManifest = errors.New("it holds an export without its export.json, as an export cut short or a sync not done leaves one: import it again once it's exported whole")
)

// Folders returns dir if it's a Mac's folder, else those in it, by name. passed is
// told of each that looks like an export but can't be taken.
func Folders(dir string, passed func(folder string, why error)) ([]string, error) {
	switch is, err := macsFolder(dir, passed); {
	case err != nil:
		return nil, err
	case is:
		return []string{dir}, nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("can't import from %s: %w", dir, err)
	}
	var folders []string
	for _, e := range entries {
		folder := filepath.Join(dir, e.Name())
		is, err := macsFolder(folder, passed)
		if err != nil {
			return nil, err
		}
		if is {
			folders = append(folders, folder)
		}
	}
	if len(folders) == 0 {
		return nil, fmt.Errorf("there's nothing to import in %s: it holds no Mac's folder, one with the export.json export writes", dir)
	}
	return folders, nil
}

func macsFolder(folder string, passed func(folder string, why error)) (bool, error) {
	m, err := ReadManifest(folder)
	switch {
	case err != nil:
		if why := whyPassed(folder); why != nil {
			passed(folder, why)
		}
		return false, nil
	case m.Version > Version:
		return false, fmt.Errorf("can't import from %s: a newer switchboard exported it, its export.json of version %d, and this one reads version %d: upgrade switchboard to import it", folder, m.Version, Version)
	}
	return true, nil
}

func whyPassed(folder string) error {
	if _, err := os.Stat(filepath.Join(folder, manifestFile)); err == nil {
		return ErrUnread
	}
	if holdsExport(folder) {
		return ErrNoManifest
	}
	return nil
}

// A config.toml alone doesn't count, as a folder of anything else may hold one.
func holdsExport(folder string) bool {
	paths, err := stagedFiles(folder)
	return err == nil && slices.ContainsFunc(paths, func(path string) bool {
		_, err := os.Lstat(path)
		return err == nil && path != ConfigFile(folder) && filepath.Base(path) != manifestFile
	})
}

// Stage copies each folder into importDir as 1, 2, …, in the order given. A
// failure removes it all, so a copy as big as the export never stays on a disk it
// may have filled.
func Stage(importDir string, folders []string) error {
	if err := os.RemoveAll(importDir); err != nil {
		return fmt.Errorf("remove what an import cut short left in %s: %w", importDir, err)
	}
	for i, folder := range folders {
		if err := stageFolder(folder, filepath.Join(importDir, strconv.Itoa(i+1))); err != nil {
			staged := fmt.Errorf("stage %s to import: %w", folder, err)
			if err := os.RemoveAll(importDir); err != nil {
				return errors.Join(staged, fmt.Errorf("remove what was staged in %s: %w", importDir, err))
			}
			return staged
		}
	}
	return nil
}

func stageFolder(folder, dst string) error {
	if err := makeAll(dst); err != nil {
		return err
	}
	paths, err := stagedFiles(folder)
	if err != nil {
		return err
	}
	for _, path := range paths {
		rel, err := filepath.Rel(folder, path)
		if err != nil {
			return err
		}
		if _, err := copyFile(path, filepath.Join(dst, rel), makeAll); err != nil {
			return err
		}
	}
	return nil
}

// Some may not be there, which copyFile passes over.
func stagedFiles(folder string) ([]string, error) {
	var paths []string
	for _, files := range linesIn(folder, slog.New(slog.DiscardHandler)) {
		dates, err := files.Compressed()
		if err != nil {
			return nil, fmt.Errorf("read the %s: %w", files.Name, err)
		}
		for _, date := range dates {
			paths = append(paths, files.CompressedPath(date))
		}
	}
	dir := ledger.Dir(folder)
	dates, err := ledger.SummaryDates(dir)
	if err != nil {
		return nil, fmt.Errorf("read the request ledger's summaries: %w", err)
	}
	for _, date := range dates {
		paths = append(paths, ledger.SummaryFile(dir, date))
	}
	return append(paths, identity.NewFile(folder).Path(), ConfigFile(folder), filepath.Join(folder, manifestFile)), nil
}
