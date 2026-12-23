package views

import (
	"slices"

	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/status"
)

// Cost is nil where no move's cost is known.
type Moving struct {
	Sessions int
	Cost     *ledger.Picodollars
}

// With no account, auto, nothing moves.
func MovingTo(accounts []string, running []status.Session, listed []ListedSession) Moving {
	if len(accounts) == 0 {
		return Moving{}
	}
	var (
		m    Moving
		cost Worth
	)
	for _, s := range running {
		if !moves(s, accounts) {
			continue
		}
		m.Sessions++
		if c, ok := conversationMove(s.ID, accounts, listed); ok {
			cost.addAmount(c)
		}
	}
	m.Cost = cost.Amount
	return m
}

func moves(s status.Session, accounts []string) bool {
	return s.Pin == "" && slices.ContainsFunc(s.Assignments, func(a status.Assignment) bool {
		return !slices.Contains(accounts, a.Account)
	})
}

func conversationMove(id string, accounts []string, listed []ListedSession) (ledger.Picodollars, bool) {
	i := slices.IndexFunc(listed, func(l ListedSession) bool { return l.Session == id })
	if i < 0 || listed[i].MoveCost == nil || slices.Contains(accounts, listed[i].Account) {
		return 0, false
	}
	return *listed[i].MoveCost, true
}

// Only what a pin's cost depends on is compared, not when a session was last
// seen, so the routing card isn't repriced at every look.
func SamePlaces(a, b []status.Session) bool {
	if len(a) != len(b) {
		return false
	}
	first := make(map[string]int, len(b))
	for i, t := range slices.Backward(b) {
		first[t.ID] = i
	}
	return !slices.ContainsFunc(a, func(s status.Session) bool {
		i, ok := first[s.ID]
		return !ok || !samePlace(s, b[i])
	})
}

func samePlace(a, b status.Session) bool {
	return a.Pin == b.Pin && len(a.Assignments) == len(b.Assignments) && !slices.ContainsFunc(a.Assignments, func(x status.Assignment) bool {
		return !slices.ContainsFunc(b.Assignments, func(y status.Assignment) bool { return x.Model == y.Model && x.Account == y.Account })
	})
}
