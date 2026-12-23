package cli

import (
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/redact"
	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

func (a *app) sessionPage(ctx context.Context, out, errOut io.Writer, given, pooled string, asJSON bool) error {
	cfg, err := a.loadConfig()
	if err != nil {
		return err
	}
	readers, err := a.newStateReaders(ctx, cfg)
	if err != nil {
		return err
	}
	pool, err := a.sessionsPool(ctx, cfg, readers.dir, pooled)
	if err != nil {
		return err
	}
	running, unlisted := a.routedSessions(ctx, errOut, pool, "showing the session from the ledger alone, as not running")
	now := a.Now()
	read := views.ReadSessions(pool.sessions(readers), running, now, given)
	named := views.NamedAmong(given, read.Named(running))
	if named.Several != nil {
		return several(given, named.Several)
	}
	if err := a.runsElsewhere(ctx, pool.ID, running, unlisted, named.ID); err != nil {
		return err
	}
	if pooled == "" {
		if read, pool, err = a.sessionIn(ctx, cfg, readers, read, named.ID, now); err != nil {
			return err
		}
	}
	page, ok := views.SessionPageOf(named.ID, views.PageSources{
		Routed:   views.Routed(running, named.ID),
		Unlisted: unlisted,
		Read:     read,
		Prices:   pricing(cfg),
		Projects: a.projects(),
		Keep:     cfg.Ledger.Keep,
		Now:      now,
	})
	if !ok {
		return fmt.Errorf("no session %s in the ledger, or among the router's sessions%s", redact.Text(prose.Clean(given)), inNamed(pool.named))
	}
	page = page.Named(pool.names(a.standing(ctx, cfg), readers.removed))
	if asJSON {
		return writeJSON(out, pooledPage{SessionPage: page, Pool: pool.ID, PoolLabel: pool.Label})
	}
	if _, err := io.WriteString(out, pool.heading()); err != nil {
		return err
	}
	return writeSessionPage(out, page, now)
}

type pooledPage struct {
	views.SessionPage
	Pool      string `json:"pool,omitempty"`
	PoolLabel string `json:"pool_label,omitempty"`
}

func (a *app) sessionsPool(ctx context.Context, cfg *config.Config, dir, named string) (filedPool, error) {
	if named == "" {
		return filedPool{}, nil
	}
	pool, _, err := a.filedPool(ctx, cfg, dir, named)
	return pool, err
}

// A session running in another pool is refused, not shown as ended in this one.
func (a *app) runsElsewhere(ctx context.Context, pool string, running []status.Session, unlisted bool, id string) error {
	if pool == "" || unlisted || views.Routed(running, id) != nil {
		return nil
	}
	every, err := a.routerSessions(ctx, func(c *router.Client) ([]status.Session, error) { return c.SessionsInEveryPool(ctx) })
	if err != nil {
		logger.Debug("can't ask the router its sessions in every pool", "error", err)
		return nil
	}
	if views.Routed(every, id) == nil {
		return nil
	}
	return fmt.Errorf("%w %s in pool %s: it runs in another; name that one with --pool, or none", router.ErrUnknownSession, redact.Text(id), prose.Clean(pool))
}

func writeSessionPage(out io.Writer, p views.SessionPage, now time.Time) error {
	heading := "session " + status.ShortID(prose.Clean(p.Session))
	if p.Dir != "" {
		heading += "  " + prose.Clean(p.Dir)
	}
	doingNow := []string{p.Activity.Said(now)}
	if where := p.Where(now).Words().String(); where != "" {
		doingNow = append(doingNow, where)
	}
	if !p.Started.IsZero() {
		doingNow = append(doingNow, startedSaid(p, now))
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n%s\n%s\n", heading, strings.Join(doingNow, prose.Separator), goesOrKept(p, now))
	if len(p.Accounts) > 0 {
		b.WriteString("\n")
		if err := writeTable(&b, ranOnRows(p, now)); err != nil {
			return err
		}
	}
	t := p.Totals
	fmt.Fprintf(&b, "\n%s%s%s%s%s from cache%s%s at API prices\n", prose.Counted(t.Turns, "turn"), prose.Separator, prose.Counted(t.Requests, "request"), prose.Separator,
		prose.Percent(t.FromCache), prose.Separator, t.Cents())
	if len(p.Turns) > 0 {
		if err := writeTable(&b, turnRows(p, now)); err != nil {
			return err
		}
	}
	_, err := io.WriteString(out, b.String())
	return err
}

func startedSaid(p views.SessionPage, now time.Time) string {
	return "started " + p.StartedSaid(now) + " · " + p.RanSaid(now)
}

func goesOrKept(p views.SessionPage, now time.Time) string {
	if !p.Runs() {
		return views.KeptUntil(p.KeptUntil, now)
	}
	goes := make([]string, len(p.Goes))
	for i, g := range p.Goes {
		goes[i] = ledger.ShortModelID(g.Model) + " → " + g.Said()
	}
	return strings.Join(goes, "   ")
}

func ranOnRows(p views.SessionPage, now time.Time) [][]string {
	var rows [][]string
	for _, s := range p.Stays(now) {
		rows = append(rows, []string{s.AccountName.Said(), s.Said, prose.Counted(s.Requests, "request"), s.PointsSaid(), s.Cents()})
	}
	return rows
}

var turnHeads = []string{"#", "started", "took", "requests", "tools", "read", "written", "out", "worth", "on"}

func turnRows(p views.SessionPage, now time.Time) [][]string {
	rows := [][]string{turnHeads}
	for _, t := range p.Turns {
		rows = append(rows, []string{strconv.Itoa(t.Turn), prose.Past(now, t.Started), turnTook(t, now), prose.Grouped(t.Requests), t.ToolsSaid(),
			prose.Tokens(t.Read), prose.Tokens(t.Written), prose.Tokens(t.Out), t.Cents(), accountsSaid(t.Names)})
	}
	return rows
}

func turnTook(t views.Turn, now time.Time) string {
	minutes, going := t.Took(now)
	if going {
		return minutes + prose.Ellipsis
	}
	return minutes
}

func accountsSaid(names []status.AccountName) string {
	said := make([]string, len(names))
	for i, n := range names {
		said[i] = n.Said()
	}
	return strings.Join(said, " → ")
}
