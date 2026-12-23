package accounts

import (
	"errors"

	"github.com/leeovery/switchboard/internal/config"
)

// A hand-edited config with a repeated label still loads, but nothing that
// writes it makes one.
var (
	ErrNoLabel    = errors.New("a label is required: every account has one")
	ErrLabelTaken = errors.New("another account has that label already, ignoring case: give each its own")
)

// CheckNew writes nothing. Primary comes back as given: whether it's first in
// its pool is worked out as it's added.
func (r Registry) CheckNew(adding Adding) (Adding, error) {
	draft, err := config.Edit(r.ConfigPath, r.HomeDir)
	if err != nil {
		return Adding{}, err
	}
	checked, _, err := checkNew(draft, adding, checkedID)
	if err != nil {
		return Adding{}, err
	}
	if adding.NewPool != nil {
		checked.Account.Pool = adding.Account.Pool
	}
	return checked, nil
}

func checkNew(draft *config.Draft, adding Adding, id poolID) (Adding, string, error) {
	label, err := config.TakeLabel(adding.Account.Label)
	switch {
	case err != nil:
		return Adding{}, "", err
	case label == "":
		return Adding{}, "", ErrNoLabel
	case labelTaken(draft.Config(), "", label):
		return Adding{}, "", ErrLabelTaken
	}
	if adding.NewPool != nil {
		if adding.Account.Pool, err = madeIn(draft, *adding.NewPool, id); err != nil {
			return Adding{}, "", err
		}
	}
	if adding.Account, err = inPool(draft.Config(), adding.Account); err != nil {
		return Adding{}, "", err
	}
	return adding, label, nil
}

func firstIn(cfg *config.Config, pool string) bool {
	return cfg != nil && len(cfg.Pools) > 0 && len(cfg.Accounts.InPool(pool)) == 0
}

func labelTaken(cfg *config.Config, id, label string) bool {
	return cfg != nil && cfg.Accounts.LabelTaken(id, label)
}
