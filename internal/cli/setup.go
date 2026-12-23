package cli

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/leeovery/switchboard/internal/accounts"
	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/interrupts"
	"github.com/leeovery/switchboard/internal/launch"
	"github.com/leeovery/switchboard/internal/service"
	"github.com/leeovery/switchboard/internal/sessionhook"
	"github.com/leeovery/switchboard/internal/setup"
	"github.com/leeovery/switchboard/internal/setup/screen"
	"github.com/leeovery/switchboard/internal/shell"
	"github.com/leeovery/switchboard/internal/skill"
)

func newSetupCommand(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "setup",
		Short: "Walk through setting switchboard up, or what's left of it, full screen",
		Long: `Walk through setting switchboard up, full screen, a page a step: the
accounts, each one's token, made with claude setup-token, and which is the
primary; priming; the service; the claude link and the session hook; and the
skill. Each step says what's done already, and does only what isn't, so
setup is safe to run again.

enter moves on once a step is done. At Done, the last, enter opens the
dashboard, and q leaves without it; q at any step before leaves too, and
setup run again carries on. It needs a terminal: without one, it says which
command takes each step alone.`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return a.setup(cmd)
		},
	}
}

const carryOn = "run setup again to carry on"

const savedFirst = "interrupted once the token was saved, as it lasts a year on the account"

func (a *app) setup(cmd *cobra.Command) error {
	out := cmd.OutOrStdout()
	if !a.TerminalInput(cmd.InOrStdin()) || !a.Terminal(out) {
		return setup.ErrNoTerminal
	}
	s, err := a.newSetup(cmd.Root())
	if err != nil {
		return err
	}
	if _, err := s.Binary(); err != nil {
		return err
	}
	ctx := cmd.Context()
	// From the screen closing on a making in hand, interrupts are held until it's
	// printed: one would lose a token that lasts a year.
	kept := &interrupts.Kept{Holder: a.Hold}
	cfg := a.setupScreen(s)
	cfg.Holding = func() { kept.Keep(nil) }
	left, err := a.SetupScreen(ctx, cfg, out, a.Environ())
	if errors.Is(err, screen.ErrNotTerminal) {
		return setup.ErrNoTerminal
	}
	var caught bool
	if len(left.Unsaved) == 0 {
		caught = kept.Let()
	}
	printLines(out, dashboard.SetupPrinted(left.Summary, a.terminalWidth(out)))
	switch {
	case len(left.Unsaved) > 0:
		printLines(out, left.UnsavedPrinted())
		caught = kept.Let()
	case left.Interrupted:
		launch.Notice(cmd.ErrOrStderr(), savedFirst)
	}
	left.Interrupted = left.Interrupted || caught
	return a.leave(ctx, out, left, err)
}

func printLines(out io.Writer, lines []string) {
	for _, line := range lines {
		_, _ = fmt.Fprintln(out, line)
	}
}

func (a *app) leave(ctx context.Context, out io.Writer, left screen.Left, err error) error {
	failed := errors.Join(err, left.Err)
	switch {
	case left.Interrupted && failed != nil:
		return fmt.Errorf("%w: %w", accounts.ErrInterrupted, failed)
	case left.Interrupted:
		return accounts.ErrInterrupted
	case failed != nil:
		return failed
	case left.Ending == screen.Paused:
		_, _ = fmt.Fprintln(out, carryOn)
	case left.Ending == screen.ToDashboard:
		return a.dashboard(ctx, out, dashboardOptions{interval: defaultInterval})
	}
	return nil
}

func (a *app) setupScreen(s *setup.Setup) screen.Config {
	cfg := screen.Config{Steps: s, Now: a.Now, Size: screen.Size(a.environSize())}
	if !a.noColour() {
		t := a.themes()
		pair := t.library.Pair(t.kept().Choice)
		cfg.Pair = &pair
	}
	return cfg
}

// No Finishing for the service: setup's screen says itself that an interrupt
// waits.
func (a *app) newSetup(root *cobra.Command) (*setup.Setup, error) {
	s, err := a.tokenSetup()
	if err != nil {
		return nil, err
	}
	cfg, err := a.serviceConfig()
	if err != nil {
		return nil, err
	}
	if s.LaunchAgent, err = service.New(cfg); err != nil {
		return nil, err
	}
	exe, err := a.Executable()
	if err != nil {
		return nil, fmt.Errorf("find this switchboard binary: %w", err)
	}
	if s.SkillFile, err = skill.Path(a.Getenv, a.HomeDir); err != nil {
		return nil, err
	}
	if s.Settings, err = sessionhook.Path(a.Getenv, a.HomeDir); err != nil {
		return nil, err
	}
	if s.Shells, err = a.shellFiles(root); err != nil {
		return nil, err
	}
	s.Root = a.Root
	s.Install = service.InstallOptions{Executable: exe, Config: a.configPath}
	s.Startable = a.startableIn
	s.Path = a.Getenv("PATH")
	s.Bin = s.Shells.Bin
	s.Login = shell.Login{Environ: a.Environ(), Run: a.LoginShell}
	s.Getenv = a.Getenv
	return s, nil
}
