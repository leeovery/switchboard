// Package setup decides each step of setting switchboard up, for setup/screen to run. Each
// step does only what isn't done already, so setup is safe to run again.
package setup

import (
	"context"
	"errors"
	"io/fs"
	"time"

	"github.com/leeovery/switchboard/internal/accounts"
	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/interrupts"
	"github.com/leeovery/switchboard/internal/logs"
	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/service"
	"github.com/leeovery/switchboard/internal/setuptoken"
	"github.com/leeovery/switchboard/internal/shell"
)

var logger = logs.For("setup")

var ErrNoTerminal = errors.New(`setup asks as it goes, so it needs a terminal: run it at one, or take each step with the command that does it alone:
  1. Accounts: switchboard accounts add <label>, with --primary for the one the browser and the Claude apps are signed into, and switchboard accounts token <id> for one without a usable token
  2. Priming, optionally: day = "HH:MM-HH:MM" in the config's [prime] table
  3. The service: switchboard service install, or switchboard service restart once it's installed
  4. The claude link: a link named claude to "$(command -v switchboard)" in switchboard's bin directory, ~/.local/share/switchboard/bin, or $XDG_DATA_HOME/switchboard/bin, and that directory first on PATH; setup alone writes switchboard's file for the shell, with its completions, and the line in the shell's startup file that reads it. The session hook: setup alone writes it
  5. The skill: setup alone writes it`)

var errNoAccount = errors.New("no account is configured, so setup stops here: run it again to add one, or switchboard accounts add <label>")

type Setup struct {
	Accounts accounts.Registry
	// A nil Root looks for none of a new pool's directories.
	Root        fs.FS
	LaunchAgent *service.Service
	Install     service.InstallOptions
	// Startable is checked before the service is installed, so a router that couldn't start never
	// replaces one that runs.
	Startable    func(start service.Start) error
	Path         string
	InstallPaths []string
	// Bin is switchboard's own directory for PATH, holding only the claude link.
	Bin, Home string
	Shells    shell.Files
	Login     LoginShell
	Getenv    func(string) string
	// A nil Interrupt is signal.NotifyContext for SIGINT.
	Interrupt              func(context.Context) (context.Context, context.CancelFunc)
	TokenMaker             TokenMaker
	Browser, PrivateWindow setuptoken.Opener
	// Hold holds interrupts while a token, which lasts a year, is saved: nil uses os/signal.
	// Saving, if set, is told of the first, on its own goroutine, possibly after MakeToken has
	// returned, so it must keep its output in order with the caller's.
	Hold   interrupts.Holder
	Saving func()
	// Settings is Claude Code's settings file, where the session hook goes.
	SkillFile, Settings string

	changed bool
	// A zero routerWait is launch.AskTimeout.
	routerWait time.Duration
}

func (s *Setup) Binary() (string, error) {
	return s.LaunchAgent.Binary(s.Install.Executable)
}

type run struct {
	*Setup
	switchboard string
	cfg         *config.Config
	tell        func(Said)
	// claudeCode is Claude Code's own claude.
	claudeCode string
	// led is where a repaired claude link led before.
	made LinkMade
	led  string
	// health is nil unless the service step saw its router answer.
	health *router.Health
	swap   service.Swap
}

func (s *Setup) wrote() {
	s.changed = true
}
