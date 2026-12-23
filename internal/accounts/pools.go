package accounts

import (
	"errors"
	"fmt"
	"slices"
	"sync"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/identity"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/redact"
)

var (
	// The router writes the first pool as it starts; a pool added before that would
	// take every account in.
	ErrNoPools = errors.New("the config names no pools yet: the router writes them into it as it starts, and pools are added after: " +
		"start the router with switchboard service install where it isn't running; where it is, switchboard logs router says what holds it up; " +
		"then add the pool again")
	ErrNoPoolLabel = errors.New("a pool needs a label")
)

type PoolLabelTakenError struct {
	Label  string
	Holder config.Pool
}

func (e *PoolLabelTakenError) Error() string {
	return fmt.Sprintf("%s is %s's label already, ignoring case: give the pool its own", prose.Quoted(prose.Clean(e.Label)), poolSaid(e.Holder))
}

type UnfencedError struct {
	Unfenced config.Pool
}

func (e *UnfencedError) Error() string {
	return fmt.Sprintf("%s is unfenced already, and only one pool can be, as a session started outside every fence would have two pools to be in: "+
		"give this one its directories, or fence %s first with switchboard pool edit %s --dirs",
		poolSaid(e.Unfenced), prose.Clean(prose.LabelOr(e.Unfenced.Label, e.Unfenced.ID)), prose.Clean(e.Unfenced.ID))
}

type PoolNeededError struct {
	Pools config.Pools
}

func (e *PoolNeededError) Error() string {
	named := make([]string, len(e.Pools))
	for i, p := range e.Pools {
		named[i] = poolSaid(p)
	}
	return "every pool is fenced, so which the account goes in is yours to say: add it with switchboard accounts add <label> --pool <id>, naming " + prose.ListOr(named)
}

func inPool(cfg *config.Config, account config.NewAccount) (config.NewAccount, error) {
	var pools config.Pools
	if cfg != nil {
		pools = cfg.Pools
	}
	switch _, configured := pools.ByID(account.Pool); {
	case account.Pool != "" && !configured:
		return config.NewAccount{}, config.PoolNotConfigured(account.Pool)
	case account.Pool != "" || len(pools) == 0:
		return account, nil
	}
	p, ok := pools.Implicit()
	if !ok {
		return config.NewAccount{}, &PoolNeededError{Pools: pools}
	}
	account.Pool = p.ID
	return account, nil
}

func poolSaid(p config.Pool) string {
	return prose.Clean(prose.LabelOr(p.Label, p.ID)) + " (" + prose.Clean(p.ID) + ")"
}

type PoolChange struct {
	Label *string
	// None unfences it.
	Dirs *[]string
}

func (c PoolChange) Asks() bool {
	return c.Label != nil || c.Dirs != nil
}

type EditedPool struct {
	Was, Now config.Pool
	Pools    config.Pools
}

func (e EditedPool) Before() config.Pools {
	before := slices.Clone(e.Pools)
	if i := slices.IndexFunc(before, func(p config.Pool) bool { return config.SamePool(p.ID, e.Was.ID) }); i >= 0 {
		before[i] = e.Was
	}
	return before
}

func (e EditedPool) Changed() bool {
	return e.Was.Label != e.Now.Label || !slices.Equal(e.Was.WrittenDirs, e.Now.WrittenDirs)
}

func (r Registry) AddPool(label string, dirs []string) (AddedPool, error) {
	var added AddedPool
	err := r.Record.Change(func(record *identity.Record, _ func() error) error {
		draft, err := config.Edit(r.ConfigPath, r.HomeDir)
		if err != nil {
			return err
		}
		id, err := poolMade(draft, label, dirs, r.drawnFrom(*record))
		if err != nil {
			return err
		}
		if err := draft.Save(); err != nil {
			return err
		}
		added.Pools = draft.Config().Pools
		added.Pool, _ = added.Pools.ByID(id)
		return nil
	})
	if err != nil {
		return AddedPool{}, err
	}
	poolAdded(added.Pool)
	return added, nil
}

type AddedPool struct {
	Pool  config.Pool
	Pools config.Pools
}

func (a AddedPool) Before() config.Pools {
	return slices.DeleteFunc(slices.Clone(a.Pools), func(p config.Pool) bool { return config.SamePool(p.ID, a.Pool.ID) })
}

func poolAdded(added config.Pool) {
	logger.Info("added a pool", "pool", added.ID, "fenced", added.Fenced())
}

