package viewstest

import (
	"time"

	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/views"
)

// LogReading is the Log's read and the session store beside it, as the watch
// keeps them.
type LogReading struct {
	Read views.LogRead
	Held views.HeldSessions
}

func ReadingLog(prices ledger.Table) LogReading {
	return LogReading{Read: views.ReadLog(prices), Held: views.HoldSessions(prices)}
}

// ReadLog takes in every line of a day at once, as the Log does today's on
// opening, with a stream that told nothing.
func ReadLog(l views.LedgerSessions, lines []ledger.Held, prices ledger.Table, now time.Time) LogReading {
	return ReadingLog(prices).Took(l, lines, true, views.Stream{}, now)
}

// Took takes lines in as a read of the ledger's tail does: today's as the
// tail's gain, each earlier day's as that day read again whole.
func (r LogReading) Took(l views.LedgerSessions, lines []ledger.Held, whole bool, s views.Stream, now time.Time) LogReading {
	today := views.Today(now)
	var gained []ledger.Held
	days := make(map[string][]ledger.Held)
	for _, h := range lines {
		if date := views.Today(h.At).Date; date != today.Date {
			days[date] = append(days[date], h)
			continue
		}
		gained = append(gained, h)
	}
	recorded := views.RecordsOf(lines)
	want := views.StreamWanted(s)
	want.Log = r.Read.Wanted(s, recorded)
	held, gains := r.Held.Fed(l, views.Took(gained, days), want, now)
	return LogReading{Read: r.Read.Taken(recorded, whole, views.LogTaking{Held: held, Gains: gains, Stream: s, Now: now}), Held: held}
}
