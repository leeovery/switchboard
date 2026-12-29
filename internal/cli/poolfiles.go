package cli

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/events"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/readings"
	"github.com/leeovery/switchboard/internal/redact"
	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/score"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

// Verbs read the recorded files through a filedPool, so none reads every pool's
// work together. poolfiles_guard_test.go holds it.

func (a *app) ledgerReader(dir string, cfg *config.Config, now func() time.Time) *ledger.Reader {
	return ledger.NewReader(dir, now, caps(cfg), logger, a.ledgerFirst(dir, func() config.Pools { return cfg.Pools }))
}

func (a *app) requestLines(p filedPool, dir string, cfg *config.Config, from time.Time) iter.Seq[ledger.Held] {
	return p.read.Lines(a.ledgerReader(dir, cfg, a.Now).Lines(from))
}

// The start is zero if the ledger can't say, and the days then count from the
// first it gives.
func (a *app) requestDays(p filedPool, dir string, cfg *config.Config, now time.Time) (views.LedgerDays, time.Time) {
	// The clock is pinned, so a run across midnight places every day against one
	// today.
	r := a.ledgerReader(dir, cfg, func() time.Time { return now })
	first, err := p.read.Start(r).FirstDay(now)
	began, _, err := ledger.Begins(first, err, now)
	if err != nil {
		logger.Debug("can't tell where the pool's work begins, so its days are counted from the first read", "error", err)
	}
	return p.read.Days(r), began
}

func (p filedPool) sessions(r stateReaders) views.Ledger {
	return p.read.Ledger(r.ledger)
}

// from is moved up to the pool's first request, so no use is spread over time
// before it, but never within the last hour.
func (a *app) paceSince(p filedPool, now status.Pace, dir string, cfg *config.Config, from, to time.Time) views.Paced {
	if _, began := a.requestDays(p, dir, cfg, to); from.Before(dayfile.DayStart(began.Local(), 1)) {
		first, ok := p.read.FirstRequest(a.ledgerReader(dir, cfg, a.Now).Lines(began))
		if ok && first.After(from) {
			from = score.Earlier(first, to.Add(-time.Hour))
		}
	}
	return p.read.PaceSince(now, views.PaceSpan{
		From: from, To: to, Lines: a.ledgerReader(dir, cfg, a.Now).Lines(from), Readings: readings.NewReader(dir, logger),
		Accounts: cfg.Accounts, Prices: ledger.Pricing,
	})
}

func (p filedPool) windows(dir string, accounts config.Accounts, from, now time.Time) views.Windows {
	return p.read.Windows(views.NewWindows(readings.NewReader(dir, logger), accounts, from, now))
}

func (a *app) eventsHeld(p filedPool, dir string, from, to time.Time, today events.Tailed) iter.Seq[events.Held] {
	return p.read.Events(events.NewReader(dir, a.Now, logger).HeldTailing(from, to, today))
}

func (a *app) eventsFollowing(dir, today string) (*eventsFollower, events.Tailed) {
	f := newEventsFollower(events.Files(ledger.Dir(dir), logger), today, a.Now)
	return f, f.listing()
}

func (p filedPool) followed(ctx context.Context, f *eventsFollower, every time.Duration, print func(events.Held) error) error {
	return f.run(ctx, every, func(h events.Held) error {
		if !p.read.ShowsHeld(h) {
			return nil
		}
		return print(h)
	})
}

func (a *app) sessionIn(ctx context.Context, cfg *config.Config, r stateReaders, read views.SessionsRead, id string, now time.Time) (views.SessionsRead, filedPool, error) {
	pooled, err := a.pooledConfig(ctx, cfg)
	if err != nil {
		return views.SessionsRead{}, filedPool{}, err
	}
	in, split := read.PoolNow(r.ledger, id, a.firstPool(r.dir, pooled.Pools))
	if !split {
		return read, a.onePool(pooled, r.dir, in), nil
	}
	pool, err := a.poolNow(pooled, r.dir, in)
	if err != nil {
		return views.SessionsRead{}, filedPool{}, err
	}
	return views.ReadSession(pool.sessions(r), now, id), pool, nil
}

func (a *app) linesIn(cfg *config.Config, dir string, held []ledger.Held) ([]ledger.Held, filedPool, error) {
	if len(held) == 0 {
		return held, filedPool{}, nil
	}
	pool, err := a.poolNow(cfg, dir, views.PoolNow(held, a.firstPool(dir, cfg.Pools)))
	if err != nil {
		return nil, filedPool{}, err
	}
	return pool.read.Held(held), pool, nil
}

// False for an account neither places, such as one an import brought: its lines
// then tell the pool.
func (a *app) accountIn(cfg *config.Config, dir, account string) (filedPool, bool, error) {
	in, placed := status.AccountPools(cfg.Accounts, recordIn(dir))(account)
	if !placed {
		return filedPool{}, false, nil
	}
	pool, err := a.poolTold(cfg, dir, in, "account "+redact.Text(prose.Clean(account))+" is in")
	return pool, true, err
}

func (a *app) poolNow(cfg *config.Config, dir, in string) (filedPool, error) {
	return a.poolTold(cfg, dir, in, "the newest request names")
}

// poolTold's error never asks for --pool, as none was given.
func (a *app) poolTold(cfg *config.Config, dir, in, told string) (filedPool, error) {
	pool, err := a.readPool(cfg, dir, in)
	if _, unknown := errors.AsType[router.PoolNeeded](err); unknown {
		return filedPool{}, fmt.Errorf("can't tell which pool to read: %s pool %q, which neither the config nor the accounts record keeps", told, redact.Text(in))
	}
	return pool, err
}

// A session of one pool's work reads alike in every pool's read, so a pool that
// can't be read only goes unnamed.
func (a *app) onePool(cfg *config.Config, dir, in string) filedPool {
	if in == "" {
		return filedPool{}
	}
	pool, err := a.readPool(cfg, dir, in)
	if err != nil {
		logger.Debug("can't read the pool a session's work is in, so its page names none", "error", err)
		return filedPool{}
	}
	return pool
}
