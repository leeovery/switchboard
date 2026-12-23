package views

import (
	"maps"
	"slices"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
)

type Totals struct {
	Accounts []AccountTotals `json:"accounts"`
}

// Sessions count once however many days. A count some days never recorded leaves them out and is
// named in Partial, or is nil if none recorded it. All, every account's, includes requests no
// account answered and has no LeftAtReset or RanOut.
type AccountTotals struct {
	Account string `json:"account,omitempty"`
	status.AccountName
	All            bool               `json:"all,omitempty"`
	Requests       int                `json:"requests"`
	Sessions       int                `json:"sessions"`
	MovedOn        int                `json:"moved_on"`
	MovedOff       int                `json:"moved_off"`
	Limits         map[string]int     `json:"limits,omitempty"`
	MinutesAtCap   *int               `json:"minutes_at_cap,omitempty"`
	MinutesAtLimit *int               `json:"minutes_at_limit,omitempty"`
	LeftAtReset    map[string]float64 `json:"left_at_reset,omitempty"`
	RanOut         map[string]string  `json:"ran_out,omitempty"`
	Worth
	ByModel    []ModelShare `json:"by_model,omitempty"`
	BusiestDay string       `json:"busiest_day,omitempty"`
	LongestRun int          `json:"longest_run"`
	Partial    []string     `json:"partial,omitempty"`
}

func (t AccountTotals) LimitCount() int {
	return limitCount(t.Limits)
}

func (t AccountTotals) LimitsHit(name func(key string) string) []string {
	return LimitsHit(t.Limits, name)
}

func (t AccountTotals) AtCapOrLimit() (int, bool) {
	if t.MinutesAtCap == nil || t.MinutesAtLimit == nil {
		return 0, false
	}
	return *t.MinutesAtCap + *t.MinutesAtLimit, true
}

// Of All, each move is counted once, onto the account it went to.
func (t AccountTotals) Moves() int {
	if t.All {
		return t.MovedOn
	}
	return t.MovedOn + t.MovedOff
}

func limitCount(limits map[string]int) int {
	n := 0
	for _, hit := range limits {
		n += hit
	}
	return n
}

// In the order status.CompareWindows lists windows.
func LimitsHit(limits map[string]int, name func(key string) string) []string {
	keys := slices.SortedFunc(maps.Keys(limits), status.CompareWindows(claude.Policy()))
	hit := make([]string, len(keys))
	for i, key := range keys {
		hit[i] = status.InProse(name(key)) + " ×" + prose.Grouped(limits[key])
	}
	return hit
}

// Share is of worth at API prices, so cache reads count for little. Nil where none of its worth is
// priced.
type ModelShare struct {
	Model string   `json:"model"`
	Share *float64 `json:"share,omitempty"`
	Worth
}

// Under it, or nil, a share isn't worth naming among others.
func AtLeastAPercent(share *float64) bool {
	return share != nil && prose.WholePercent(*share) > 0
}

func ShareSaid(share *float64) (string, bool) {
	switch {
	case share == nil:
		return "", false
	case !AtLeastAPercent(share):
		return "<1%", true
	}
	return prose.Percent(*share), true
}

// before are earlier days, read only for where the runs of windows that ended among days began.
func accountTotalsOf(before, days []Day, accounts config.Accounts, moved status.MovedAccounts, v versions) Totals {
	listed := make([]AccountTotals, 0, len(accounts)+len(moved))
	for _, a := range accounts {
		listed = append(listed, AccountTotals{Account: a.ID, AccountName: status.ConfiguredName(a)})
	}
	for _, a := range moved {
		listed = append(listed, AccountTotals{Account: a.ID, AccountName: a.Name()})
	}
	index := make(map[string]int, len(listed))
	tallies := make([]*totalling, len(listed)+1)
	for i, a := range listed {
		index[a.Account], tallies[i] = i, newTotalling(a)
		tallies[i].before = accountDays(before, a.Account)
	}
	all := len(listed)
	tallies[all] = newTotalling(AccountTotals{All: true})
	for _, d := range days {
		requests := make([]int, len(tallies))
		for _, a := range d.Accounts {
			n := tallies[all].add(a, v)
			requests[all] += n
			if i, ok := index[a.Account]; ok {
				tallies[i].add(a, v)
				requests[i] += n
			}
		}
		for i, t := range tallies {
			t.day(d.Day, requests[i])
		}
	}
	totals := Totals{Accounts: make([]AccountTotals, len(tallies))}
	for i, t := range tallies {
		totals.Accounts[i] = t.totals()
	}
	return totals
}

