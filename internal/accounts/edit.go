package accounts

import (
	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/identity"
)

// A nil field, or Primary false, leaves what it sets as it is.
type Change struct {
	Label *string
	// "" leaves it unknown.
	Plan    *string
	Primary bool
	// 0 for none.
	Reserve *float64
	Pool    *string
	// In place of Pool; the account is its first, so its primary.
	NewPool *NewPool
}

func (c Change) Asks() bool {
	return c.Label != nil || c.Plan != nil || c.Primary || c.Reserve != nil || c.Pool != nil || c.NewPool != nil
}

type Edited struct {
	Was, Now                 config.Account
	WasLabelled, NowLabelled bool
	// "" if the edit didn't make this one the primary.
	FormerPrimary string
	// Set even if it was the primary already, only as the first with none marked.
	Marked bool
	// Set where the account, moved in before the pool's primary, would have taken
	// its place as the first with none marked.
	KeptPrimary string
	Left        Left
	// "" if the edit didn't rewrite an old plan name.
	Unaliased string
	Before    *config.Config
}

func (e Edited) Changed() bool {
	return e.Was != e.Now || e.Marked || e.Unaliased != ""
}

func (r Registry) Configured(id string) error {
	draft, err := config.Edit(r.ConfigPath, r.HomeDir)
	if err != nil {
		return err
	}
	_, err = configured(draft.Config(), id)
	return err
}

// A new pool is made under the record's lock.
func (r Registry) Edit(id string, change Change) (Edited, error) {
	if change.NewPool == nil {
		return r.edit(id, change, nil)
	}
	var edited Edited
	err := r.Record.Change(func(record *identity.Record, _ func() error) error {
		var err error
		edited, err = r.edit(id, change, r.drawnFrom(*record))
		return err
	})
	return edited, err
}

func (r Registry) edit(id string, change Change, poolID poolID) (Edited, error) {
	draft, err := config.Edit(r.ConfigPath, r.HomeDir)
	if err != nil {
		return Edited{}, err
	}
	before := draft.Config()
	was, err := configured(before, id)
	if err != nil {
		return Edited{}, err
	}
	if change.Label != nil && *change.Label == "" {
		return Edited{}, ErrNoLabel
	}
	if change.NewPool != nil {
		made, err := madeIn(draft, *change.NewPool, poolID)
		if err != nil {
			return Edited{}, err
		}
		change.Pool = &made
	}
	wasLabelled, wasMarked, wasAlias := draft.Labelled(id), draft.MarksPrimaryOf(id), draft.PlanAlias(id)
	kept, err := change.apply(draft, was)
	if err != nil {
		return Edited{}, err
	}
	now, err := configured(draft.Config(), id)
	if err != nil {
		return Edited{}, err
	}
	if change.Label != nil && labelTaken(draft.Config(), id, now.Label) {
		return Edited{}, ErrLabelTaken
	}
	edited := Edited{
		Was: was, Now: now,
		WasLabelled: wasLabelled, NowLabelled: draft.Labelled(id),
		Marked:      !wasMarked && draft.MarksPrimaryOf(id),
		KeptPrimary: kept,
		Before:      before,
	}
	if draft.PlanAlias(id) != wasAlias {
		edited.Unaliased = wasAlias
	}
	if !edited.Changed() {
		return edited, nil
	}
	if now.Primary && (!was.Primary || !config.SamePool(was.Pool, now.Pool)) {
		edited.FormerPrimary = primaryOf(before, now.Pool)
	}
	if !config.SamePool(was.Pool, now.Pool) {
		edited.Left = leftBy(before, draft.Config(), id)
	}
	if err := draft.Save(); err != nil {
		return Edited{}, err
	}
	if change.NewPool != nil {
		made, _ := draft.Config().Pools.ByID(now.Pool)
		poolAdded(made)
	}
	logger.Info("edited an account", "account", id, "primary", now.Primary, "plan", now.Plan, "reserve", now.Reserve)
	return edited, nil
}

func primaryOf(cfg *config.Config, pool string) string {
	if len(cfg.Pools) == 0 {
		return cfg.Accounts.Primary().ID
	}
	primary, _ := cfg.Accounts.PrimaryOf(pool)
	return primary.ID
}

func (c Change) apply(draft *config.Draft, was config.Account) (kept string, err error) {
	if c.Label != nil {
		if err := draft.SetLabel(was.ID, *c.Label); err != nil {
			return "", err
		}
	}
	if c.Plan != nil {
		if err := draft.SetPlan(was.ID, *c.Plan); err != nil {
			return "", err
		}
	}
	if c.Pool != nil {
		if kept, err = c.move(draft, was.ID); err != nil {
			return "", err
		}
	}
	if c.Primary {
		if err := draft.SetPrimary(was.ID); err != nil {
			return "", err
		}
	}
	if c.Reserve != nil {
		return kept, draft.SetReserve(was.ID, *c.Reserve)
	}
	return kept, nil
}

func (c Change) move(draft *config.Draft, id string) (string, error) {
	first := firstIn(draft.Config(), *c.Pool)
	primary, _ := draft.Config().Accounts.PrimaryOf(*c.Pool)
	if err := draft.SetPool(id, *c.Pool); err != nil {
		return "", err
	}
	switch {
	case first:
		return "", draft.SetPrimary(id)
	case c.Primary:
		return "", nil
	}
	if now, _ := draft.Config().Accounts.PrimaryOf(*c.Pool); now.ID == primary.ID {
		return "", nil
	}
	return primary.ID, draft.SetPrimary(primary.ID)
}

func configured(cfg *config.Config, id string) (config.Account, error) {
	if cfg != nil {
		for _, a := range cfg.Accounts {
			if a.ID == id {
				return a, nil
			}
		}
	}
	return config.Account{}, config.NotConfigured(id)
}
