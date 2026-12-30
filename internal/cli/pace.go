package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/redact"
	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

var (
	errRouterBeforePace = errors.New("the router can't say the pool's pace, as it started before switchboard could: restart it with switchboard service restart")
	errPaceSpan         = errors.New("--since must reach back over an hour, as the pace is measured over an hour at least: leave it out for the last hour's")
)

type paceOptions struct {
	session, since, pool string
	form                 formFlags
}

func newPaceCommand(a *app) *cobra.Command {
	var opts paceOptions
	cmd := &cobra.Command{
		Use:   "pace [--session <id>] [--since <when>] [--pool <id>] [--json | --pretty]",
		Short: "Show how fast the pool is used, against the most it can take",
		Long: `Show how fast the sessions use the pool's shared week, against the most it can
take and last to every reset ahead, in percent of an account an hour: of the
largest, where their plans differ. Then every session that used anything in
the last hour, the biggest first, with what it's asked to come to while the
pool is more than 5% over what it can take, or 10% under. A pool that was over,
but whose last 20 minutes no longer are, is slowing, and asks nothing. Only a
long-running session is asked, one that has used 0.2% of an account in each of
the last two hours. Too fast, the biggest of them are asked to ease first, by
a quarter at most, and one that others use more than isn't asked. With room,
each is asked to go up by the same proportion. It asks the router, so it needs
it running.

With tell off in the config's [pace], or tell_pace off in the pool's table, no
session is told, and pace says so under the same figures.

--session shows one session alone, by its id or as much of it as is unique
among those that used anything in the last two hours, then its main
conversation and each of its subagents, by the id Claude Code gives it.

--since shows who used what over longer than the last hour, from the ledger's
files: from a day, as 2026-10-01, a time today, as 14:00, or how long ago, as
3h or 2d. It's still an hour's use, on average. It asks nothing of a session,
as that goes by the last hour alone.

It shows one pool's sessions. ` + readingAPool + ` A session
given is found in whatever pool it's in, or with --pool, in that pool alone.

On a terminal, pace prints this as text. Anywhere else, as in a pipe or an
agent's shell, it prints it as JSON, for an agent or a script to read. --json
prints the JSON, and --pretty the text, wherever stdout is.`,
		Args: a.ledgerArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return a.pace(cmd.Context(), cmd.OutOrStdout(), opts)
		},
	}
	cmd.Flags().StringVar(&opts.session, "session", "", "show session `ID` alone, with its subagents")
	cmd.Flags().StringVar(&opts.since, "since", "", "show who used what since `WHEN`: "+sinceForms+" (default the last hour)")
	addPoolFlag(cmd, &opts.pool, "show the pace of")
	opts.form.add(cmd)
	return cmd
}

func (a *app) pace(ctx context.Context, out io.Writer, opts paceOptions) error {
	now := a.Now()
	paces, err := a.paces(ctx, opts, now)
	if err != nil {
		return err
	}
	shown := views.PoolPaceOf(paces[0])
	if opts.session != "" {
		if shown, err = sessionPaced(opts, paces); err != nil {
			return err
		}
	}
	if a.printsJSON(opts.form, out) {
		return writeJSON(out, shown)
	}
	heading := prose.PoolLed(poolNamed(a.poolsStanding(ctx), shown.PoolLabel, shown.Pool), shown.Span(now))
	return writePace(out, heading, shown, now)
}

// paces is the one pool's asked for, or every pool's, for a session to be found
// in.
func (a *app) paces(ctx context.Context, opts paceOptions, now time.Time) ([]views.Paced, error) {
	from, err := sinceOr(opts.since, now, now)
	if err != nil {
		return nil, err
	}
	if opts.since != "" && now.Sub(from) <= time.Hour {
		return nil, errPaceSpan
	}
	read, err := a.routersPaces(ctx, opts)
	if err != nil {
		return nil, err
	}
	paces := make([]views.Paced, len(read))
	for i, p := range read {
		paces[i] = views.LastHour(p)
		if opts.since == "" {
			continue
		}
		if paces[i], err = a.pacedSince(ctx, p, from, now); err != nil {
			return nil, err
		}
	}
	return paces, nil
}

// It's never empty.
func (a *app) routersPaces(ctx context.Context, opts paceOptions) ([]status.Pace, error) {
	client, err := a.routerClient()
	if err != nil {
		return nil, err
	}
	var paces []status.Pace
	if opts.session != "" && opts.pool == "" {
		paces, err = client.PaceInEveryPool(ctx)
	} else {
		paces = make([]status.Pace, 1)
		paces[0], err = client.InPool(opts.pool).Pace(ctx)
	}
	if errors.Is(err, router.ErrNoPace) {
		return nil, errRouterBeforePace
	}
	return paces, poolFlagNeeded(fromRouter(err))
}

func (a *app) pacedSince(ctx context.Context, p status.Pace, from, now time.Time) (views.Paced, error) {
	cfg, dir, err := a.ledgerState()
	if err != nil {
		return views.Paced{}, err
	}
	pool, cfg, err := a.filedPool(ctx, cfg, dir, p.PoolID)
	if err != nil {
		return views.Paced{}, err
	}
	return a.paceSince(pool, p, dir, cfg, from, now), nil
}

func sessionPaced(opts paceOptions, paces []views.Paced) (views.PoolPace, error) {
	shown, named, found := views.PaceNamed(opts.session, paces)
	switch {
	case named.Several != nil:
		return views.PoolPace{}, several(opts.session, named.Several)
	case !found:
		return views.PoolPace{}, fmt.Errorf("no session %s used anything %s", redact.Text(prose.Clean(opts.session)), opts.noneUsed())
	}
	return shown, nil
}

func (o paceOptions) noneUsed() string {
	if o.since != "" {
		return "since then: an earlier --since reaches further back"
	}
	return "lately: switchboard pace lists those that did, and --since reaches further back"
}

func writePace(out io.Writer, heading string, p views.PoolPace, now time.Time) error {
	var b strings.Builder
	b.WriteString(heading + "\n\n")
	for _, f := range p.Facts(now) {
		b.WriteString(strings.TrimRight(fmt.Sprintf("%-*s%s", views.PaceLabelCells, f.Label, f.Says), " ") + "\n")
	}
	if why := p.Why(); len(why) > 0 {
		b.WriteString("\n" + strings.Join(why, "\n") + "\n")
	}
	if rows := p.Rows(); len(rows) > 0 {
		b.WriteString("\n")
		if err := writeTable(&b, rows); err != nil {
			return err
		}
	}
	_, err := io.WriteString(out, b.String())
	return err
}
