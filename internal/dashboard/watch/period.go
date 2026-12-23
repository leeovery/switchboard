package watch

import (
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/theme"
	"github.com/leeovery/switchboard/internal/views"
)

// -1 unless the period is today. Today's pages are built of it, so their charts
// move on as the hour turns, though nothing arrives.
func todayHour(period views.Period, now time.Time, starts time.Weekday) int {
	if _, gone := period.Until(now, starts); gone || period.Length() != views.LengthToday {
		return -1
	}
	return now.Local().Hour()
}

func (m Model) gone(now time.Time) bool {
	_, gone := m.period.Until(now, m.cfg.WeekStarts)
	return gone
}

func (m Model) dial(now time.Time) views.Dial {
	return views.DialOf(m.period, now, m.cfg.WeekStarts, m.begun.began)
}

func (m Model) dialShown() bool {
	switch m.shownView() {
	case dashboard.Accounts, dashboard.Projects:
		return true
	}
	return m.listShown()
}

// = is +, so + needs no shift on a Mac.
var lengthKeyed = map[string]func(views.Period, time.Time, time.Weekday) (views.Period, bool){
	"-": views.Period.Shorter,
	"+": views.Period.Longer,
	"=": views.Period.Longer,
}

// Only the length is kept in the preferences, as the dashboard always opens on
// now.
func (m Model) periodStepped(key string) (Model, bool) {
	now, starts := m.now(), m.cfg.WeekStarts
	var next views.Period
	var stepped bool
	switch key {
	case "<":
		next, stepped = m.period.Back(now, starts, m.begun.began)
	case ">":
		next, stepped = m.period.On(now, starts)
	case "n":
		next, stepped = m.period.Length().Now(), m.dial(now).Gone()
	default:
		lengthened, ok := lengthKeyed[key]
		if !ok {
			return m, false
		}
		if next, stepped = lengthened(m.period, now, starts); stepped {
			length := next.Length()
			m = m.keepPrefs("the period", func(prefs *theme.Prefs) { dashboard.KeepLength(prefs, length) }, "period", string(length))
		}
	}
	if stepped {
		m = m.periodShown(next)
	}
	return m, true
}

// The three that keep their scroll are left for projectsBuilt, sessionsLooked and
// sessionsKept to judge, which keep the session selected in view.
func (m Model) periodShown(period views.Period) Model {
	m.period = period
	if m.shownView() != dashboard.Projects && !m.listShown() && !m.sessionsHeld() {
		m.scroll = 0
	}
	return m
}

func dialListings(d views.Dial, works bool) []keyListing {
	return []keyListing{
		{Key: dashboard.Key{Key: "- +", Does: "range"}, works: works, helpful: true},
		{Key: dashboard.Key{Key: "< >", Does: "time"}, works: works, helpful: true},
		{Key: dashboard.Key{Key: "n", Does: "now"}, works: works && d.Gone(), apart: true, kept: true},
	}
}

func dialNarrower(groups [][]dashboard.Key) [][][]dashboard.Key {
	unpinned := make([][]dashboard.Key, len(groups))
	for i, group := range groups {
		unpinned[i] = slices.DeleteFunc(slices.Clone(group), func(k dashboard.Key) bool { return k.Key == pinWord.Key })
	}
	return [][][]dashboard.Key{unpinned}
}
