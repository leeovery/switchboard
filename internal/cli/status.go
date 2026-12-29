package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/status"
)

func newStatusCommand(a *app) *cobra.Command {
	var (
		form    formFlags
		probe   bool
		refresh bool
		session string
		pool    string
	)
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show every account's usage and when it resets",
		Long: `Show every account's usage and when it resets: the router's, while it runs,
with the sessions it has routed in the last hour, its pin, the limits it has
seen and its health; else read by probing each account, as --probe does
whether the router runs or not. The last line says which, but for a restart
the router has due, which the line under it says, with how to have it now.
When the claude a shell runs from PATH isn't switchboard, so the sessions it
starts don't go through the router, the first line says so. Where the config
can't be read, as when an upgrade's rules refuse it and the router's restart
into the new version is held, status shows the router's document while the
router answers, then fails, saying why the config can't be read.

It shows one pool's accounts. ` + readingAPool + ` Where there's more
than one pool, the text names the one shown first.

On a terminal, status prints this as text. Anywhere else, as in a pipe or an
agent's shell, it prints the status document as JSON, for an agent or a
script to read. --json prints the JSON, and --pretty the text, wherever
stdout is.

With --refresh, the router first reads every account it may, as usage
--refresh has it do, and waits for those reads, ten seconds at most, so once
a limit is reset by hand, the router sees it. Without the router, or with
--probe, every account is probed anyway, so --refresh changes nothing.

With --session, print the label of the account the router sends a Claude Code
session's requests to, the one its last-used model went to, as a statusline
asks, on a terminal or off one; or with --json, the session's every model and
why it went where it did, each account by its id. The session is found in
whatever pool it's in, or with --pool, in that pool alone. A session resumed
in another pool runs in both, and reads as the pool --pool names, else as the
one it was routed in last, so a statusline in a config with pools passes
--pool "$SWITCHBOARD_POOL". It needs the router running: start it with
switchboard service install (or switchboard serve).

` + namingASession,
		Args: func(cmd *cobra.Command, args []string) error {
			switch {
			case cmd.Flags().Changed("session") && session == "":
				return errors.New("--session takes the id of a session")
			case session != "" && probe:
				return errors.New("--session asks the router, so it takes no --probe")
			case session != "" && refresh:
				return errors.New("--session asks after one session, not the accounts, so it takes no --refresh")
			}
			return noArgs(cmd, args)
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			out := cmd.OutOrStdout()
			if session != "" {
				return a.sessionStatus(cmd.Context(), out, session, pool, form.json)
			}
			doc, unread, err := a.statusDocument(cmd.Context(), probe, readOnce(refresh), pool)
			if err != nil {
				return err
			}
			if a.printsJSON(form, out) {
				err = writeJSON(out, a.toPrint(doc))
			} else {
				m := a.withOthers(cmd.Context(), doc).At(a.Now(), claude.Policy())
				_, err = io.WriteString(out, a.unrouted()+a.momentHeading(cmd.Context(), m)+m.Text(a.running(cmd.Context(), m)...))
			}
			return cmp.Or(err, unread)
		},
	}
	form.addWithJSON(cmd, "print the status document as JSON, as off a terminal; with --session, the session's every model and why it went where it did")
	cmd.Flags().BoolVar(&probe, "probe", false, "probe every account, even while the router runs")
	cmd.Flags().BoolVarP(&refresh, "refresh", "r", false, "have the router read every account it may first, as usage --refresh does")
	cmd.Flags().StringVar(&session, "session", "", "print the account the router sends session `ID`'s requests to")
	addPoolFlag(cmd, &pool, "show")
	return cmd
}

func (a *app) momentHeading(ctx context.Context, m status.Moment) string {
	return poolHeading(poolNamed(a.poolsStanding(ctx), m.PoolLabel, m.PoolID))
}

func (a *app) unrouted() string {
	through, err := claude.ThroughSwitchboard(a.Getenv("PATH"), a.Executable)
	if err != nil {
		logger.Debug("can't tell whether claude on PATH is switchboard", "error", err)
		return ""
	}
	if through {
		return ""
	}
	return "claude on PATH isn't switchboard, so the sessions it starts don't go through the router: run switchboard setup\n\n"
}

func (a *app) running(ctx context.Context, m status.Moment) []status.Session {
	if !m.Routed {
		return nil
	}
	sessions, err := a.routerSessions(ctx, func(c *router.Client) ([]status.Session, error) { return c.InPool(m.PoolID).Sessions(ctx) })
	if err != nil {
		logger.Warn("can't list the router's sessions", "error", err)
		return nil
	}
	return sessions
}

// Only JSON asked in a pool checks for a router from before pools: a statusline
// asks at every refresh, and shouldn't pay for a health check.
func (a *app) sessionStatus(ctx context.Context, out io.Writer, given, pool string, asJSON bool) error {
	client, err := a.routerClient()
	if err != nil {
		return err
	}
	if pool != "" && asJSON && a.routerBeforePools(ctx) {
		return expected{status.ErrBeforePools}
	}
	names := a.accountNamesNoting(logger.Debug)
	session, err := a.session(ctx, client, names, given, pool)
	if err != nil {
		return poolFlagNeeded(sessionError(err))
	}
	if asJSON {
		return writeJSON(out, session)
	}
	_, err = fmt.Fprintln(out, names.Named(session.AccountID()).Said())
	return err
}

func (a *app) session(ctx context.Context, client *router.Client, names status.Names, given, pool string) (status.Session, error) {
	id, answered, err := a.lookUpSession(ctx, client, names, given, pool)
	if err != nil {
		return status.Session{}, err
	}
	if answered != nil {
		return *answered, nil
	}
	return client.InPool(pool).Session(ctx, id)
}

func (a *app) withOthers(ctx context.Context, doc status.Document) status.Document {
	cfg, err := a.loadConfig()
	if err != nil {
		return doc
	}
	pooled := a.standing(ctx, cfg)
	return doc.WithRemoved(a.removedHere(cfg)).WithMovedOf(pooled.Pools, pooled.Accounts)
}

func sessionError(err error) error {
	err = fromRouter(err)
	if errors.Is(err, errRouterDown) || errors.Is(err, router.ErrUnknownSession) {
		return expected{err}
	}
	return err
}
