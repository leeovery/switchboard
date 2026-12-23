package views

import (
	"slices"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/status"
)

// At is the page at the moment m, its weeks told afresh at m's Now, with any
// reset since the days were read filed among them.
func (p AccountsPage) At(m status.Moment) AccountsPage {
	stood, _ := Past{in: p.in, days: p.days}.filedAt(m)
	stood.in.Now = m.Now
	p.Rows = slices.Clone(p.Rows)
	p.stand(stood.in, stood.days)
	return p
}

// filedAt files the resets m reads that the days don't hold yet. Every page
// that tells the weeks must stand this way, so they agree.
func (p Past) filedAt(m status.Moment) (Past, bool) {
	resets := p.unfiled(m)
	if len(resets) == 0 {
		return p, false
	}
	p.in.Now, p.days = m.Now, filedIn(p.days, resets)
	return p, true
}

// Until is when At next gives a different page. Till then it's the same for
// every moment of m's document.
func (p AccountsPage) Until(m status.Moment) time.Time {
	return Past{in: p.in, days: p.days}.standsUntil(m)
}

// Only three things change what filedAt gives: the day ending, a week resetting
// as m reads it, and a window running its length on from a reset the days give.
// Anything else At comes to read must be asked here too.
func (p Past) standsUntil(m status.Moment) time.Time {
	stood, _ := p.filedAt(m)
	next := dayfile.DayStart(m.Now, 1)
	ahead := func(at time.Time) {
		if at.After(m.Now) && at.Before(next) {
			next = at
		}
	}
	for _, c := range p.in.Accounts {
		if a, ok := m.Account(c.ID); ok {
			if w, read := a.Window(p.in.WeekWindow); read {
				ahead(w.Read.ResetsAt)
			}
		}
		for _, d := range accountDays(stood.days, c.ID) {
			for _, r := range d.Resets {
				if length, ok := quota.Length(r.Window); ok && quota.WeekLong(r.Window) {
					ahead(r.At.Add(length))
				}
			}
		}
	}
	return next
}

type accountReset struct {
	account string
	reset   ledger.Reset
}

func (p Past) unfiled(m status.Moment) []accountReset {
	var resets []accountReset
	for _, a := range m.Accounts {
		w, read := a.Window(p.in.WeekWindow)
		if !read || !slices.ContainsFunc(p.in.Accounts, func(c config.Account) bool { return c.ID == a.ID }) {
			continue
		}
		for _, reset := range p.endedSince(w, accountDays(p.days, a.ID), m.Now) {
			resets = append(resets, accountReset{account: a.ID, reset: reset})
		}
	}
	return resets
}

// endedSince runs the ledger's Climb over the days' last reading of w and w's
// own. A run the ledger never read, as on a fresh install or after a lapsed
// week, ends no run before it. If the days hold a reset since w was read,
// they've read past its run, and none is filed.
func (p Past) endedSince(w status.WindowNow, own []ledger.AccountDay, now time.Time) []ledger.Reset {
	length, ok := quota.Length(w.Key)
	if !ok || resetAfter(own, w.Key, w.Read.At) {
		return nil
	}
	read := quota.Window{Key: w.Key, Utilization: w.Read.Used, ResetsAt: w.Read.ResetsAt}
	climb := ledger.NewClimb(w.Key, nil)
	if began := runBegun(w, length); p.begunSince(began, own, w.Key, length) {
		climb.Carry(quota.Window{Key: w.Key, Utilization: highestBefore(p.days, own, w.Key, began).share(), ResetsAt: began}, p.in.read)
	} else {
		climb.BeginAt(highestBefore(p.days, own, w.Key, w.Read.ResetsAt).share())
	}
	climb.Take(read, w.Read.At)
	climb.End(now)
	return climb.Resets()
}

func runBegun(w status.WindowNow, length time.Duration) time.Time {
	if w.ResetSinceRead {
		return w.Read.ResetsAt.Add(-length)
	}
	return w.Start
}

// It's since the days were read, not since Now, as a page is built after they
// land. The ledger files a reset at the run's start only to a second or so,
// and the one before was a whole length earlier, so half a length tells them
// apart.
func (p Past) begunSince(began time.Time, own []ledger.AccountDay, key string, length time.Duration) bool {
	return began.After(p.in.read) && !resetAfter(own, key, began.Add(-length/2))
}

func resetAfter(days []ledger.AccountDay, key string, at time.Time) bool {
	return slices.ContainsFunc(days, func(d ledger.AccountDay) bool {
		return slices.ContainsFunc(d.Resets, func(r ledger.Reset) bool { return r.Window == key && r.At.After(at) })
	})
}

// On the day the run began, that day's highest may be the run before's, so it
// counts only from a reset recorded that day.
func highestBefore(days []Day, own []ledger.AccountDay, key string, end time.Time) millionths {
	length, _ := quota.Length(key)
	began := dayfile.DateOf(end.Add(-length))
	ends, on := slices.BinarySearchFunc(days, dayfile.DateOf(end), func(d Day, date string) int { return strings.Compare(d.Day, date) })
	if on {
		ends++
	}
	days, own = days[:ends], own[:ends]
	var peak millionths
	for i := len(own) - 1; i >= 0 && days[i].Day >= began; i-- {
		if resetOn(own[i], key) {
			peak, _ = soFar(own, key, i)
			return peak
		}
		if highest, ok := own[i].Highest[key]; ok && days[i].Day > began {
			peak = max(peak, millionthsOf(highest))
		}
	}
	return peak
}

// The days given are left as they were.
func filedIn(days []Day, resets []accountReset) []Day {
	filed := slices.Clone(days)
	for _, r := range resets {
		date := dayfile.DateOf(r.reset.At)
		i, found := slices.BinarySearchFunc(filed, date, func(d Day, date string) int { return strings.Compare(d.Day, date) })
		if !found {
			filed = slices.Insert(filed, i, Day{Day: date})
		}
		filed[i].Accounts = filedFor(filed[i].Accounts, r)
	}
	return filed
}

// The accounts given are left as they were.
func filedFor(accounts []ledger.PricedAccount, r accountReset) []ledger.PricedAccount {
	accounts = slices.Clone(accounts)
	j := slices.IndexFunc(accounts, func(a ledger.PricedAccount) bool { return a.Account == r.account })
	if j < 0 {
		j, accounts = len(accounts), append(accounts, ledger.PricedAccount{Account: r.account})
	}
	resets := append(slices.Clone(accounts[j].Resets), r.reset)
	slices.SortStableFunc(resets, func(a, b ledger.Reset) int { return a.At.Compare(b.At) })
	accounts[j].Resets = resets
	return accounts
}
