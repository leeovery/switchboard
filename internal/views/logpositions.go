package views

import (
	"slices"
	"time"
)

// LineKey identifies a line across tables built afresh. A request id alone
// isn't enough, as the router's ids start again each run, so the time it ran
// over tells them apart.
type LineKey struct {
	id    string
	kind  lineKind
	ran   runSpan
	place time.Time
}

type lineKind int

const (
	rowLine lineKind = iota
	ruleLine
	oldestLine
)

type runSpan struct {
	from, to time.Time
}

func runSpanOf(r RequestRow) runSpan {
	s := runSpan{from: r.At, to: r.At}
	if r.Took != nil {
		s.to = r.At.Add(*r.Took)
	}
	return s
}

func (s runSpan) meets(o runSpan) bool {
	return !s.from.After(o.to) && !o.from.After(s.to)
}

func (l LogLine) Key() LineKey {
	switch {
	case l.Rule != nil:
		return LineKey{id: l.Rule.Ended.Date + " " + l.Rule.Began.Date, kind: ruleLine}
	case l.Oldest != nil:
		return LineKey{id: l.Oldest.Day.Date, kind: oldestLine}
	}
	return LineKey{id: l.Row.Request, ran: runSpanOf(l.Row), place: l.place}
}

func (k LineKey) is(o LineKey) bool {
	return k.id == o.id && k.kind == o.kind && (k.kind != rowLine || k.ran.meets(o.ran))
}

// A line may sit where it arrived, up to arrivesWithin before it was sent.
func (t LogTable) Find(k LineKey) (int, bool) {
	at := 0
	if t.oldest != nil {
		if (LogLine{Oldest: t.oldest}).Key().is(k) {
			return 0, true
		}
		at = 1
	}
	days := []string{Today(k.place).Date, Today(k.place.Add(-arrivesWithin)).Date}
	for _, s := range t.sections {
		switch {
		case k.kind == ruleLine && s.rule != nil && (LogLine{Rule: s.rule}).Key().is(k):
			return at + s.start, true
		case k.kind != rowLine || !slices.Contains(days, s.day.Date):
			continue
		}
		if o, ok := s.find(k); ok {
			return at + s.start + o, true
		}
	}
	return 0, false
}

func (s tableSection) find(k LineKey) (int, bool) {
	earliest := k.place.Add(-arrivesWithin)
	from := s.rows.search(func(l *loggedLine) bool { return !l.place.Before(earliest) })
	for i, l := range s.rows.from(from) {
		if l.place.After(k.place) {
			break
		}
		if s.lined(i).Key().is(k) {
			return s.placeOf(i), true
		}
	}
	for j, p := range s.told {
		if (LogLine{Row: p.row, place: p.place}).Key().is(k) {
			o := p.before + j
			if s.rule != nil {
				o++
			}
			return o, true
		}
	}
	return 0, false
}

// Rows sit where they were sent, so an earlier one may have arrived later.
func (t LogTable) At(at time.Time) (int, bool) {
	found, first := -1, time.Time{}
	for i, l := range t.All() {
		if l.IsRow() && !l.Row.At.Before(at) && (found < 0 || l.Row.At.Before(first)) {
			found, first = i, l.Row.At
		}
	}
	return found, found >= 0
}

// It holds no row of the table.
type LogMark struct {
	first LedgerDay
	seq   int
	told  []LineKey
}

func (t LogTable) Mark() LogMark {
	return LogMark{first: t.lines.first, seq: t.lines.read.seq, told: t.told}
}

// A day read back again since the mark, as for another filter, counts only the
// lines taken in after that read (backTo): the older ones were there before. A
// late line taken onto the day in between is missed.
func (t LogTable) NewSince(m LogMark) int {
	n := 0
	for _, d := range t.lines.read.days {
		if d.day.Date < m.first.Date || d.day.Date < t.lines.first.Date {
			continue
		}
		since := max(m.seq, d.backTo)
		from := d.lines.search(func(l *loggedLine) bool { return l.seq > since })
		for _, l := range d.lines.from(from) {
			k := LineKey{id: l.row.Request, ran: runSpanOf(l.row)}
			if t.lines.filter.hiding(&l.row) == notHidden && !m.toldOf(k) {
				n++
			}
		}
	}
	for _, s := range t.sections {
		for _, p := range s.told {
			if m.first.Holds(p.day.Start) && !m.toldOf(LineKey{id: p.row.Request, ran: runSpanOf(p.row)}) {
				n++
			}
		}
	}
	return n
}

func (m LogMark) toldOf(k LineKey) bool {
	return slices.ContainsFunc(m.told, func(o LineKey) bool { return o.is(k) })
}

func (l LogLine) IsRow() bool {
	return l.Rule == nil && l.Oldest == nil
}

func (t LogTable) FilledFrom(rows int) (LedgerDay, bool) {
	n := 0
	for _, s := range slices.Backward(t.sections) {
		n += s.n
		if s.rule != nil && n-1 >= rows || s.rule == nil && n >= rows {
			return s.day, true
		}
	}
	return LedgerDay{}, false
}
