package views

import (
	"cmp"
	"maps"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/readings"
	"github.com/leeovery/switchboard/internal/status"
)

type Windows struct {
	Windows []WindowReadings `json:"windows"`
}

// A reading is recorded each time a window's use, reset, status or held reserve changes.
type WindowReadings struct {
	Account string `json:"account"`
	status.AccountName
	Window   string          `json:"window"`
	Readings []WindowReading `json:"readings"`
}

// Nil where the history recorded none.
type WindowReading struct {
	At          time.Time       `json:"at"`
	Utilization float64         `json:"utilization"`
	ResetsAt    time.Time       `json:"resets_at,omitzero"`
	Status      quota.Status    `json:"status,omitempty"`
	Source      readings.Source `json:"source"`
	Reserve     *float64        `json:"reserve,omitempty"`
}

func NewWindows(history Readings, accounts config.Accounts, from, now time.Time) Windows {
	type window struct{ account, key string }
	held := make(map[window][]WindowReading)
	for r := range history.Between(dayfile.DayStart(from.Local(), 0), dayfile.DayStart(now.Local(), 1)) {
		w := window{account: r.Account, key: r.Key}
		held[w] = append(held[w], WindowReading{At: r.At, Utilization: r.Utilization, ResetsAt: r.ResetsAt, Status: r.Status, Source: r.Source,
			Reserve: r.Reserve})
	}
	order := byConfig(accounts)
	listed := slices.SortedFunc(maps.Keys(held), func(a, b window) int {
		return cmp.Or(order(a.account, b.account), quota.CompareKeys(a.key, b.key))
	})
	windows := Windows{Windows: make([]WindowReadings, len(listed))}
	for i, w := range listed {
		windows.Windows[i] = WindowReadings{Account: w.account, Window: w.key, Readings: held[w]}
	}
	return windows
}

func (w Windows) Named(n status.Namer) Windows {
	named := Windows{Windows: slices.Clone(w.Windows)}
	for i, r := range named.Windows {
		named.Windows[i].AccountName = n.Named(r.Account)
	}
	return named
}

func (w Windows) Listed() []WindowReadings {
	place := make(map[string]int)
	for i, r := range w.Windows {
		if _, ok := place[r.Account]; !ok {
			place[r.Account] = i
		}
	}
	order := status.CompareWindows(claude.Policy())
	return slices.SortedStableFunc(slices.Values(w.Windows), func(a, b WindowReadings) int {
		return cmp.Or(cmp.Compare(place[a.Account], place[b.Account]), order(a.Window, b.Window))
	})
}

func byConfig(accounts config.Accounts) func(a, b string) int {
	place := func(id string) int {
		if i := accounts.Index(id); i >= 0 {
			return i
		}
		return len(accounts)
	}
	return func(a, b string) int {
		return cmp.Or(cmp.Compare(place(a), place(b)), cmp.Compare(a, b))
	}
}
