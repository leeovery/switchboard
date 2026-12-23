package router

import (
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/identity"
)

// accountsRecord keeps the accounts record in step with the config, so an
// account added or removed on another Mac that shares the config is known here
// too. It does nothing while the move to made ids is owed: the config's ids and
// the record's differ till then.
type accountsRecord struct {
	record identity.File
	owed   func() bool
	now    func() time.Time
	// "" if the router has no config file.
	path         string
	homeDir      func() (string, error)
	started      config.Accounts
	startedPools config.Pools
	// mu guards seen and seenPools, as an import reads them. seen is nil before
	// the first look.
	mu        sync.Mutex
	seen      config.Accounts
	seenPools config.Pools
	// Only upkeep uses these, so they need no lock. nil until the record is
	// first kept in step.
	kept      config.Accounts
	keptPools config.Pools
}

// It returns nil without a state directory, and a nil one does nothing.
func newAccountsRecord(cfg Config, started accounts, owed func() bool) *accountsRecord {
	if cfg.StateDir == "" {
		return nil
	}
	return &accountsRecord{record: identity.NewFile(cfg.StateDir), owed: owed, now: cfg.Now, path: cfg.ConfigFile.path, homeDir: cfg.HomeDir, started: started.configured(), startedPools: cfg.Pools}
}

// A failure is logged once. It's tried again only when the configured accounts
// or pools change, or the router restarts.
func (a *accountsRecord) look(seen config.Accounts, seenPools config.Pools) {
	if a == nil || a.owed() || !a.saw(seen, seenPools) {
		return
	}
	var kept identity.Kept
	var configured config.Accounts
	var pools config.Pools
	err := a.record.Change(func(r *identity.Record, _ func() error) error {
		configured, pools = a.followed()
		kept = r.KeepUp(identity.Followed{Accounts: configured, AccountLabel: a.labelOf, Pools: pools, PoolLabel: a.poolLabelOf}, a.now().UTC())
		return nil
	})
	if err != nil {
		logger.Warn("can't keep the accounts record in step with the config", "error", err)
		return
	}
	if len(kept.Unhealed) > 0 {
		logger.Warn("the config names accounts by the ids they had before switchboard made ids; the accounts record is kept in step once the router restarts, giving them their new ids", "accounts", strings.Join(kept.Unhealed, ","))
		return
	}
	a.kept = configured
	if pools != nil {
		a.keptPools = pools
	}
	logKept(kept)
}

func (a *accountsRecord) saw(seen config.Accounts, pools config.Pools) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.seen != nil && slices.Equal(seen, a.seen) && identicalPools(pools, a.seenPools) {
		return false
	}
	// Never nil: nil would keep the record again at every look.
	a.seen, a.seenPools = append(config.Accounts{}, seen...), slices.Clone(pools)
	return true
}

// look calls it under the record's lock. accounts add and remove save the
// config under that lock, so what's read here is never a moment old. The
// accounts and pools are always one config's, as the record keeps which pool
// each account is in.
func (a *accountsRecord) followed() (config.Accounts, config.Pools) {
	if a.path != "" {
		if cfg, err := config.Load(a.path, a.homeDir); err == nil {
			return cfg.Accounts, cfg.Pools
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.seen) == 0 {
		return a.started, a.startedPools
	}
	return a.seen, a.seenPools
}

func (a *accountsRecord) labelOf(id string) string {
	for _, as := range []config.Accounts{a.kept, a.started} {
		if c, ok := as.ByID(id); ok {
			return c.Label
		}
	}
	return ""
}

func (a *accountsRecord) poolLabelOf(id string) string {
	for _, ps := range []config.Pools{a.keptPools, a.startedPools} {
		if p, ok := ps.ByID(id); ok {
			return p.Label
		}
	}
	return ""
}

func logKept(kept identity.Kept) {
	for _, id := range kept.Added {
		logger.Info("account configured here added to the accounts record", "account", id)
	}
	for _, id := range kept.Removed {
		logger.Info("account no longer configured marked removed in the accounts record", "account", id)
	}
	for _, id := range kept.Returned {
		logger.Info("account configured again; the accounts record has it so", "account", id)
	}
	for _, id := range kept.Clashed {
		logger.Warn("account configured under an id the accounts record holds for another, or that switchboard doesn't make; left out of the record", "account", id)
	}
	for _, id := range kept.Pools.Added {
		logger.Info("pool configured here added to the accounts record", "pool", id)
	}
	for _, id := range kept.Pools.Removed {
		logger.Info("pool no longer configured marked removed in the accounts record", "pool", id)
	}
	for _, id := range kept.Pools.Returned {
		logger.Info("pool configured again; the accounts record has it so", "pool", id)
	}
	for _, id := range kept.Pools.Clashed {
		logger.Warn("pool configured under an id the accounts record holds for an account, or that switchboard doesn't make; left out of the record", "pool", id)
	}
}
