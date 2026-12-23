package views

import (
	"iter"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
)

// From a day read raw it carries the line, decoded only once the turn takes it; from a day's rows,
// the record.
type readLine struct {
	flight
	facts turnFacts
	line  ledger.Line
	rec   *lineRecord
}

func rawLine(l ledger.Line) readLine {
	return readLine{flight: flightOf(&l), facts: turnFactsOf(&l), line: l}
}

func restoredLine(r *lineRecord) readLine {
	return readLine{flight: r.flight, facts: r.turnFacts(), rec: r}
}

func (l *readLine) record() lineRecord {
	if l.rec != nil {
		return *l.rec
	}
	return lineRecordOf(&l.line)
}

// Newest first.
func (w worked) linesOfTurn(l LedgerSession, t *turnTally) iter.Seq[readLine] {
	spans := w.turnSpans(t)
	if spans == nil {
		return turnDays{}.read(l.Session(w.h.id))
	}
	days := turnDaysOf(l, w.h.id, spans[0], spans[1])
	return days.read(l.Session(w.h.id, days.rawSpans()...))
}

type turnDays struct {
	turn, horizon ledger.Span
	rowDays       []dayfile.Bounds
	restored      []lineRecord
}

// The turn's days before the horizon's are read from their rows where those stand. The horizon's
// days, today's among them, and the rest are read raw.
func turnDaysOf(l LedgerRows, id string, turn, horizon ledger.Span) turnDays {
	d := turnDays{turn: turn, horizon: horizon}
	before := dayfile.DateOf(horizon.From)
	for _, date := range slices.Backward(dayfile.Span(turn.From, turn.To)) {
		if date >= before {
			continue
		}
		if records, ok := rowsOfTurn(l, id, date, turn); ok {
			day, _ := dayfile.DayBounds(date)
			d.rowDays, d.restored = append(d.rowDays, day), append(d.restored, records...)
		}
	}
	return d
}

// Only chunks whose meta may hold a line of the turn are read. False has the day read raw.
func rowsOfTurn(l LedgerRows, id, date string, turn ledger.Span) ([]lineRecord, bool) {
	meeting, ok := chunksMeeting(l, date, func(m *chunkMeta) bool { return m.meets(id, turn) })
	if !ok {
		return nil, false
	}
	records, ok := restoredChunks(l, date, meeting, nil)
	if !ok {
		return nil, false
	}
	records = slices.DeleteFunc(records, func(r lineRecord) bool { return r.session != id })
	slices.Reverse(records)
	return records, true
}

func (d turnDays) rawSpans() []ledger.Span {
	var spans []ledger.Span
	from := d.turn.From
	for _, day := range slices.Backward(d.rowDays) {
		if from.Before(day.Start) {
			// A span includes its end instant, so this one stops a nanosecond before the day.
			spans = append(spans, ledger.Span{From: from, To: day.Start.Add(-time.Nanosecond)})
		}
		from = day.End
	}
	if !from.After(d.turn.To) {
		spans = append(spans, ledger.Span{From: from, To: d.turn.To})
	}
	return append(spans, d.horizon)
}

// Each line is given once, by the day it arrived on: a raw line of a day read from rows, held in a
// neighbouring day's file, is skipped.
func (d turnDays) read(raw iter.Seq[ledger.Held]) iter.Seq[readLine] {
	return func(yield func(readLine) bool) {
		restored := d.restored
		restoredAfter := func(at instant) bool {
			for ; len(restored) > 0 && restored[0].at.compare(at) > 0; restored = restored[1:] {
				if !yield(restoredLine(&restored[0])) {
					return false
				}
			}
			return true
		}
		for held := range raw {
			if d.fromRows(held.At) {
				continue
			}
			if !restoredAfter(instantOf(held.At)) || !yield(rawLine(held.Line)) {
				return
			}
		}
		restoredAfter(unsealed)
	}
}

func (d turnDays) fromRows(at time.Time) bool {
	for _, day := range d.rowDays {
		if day.Holds(at) {
			return true
		}
	}
	return false
}
