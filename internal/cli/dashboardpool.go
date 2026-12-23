package cli

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/dashboard/watch"
	"github.com/leeovery/switchboard/internal/events"
	"github.com/leeovery/switchboard/internal/filestate"
	"github.com/leeovery/switchboard/internal/idmove"
	"github.com/leeovery/switchboard/internal/launch"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

// shownPools holds no ledger: the dashboard's model alone does, so none it no
// longer reads is kept.
type shownPools struct {
	a      *app
	probe  bool
	dir    string
	events views.Events
	read   bool
	stamp  filestate.State
}

func (s shownPools) opened(ctx context.Context, cfg *config.Config, named, carried string) (watch.Pooled, error) {
	pooled, err := s.a.pooledConfig(ctx, cfg)
	switch {
	case err != nil && named != "":
		return watch.Pooled{}, err
	case err != nil:
		logger.Warn("can't tell which pool the dashboard shows, so it reads none of the router's files of events, nor the request ledger", "error", err)
		return watch.Pooled{
			Source: untoldSource{usageSource: s.a.source(ctx, cfg, s.probe), why: err}, Events: events.Empty{}, Read: views.NoPool(), Stamp: s.stamp,
			Placed: status.Placed(cfg.Pools, cfg.Accounts), Grounds: groundsOf(cfg, s.firstOf(cfg.Pools)),
		}, nil
	}
	shown, err := s.shown(ctx, cfg, pooled, namedOrCarried(pooled.Pools, named, carried))
	shown.Stamp = s.stamp
	return shown, err
}

func namedOrCarried(pools config.Pools, named, carried string) string {
	if named != "" || carried == "" {
		return named
	}
	if p, ok := pools.ByID(carried); ok {
		return p.ID
	}
	logger.Info("the pool the dashboard showed before it restarted is gone; opening on the one the verbs act on", "pool", carried)
	return ""
}

// untoldSource is the source while the pools can't be told: its reads fail, so
// no screen shows every pool's accounts together. Once the router names pools,
// Read fails with watch.ErrPoolsTold, and the pool shown is read again.
type untoldSource struct {
	usageSource
	why error
}

func (s untoldSource) Read(ctx context.Context, _ status.Read) (status.Document, router.Health, error) {
	if s.router == nil {
		return status.Document{}, router.Health{}, s.why
	}
	health, _, answered := s.answers(ctx)
	if _, told := launch.RoutedPools(health); answered && told {
		return status.Document{}, health, fmt.Errorf("%w: the router routes for them", watch.ErrPoolsTold)
	}
	return status.Document{}, health, s.why
}

func (s untoldSource) History(context.Context, string, time.Duration) (router.History, error) {
	return router.History{}, s.why
}

func (s untoldSource) Sessions(context.Context) ([]status.Session, error) {
	return nil, s.why
}

func (s untoldSource) Stream(context.Context) (<-chan router.StreamEvent, error) {
	return nil, s.why
}

func (s untoldSource) Pin(context.Context, []string, bool) error {
	return s.why
}

func (s untoldSource) Unpin(context.Context) error {
	return s.why
}

func (s untoldSource) PinSession(context.Context, string, string) error {
	return s.why
}

func (s untoldSource) UnpinSession(context.Context, string) error {
	return s.why
}

// turn stamps the config before reading it, so a change made while it's read is
// read again.
func (s shownPools) turn(ctx context.Context, from string, ask watch.PoolAsk) (watch.Pooled, error) {
	stamp := s.a.configStamp()
	cfg, err := s.a.loadConfig()
	if err != nil {
		return watch.Pooled{}, errors.Join(watch.ErrConfigUnread, err)
	}
	pooled, err := s.a.pooledConfig(ctx, cfg)
	if err != nil {
		return watch.Pooled{}, err
	}
	named, err := poolAsked(pooled.Pools, from, ask)
	if err != nil {
		return watch.Pooled{}, err
	}
	shown, err := s.shown(ctx, cfg, pooled, named)
	if err != nil {
		return watch.Pooled{}, err
	}
	shown.Stamp, shown.NewLedger = stamp, s.ledgerOn(shown.Grounds.Caps, pooled.Pools)
	if s.read {
		shown.Removed = removedIn(s.dir, cfg)
	}
	return shown, nil
}

// First is only compared: the ledger itself reads the first pool at each ask.
func groundsOf(cfg *config.Config, first string) ledger.Grounds {
	return ledger.Grounds{Caps: caps(cfg), First: first}
}

func (s shownPools) firstOf(pools config.Pools) string {
	if !s.read {
		return ""
	}
	return idmove.FirstOf(pools, idmove.FirstPoolID(s.dir))
}

func (s shownPools) ledgerOn(caps ledger.Caps, pools config.Pools) func() views.Ledger {
	if !s.read {
		return func() views.Ledger { return ledger.NewEmpty(s.a.Now, caps) }
	}
	return func() views.Ledger {
		return s.a.followerIn(s.dir, caps, idmove.FirstPool(s.dir, func() config.Pools { return pools }))
	}
}

// Asked for none again, poolAsked answers none, so the pool the verbs act on
// shows once there is one.
func poolAsked(pools config.Pools, from string, ask watch.PoolAsk) (string, error) {
	if ask == watch.SamePool && from == "" {
		return "", nil
	}
	pick := status.PoolAfter
	if ask == watch.SamePool {
		pick = status.PoolAgain
	}
	p, ok := pick(pools, from)
	if !ok {
		return "", errors.New("the config names no pools")
	}
	return p.ID, nil
}

func (a *app) configStamp() filestate.State {
	path, err := a.configFile()
	if err != nil {
		return filestate.State{}
	}
	return filestate.Of(path)
}

// A pool only the accounts record keeps is refused: it has no accounts, and the
// router gives no document for it.
func (s shownPools) shown(ctx context.Context, cfg, pooled *config.Config, named string) (watch.Pooled, error) {
	p, err := askedPool(pooled.Pools, named)
	if err != nil && named != "" {
		return watch.Pooled{}, poolFlagNeeded(err)
	}
	first := s.firstOf(pooled.Pools)
	shown := watch.Pooled{
		Pool:     status.PoolShown(pooled.Pools, pooled.Accounts, p.ID),
		Accounts: status.PoolAccounts(pooled.Pools, pooled.Accounts, p.ID),
		Moved:    status.MovedOf(pooled.Pools, pooled.Accounts, p.ID),
		Source:   s.a.source(ctx, cfg, s.probe).inPool(p.ID),
		Placed:   status.Placed(pooled.Pools, pooled.Accounts),
		Grounds:  groundsOf(cfg, first),
	}
	if err != nil {
		logger.Warn("can't tell which pool the dashboard shows, so it reads none of the router's files of events, nor the request ledger", "error", err)
		shown.Events, shown.Read = events.Empty{}, views.NoPool()
		return shown, nil
	}
	shown.Events, shown.PoolNamed, shown.Read = s.shownFiled(pooled, p.ID, first)
	return shown, nil
}

func (s shownPools) shownFiled(pooled *config.Config, id, first string) (views.Events, func(id string) string, views.PoolRead) {
	if !s.read {
		return events.Empty{}, nil, views.PoolRead{}
	}
	record := recordIn(s.dir)
	read := pooledRead(pooled, first, record, id)
	return read.Filed(s.events), poolsNamed(pooled.Pools, record), read
}
