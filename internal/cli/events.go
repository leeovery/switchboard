package cli

import (
	"context"
	"fmt"
	"io"
	"iter"
	"os"
	"os/signal"
	"slices"
	"time"

	"github.com/spf13/cobra"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/events"
	"github.com/leeovery/switchboard/internal/logs"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

type eventsOptions struct {
	since, pool string
	follow      bool
	form        formFlags
}

func newEventsCommand(a *app) *cobra.Command {
	var opts eventsOptions
	cmd := &cobra.Command{
		Use:   "events",
		Short: "List the router's events: sessions started and moved, limits, caps, pins and more",
		Long: `List the router's events, from the files it keeps them in: today's, unless
--since reaches further back, oldest first, each once, as it last stood, a line
each with when it happened, its session's id cut short, if it's of one, what
kind it is, the account it befell, and what happened. It reads the events'
files, so it needs no router.

--since starts at a day, as 2026-10-01, a time today, as 14:00, or how long
ago, as 3h or 2d. -f, --follow then prints a line each time the router files
one, a changed event again, whole, until interrupted.

It lists one pool's events: a session's start or move, a pace it was told, and
a pin, by the pool each was filed in, one from before pools the first pool's; what befell
an account, by the pool it's in now; and the router's own in every pool. ` + readingAPool + `
Without a config to read, it lists every event.

` + readingAKeptPool + `

On a terminal, events prints its lines as text. Anywhere else, as in a pipe or
an agent's shell, it prints each event as the router files it, with "schema": 1
put first, a JSON object a line, with its run and id, so a reader of a changed
one takes the last. --json prints the JSON, and --pretty the text, wherever
stdout is.`,
		Args: a.ledgerArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			if opts.follow {
				var stop context.CancelFunc
				ctx, stop = signal.NotifyContext(ctx, os.Interrupt)
				defer stop()
			}
			return a.events(ctx, cmd.OutOrStdout(), opts)
		},
	}
	cmd.Flags().StringVar(&opts.since, "since", "", "start at `WHEN`: "+sinceForms+" (default today's start)")
	cmd.Flags().BoolVarP(&opts.follow, "follow", "f", false, "go on printing events as they're filed, until interrupted")
	addPoolFlag(cmd, &opts.pool, "list the events of")
	opts.form.add(cmd)
	return cmd
}

func (a *app) events(ctx context.Context, out io.Writer, opts eventsOptions) error {
	dir, err := config.StateDir(a.Getenv, a.HomeDir)
	if err != nil {
		return err
	}
	if err := historyMoved(dir); err != nil {
		return err
	}
	pool, pooled, err := a.eventsPool(ctx, dir, opts.pool)
	if err != nil {
		return err
	}
	now := a.Now()
	from, err := sinceOr(opts.since, now, startOfDay(now, 0))
	if err != nil {
		return err
	}
	var follower *eventsFollower
	var today events.Tailed
	if opts.follow {
		follower, today = a.eventsFollowing(dir, dayfile.DateOf(now))
	}
	record := recordIn(dir)
	printer := a.eventsPrinter(out, opts.form, status.PoolLabels(pooled.Pools, record), poolsNamed(pooled.Pools, record), pool.heading(), pool.moved(pooled))
	held := a.eventsHeld(pool, dir, printer.readFrom(from), startOfDay(now, -1), today)
	if err := printer.list(held, from, now); err != nil || follower == nil {
		return err
	}
	return pool.followed(ctx, follower, logs.PollEvery(a.FollowEvery), printer.follow)
}

func (a *app) eventsPool(ctx context.Context, dir, named string) (filedPool, *config.Config, error) {
	cfg, err := a.loadConfig()
	switch moved := a.poolsMoved(); {
	case err != nil && !moved && named == "":
		logger.Debug("can't load the config, so every pool's events are listed", "error", err)
		return filedPool{}, &config.Config{}, nil
	case err != nil && !moved:
		return filedPool{}, nil, err
	case err != nil:
		logger.Debug("can't load the config, so the pools are the router's, else the accounts record's", "error", err)
		cfg = &config.Config{}
	}
	return a.filedPool(ctx, cfg, dir, named)
}

type eventsPrinter interface {
	// readFrom is when to read from to list from from on: earlier events can tell
	// what later ones mean.
	readFrom(from time.Time) time.Time
	list(held iter.Seq[events.Held], from, now time.Time) error
	follow(h events.Held) error
}

func (a *app) eventsPrinter(out io.Writer, f formFlags, label, named func(pool string) string, heading string, moved status.MovedAccounts) eventsPrinter {
	if a.printsJSON(f, out) {
		return eventsJSON{out: out, label: label}
	}
	telling := views.NewTelling(status.NameOfKey).NamingPools(named)
	return &eventsText{out: out, now: a.Now, telling: telling, names: a.accountNames().WithMoved(moved), heading: heading}
}

// eventsJSON prints each event as filed, so fields a later release added are
// kept.
type eventsJSON struct {
	out   io.Writer
	label func(pool string) string
}

func (eventsJSON) readFrom(from time.Time) time.Time {
	return from
}

func (p eventsJSON) list(held iter.Seq[events.Held], _, _ time.Time) error {
	for h := range held {
		if err := p.follow(h); err != nil {
			return err
		}
	}
	return nil
}

func (p eventsJSON) follow(h events.Held) error {
	data, err := h.Filed()
	if err != nil {
		return fmt.Errorf("print an event: %w", err)
	}
	var poolLabel string
	if h.Pool != "" {
		poolLabel = p.label(h.Pool)
	}
	return writeStoredInPool(p.out, data, poolLabel)
}

type eventsText struct {
	out     io.Writer
	now     func() time.Time
	telling *views.Telling
	names   status.Names
	heading string
	day     time.Time
	widths  []int
}

func (*eventsText) readFrom(from time.Time) time.Time {
	return views.EventsFrom(from)
}

func (p *eventsText) list(held iter.Seq[events.Held], from, now time.Time) error {
	if _, err := io.WriteString(p.out, p.heading); err != nil {
		return err
	}
	var rows []views.EventRow
	p.widths = []int{len(indent) + prose.DatedWidth()}
	read := slices.Collect(held)
	p.telling.Pairing(read)
	for _, h := range read {
		r := p.telling.Row(h, now).Named(p.names)
		if r.At.Before(from) {
			continue
		}
		rows = append(rows, r)
		p.widths = widths(p.widths, indented(eventRow(r, now)))
	}
	at := func(r views.EventRow) time.Time { return r.At }
	row := func(r views.EventRow) []string { return eventRow(r, now) }
	table, err := writeDays(p.out, slices.Values(rows), at, row, "events", from, now, p.widths)
	p.day = table.day
	return err
}

func (p *eventsText) follow(h events.Held) error {
	now := p.now()
	told := p.telling.Row(h, now).Named(p.names)
	row := indented(eventRow(told, now))
	if p.day.IsZero() || !prose.SameDay(now, p.day, told.At) {
		p.day = dayOf(now, told.At)
		if err := (dayTable{day: p.day}).writeHeading(p.out, now, false); err != nil {
			return err
		}
	}
	p.widths = widths(p.widths, row)
	return writeRow(p.out, row, p.widths)
}

func eventRow(r views.EventRow, now time.Time) []string {
	return []string{prose.Dated(now, r.At), status.ShortID(prose.Clean(r.Session)), r.Kind, r.Account.String(), r.What.String()}
}