func poolTaken(pools config.Pools, id, label string, unfenced bool) error {
	if err := poolLabelTaken(pools, id, label); err != nil {
		return err
	}
	return unfencedTaken(pools, id, unfenced)
}

func poolLabelTaken(pools config.Pools, id, given string) error {
	if prose.Clean(given) == "" {
		return ErrNoPoolLabel
	}
	label, err := config.TakePoolLabel(id, given)
	if err != nil {
		return err
	}
	if holder, taken := pools.Labelled(id, label); taken {
		return &PoolLabelTakenError{Label: label, Holder: holder}
	}
	return nil
}

func unfencedTaken(pools config.Pools, id string, unfenced bool) error {
	if other, ok := pools.Unfenced(); ok && unfenced && other.ID != id {
		return &UnfencedError{Unfenced: other}
	}
	return nil
}

func (r Registry) EditPool(id string, change PoolChange) (EditedPool, error) {
	draft, err := config.Edit(r.ConfigPath, r.HomeDir)
	if err != nil {
		return EditedPool{}, err
	}
	was, err := configuredPool(draft.Config(), id)
	if err != nil {
		return EditedPool{}, err
	}
	pools, unfencing := draft.Config().Pools, change.Dirs != nil && len(*change.Dirs) == 0
	if change.Label != nil {
		if err := poolLabelTaken(pools, was.ID, *change.Label); err != nil {
			return EditedPool{}, err
		}
	}
	if err := unfencedTaken(pools, was.ID, unfencing); err != nil {
		return EditedPool{}, err
	}
	if err := change.apply(draft, was.ID); err != nil {
		return EditedPool{}, err
	}
	now, err := configuredPool(draft.Config(), was.ID)
	if err != nil {
		return EditedPool{}, err
	}
	edited := EditedPool{Was: was, Now: now, Pools: draft.Config().Pools}
	if !edited.Changed() {
		return edited, nil
	}
	if err := draft.Save(); err != nil {
		return EditedPool{}, err
	}
	logger.Info("edited a pool", "pool", was.ID, "fenced", now.Fenced())
	return edited, nil
}

func (c PoolChange) apply(draft *config.Draft, id string) error {
	if c.Label != nil {
		if err := draft.SetPoolLabel(id, *c.Label); err != nil {
			return err
		}
	}
	if c.Dirs != nil {
		return draft.SetPoolDirs(id, draft.FromHome(*c.Dirs))
	}
	return nil
}

func (r Registry) RemovePool(id string) (config.Pool, error) {
	draft, err := config.Edit(r.ConfigPath, r.HomeDir)
	if err != nil {
		return config.Pool{}, err
	}
	removed, err := configuredPool(draft.Config(), id)
	if err != nil {
		return config.Pool{}, err
	}
	if err := draft.RemovePool(removed.ID); err != nil {
		return config.Pool{}, err
	}
	if err := draft.Save(); err != nil {
		return config.Pool{}, err
	}
	logger.Info("removed a pool", "pool", removed.ID)
	return removed, nil
}

func configuredPool(cfg *config.Config, id string) (config.Pool, error) {
	if cfg == nil {
		return config.Pool{}, config.PoolNotConfigured(id)
	}
	if p, ok := cfg.Pools.ByID(id); ok {
		return p, nil
	}
	if p, ok := cfg.Pools.Labelled("", id); ok {
		return config.Pool{}, fmt.Errorf("%w: %s is a label: give its id, %s", config.PoolNotConfigured(id), redact.Text(prose.Clean(id)), prose.Clean(p.ID))
	}
	return config.Pool{}, config.PoolNotConfigured(id)
}

func (r Registry) SignedIn(cfg *config.Config) (config.Account, bool) {
	return cfg.SignedIn(r.notedFirst())
}

func (r Registry) FirstPool(cfg *config.Config) string {
	return cfg.Pools.First(r.notedFirst())
}

func (r Registry) notedFirst() string {
	record, err := r.Record.Read()
	if err != nil {
		if _, warned := unreadFirst.LoadOrStore(r.Record.Path(), true); !warned {
			logger.Warn("can't read the accounts record, so the config's first pool is taken for the one the browser and the Claude apps are signed in to", "error", err)
		}
	}
	first, _ := record.FirstPool()
	return first.ID
}

// Each is warned of once, not at every review and token.
var unreadFirst sync.Map
