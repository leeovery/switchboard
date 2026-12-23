package views

import (
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/score"
)

// SessionDays are each day's sessions from the first day read to today: days gone from a head's
// side or their lines, read once, and today folded from the ledger's tail. It's a value: each
// change shares nothing it changes with the last.
type SessionDays struct {
	days  []sessionDay
	today LedgerDay
	held  daySessions
	folds int
	first string
	begun map[string]time.Time
	lines Begun
}

// owed marks a day holding only what the tail gave before the day turned, its later lines unread,
// till Tailed gets it read again whole. Its at is zero.
type sessionDay struct {
	date     string
	sessions []DaySession
	at       time.Time
	owed     bool
}

func todaysSessions() daySessions {
	d := hourlySessions()
	d.keys = make(map[turnKey]int)
	return d
}

// startedBack caps how many days ReadSessionDays walks back for when a session began.
const startedBack = 31

// Today is left empty, for Tailed or Joined to fill. It walks back before from's day so a session's
// start is its first request in the pool, wherever that fell.
func ReadSessionDays(l Ledger, from, now time.Time, p PoolRead) SessionDays {
	d := SessionDays{today: Today(now), held: todaysSessions(), first: dayfile.DateOf(from)}
	for _, date := range dayfile.Span(from, dayfile.DayStart(now.Local(), -1)) {
		d.days = append(d.days, sessionDay{date: date, sessions: DaySessionsOn(l, date, p), at: now})
	}
	var first []DaySession
	if len(d.days) > 0 {
		first = d.days[0].sessions
	}
	d.begun = begunBefore(l, p, dayfile.DayStart(score.Earlier(from, now).Local(), -1), first, len(d.days) > 0)
	d.lines = linesBegunIn(l, now)
	return d
}

// While read is false, after is unused and every session of the day is followed, as for today,
// whose sessions only the tail gives.
func begunBefore(l Ledger, p PoolRead, day time.Time, after []DaySession, read bool) map[string]time.Time {
	var running map[string]bool
	if read {
		running = make(map[string]bool, len(after))
		for _, s := range after {
			running[s.ID] = true
		}
	}
	begun := make(map[string]time.Time)
	for range startedBack {
		ran := make(map[string]bool)
		for _, s := range DaySessionsOn(l, dayfile.DateOf(day), p) {
			if running == nil || running[s.ID] {
				ran[s.ID] = true
				if !s.FirstRequest.IsZero() {
					begun[s.ID] = s.FirstRequest
				}
			}
		}
		if len(ran) == 0 {
			break
		}
		running, day = ran, dayfile.DayStart(day, -1)
	}
	return begun
}

// Owed are the days gone to read again whole: those held owed, and, once the day has turned, the
// day followed till then and each after it. The caller hands Tailed every date it read as read, a
// day with no lines too, so it stops being owed. Done at each read of the tail, no line of a day
// that turns is lost.
func (d SessionDays) Owed(now time.Time) []string {
	var owed []string
	for _, day := range d.days {
		if day.owed {
			owed = append(owed, day.date)
		}
	}
	if d.turned(now) {
		owed = append(owed, dayfile.Span(d.today.Start, dayfile.DayStart(Today(now).Start, -1))...)
	}
	slices.Sort(owed)
	return slices.Compact(owed)
}

// When the day has turned, today's fold is kept as that day's, owed, so no line is lost or taken
// twice. A day read again replaces what was held. Gained lines that arrived on another day are
// dropped, as that day's late read gives them.
func (d SessionDays) Tailed(gained []ledger.Held, afresh bool, read []string, late map[string][]ledger.Held, now time.Time, p PoolRead) SessionDays {
	today := Today(now)
	switch {
	case d.turned(now):
		d.days = withDay(d.days, sessionDay{date: d.today.Date, sessions: d.held.sessions(), owed: true})
		for _, date := range dayfile.Span(dayfile.DayStart(d.today.Start, 1), dayfile.DayStart(today.Start, -1)) {
			d.days = withDay(d.days, sessionDay{date: date, owed: true})
		}
		d.today, d.held, d.folds = today, todaysSessions(), d.folds+1
	case d.today.Date != today.Date, afresh:
		d.today, d.held, d.folds = today, todaysSessions(), d.folds+1
	}
	dates := slices.Concat(read, slices.Collect(maps.Keys(late)))
	slices.Sort(dates)
	for _, date := range slices.Compact(dates) {
		if date < today.Date {
			d.days = withDay(d.days, sessionDay{date: date, sessions: DaySessions(RecordsOf(p.Held(late[date]))), at: now})
		}
	}
	records := slices.DeleteFunc(RecordsOf(p.Held(gained)).records, func(r lineRecord) bool { return dayfile.DateOf(r.arrived()) != today.Date })
	if len(records) > 0 {
		d.held, d.folds = d.held.with(records), d.folds+1
	}
	return d
}

