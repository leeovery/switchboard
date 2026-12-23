package shell

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/leeovery/switchboard/internal/atomicfile"
)

// Files are switchboard's own files for the shells, in Dir. Each puts Bin first on
// PATH and loads Completion's script.
type Files struct {
	Dir, Bin   string
	Completion func(Shell) ([]byte, error)
}

type State int

const (
	Current State = iota
	Created
	Updated
	Absent
	Removed
)

type File struct {
	Shell Shell
	Path  string
	State State
}

func (f Files) Write() ([]File, error) {
	if err := os.MkdirAll(f.Dir, 0o755); err != nil {
		return nil, fmt.Errorf("make switchboard's shell directory: %w", err)
	}
	return f.each(true)
}

// Refresh rewrites the files that differ. It never makes a shell's own file, as
// setup didn't write it or the user removed it, but adds any that go beside one.
func (f Files) Refresh() ([]File, error) {
	return f.each(false)
}

func (f Files) each(create bool) ([]File, error) {
	wanted, err := f.wanted()
	if err != nil {
		return nil, err
	}
	var files []File
	present := make(map[Shell]bool)
	for _, w := range wanted {
		own := w.Path == InitFile(f.Dir, w.Shell)
		file, err := bring(w.File, w.text, create || !own && present[w.Shell])
		if err != nil {
			return files, err
		}
		if own {
			present[w.Shell] = file.State != Absent
		}
		files = append(files, file)
	}
	return files, nil
}

type wanted struct {
	File
	text []byte
}

// A shell's own file comes before the one beside it, which each relies on.
func (f Files) wanted() ([]wanted, error) {
	var files []wanted
	for _, sh := range Shells {
		completion, err := f.Completion(sh)
		if err != nil {
			return nil, fmt.Errorf("make switchboard's completions for %s: %w", sh, err)
		}
		text, err := Init(sh, f.Dir, f.Bin, completion)
		if err != nil {
			return nil, err
		}
		files = append(files, wanted{File{Shell: sh, Path: InitFile(f.Dir, sh)}, text})
		if sh == Bash {
			files = append(files, wanted{File{Shell: sh, Path: CompletionFile(f.Dir)}, completion})
		}
	}
	return files, nil
}

func filesIn(dir string) []File {
	var files []File
	for _, sh := range Shells {
		files = append(files, File{Shell: sh, Path: InitFile(dir, sh)})
		if sh == Bash {
			files = append(files, File{Shell: sh, Path: CompletionFile(dir)})
		}
	}
	return files
}

func RemoveFiles(dir string) ([]File, error) {
	var files []File
	var errs []error
	for _, file := range filesIn(dir) {
		err := os.Remove(file.Path)
		switch {
		case err == nil:
			file.State = Removed
		case errors.Is(err, fs.ErrNotExist):
			file.State = Absent
		default:
			errs = append(errs, fmt.Errorf("remove switchboard's file %s: %w", file.Path, err))
			continue
		}
		files = append(files, file)
	}
	if _, err := atomicfile.RemoveIfEmpty(dir); err != nil {
		errs = append(errs, fmt.Errorf("remove switchboard's shell directory: %w", err))
	}
	return files, errors.Join(errs...)
}

func bring(file File, want []byte, create bool) (File, error) {
	have, err := os.ReadFile(file.Path)
	switch {
	case errors.Is(err, fs.ErrNotExist) && !create:
		file.State = Absent
		return file, nil
	case errors.Is(err, fs.ErrNotExist):
		file.State = Created
	case err == nil && bytes.Equal(have, want):
		file.State = Current
		return file, nil
	default:
		// One that can't be read is rewritten.
		file.State = Updated
	}
	if err := atomicfile.Write(file.Path, want, 0o644); err != nil {
		return file, fmt.Errorf("write switchboard's file %s: %w", file.Path, err)
	}
	return file, nil
}
