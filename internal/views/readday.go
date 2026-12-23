package views

import (
	"slices"

	"github.com/leeovery/switchboard/internal/ledger"
)

// ReadDay reads a day from its rows, or from its lines where the rows don't stand or won't read.
// Both give the same day, because a day's rows are exactly its lines' records, in Day's order.
// Through a filter or a pool, the day holds every record the filter keeps in the pool, in order,
// and may hold others it drops. A pool's read holds no other pool's record.
func ReadDay(l Ledger, date string, through LogFilter, p PoolRead) LogDay {
	through = through.through()
	day := readThrough(l, date, through, p)
	day.through, day.date = through, date
	return day
}

func readThrough(l Ledger, date string, through LogFilter, p PoolRead) LogDay {
	if !mayHold(l, date, through, p) {
		// Empty, not nil, as RecordsOf gives for no lines.
		return LogDay{records: []lineRecord{}}
	}
	if day, ok := restoredDay(l, date, through, p); ok {
		return day
	}
	return RecordsOf(p.Held(l.Day(date)))
}

// Without a filter it asks only the summaries the ledger holds, so a day with none, today's among
// them, isn't summarised from its lines just to be skipped.
func mayHold(l Ledger, date string, through LogFilter, p PoolRead) bool {
	if through.whole() {
		return p.mayHoldOn(l, date)
	}
	return through.mayKeepOn(p.Dates(l), date)
}

// It reports false, never part of the day, where the rows don't stand or a meta or chunk won't
// read.
func restoredDay(l LedgerRows, date string, through LogFilter, p PoolRead) (LogDay, bool) {
	chunks, ok := chunksThrough(l, date, through, p)
	if !ok {
		return LogDay{}, false
	}
	// Empty, not nil, as RecordsOf gives for no lines.
	records, ok := restoredChunks(l, date, chunks, []lineRecord{})
	if !p.every() {
		records = slices.DeleteFunc(records, func(r lineRecord) bool { return !p.keeps(r.pool) })
	}
	return LogDay{records: records}, ok
}

func chunksThrough(l LedgerRows, date string, through LogFilter, p PoolRead) ([]ledger.RowsChunk, bool) {
	if through.whole() && p.every() {
		rows, ok := l.DayRows(date, RowsVersion)
		return rows.Chunks, ok
	}
	return chunksMeeting(l, date, func(m *chunkMeta) bool { return m.holdsPool(p) && m.mayKeep(through) })
}

func chunksMeeting(l LedgerRows, date string, meets func(m *chunkMeta) bool) ([]ledger.RowsChunk, bool) {
	rows, ok := l.DayRows(date, RowsVersion)
	if !ok {
		return nil, false
	}
	var meeting []ledger.RowsChunk
	for _, c := range rows.Chunks {
		meta, err := chunkMetaOf(c.Meta)
		if err != nil {
			return nil, false
		}
		if meets(&meta) {
			meeting = append(meeting, c)
		}
	}
	return meeting, true
}

// A chunk that restores other than the count in the head fails the whole read, so the caller reads
// the day's lines instead, never part of them.
func restoredChunks(l LedgerRows, date string, chunks []ledger.RowsChunk, records []lineRecord) ([]lineRecord, bool) {
	// Room grows with the rows read, not by the counts in the head, which a head edited by hand can
	// make as large as it likes.
	for _, c := range chunks {
		data, err := l.RowChunk(date, c)
		if err != nil {
			return nil, false
		}
		from := len(records)
		if records, err = restoredRows(records, data); err != nil || len(records)-from != c.Count {
			return nil, false
		}
	}
	return records, true
}
