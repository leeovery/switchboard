package router

import (
	"github.com/leeovery/switchboard/internal/identity"
)

// Nothing is held to an organization while the move onto made ids is owed, as
// the config's ids and the record's differ till then.
type organizations struct {
	record identity.File
	owed   func() bool
}

func (o organizations) hold(id, organization string) identity.Holding {
	if organization == "" || o.owed() {
		return identity.Unheld
	}
	record, err := o.record.Read()
	if err != nil {
		logger.Debug("can't hold the organization a probe named to the account's", "account", id, "error", err)
		return identity.Unheld
	}
	held, _ := record.Hold(id, organization)
	return held
}

// Held again under the record's lock, as a token given since may have recorded
// another organization.
func (o organizations) take(id, organization string) identity.Holding {
	held := identity.Unheld
	err := o.record.Change(func(r *identity.Record, _ func() error) error {
		if held, _ = r.Hold(id, organization); held == identity.HeldNew {
			r.Organize(id, organization)
		}
		return nil
	})
	if err != nil {
		logger.Warn("can't record the organization of the account's token", "account", id, "error", err)
		return identity.Unheld
	}
	return held
}
