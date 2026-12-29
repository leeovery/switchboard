package cli

import (
	"context"
	"encoding/json"
	"io"

	"github.com/charmbracelet/x/term"
	"github.com/spf13/cobra"

	"github.com/leeovery/switchboard/internal/hooks"
	"github.com/leeovery/switchboard/internal/launch"
	"github.com/leeovery/switchboard/internal/views"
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
it right. As a turn starts and after a tool runs, it asks the router whether
the session is to ease off or has room for more, and tells Claude so at most
once an hour. On any other event it says nothing. It always succeeds.`,
		Args: noArgs,
		// In place of the root's, which opens the log: this runs at every tool call.
		PersistentPreRun: func(*cobra.Command, []string) {},
		Run: func(cmd *cobra.Command, _ []string) {
			a.hook(cmd)
		},
	})
	return hook
}

// hook never fails, so never holds the session up.
func (a *app) hook(cmd *cobra.Command) {
	input, err := a.hookInput(cmd.InOrStdin())
	started := launch.StartedBy(a.Getenv)
	if input.Event == hooks.UserPromptSubmit || input.Event == hooks.PostToolUse {
		if started && input.Agent == "" {
			a.tellPace(cmd.Context(), input, cmd.OutOrStdout())
		}
		return
	}
	a.startLog(cmd)
	if err != nil {
		logger.Warn("can't read the hook's input", "error", err)
	}
	notice := hooks.Notice(input, started)
	if notice == nil {
		return
	}
	if _, err := cmd.OutOrStdout().Write(notice); err != nil {
		logger.Warn("can't tell the session it isn't going through switchboard", "error", err)
	}
}

func (a *app) hookInput(in io.Reader) (hooks.Input, error) {
	if a.TerminalInput(in) {
		return hooks.Input{Event: hooks.SessionStart}, nil
	}
	return hooks.ReadInput(in)
}

// Claude reads the context, and the user isn't shown it.
type hookAnswer struct {
	Output struct {
		Event   string `json:"hookEventName"`
		Context string `json:"additionalContext"`
	} `json:"hookSpecificOutput"`
}

// tellPace logs no failure, as it runs at every tool call: the session hears
// nothing this time.
func (a *app) tellPace(ctx context.Context, in hooks.Input, out io.Writer) {
	client, err := a.routerClient()
	if err != nil {
		return
	}
	told, tell, err := client.PaceTold(ctx, in.Session)
	if err != nil || !tell {
		return
	}
	var answer hookAnswer
	answer.Output.Event, answer.Output.Context = in.Event, views.PaceLine(told, in.Session)
	_ = json.NewEncoder(out).Encode(answer)
}

func IsTerminalInput(in io.Reader) bool {
	f, ok := in.(term.File)
	return ok && term.IsTerminal(f.Fd())
}
