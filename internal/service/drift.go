package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
)

const environmentKey = "EnvironmentVariables"

var byteOrderMark = []byte("\xef\xbb\xbf")

var errNoPlutil = errors.New("it isn't XML, and there's no plutil to read it")

// Options reads back what the plist in place was installed with. With no plist it
// fails as fs.ErrNotExist.
func (s *Service) Options(ctx context.Context) (InstallOptions, error) {
	installed, err := s.readPlist(ctx)
	if err != nil {
		return InstallOptions{}, err
	}
	return s.optionsIn(installed)
}

func (s *Service) optionsIn(installed []entry) (InstallOptions, error) {
	program, _ := lookup(installed, "ProgramArguments")
	opts := optionsOf(program.strings())
	if opts.Executable == "" {
		return InstallOptions{}, fmt.Errorf("the service's plist, %s, names no program", s.Plist())
	}
	opts.environment = map[string]string{}
	variables, _ := lookup(installed, environmentKey)
	for _, v := range variables.entries() {
		value := v.value.Text
		if slices.Contains(madeAbsolute, v.key) || v.key == "HOME" {
			value = asLaunchdRuns(value)
		}
		opts.environment[v.key] = value
	}
	return opts, nil
}

// launchd runs the router in /, so a relative path in the plist is under /.
func asLaunchdRuns(path string) string {
	if path == "" {
		return path
	}
	return filepath.Join("/", path)
}

// Drift says how the plist in place differs from the one Install would write,
// naming keys and arguments but never values. The environment never counts, as it
// differs with the shell that installs.
func (s *Service) Drift(ctx context.Context, opts InstallOptions) ([]string, error) {
	installed, err := s.readPlist(ctx)
	if err != nil {
		return nil, err
	}
	a, err := s.describe(opts)
	if err != nil {
		return nil, err
	}
	data, err := a.plist()
	if err != nil {
		return nil, fmt.Errorf("describe the service: %w", err)
	}
	want, err := parsePlist(data)
	if err != nil {
		return nil, fmt.Errorf("read back the service's plist as written: %w", err)
	}
	return differences(withoutEnvironment(want), withoutEnvironment(installed), ""), nil
}

func withoutEnvironment(entries []entry) []entry {
	return slices.DeleteFunc(entries, func(e entry) bool { return e.key == environmentKey })
}

func (s *Service) readPlist(ctx context.Context) ([]entry, error) {
	data, err := os.ReadFile(s.Plist())
	if err != nil {
		return nil, fmt.Errorf("read the service's plist: %w", err)
	}
	return s.entriesOf(ctx, data)
}

func (s *Service) entriesOf(ctx context.Context, data []byte) ([]entry, error) {
	if !isXML(data) {
		var err error
		// Not wrapped: a missing plutil mustn't read as a missing plist.
		if data, err = s.asXML(ctx); err != nil {
			return nil, fmt.Errorf("read the service's plist, %s, through plutil: %v", s.Plist(), err)
		}
	}
	entries, err := parsePlist(data)
	if err != nil {
		return nil, fmt.Errorf("parse the service's plist, %s: %w", s.Plist(), err)
	}
	return entries, nil
}

func isXML(data []byte) bool {
	return bytes.HasPrefix(bytes.TrimLeft(bytes.TrimPrefix(data, byteOrderMark), " \t\r\n"), []byte("<"))
}

func (s *Service) asXML(ctx context.Context) ([]byte, error) {
	if s.cfg.Plutil == nil {
		return nil, errNoPlutil
	}
	ctx, cancel := context.WithTimeout(ctx, launchctlTimeout)
	defer cancel()
	out, err := s.cfg.Plutil(ctx, "-convert", "xml1", "-o", "-", s.Plist())
	if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return nil, fmt.Errorf("plutil didn't finish within %v", launchctlTimeout)
	}
	return out, err
}

// A plist written before the router's copy has no --from: the program it runs is
// the binary.
func optionsOf(program []string) InstallOptions {
	plain, flags, _ := arguments(program)
	var opts InstallOptions
	if from, ok := lookup(flags, fromFlag); ok {
		opts.Executable = from.Text
	} else if len(plain) > 0 {
		opts.Executable = plain[0]
	}
	if config, ok := lookup(flags, configFlag); ok {
		opts.Config = config.Text
	}
	if level, ok := lookup(flags, logLevelFlag); ok {
		opts.LogLevel = level.Text
	}
	return opts
}
