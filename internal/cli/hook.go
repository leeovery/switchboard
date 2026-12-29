package cli

import (
	"io"

	"github.com/charmbracelet/x/term"
	"github.com/spf13/cobra"

	"github.com/leeovery/switchboard/internal/hooks"
	"github.com/leeovery/switchboard/internal/launch"
)

func newHookCommand(a *app) *cobra.Command {
	hook := &cobra.Command{
		Use:    "hook",
		Short:  "The hooks other programs run, which setup installs",
		Hidden: true,
		// Runnable, so a mistyped subcommand is an error rather than help.
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
	}
	hook.AddCommand(&cobra.Command{
		Use:   "claude-code",
		Short: "Answer the hooks Claude Code runs",
		Long: `Run by Claude Code for each hook setup installs, it reads Claude Code's
input on stdin and goes by the event that names. As a session starts, it tells
one that didn't start through switchboard so, and that switchboard setup puts
it right. On any other event it says nothing. It always succeeds.`,
		Args: noArgs,
		Run: func(cmd *cobra.Command, _ []string) {
			a.hook(cmd.InOrStdin(), cmd.OutOrStdout())
		},
	})
	return hook
}

// hook never fails, so never holds the session up.
func (a *app) hook(in io.Reader, out io.Writer) {
	notice := hooks.Notice(a.hookInput(in), launch.StartedBy(a.Getenv))
	if notice == nil {
		return
	}
	if _, err := out.Write(notice); err != nil {
		logger.Warn("can't tell the session it isn't going through switchboard", "error", err)
	}
}

func (a *app) hookInput(in io.Reader) hooks.Input {
	if a.TerminalInput(in) {
		return hooks.Input{Event: hooks.SessionStart}
	}
	input, err := hooks.ReadInput(in)
	if err != nil {
		logger.Warn("can't read the hook's input", "error", err)
	}
	return input
}

func IsTerminalInput(in io.Reader) bool {
	f, ok := in.(term.File)
	return ok && term.IsTerminal(f.Fd())
}
