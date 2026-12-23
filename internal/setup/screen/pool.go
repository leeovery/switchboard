package screen

import (
	"slices"

	"github.com/leeovery/switchboard/internal/accounts"
	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/setup"
)

type poolField struct {
	pools   []setup.PoolChoice
	made    *accounts.NewPool
	missing []string
	chosen  int
}

// poolOf is nil in a config without pools.
func poolOf(review *setup.Review, id string) *poolField {
	if review == nil || len(review.Pools) == 0 {
		return nil
	}
	f := &poolField{pools: review.PoolChoices()}
	f.chosen = max(slices.IndexFunc(f.pools, func(p setup.PoolChoice) bool { return config.SamePool(p.ID, id) }), 0)
	return f
}

func (f poolField) choices() []setup.PoolChoice {
	if f.made == nil {
		return f.pools
	}
	return append(slices.Clone(f.pools), setup.PoolChoice{Label: f.made.Label, Dirs: f.made.Dirs, Held: true, Missing: f.missing})
}

func (f poolField) options() []string {
	var options []string
	for _, p := range f.choices() {
		options = append(options, p.Label)
	}
	return append(options, setup.NewPoolOption)
}

func (f poolField) choice() (setup.PoolChoice, bool) {
	choices := f.choices()
	if f.chosen >= len(choices) {
		return setup.PoolChoice{}, false
	}
	return choices[f.chosen], true
}

func (f poolField) moved(by int) poolField {
	f.chosen = min(max(f.chosen+by, 0), len(f.options())-1)
	return f
}

func (f poolField) holding(pool accounts.NewPool, missing []string) poolField {
	f.made, f.missing, f.chosen = &pool, missing, len(f.pools)
	return f
}

func (f poolField) usedBy() string {
	if p, ok := f.choice(); ok {
		return p.UsedBy(len(f.choices()))
	}
	return setup.NewPoolHint
}

func (f poolField) drawn(hint string) *dashboard.SetupPool {
	p, chosen := f.choice()
	return &dashboard.SetupPool{Options: f.options(), Chosen: f.chosen, Hint: hint, Warning: p.Warning(), New: !chosen}
}

// placed is "" and nil on new pool.
func (f poolField) placed() (string, *accounts.NewPool) {
	p, ok := f.choice()
	switch {
	case !ok:
		return "", nil
	case p.Held:
		return "", f.made
	}
	return p.ID, nil
}
