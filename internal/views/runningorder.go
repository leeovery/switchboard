package views

import (
	"cmp"
	"slices"
	"strings"

	"github.com/leeovery/switchboard/internal/status"
)

// The grouping by account wins: an idle session of a busy account comes before a busier one of a
// quieter account.
func BusiestFirst(m status.Moment, running []Running, traces Traces) []Running {
	type busy struct{ rate, count, place int }
	rates, accounts := make(map[string]int, len(running)), make(map[string]busy)
	for _, r := range running {
		if _, ok := rates[r.Session]; !ok {
			rates[r.Session] = traces.Sessions[r.Session].Rate(m.Now)
		}
		a, ok := accounts[r.Account]
		if !ok {
			now, _ := m.Account(r.Account)
			a.place = now.Place
		}
		a.rate, a.count = a.rate+rates[r.Session], a.count+1
		accounts[r.Account] = a
	}
	return slices.SortedStableFunc(slices.Values(running), func(x, y Running) int {
		if x.Account != y.Account {
			ax, ay := accounts[x.Account], accounts[y.Account]
			return cmp.Or(cmp.Compare(ay.rate, ax.rate), cmp.Compare(ay.count, ax.count),
				cmp.Compare(ax.place, ay.place), strings.Compare(x.Account, y.Account))
		}
		return cmp.Or(cmp.Compare(rates[y.Session], rates[x.Session]), y.Activity.LastSeen.Compare(x.Activity.LastSeen))
	})
}

type RunningRow struct {
	Account, Session string
}

func (r Running) Row() RunningRow {
	return RunningRow{Account: r.Account, Session: r.Session}
}

func (r Running) Blank() bool {
	return r.Session == ""
}

func RowsOf(running []Running) []RunningRow {
	rows := make([]RunningRow, len(running))
	for i, r := range running {
		rows[i] = r.Row()
	}
	return rows
}

// Steady keeps rows where they were: a kept row whose session has stopped there is left blank, and
// new ones come last.
func Steady(kept []RunningRow, running []Running) []Running {
	now := make(map[RunningRow]Running, len(running))
	for _, r := range running {
		now[r.Row()] = r
	}
	steady := make([]Running, 0, len(kept)+len(running))
	for _, row := range kept {
		steady = append(steady, now[row])
		delete(now, row)
	}
	for _, r := range running {
		if _, unkept := now[r.Row()]; unkept {
			steady = append(steady, r)
		}
	}
	return steady
}
