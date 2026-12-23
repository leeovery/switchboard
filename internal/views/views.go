// Package views builds each view's data, one function a view, so a dashboard page and its data verb
// never disagree. It opens nothing itself: it reads through the readers it's given.
package views

import (
	"encoding/json"
	"iter"
	"time"

	"github.com/leeovery/switchboard/internal/events"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/readings"
)

type LedgerDays interface {
	Days(from time.Time) []ledger.Summary
}

// LedgerHeld gives only the summaries already held, summarising none from lines.
type LedgerHeld interface {
	// It reports false where one of the days has lines but no standing summary, as today does.
	DaysHeldOn(dates []string) ([]ledger.Summary, bool)
}

type LedgerStart interface {
	// FirstDay fails where the ledger holds none.
	FirstDay(now time.Time) (time.Time, error)
}

type Ledger interface {
	LedgerDays
	LedgerDates
	LedgerHeld
	// Today gives today's lines since mark; afresh means they're all of today's, and those read
	// before must be let go.
	Today(mark ledger.Mark) (lines []ledger.Held, next ledger.Mark, afresh bool)
	// Day reads the whole day at each call, oldest first. Today and Day keep none of the lines'
	// JSON.
	Day(date string) []ledger.Held
	// DaySide reports false where no head of that version stands, so the day's lines are read
	// instead.
	DaySide(date string, body int) (json.RawMessage, bool)
	// The first day Day can read back to, past summaries of pruned days. It fails with
	// fs.ErrNotExist where no day has lines.
	FirstLinesDay(now time.Time) (time.Time, error)
	LedgerSession
	LedgerSessions
}

type LedgerSession interface {
	// Newest first, read only as far as the caller goes on. With spans, only days that may hold
	// lines in them are read, and lines that arrived before a span may come too. With none, every
	// day whole.
	Session(id string, within ...ledger.Span) iter.Seq[ledger.Held]
	LedgerRows
}

type LedgerRows interface {
	// It reports false where no head's rows stand, so the day's lines are read instead.
	DayRows(date string, body int) (ledger.DayRows, bool)
	// RowChunk fails where the chunk fails its CRC.
	RowChunk(date string, chunk ledger.RowsChunk) ([]byte, error)
}

type LedgerSessions interface {
	// Sessions gives today's sessions and those named, each resting on the newest digest state that
	// stands, or the one rest gives, with its lines after it up to now, oldest first. A non-nil in
	// keeps each to its pool's work. take, if set, is handed every line read, of any session, with
	// its file's date.
	Sessions(in ledger.RoutedIn, ids []string, rest func(id string) ledger.Rest, take func(date string, l ledger.Line)) map[string]ledger.SessionFrom
	// SessionsOf reads only the days of the sessions named.
	SessionsOf(in ledger.RoutedIn, ids []string, rest func(id string) ledger.Rest, take func(date string, l ledger.Line)) map[string]ledger.SessionFrom
}

type Readings interface {
	Between(from, to time.Time) iter.Seq[readings.Reading]
	// Tail's first call reads the readings whole, later ones only what was gained, with each
	// window's run from from carried in, so a hold begun before start is seen. A read isn't safe
	// for concurrent use.
	Tail(from, start, end time.Time) func() []readings.Reading
	// FirstDay fails with fs.ErrNotExist where the history holds none.
	FirstDay() (time.Time, error)
}

type Events interface {
	Between(from, to time.Time) iter.Seq[events.Line]
	// FirstDay fails with fs.ErrNotExist where no events were filed.
	FirstDay() (time.Time, error)
}
