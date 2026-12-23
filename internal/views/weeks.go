package views

import (
	"maps"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/status"
)

type Week struct {
	Week     string        `json:"week"`
	Accounts []AccountWeek `json:"accounts"`
}

// Peaks are the highest use of each week-long window in the account's own week placed here, and
// Open those still running. All's peaks are the mean of the accounts that have one, and it has no
// Limits.
type AccountWeek struct {
	Account string `json:"account,omitempty"`
	status.AccountName
	All    bool               `json:"all,omitempty"`
	Peaks  map[string]float64 `json:"peaks,omitempty"`
	Open   []string           `json:"open,omitempty"`
	Limits map[string]int     `json:"limits,omitempty"`
}

const weeksShown = 8

func WeekStart(now time.Time, starts time.Weekday) time.Time {
	return dayStartOf(weekOf(civilOf(now), starts), now.Location())
}

func civilOf(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

func weeksTo(day time.Time, starts time.Weekday, n int) time.Time {
	return weekOf(day, starts).AddDate(0, 0, -7*(n-1))
}

func weekDates(first time.Time, n int) []string {
	dates := make([]string, n)
	for i := range dates {
		dates[i] = first.AddDate(0, 0, 7*i).Format(time.DateOnly)
	}
	return dates
}

// A week beginning more than this far into a calendar week is placed under the next.
const halfAWeek = 7 * 24 * time.Hour / 2

type weekly struct {
	key    string
	length time.Duration
	starts time.Weekday
	now    time.Time
	this   string
}

func weeklyOf(key string, starts time.Weekday, now time.Time) weekly {
	length, _ := quota.Length(key)
	this := weekOf(dayfile.CivilOf(now), starts).Format(time.DateOnly)
	return weekly{key: key, length: length, starts: starts, now: now, this: this}
}

// peak is the use read just before the reset that ended it, or the highest so far while open.
type ownWeek struct {
	start, end time.Time
	open       bool
	peak       millionths
	known      bool
	reserve    *float64
}

func (o ownWeek) holds(t time.Time) bool {
	return !t.Before(o.start) && (o.open || t.Before(o.end))
}

type ownWeeks map[string][]ownWeek

func (o ownWeeks) holding(key, week string, at time.Time) (ownWeek, bool) {
	weeks := o[key]
	if len(weeks) == 0 {
		weeks = o[week]
	}
	for _, own := range weeks {
		if own.holds(at) {
			return own, true
		}
	}
	return ownWeek{}, false
}

// The zero day stands for a day the account has none of. A reset the days don't give (a day pruned
// before it was summarised, or an old summary's) isn't taken as never having come: a week's start
// is never more than its window before its end.
func (w weekly) ownWeeksOf(days []ledger.AccountDay) ownWeeks {
	weeks := ownWeeks{}
	last, lastDay := make(map[string]time.Time), make(map[string]int)
	for i, d := range days {
		for _, r := range d.Resets {
			if !quota.WeekLong(r.Window) || !r.At.After(last[r.Window]) {
				continue
			}
			weeks[r.Window] = append(weeks[r.Window], ownWeek{start: w.began(last[r.Window], r.At), end: r.At, peak: millionthsOf(r.Before), known: true, reserve: r.Reserve})
			last[r.Window], lastDay[r.Window] = r.At, i
		}
	}
	for key, at := range last {
		if w.now.Before(at.Add(w.length)) {
			peak, known := soFar(days, key, lastDay[key])
			weeks[key] = append(weeks[key], ownWeek{start: at, open: true, peak: peak, known: known})
		}
	}
	return weeks
}

func (w weekly) began(last, end time.Time) time.Time {
	return began(last, end, w.length)
}

// The highest use since the last reset: of the days after it, else what that day rose to after the
// reset.
func soFar(days []ledger.AccountDay, key string, began int) (millionths, bool) {
	var peak millionths
	known := false
	for _, d := range days[began+1:] {
		if highest, ok := d.Highest[key]; ok {
			peak, known = max(peak, millionthsOf(highest)), true
		}
	}
	if known {
		return peak, true
	}
	return afterReset(days, key, began)
}

// The reset day's highest belongs to the week that ended. Use only rises, so use since its last
// reset is the day's rise less each reset's before, plus the highest of the day before, which must
// have had no reset.
func afterReset(days []ledger.AccountDay, key string, i int) (millionths, bool) {
	if i == 0 {
		return 0, false
	}
	day, before := days[i], days[i-1]
	rise, risen := day.Rise[key]
	began, read := before.Highest[key]
	if !risen || !read || resetOn(before, key) {
		return 0, false
	}
	use := millionthsOf(rise) + millionthsOf(began)
	for _, r := range day.Resets {
		if r.Window == key {
			use -= millionthsOf(r.Before)
		}
	}
	return max(use, 0), true
}

func resetOn(day ledger.AccountDay, key string) bool {
	for _, r := range day.Resets {
		if r.Window == key {
			return true
		}
	}
	return false
}

// An open week goes under this week. Another goes under its start date's calendar week, or the next
// if it began over half way in. By date, so a reset fixed by another zone's clock keeps its week as
// clocks change.
func (w weekly) placedUnder(o ownWeek) string {
	if o.open {
		return w.this
	}
	y, m, d := o.start.In(w.now.Location()).Date()
	day := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	week := weekOf(day, w.starts)
	if day.Sub(week) > halfAWeek {
		week = week.AddDate(0, 0, 7)
	}
	return week.Format(time.DateOnly)
}

type peak struct {
	use         millionths
	known, open bool
	reserve     *float64
}

type placedWeek struct {
	week   string
	peaks  []map[string]peak
	limits []map[string]int
}

// An open week replaces an ended one. Two ended under one come only of a reset by hand, and the
// higher is kept.
func (p *placedWeek) place(account int, key string, o ownWeek) {
	if p.peaks[account] == nil {
		p.peaks[account] = make(map[string]peak)
	}
	if held, ok := p.peaks[account][key]; !ok || o.open || !held.open && o.peak > held.use {
		p.peaks[account][key] = peak{use: o.peak, known: o.known, open: o.open, reserve: o.reserve}
	}
}

func (p *placedWeek) limit(account int, key string) {
	if p.limits[account] == nil {
		p.limits[account] = make(map[string]int)
	}
	p.limits[account][key]++
}

type calendar map[string]*placedWeek

// before is read only for the resets the accounts' weeks are told by, so no week ending before days
// begin is placed.
func (w weekly) placedWeeks(before, days []Day, accounts config.Accounts) []placedWeek {
	spans := spansOf(days, weekKey(w.starts))
	weeks := make([]placedWeek, len(spans))
	at := make(calendar, len(spans))
	for i, s := range spans {
		weeks[i] = placedWeek{week: s.key, peaks: make([]map[string]peak, len(accounts)), limits: make([]map[string]int, len(accounts))}
		at[s.key] = &weeks[i]
	}
	var begun time.Time
	if len(days) > 0 {
		begun, _, _ = dayfile.Day(days[0].Day)
	}
	for i, a := range accounts {
		own := accountDays(days, a.ID)
		weeksOf := w.ownWeeksOf(append(accountDays(before, a.ID), own...))
		w.placePeaks(at, i, weeksOf, begun)
		w.placeLimits(at, i, weeksOf, own, days)
	}
	return weeks
}

func (w weekly) placePeaks(at calendar, account int, weeks ownWeeks, begun time.Time) {
	for key, list := range weeks {
		for _, o := range list {
			if p, ok := at[w.placedUnder(o)]; ok && (o.open || !o.end.Before(begun)) {
				p.place(account, key, o)
			}
		}
	}
}

func (w weekly) placeLimits(at calendar, account int, weeks ownWeeks, own []ledger.AccountDay, days []Day) {
	filed := weekKey(w.starts)
	for i, d := range own {
		for _, l := range d.Limits {
			week, _ := filed(days[i])
			if o, ok := weeks.holding(l.Window, w.key, l.At); ok {
				week = w.placedUnder(o)
			}
			if p, ok := at[week]; ok {
				p.limit(account, l.Window)
			}
		}
	}
}

func accountDays(days []Day, id string) []ledger.AccountDay {
	own := make([]ledger.AccountDay, len(days))
	for i, d := range days {
		for _, a := range d.Accounts {
			if a.Account == id {
				own[i] = a.AccountDay
			}
		}
	}
	return own
}

func weeksOf(placed []placedWeek, accounts config.Accounts) []Week {
	weeks := make([]Week, len(placed))
	for i, p := range placed {
		weeks[i] = p.of(accounts)
	}
	return weeks
}

func (p placedWeek) of(accounts config.Accounts) Week {
	week := Week{Week: p.week, Accounts: make([]AccountWeek, 0, len(accounts)+1)}
	sums, counts, open := make(map[string]millionths), make(map[string]int), make(map[string]peak)
	for i, a := range accounts {
		week.Accounts = append(week.Accounts, AccountWeek{Account: a.ID, AccountName: status.ConfiguredName(a), Peaks: shares(p.peaks[i]), Open: openOf(p.peaks[i]), Limits: p.limits[i]})
		for key, peak := range p.peaks[i] {
			if peak.known {
				sums[key] += peak.use
				counts[key]++
			}
			if peak.open {
				open[key] = peak
			}
		}
	}
	all := AccountWeek{All: true, Open: openOf(open)}
	for key, sum := range sums {
		if all.Peaks == nil {
			all.Peaks = make(map[string]float64)
		}
		all.Peaks[key] = meanOf(sum, counts[key])
	}
	week.Accounts = append(week.Accounts, all)
	return week
}

func shares(peaks map[string]peak) map[string]float64 {
	var given map[string]float64
	for key, peak := range peaks {
		if !peak.known {
			continue
		}
		if given == nil {
			given = make(map[string]float64)
		}
		given[key] = peak.use.share()
	}
	return given
}

func openOf(peaks map[string]peak) []string {
	open := slices.SortedFunc(maps.Keys(peaks), quota.CompareKeys)
	open = slices.DeleteFunc(open, func(key string) bool { return !peaks[key].open })
	if len(open) == 0 {
		return nil
	}
	return open
}
