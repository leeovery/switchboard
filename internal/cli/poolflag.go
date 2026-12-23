package cli

import (
	"context"
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/identity"
	"github.com/leeovery/switchboard/internal/launch"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

const readingAPool = `--pool names the pool by its id, as switchboard pool lists them. Without it,
it's the only pool, where there's one, else the one fenced to no directory;
where every pool is fenced, it asks for --pool. The directory it's run in
never chooses.`

const readingAKeptPool = `--pool also takes a pool the config no longer has, removed, or another
Mac's from an import, by the id its history is kept under, naming it as
removed, or as not configured here, and reads its work as it was recorded,
never in another pool.`

func addPoolFlag(cmd *cobra.Command, pool *string, what string) {
	cmd.Flags().StringVar(pool, "pool", "", what+" pool `ID`, else the only one, else the unfenced one")
}

// askedPool is zero, whatever is named, in a config with no pools.
func askedPool(pools config.Pools, named string) (config.Pool, error) {
	if len(pools) == 0 {
		return config.Pool{}, nil
	}
	p, ok := pools.Asked(named)
	if !ok {
		return config.Pool{}, router.NeedPool(named, pools)
	}
	return p, nil
}

// pooledConfig fails if nothing names a pool, so no verb reads every pool's work
// together.
func (a *app) pooledConfig(ctx context.Context, cfg *config.Config) (*config.Config, error) {
	pooled, ok := launch.PoolsOf(cfg, a.poolsMoved(), func() router.Health { return a.routersHealth(ctx) }, a.keptPools)
	if !ok {
		return nil, errors.New("can't tell which pool to read: " + launch.NoPoolsNamed)
	}
	return pooled, nil
}

func (a *app) poolsStanding(ctx context.Context) config.Pools {
	cfg, err := a.loadConfig()
	if err != nil {
		logger.Debug("can't load the config, so no pool is counted", "error", err)
		return nil
	}
	return a.standing(ctx, cfg).Pools
}

func (a *app) standing(ctx context.Context, cfg *config.Config) *config.Config {
	pooled, err := a.pooledConfig(ctx, cfg)
	if err != nil {
		logger.Debug("can't tell the pools, so none is counted", "error", err)
		return cfg
	}
	return pooled
}

// The zero filedPool reads every pool's work.
type filedPool struct {
	config.Pool
	read views.PoolRead
	// "" with one pool or none, and in every pool's read.
	named string
	// The router routes nothing in a kept pool.
	kept bool
}

func (p filedPool) heading() string {
	return poolHeading(p.named)
}

func (p filedPool) moved(cfg *config.Config) status.MovedAccounts {
	return status.MovedOf(cfg.Pools, cfg.Accounts, p.ID)
}

func (p filedPool) names(cfg *config.Config, removed status.RemovedAccounts) status.Names {
	return status.NamesOf(cfg.Accounts, removed).WithMoved(p.moved(cfg))
}

func poolHeading(named string) string {
	if named == "" {
		return ""
	}
	return named + "\n\n"
}

func (a *app) filedPool(ctx context.Context, cfg *config.Config, dir, named string) (filedPool, *config.Config, error) {
	pooled, err := a.pooledConfig(ctx, cfg)
	if err != nil {
		return filedPool{}, nil, err
	}
	pool, err := a.readPool(pooled, dir, named)
	return pool, pooled, err
}

func (a *app) readPool(cfg *config.Config, dir, named string) (filedPool, error) {
	record := recordIn(dir)
	p, err := askedPool(cfg.Pools, named)
	switch {
	case err != nil && named != "":
		return a.keptPool(cfg, dir, record, named, err)
	case err != nil || p.ID == "":
		return filedPool{}, poolFlagNeeded(err)
	}
	return filedPool{Pool: p, read: a.poolRead(cfg, dir, record, p.ID), named: poolNamed(cfg.Pools, p.Label, p.ID)}, nil
}

func (a *app) keptPool(cfg *config.Config, dir string, record func() identity.Record, named string, err error) (filedPool, error) {
	kept, ok := status.KeptPoolOf(record(), cfg.Pools, named)
	if !ok {
		return filedPool{}, poolFlagNeeded(err)
	}
	pool := config.Pool{ID: kept.ID, Label: kept.Label}
	return filedPool{Pool: pool, read: a.poolRead(cfg, dir, record, kept.ID), named: kept.Said(), kept: true}, nil
}

func (a *app) poolRead(cfg *config.Config, dir string, record func() identity.Record, id string) views.PoolRead {
	return pooledRead(cfg, a.firstPool(dir, cfg.Pools), record, id)
}

func pooledRead(cfg *config.Config, first string, record func() identity.Record, id string) views.PoolRead {
	return views.PoolRead{ID: id, First: first, PoolOf: status.AccountPools(cfg.Accounts, record)}
}

func poolNamed(pools config.Pools, label, id string) string {
	if !status.NamesThePool(len(pools)) {
		return ""
	}
	return prose.Pool(prose.LabelOr(label, id))
}

func inPoolNamed(pools config.Pools, label, id string) string {
	return inNamed(poolNamed(pools, label, id))
}

func inNamed(named string) string {
	if named == "" {
		return ""
	}
	return " in " + named
}

func poolFlagNeeded(err error) error {
	if _, needs := errors.AsType[router.PoolNeeded](err); needs {
		return fmt.Errorf("%w, with --pool", err)
	}
	return err
}
