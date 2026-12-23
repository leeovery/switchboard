package status

import (
	"github.com/leeovery/switchboard/internal/config"
)

// Configured keeps the config's order, so each account has the same row on
// every tab while the router has yet to take up a change. One the router
// doesn't hold has no Place, and nothing read.
func (m Moment) Configured(configured config.Accounts) []AccountNow {
	accounts := make([]AccountNow, len(configured))
	for i, a := range configured {
		held, ok := m.Account(a.ID)
		if !ok {
			held = AccountNow{ID: a.ID, Label: a.Label, Primary: a.Primary}
		}
		accounts[i] = held
	}
	return accounts
}
