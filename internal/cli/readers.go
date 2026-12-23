package cli

import (
	"context"
	"fmt"
	"sync"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/dashboard/watch"
	"github.com/leeovery/switchboard/internal/events"
	"github.com/leeovery/switchboard/internal/filestate"
	"github.com/leeovery/switchboard/internal/identity"
	"github.com/leeovery/switchboard/internal/idmove"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/readings"
	"github.com/leeovery/switchboard/internal/redact"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

func caps(cfg *config.Config) ledger.Caps {
	return ledger.CapsOf(cfg.Accounts, claude.SharedWindows())
}

type stateReaders struct {
	ledger   views.Ledger
	readings views.Readings
	events   views.Events
	removed  status.RemovedAccounts
	dir      string
}

// The record is read once a run, so a later dir is ignored: a command reads one
// state directory.
func (a *app) notedFirst(dir string) string {
	a.notedOnce.Do(func() { a.noted = sync.OnceValue(func() string { return idmove.FirstPoolID(dir) }) })
	return a.noted()
}

func (a *app) firstPool(dir string, pools config.Pools) string {
	return idmove.FirstOf(pools, a.notedFirst(dir))
}

func (a *app) ledgerFirst(dir string, pools func() config.Pools) ledger.Option {
	return ledger.FirstPool(sync.OnceValue(func() string { return a.firstPool(dir, pools()) }))
}

func (a *app) newStateReaders(ctx context.Context, cfg *config.Config) (stateReaders, error) {
	return a.stateReadersKnowing(ctx, cfg, a.ledgerFirst)
}

func (a *app) stateReadersKnowing(ctx context.Context, cfg *config.Config, first func(dir string, pools func() config.Pools) ledger.Option) (stateReaders, error) {
	dir, err := config.StateDir(a.Getenv, a.HomeDir)
	if err != nil {
		return stateReaders{}, err
	}
	if err := historyMoved(dir); err != nil {
		return stateReaders{}, err
	}
	pools := sync.OnceValue(func() config.Pools { return a.standing(ctx, cfg).Pools })
	return stateReaders{
		ledger:   a.followerIn(dir, caps(cfg), first(dir, pools)),
		readings: readings.NewReader(dir, logger),
		events:   events.NewReader(dir, a.Now, logger),
		removed:  removedIn(dir, cfg),
		dir:      dir,
	}, nil
}

func (a *app) followerIn(dir string, caps ledger.Caps, first ledger.Option) *ledger.Follower {
	return ledger.NewFollower(dir, a.Now, caps, views.DigestVersion, logger, first)
}

func removedIn(dir string, cfg *config.Config) status.RemovedAccounts {
	record, err := identity.NewFile(dir).Read()
	if err != nil {
		logger.Warn("can't read the accounts record, so the accounts removed are named by their ids", "error", err)
		return nil
	}
	return status.RemovedOf(record, cfg.Accounts)
}

func recordIn(dir string) func() identity.Record {
	return sync.OnceValue(func() identity.Record {
		record, err := identity.NewFile(dir).Read()
		if err != nil {
			logger.Warn("can't read the accounts record, so the accounts and pools removed are known by their ids alone", "error", err)
		}
		return record
	})
}

func poolLabelsIn(dir string, cfg *config.Config) func(id string) string {
	return status.PoolLabels(cfg.Pools, recordIn(dir))
}

// The ledger here reads the first pool afresh at each ask, as a dashboard may
// stay open across the move to pools.
func (a *app) readers(ctx context.Context, wc *watch.Config, cfg *config.Config) (stateReaders, bool) {
	r, err := a.stateReadersKnowing(ctx, cfg, idmove.FirstPool)
	if err != nil {
		logger.Debug("can't find the ledger, the readings history or the router's events", "error", err)
		wc.Ledger, wc.Readings = ledger.NewEmpty(a.Now, caps(cfg)), readings.Empty{}
		return stateReaders{}, false
	}
	wc.Ledger, wc.Readings, wc.Removed = r.ledger, r.readings, r.removed
	return r, true
}

func (a *app) dashboardPools(ctx context.Context, wc *watch.Config, cfg *config.Config, probe bool, stamp filestate.State) shownPools {
	r, read := a.readers(ctx, wc, cfg)
	return shownPools{a: a, probe: probe, dir: r.dir, events: r.events, read: read, stamp: stamp}
}

// nil, naming none, where the recorded files hold one pool's work alone.
func poolsNamed(pools config.Pools, record func() identity.Record) func(id string) string {
	if !status.ManyPoolsFiled(pools, record) {
		return nil
	}
	return status.PoolLabels(pools, record)
}

func namesIn(dir string, cfg *config.Config) status.Names {
	return status.NamesOf(cfg.Accounts, removedIn(dir, cfg))
}

func (a *app) accountNames() status.Names {
	return a.accountNamesNoting(logger.Warn)
}

// status --session notes it at debug, as a statusline asks at every refresh.
func (a *app) accountNamesNoting(note func(msg string, args ...any)) status.Names {
	cfg, err := a.loadConfig()
	if err != nil {
		note("can't load the config, so each account is named by its id", "error", err)
		return status.Names{}
	}
	return a.namesOf(cfg)
}

func (a *app) namesOf(cfg *config.Config) status.Names {
	return status.NamesOf(cfg.Accounts, a.removedHere(cfg))
}

func (a *app) idGiven(given string) error {
	return notALabel(a.accountNames(), given)
}

func notALabel(names status.Names, given string) error {
	ids := names.Labelled(given)
	if len(ids) == 0 || names.Knows(given) {
		return nil
	}
	for i, id := range ids {
		ids[i] = prose.Clean(id)
	}
	return fmt.Errorf("%s is a label: give its id, %s", redact.Text(prose.Clean(given)), prose.ListOr(ids))
}

func (a *app) removedHere(cfg *config.Config) status.RemovedAccounts {
	dir, err := config.StateDir(a.Getenv, a.HomeDir)
	if err != nil {
		logger.Debug("can't find the state directory, so the accounts removed are named by their ids", "error", err)
		return nil
	}
	return removedIn(dir, cfg)
}
