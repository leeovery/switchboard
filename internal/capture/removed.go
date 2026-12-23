package capture

import (
	"cmp"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/status"
)

// teamRemoved is Friday 4 September.
const (
	teamID      = "h7c2"
	teamRemoved = eightWeeks + 25
)

// goneAccount is an account no longer in the pool shown, its days keyed by day
// of the year. A movedTo of "" means removed; else it's the pool it moved to.
type goneAccount struct {
	status.RemovedAccount
	days    map[int]ledger.AccountDay
	movedTo string
}

// removedTeam has team removed on 4 September, with work enough before then for
// Tokens to name it.
func (a accountWorlds) removedTeam() accountWorld {
	return a.kept("removedTeam", func() accountWorld {
		w := a.autoOf(a.today().three(true))
		w.gone = []goneAccount{teamOf(a.now)}
		return w
	})
}

// movedTeam has team moved to Acme instead: its work in Default before then
// stays Default's.
func (a accountWorlds) movedTeam() accountWorld {
	return a.kept("movedTeam", func() accountWorld {
		w := a.autoOf(a.today().three(true))
		team := teamOf(a.now)
		team.movedTo = acmePool.ID
		w.gone = []goneAccount{team}
		return w
	})
}

func teamOf(now time.Time) goneAccount {
	limited := eightWeeks + 15
	days := make(map[int]ledger.AccountDay)
	for d := eightWeeks + 7; d <= teamRemoved; d++ {
		if d%7 < 5 {
			days[d] = ledger.AccountDay{Account: teamID, Rise: map[string]float64{claude.WeekWindow: 0.04 + 0.02*float64(d%3)},
				Models: []ledger.ModelDay{askedOn(d, ledger.ModelDay{Model: "claude-opus-5-5", Upstream: 60, Hours: hoursOf(60, d), Usage: usageWorth(18)})}}
		}
	}
	day := days[limited]
	day.Limits = []ledger.Limit{
		{Window: claude.FiveHourWindow, At: dayAt(now, limited, 11, 20, 0).UTC()},
		{Window: claude.FiveHourWindow, At: dayAt(now, limited, 16, 45, 0).UTC()},
	}
	days[limited] = day
	removed := status.RemovedAccount{ID: teamID, Label: "team", Removed: dayAt(now, teamRemoved, 16, 0, 0).UTC()}
	return goneAccount{RemovedAccount: removed, days: days}
}

func removedOf(gone []goneAccount) status.RemovedAccounts {
	var removed status.RemovedAccounts
	for _, g := range gone {
		if g.movedTo == "" {
			removed = append(removed, g.RemovedAccount)
		}
	}
	return removed
}

var framesPools = config.Pools{{ID: defaultPool.ID, Label: defaultPool.Label}, {ID: acmePool.ID, Label: acmePool.Label}}

func movedOf(gone []goneAccount, shown string) status.MovedAccounts {
	var placed config.Accounts
	for _, g := range gone {
		if g.movedTo != "" {
			placed = append(placed, config.Account{ID: g.ID, Label: g.Label, Pool: g.movedTo})
		}
	}
	return status.MovedOf(framesPools, placed, shown)
}

func withGone(days []ledger.Summary, gone []goneAccount) []ledger.Summary {
	for _, g := range gone {
		for d, day := range g.days {
			s := &days[d]
			i, _ := slices.BinarySearchFunc(s.Accounts, day.Account, func(a ledger.AccountDay, id string) int { return cmp.Compare(a.Account, id) })
			s.Accounts = slices.Insert(s.Accounts, i, day)
		}
	}
	return days
}
