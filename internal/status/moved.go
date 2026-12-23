package status

import (
	"slices"
	"strings"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/prose"
)

// MovedAccount is in another pool than the one read. Its work recorded in the
// pool read stays that pool's.
type MovedAccount struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	Pool      string `json:"pool"`
	PoolLabel string `json:"pool_label"`
}

func (a MovedAccount) Said() string {
	return "now in " + prose.Clean(a.PoolLabel)
}

func (a MovedAccount) Name() AccountName {
	return AccountName{Label: prose.LabelOr(a.Label, a.ID), Other: true, Moved: a.Said()}
}

type MovedAccounts []MovedAccount

// pool is "" for a read of every pool's work, which has none elsewhere.
func MovedOf(pools config.Pools, configured config.Accounts, pool string) MovedAccounts {
	if len(pools) == 0 || pool == "" {
		return nil
	}
	var moved MovedAccounts
	for _, a := range configured {
		if a.Pool == "" || config.SamePool(a.Pool, pool) {
			continue
		}
		label := a.Pool
		if p, ok := pools.ByID(a.Pool); ok {
			label = prose.LabelOr(p.Label, p.ID)
		}
		moved = append(moved, MovedAccount{ID: a.ID, Label: prose.LabelOr(a.Label, a.ID), Pool: a.Pool, PoolLabel: label})
	}
	return moved
}

func (m MovedAccounts) Of(id string) (MovedAccount, bool) {
	i := slices.IndexFunc(m, func(a MovedAccount) bool { return strings.EqualFold(a.ID, id) })
	if i < 0 {
		return MovedAccount{}, false
	}
	return m[i], true
}

func (m MovedAccounts) named(id string) (AccountName, bool) {
	a, ok := m.Of(id)
	if !ok {
		return AccountName{}, false
	}
	return a.Name(), true
}
