package status

import (
	"cmp"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/identity"
	"github.com/leeovery/switchboard/internal/ledger"
)

// Befell is "" for the router's own events.
func (e Event) Befell() string {
	var pinned string
	if len(e.Accounts) > 0 {
		pinned = e.Accounts[0]
	}
	return cmp.Or(e.Account, pinned, e.To, e.From)
}

// An event that names its pool stays that pool's, and one of those kinds naming
// none is from before pools, so the first's. Any other goes by its account's
// pool now, or is in every pool if it has none.
func (e Event) InPool(pool, first string, poolOf func(account string) (string, bool)) bool {
	if KindNamesItsPool(e.Kind) {
		return config.SamePool(ledger.PoolRecorded(e.Pool, first), pool)
	}
	account := e.Befell()
	return account == "" || AccountIn(account, pool, poolOf)
}

// An account nothing places, removed before pools, is in every pool.
func AccountIn(account, pool string, poolOf func(account string) (string, bool)) bool {
	in, placed := poolOf(account)
	return !placed || config.SamePool(in, pool)
}

// Unlike AccountIn, false for an account nothing places.
func AccountPlacedIn(account, pool string, poolOf func(account string) (string, bool)) bool {
	in, placed := poolOf(account)
	return placed && config.SamePool(in, pool)
}

func KindNamesItsPool(kind string) bool {
	switch kind {
	case EventStarted, EventMoved, EventPin, EventAuto, EventPaced:
		return true
	}
	return false
}

func AccountPools(configured config.Accounts, record func() identity.Record) func(account string) (string, bool) {
	return func(account string) (string, bool) {
		if a, ok := configured.ByID(account); ok {
			return a.Pool, a.Pool != ""
		}
		e, ok := record().ByID(account)
		return e.Pool, ok && e.Pool != ""
	}
}
