package views

import (
	"time"

	"github.com/leeovery/switchboard/internal/status"
)

// PoolSpan is Graphs' pool room over its windows' span. Columns are empty where
// there's no pool, no such window or no known span.
type PoolSpan struct {
	Timeline Timeline
	Key      string
	Of       int
	Columns  []PoolRoomColumn

	then roomJudge
	past heldRoom
}

// Where there's nothing to draw, what was judged is held for when there is.
func (p PoolSpan) Look(from PoolRoomFrom) PoolSpan {
	m := from.Moment
	held := PoolSpan{then: p.then, past: p.past}
	pooled, ok := poolWindow(m, from.Key)
	if !ok {
		return held
	}
	tl, ok := poolSpanOf(m, from.Key, from.Columns)
	if !ok {
		return held
	}
	accounts, past, ok := p.past.stacked(pastFrom{moment: m, readings: from.Readings, through: from.ReadThrough, key: from.Key}, tl, p.then.orRoomThen())
	if !ok {
		return held
	}
	span := PoolSpan{Timeline: tl, Key: from.Key, Of: pooled.Of, Columns: make([]PoolRoomColumn, tl.Columns), then: p.then, past: past}
	rooms := make([]AccountRoom, len(accounts))
	for c := range span.Columns {
		for i, a := range accounts {
			rooms[i] = a.Rooms[c]
		}
		col := poolRoomOf(rooms)
		if col.Known {
			col.Used = status.PoolUsed(col.Room, span.Of)
		}
		span.Columns[c] = col
	}
	return span
}

func poolSpanOf(m status.Moment, key string, columns int) (Timeline, bool) {
	var start, end time.Time
	for _, id := range m.Pool().Accounts {
		a, _ := m.Account(id)
		w, _ := a.Window(key)
		if w.Length <= 0 {
			continue
		}
		reset := w.Start.Add(w.Length)
		if start.IsZero() || w.Start.Before(start) {
			start = w.Start
		}
		if reset.After(end) {
			end = reset
		}
	}
	return Timeline{Start: start, End: end, Columns: columns, Now: m.Now}, !start.IsZero()
}
