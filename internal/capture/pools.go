package capture

import (
	"context"
	"errors"

	"github.com/leeovery/switchboard/internal/dashboard/watch"
	"github.com/leeovery/switchboard/internal/status"
)

var (
	poolIDs     = []string{"b2n8", "q7mt"}
	defaultPool = status.ShownPool{ID: "b2n8", Label: "Default", Accounts: 3, Pools: 2, Turn: status.PoolTurn(poolIDs, "b2n8")}
	acmePool    = status.ShownPool{ID: "q7mt", Label: "Acme", Dirs: []string{"~/Code/acme"}, Accounts: 3, Pools: 2, Turn: status.PoolTurn(poolIDs, "q7mt")}
	emptyPool   = status.ShownPool{ID: "q7mt", Label: "Acme", Dirs: []string{"~/Code/acme"}, Pools: 2, Turn: status.PoolTurn(poolIDs, "q7mt")}
)

var acmeLabels = map[string]string{"work": "Acme 1", "personal": "Acme 2", "side": "Acme 3"}

func (a accountWorlds) acme() accountWorld {
	return a.kept("acme", func() accountWorld {
		w := a.auto()
		for i, account := range w.accounts {
			w.accounts[i].Label = acmeLabels[account.ID]
		}
		return w
	})
}

func (a accountWorlds) noAccounts() accountWorld {
	return a.kept("noAccounts", func() accountWorld { return accountWorld{} })
}

var errOnePool = errors.New("a capture shows its fixture's pool alone")

// turnNowhere lets P list pools, but never turns to one.
func turnNowhere(context.Context, string, watch.PoolAsk) (watch.Pooled, error) {
	return watch.Pooled{}, errOnePool
}
