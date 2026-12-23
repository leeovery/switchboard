package accounts

import (
	"errors"
	"fmt"
	"slices"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/identity"
)

// Written in the same edit that adds or moves the account, so a failed add
// leaves no pool: an empty fenced pool would stop every session started in its
// directories.
type NewPool struct {
	Label string
	Dirs  []string
}

// NewPool is nil for a configured pool: Account.Pool, or "" for the one
// accounts add picks without --pool.
type Adding struct {
	Account config.NewAccount
	NewPool *NewPool
}

type NewPoolError struct {
	Err error
}

func (e *NewPoolError) Error() string {
	return "the new pool: " + e.Err.Error()
}

func (e *NewPoolError) Unwrap() error {
	return e.Err
}

func (r Registry) CheckNewPool(pool NewPool) (config.Pool, error) {
	draft, err := config.Edit(r.ConfigPath, r.HomeDir)
	if err != nil {
		return config.Pool{}, err
	}
	id, err := madeIn(draft, pool, checkedID)
	if err != nil {
		return config.Pool{}, err
	}
	checked, _ := draft.Config().Pools.ByID(id)
	return checked, nil
}

type poolID func(configured []string) (string, error)

// Called under the record's lock.
func (r Registry) drawnFrom(record identity.Record) poolID {
	return func(configured []string) (string, error) {
		return record.NewPoolID(r.random(), configured)
	}
}

// "" is apart from every id.
func (id poolID) apartFrom(other string) poolID {
	return func(configured []string) (string, error) {
		return id(append(configured, other))
	}
}

// Written nowhere, so a check draws nothing.
func checkedID(configured []string) (string, error) {
	for n := range 1000 {
		id := fmt.Sprintf("z%03d", n)
		if !slices.ContainsFunc(configured, func(c string) bool { return config.SamePool(c, id) }) {
			return id, nil
		}
	}
	return "", fmt.Errorf("check the new pool: every id it could be checked under is configured")
}

func madeIn(draft *config.Draft, pool NewPool, id poolID) (string, error) {
	added, err := poolMade(draft, pool.Label, pool.Dirs, id)
	if err != nil && !errors.Is(err, ErrNoPools) {
		return "", &NewPoolError{Err: err}
	}
	return added, err
}

func poolMade(draft *config.Draft, label string, dirs []string, id poolID) (string, error) {
	cfg := draft.Config()
	if cfg == nil || len(cfg.Pools) == 0 {
		return "", ErrNoPools
	}
	if err := poolTaken(cfg.Pools, "", label, len(dirs) == 0); err != nil {
		return "", err
	}
	made, err := id(slices.Concat(cfg.Accounts.IDs(), cfg.Pools.IDs()))
	if err != nil {
		return "", err
	}
	return made, draft.AddPool(config.NewPool{ID: made, Label: label, Dirs: draft.FromHome(dirs)})
}
