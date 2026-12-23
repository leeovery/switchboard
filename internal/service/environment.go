package service

import (
	"cmp"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/skill"
	"github.com/leeovery/switchboard/internal/tokens"
)

var errNoRouterAt = errors.New("the service keeps its state in another directory, and there's no asking the router there")

// For returns the service as the router installed with opts sees it.
func (s *Service) For(opts InstallOptions) (*Service, error) {
	if opts.environment == nil {
		return s, nil
	}
	return s.seenIn(opts.environment)
}

// Planned returns the service and opts as Install, given opts, would write them.
// A service For has seen already is left as it is.
func (s *Service) Planned(ctx context.Context, opts InstallOptions) (*Service, InstallOptions, error) {
	switch {
	case opts.environment == nil:
		environment, unread, err := s.installing(ctx)
		if err != nil {
			return nil, InstallOptions{}, err
		}
		opts.environment, opts.unread = environment, unread
	case s.base != nil:
		return s, opts, nil
	}
	seen, err := s.seenIn(opts.environment)
	return seen, opts, err
}

// A carried variable env doesn't set is unset, not inherited, as launchd's router
// won't have it. The router at the asker's state directory is asked too, for when
// it alone answers.
func (s *Service) seenIn(env map[string]string) (*Service, error) {
	root := s.root()
	cfg := root.cfg
	cfg.Getenv = func(name string) string {
		if value, ok := env[name]; ok {
			return value
		}
		if slices.Contains(carried, name) {
			return ""
		}
		return root.cfg.Getenv(name)
	}
	home, set := env["HOME"]
	seen := &Service{cfg: cfg, home: home, emptyHome: set && home == "", base: root}
	dir, err := config.StateDir(cfg.Getenv, seen.homeDir)
	if err != nil {
		return nil, err
	}
	if dir != root.cfg.StateDir {
		if cfg.RouterAt == nil {
			return nil, errNoRouterAt
		}
		seen.cfg.StateDir, seen.cfg.Router, seen.also = dir, cfg.RouterAt(dir), []Router{root.cfg.Router}
	}
	return seen, nil
}

// i is as answering gives it: past 0, the router at the asker's state directory.
func (s *Service) seenAt(i int) *Service {
	if i <= 0 {
		return s
	}
	root := s.root()
	seen := *s
	seen.cfg.StateDir, seen.cfg.Router, seen.also = root.cfg.StateDir, root.cfg.Router, nil
	return &seen
}

// Unplaced is the service when its plist can't be read back: the router that
// answers isn't taken for launchd's.
func (s *Service) Unplaced() *Service {
	unplaced := *s
	unplaced.unplaced = true
	return &unplaced
}

// Found is the service as the router answering now sees it, and whether that
// router is at the asker's state directory instead of the plist's.
func (s *Service) Found(ctx context.Context) (*Service, bool) {
	_, i, _ := s.answering(ctx)
	return s.seenAt(i), i > 0
}

func (s *Service) root() *Service {
	if s.base != nil {
		return s.base
	}
	return s
}

func (s *Service) ConfigFile(opts InstallOptions) (string, error) {
	if file, err := absolute(opts.Config); err != nil || file != "" {
		return file, err
	}
	file, err := config.Path(s.cfg.Getenv, s.homeDir)
	if err != nil {
		return "", err
	}
	return absolute(file)
}

type Places struct {
	// Tokens is the token files' directory. ClaudeDir is "" if none is found.
	Tokens, ConfigFile, ClaudeDir string
}

// A Claude Code config directory under an empty HOME is none: the router serves
// all the same, but keeps no skill up to date.
func (s *Service) Places(opts InstallOptions) (Places, error) {
	file, err := s.ConfigFile(opts)
	if err != nil {
		return Places{}, err
	}
	claude, err := skill.ConfigDir(s.cfg.Getenv, s.homeDir)
	switch {
	case errors.Is(err, errEmptyHome):
		return Places{Tokens: tokens.NewStore(s.cfg.StateDir, s.cfg.UID).Dir(), ConfigFile: file}, nil
	case err != nil:
		return Places{}, err
	}
	if claude, err = absolute(claude); err != nil {
		return Places{}, err
	}
	return Places{Tokens: tokens.NewStore(s.cfg.StateDir, s.cfg.UID).Dir(), ConfigFile: file, ClaudeDir: claude}, nil
}

// Apart names what p has that q finds elsewhere.
func (p Places) Apart(q Places) []string {
	var apart []string
	for _, place := range []struct{ name, a, b string }{
		{"state directory", p.Tokens, q.Tokens},
		{"config file", p.ConfigFile, q.ConfigFile},
		{"Claude Code config directory", p.ClaudeDir, q.ClaudeDir},
	} {
		if place.a != "" && !SameFile(place.a, place.b) {
			apart = append(apart, place.name)
		}
	}
	return apart
}

func (p Places) SharesConfig(q Places) bool {
	return SameFile(p.ConfigFile, q.ConfigFile)
}

// Shared reports whether p and q have the same token files and config file.
func (p Places) Shared(q Places) bool {
	return SameFile(p.Tokens, q.Tokens) && p.SharesConfig(q)
}

// SameFile reports whether a and b lead to the same file, through links, whether
// or not it's there yet.
func SameFile(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if a == b {
		return true
	}
	aThere, aRest := nearest(a)
	bThere, bRest := nearest(b)
	if aRest != bRest {
		return false
	}
	ai, err := os.Stat(aThere)
	if err != nil {
		return false
	}
	bi, err := os.Stat(bThere)
	return err == nil && os.SameFile(ai, bi)
}

func nearest(path string) (there, rest string) {
	for {
		if _, err := os.Stat(path); err == nil {
			return path, rest
		}
		parent := filepath.Dir(path)
		if parent == path {
			return path, rest
		}
		rest = filepath.Join(filepath.Base(path), rest)
		path = parent
	}
}

// installing keeps what a plist in place sets beyond carried, such as an
// HTTPS_PROXY added by hand. Not HOME: launchd gives the router the user's, as
// this shell has.
func (s *Service) installing(ctx context.Context) (environment map[string]string, unread, err error) {
	environment = map[string]string{}
	installed, err := s.readPlist(ctx)
	switch {
	case err == nil:
		variables, _ := lookup(installed, environmentKey)
		for _, v := range variables.entries() {
			if !slices.Contains(carried, v.key) && v.key != "HOME" {
				environment[v.key] = v.value.Text
			}
		}
	case !errors.Is(err, fs.ErrNotExist):
		unread = err
	}
	here, err := carry(s.cfg.Getenv)
	if err != nil {
		return nil, nil, err
	}
	for _, v := range here {
		environment[v.Name] = v.Value
	}
	return environment, unread, nil
}

// LogLevel "" is the one the environment names.
type Start struct {
	StateDir, ConfigFile, LogLevel string
}

func (s *Service) StartsFrom(opts InstallOptions) (Start, error) {
	file, err := s.ConfigFile(opts)
	if err != nil {
		return Start{}, err
	}
	return Start{StateDir: s.cfg.StateDir, ConfigFile: file, LogLevel: opts.LogLevel}, nil
}

// launchd passes on a HOME the plist sets empty. The router still serves if none
// of its places needs a home.
var errEmptyHome = errors.New("the service's plist sets HOME empty, where the router finds no home directory")

func (s *Service) homeDir() (string, error) {
	if s.emptyHome {
		return "", errEmptyHome
	}
	return cmp.Or(s.home, s.cfg.Home), nil
}
