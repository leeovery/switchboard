package views

import (
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/status"
)

type sighting struct {
	model, account string
	at             time.Time
}

// A request the router answered itself went to no account and names nothing.
type naming struct {
	main, latest sighting
}

func (n *naming) see(model, account, class string, at time.Time) {
	if account == "" {
		return
	}
	s := sighting{model: model, account: account, at: at}
	if !at.Before(n.latest.at) {
		n.latest = s
	}
	if class == ledger.ClassMain && !at.Before(n.main.at) {
		n.main = s
	}
}

func (n naming) heard(told []Told) naming {
	for _, t := range told {
		n.see(t.Model, t.Account, t.Class, t.Sent)
	}
	return n
}

func (n naming) with(o naming) naming {
	if o.latest.account != "" && !o.latest.at.Before(n.latest.at) {
		n.latest = o.latest
	}
	if o.main.account != "" && !o.main.at.Before(n.main.at) {
		n.main = o.main
	}
	return n
}

// The main thread names a session. A Claude Code from before requests said
// their class has none, so the model seen last does.
func (n naming) names(goes []status.Assignment) (account, model string) {
	if !n.main.at.IsZero() {
		if i := slices.IndexFunc(goes, func(a status.Assignment) bool { return a.Model == n.main.model }); i >= 0 {
			return goes[i].Account, n.main.model
		}
		return n.main.account, n.main.model
	}
	if len(goes) > 0 {
		last := slices.MaxFunc(goes, func(a, b status.Assignment) int { return a.LastSeen.Compare(b.LastSeen) })
		return last.Account, last.Model
	}
	return n.latest.account, n.latest.model
}