func (d SessionDays) Told(was SessionDays) bool {
	return d.today.Date != was.today.Date || d.folds != was.folds || !slices.EqualFunc(d.days, was.days, sameRead)
}

func sameRead(a, b sessionDay) bool {
	return a.date == b.date && a.at.Equal(b.at) && a.owed == b.owed
}

// Of each day the copy read later wins, and today is always the tail's. So a full read landing
// after a read of the tail never undoes what the tail gave meanwhile.
func (d SessionDays) Joined(read SessionDays) SessionDays {
	joined := read
	joined.today, joined.held = d.today, d.held
	for _, day := range d.days {
		if !read.readLater(day) {
			joined.days = withDay(joined.days, day)
		}
	}
	return joined
}

func (d SessionDays) Without(read SessionDays) SessionDays {
	d.days = slices.DeleteFunc(slices.Clone(d.days), func(day sessionDay) bool { return day.date < read.first || read.readLater(day) })
	return d
}

// From drops the days before from's, keeping the starts of sessions that run into it from the
// joined days and d's walk back. That start can be earlier than a fresh read's, which walks back
// startedBack days at most, and it's the truer one. Call Without with the result before tailed
// drops those days.
func (d SessionDays) From(from time.Time, tailed SessionDays) SessionDays {
	first := dayfile.DateOf(from)
	if first <= d.first {
		return d
	}
	joined := tailed.Joined(d)
	started := joined.startedBefore(first)
	d.begun = make(map[string]time.Time)
	for _, id := range joined.ranOn(dayfile.DateOf(dayfile.DayStart(from, -1))) {
		if at, ok := started[id]; ok {
			d.begun[id] = at
		}
	}
	d.days = slices.DeleteFunc(slices.Clone(d.days), func(day sessionDay) bool { return day.date < first })
	d.first = first
	return d
}

func (d SessionDays) ranOn(date string) []string {
	if date == d.today.Date {
		return slices.Collect(maps.Keys(d.held.held))
	}
	i, found := dayAt(d.days, date)
	if !found {
		return nil
	}
	ids := make([]string, len(d.days[i].sessions))
	for j, s := range d.days[i].sessions {
		ids[j] = s.ID
	}
	return ids
}

func (d SessionDays) Dates() []string {
	dates := make([]string, len(d.days))
	for i, day := range d.days {
		dates[i] = day.date
	}
	return dates
}

func (d SessionDays) readLater(day sessionDay) bool {
	i, found := dayAt(d.days, day.date)
	return found && d.days[i].at.After(day.at)
}

func (d SessionDays) TodayAlone() SessionDays {
	return SessionDays{today: d.today, held: d.held, folds: d.folds}
}

// A clock set back doesn't count as a turn: Tailed just folds today afresh.
func (d SessionDays) turned(now time.Time) bool {
	return d.today.Date != "" && d.today.Date < Today(now).Date
}

// It returns a copy, so no earlier value sees the change.
func withDay(days []sessionDay, day sessionDay) []sessionDay {
	i, found := dayAt(days, day.date)
	days = slices.Clone(days)
	if found {
		days[i] = day
		return days
	}
	return slices.Insert(days, i, day)
}

func dayAt(days []sessionDay, date string) (int, bool) {
	return slices.BinarySearchFunc(days, date, func(d sessionDay, date string) int { return strings.Compare(d.date, date) })
}
