package views

import (
	"maps"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/readings"
	"github.com/leeovery/switchboard/internal/score"
	"github.com/leeovery/switchboard/internal/status"
)

// heldPast is the judged past, reused from look to look. holds compares every
// input judgePast reads, so anything new it reads must be compared too.
type heldPast struct {
	start, end         time.Time
	columns, nowColumn int
	key                string
	read               heldReadings
	reach              status.Reach
	summarised         []string
	policy             score.Policy
	accounts           []pastOf
}

// The readings history only gains, oldest first, so the count, first and last
// reading identify it.
type heldReadings struct {
	n           int
	first, last readings.Reading
}

func heldReadingsOf(read []readings.Reading) heldReadings {
	if len(read) == 0 {
		return heldReadings{}
	}
	return heldReadings{n: len(read), first: read[0], last: read[len(read)-1]}
}

type pastOf struct {
	id           string
	tokenSet     bool
	reserve      float64
	reserveHolds bool
	told         []status.Span
	read         status.Readings
	resets       []time.Time
	was          []status.Was
	since        time.Time
}

// Days before Kept are compared by date alone, their summaries taken as final.
func (p heldPast) holds(from LanesFrom) bool {
	tl, m := from.Timeline, from.Moment
	if !p.start.Equal(tl.Start) || !p.end.Equal(tl.End) || p.columns != tl.Columns || p.nowColumn != tl.NowColumn() ||
		p.key != from.viewKey() || p.read != heldReadingsOf(from.Readings) || !sameReach(p.reach, from.reach()) || !slices.Equal(p.summarised, from.summarisedDays()) ||
		!p.policy.Equal(m.Policy()) || len(p.accounts) != len(m.Accounts) {
		return false
	}
	for i, a := range m.Accounts {
		if !p.accounts[i].of(a, from.told(a.ID)) {
			return false
		}
	}
	return true
}

// On a week gone, a hold no event dates is known only to hold now, so it's left
// out.
func (from LanesFrom) told(id string) []status.Span {
	told := from.Moment.Told(id)
	if from.Timeline.NowColumn() >= 0 {
		return told
	}
	return slices.DeleteFunc(told, func(s status.Span) bool { return s.From.IsZero() })
}

func (p pastOf) of(a status.AccountNow, told []status.Span) bool {
	return p.id == a.ID && p.tokenSet == a.TokenSet && p.reserve == a.Reserve && p.reserveHolds == a.ReserveHolds &&
		slices.EqualFunc(p.told, told, sameSpan)
}

func sameReach(a, b status.Reach) bool {
	return a.Kept.Equal(b.Kept) && a.Seen.Equal(b.Seen)
}

func sameSpan(a, b status.Span) bool {
	return a.Kind == b.Kind && a.From.Equal(b.From) && a.Until.Equal(b.Until) && slices.Equal(a.Windows, b.Windows)
}

// Every reading is indexed, those after a moment too: they tell when a hold
// then lifted.
func (l Lanes) judgePast(from LanesFrom) heldPast {
	m, tl, then := from.Moment, from.Timeline, l.judging()
	past := heldPast{
		start: tl.Start, end: tl.End, columns: tl.Columns, nowColumn: tl.NowColumn(), key: from.viewKey(),
		read: heldReadingsOf(from.Readings), reach: from.reach(), summarised: from.summarisedDays(), policy: m.Policy(),
	}
	// Only the columns before now's are judged, every one of a week gone: the rest
	// come from the moment.
	judged := max(tl.Columns, 0)
	if now := tl.NowColumn(); now >= 0 {
		judged = now
	}
	all, key := from.readingsAll(), from.viewKey()
	read, firsts := status.Index(all), firstReadsOf(all)
	for _, a := range m.Accounts {
		p := pastOf{id: a.ID, tokenSet: a.TokenSet, reserve: a.Reserve, reserveHolds: a.ReserveHolds, told: from.told(a.ID), read: read}
		p.since = firsts.newSince(a.ID, tl)
		p.resets = read.Resets(a.ID, key)
		p.was = make([]status.Was, judged)
		for c := range p.was {
			at := tl.Moment(c)
			p.was[c] = then(m, a, p.read, past.reach, p.told, at)
		}
		past.accounts = append(past.accounts, p)
	}
	return past
}

type firstReads struct {
	of    map[string]time.Time
	first time.Time
}

// The readings are in no order: a tail carries each window's run in first.
func firstReadsOf(read []readings.Reading) firstReads {
	f := firstReads{of: make(map[string]time.Time)}
	for _, r := range read {
		if at, ok := f.of[r.Account]; !ok || r.At.Before(at) {
			f.of[r.Account] = r.At
		}
		if f.first.IsZero() || r.At.Before(f.first) {
			f.first = r.At
		}
	}
	return f
}

// Zero unless the readings reach back before the timeline: on a fresh install
// every account's begin inside it, and none is new.
func (f firstReads) newSince(id string, tl Timeline) time.Time {
	at, ok := f.of[id]
	if !ok || !f.first.Before(tl.Start) || !tl.holds(at) {
		return time.Time{}
	}
	return at
}

// The made-up readings are all before Kept, so putting them first keeps each
// account's oldest first.
func (from LanesFrom) readingsAll() []readings.Reading {
	summarised := from.summarised()
	if len(summarised) == 0 {
		return from.Readings
	}
	return slices.Concat(summarised, from.Readings)
}

func (from LanesFrom) summarisedDays() []string {
	var dates []string
	for _, s := range from.Days {
		if from.beforeKept(s.Day) {
			dates = append(dates, s.Day)
		}
	}
	return dates
}

// A zero Kept puts no day before it.
func (from LanesFrom) beforeKept(date string) bool {
	day, ok := dayfile.Civil(date)
	return ok && dayStartOf(day, from.Timeline.Start.Location()).Before(from.Kept)
}

// summarised makes up readings for the days whose real ones are gone: each
// window with room at the day's start, unless the day before left it at a
// limit, one at each reset, and a spent one at each limit.
func (from LanesFrom) summarised() []readings.Reading {
	var read []readings.Reading
	for _, s := range from.Days {
		if !from.beforeKept(s.Day) {
			continue
		}
		day, _ := dayfile.Civil(s.Day)
		start := dayStartOf(day, from.Timeline.Start.Location())
		for _, a := range s.Accounts {
			read = append(read, dayRead(a, start, read)...)
		}
	}
	return read
}

// before must hold the earlier days' readings, so days are taken oldest first.
func dayRead(a ledger.AccountDay, start time.Time, before []readings.Reading) []readings.Reading {
	var read []readings.Reading
	for _, key := range slices.Sorted(maps.Keys(a.Highest)) {
		if !leftAtLimit(before, a.Account, key) {
			read = append(read, readings.Reading{At: start, Account: a.Account, Key: key})
		}
	}
	for _, r := range a.Resets {
		read = append(read, readings.Reading{At: r.At, Account: a.Account, Key: r.Window})
	}
	for _, l := range a.Limits {
		read = append(read, readings.Reading{At: l.At, Account: a.Account, Key: l.Window, Utilization: 1, ResetsAt: l.ResetsAt, Status: quota.StatusRejected})
	}
	slices.SortStableFunc(read, byReadingTime)
	return read
}

func leftAtLimit(read []readings.Reading, id, key string) bool {
	for _, r := range slices.Backward(read) {
		if r.Account == id && r.Key == key {
			return r.Status == quota.StatusRejected
		}
	}
	return false
}

func byReadingTime(a, b readings.Reading) int {
	return a.At.Compare(b.At)
}