// unnamed counts sessions days count without naming them, as version 1 summaries do.
type totalling struct {
	AccountTotals
	ids          map[string]bool
	unnamed      int
	before, days []ledger.AccountDay
	atCap        int
	atLimit      int
	read, unread bool
	models       modelTally
	run, most    int
}

func newTotalling(totals AccountTotals) *totalling {
	return &totalling{AccountTotals: totals, ids: make(map[string]bool), models: modelTally{}}
}

func (t *totalling) add(a ledger.PricedAccount, v versions) int {
	requests := 0
	for _, m := range a.Models {
		requests += m.Requests()
		t.addModel(m)
		t.models.add(v, m, m.Tokens(), "")
	}
	t.Requests += requests
	t.unnamed += a.Unnamed()
	for _, id := range a.SessionIDs {
		t.ids[id] = true
	}
	t.MovedOn += a.MovedOn
	t.MovedOff += a.MovedOff
	for _, l := range a.Limits {
		if t.Limits == nil {
			t.Limits = make(map[string]int)
		}
		t.Limits[l.Window]++
	}
	if !t.All {
		t.days = append(t.days, a.AccountDay)
	}
	if a.Account != "" {
		t.minutes(a.AccountDay)
	}
	return requests
}

func (t *totalling) minutes(a ledger.AccountDay) {
	if a.MinutesAtCap == nil || a.MinutesAtLimit == nil {
		t.unread = true
		return
	}
	t.atCap += *a.MinutesAtCap
	t.atLimit += *a.MinutesAtLimit
	t.read = true
}

func (t *totalling) day(date string, requests int) {
	if requests > t.most {
		t.most, t.BusiestDay = requests, date
	}
	if requests == 0 {
		t.run = 0
		return
	}
	t.run++
	t.LongestRun = max(t.LongestRun, t.run)
}

func (t *totalling) totals() AccountTotals {
	totals := t.AccountTotals
	totals.Sessions = len(t.ids) + t.unnamed
	if t.read {
		totals.MinutesAtCap, totals.MinutesAtLimit = &t.atCap, &t.atLimit
		if t.unread {
			totals.Partial = []string{"minutes_at_cap", "minutes_at_limit"}
		}
	}
	totals.LeftAtReset, totals.RanOut = t.endedRuns()
	totals.ByModel = t.byModel()
	return totals
}

// A run may begin before the days.
func (t *totalling) endedRuns() (left map[string]float64, ranOut map[string]string) {
	for _, key := range resetWindows(t.days) {
		run, _ := lastEnded(slices.Concat(t.before, t.days), key)
		if left == nil {
			left = make(map[string]float64)
		}
		left[key] = run.left
		if run.ranOut != "" {
			if ranOut == nil {
				ranOut = make(map[string]string)
			}
			ranOut[key] = run.ranOut
		}
	}
	return left, ranOut
}

func resetWindows(days []ledger.AccountDay) []string {
	var keys []string
	for _, d := range days {
		for _, r := range d.Resets {
			if !slices.Contains(keys, r.Window) {
				keys = append(keys, r.Window)
			}
		}
	}
	return keys
}

func (t *totalling) byModel() []ModelShare {
	return sharesOf(t.models, t.amount())
}

func sharesOf(models modelTally, worth ledger.Picodollars) []ModelShare {
	listed := models.list(status.Names{})
	shares := make([]ModelShare, len(listed))
	for i, m := range listed {
		shares[i] = ModelShare{Model: m.Model, Worth: m.Worth}
		if m.Amount != nil && *m.Amount > 0 && worth > 0 {
			share := float64(*m.Amount) / float64(worth)
			shares[i].Share = &share
		}
	}
	return shares
}
