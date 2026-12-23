package views

import (
	"cmp"
	"errors"
	"io/fs"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/dayfile"
)

// The zero OldestDay is none known: no day is read back, and no oldest day's
// line drawn. Keep is dayfile.Forever for good.
type OldestDay struct {
	Day  LedgerDay
	Keep time.Duration
}

func ledgerKept(keep time.Duration) time.Duration {
	return cmp.Or(keep, config.DefaultLedgerKeep)
}

// A zero first means no lines yet. A zero keep is the config's default.
func OldestKept(first time.Time, keep time.Duration, now time.Time) OldestDay {
	keep = ledgerKept(keep)
	if first.IsZero() {
		first = now
	}
	oldest := OldestDay{Day: Today(first), Keep: keep}
	if kept, ok := dayfile.OldestKept(now, keep); ok && kept.After(oldest.Day.Start) {
		oldest.Day = Today(kept)
	}
	return oldest
}

func (o OldestDay) DayBefore(first LedgerDay) (LedgerDay, bool) {
	before := Today(dayfile.DayStart(first.Start, -1))
	if !o.keeps(before) {
		return LedgerDay{}, false
	}
	return before, true
}

func (o OldestDay) keeps(d LedgerDay) bool {
	return o.known() && o.kept(d.Date)
}

// Every day is kept where the oldest isn't known, as none can then be told as
// gone, unlike keeps.
func (o OldestDay) kept(date string) bool {
	return !o.known() || date >= o.Day.Date
}

type Begun struct {
	first time.Time
	known bool
}

// Holding nothing yet counts as beginning today, so a read held as the days
// turn holds nothing before the day it was made.
func BegunOf(first time.Time, err error, now time.Time) Begun {
	switch {
	case err == nil:
		return Begun{first: first, known: true}
	case errors.Is(err, fs.ErrNotExist):
		return Begun{first: dayfile.DayStart(now.Local(), 0), known: true}
	}
	return Begun{}
}

func linesBegunIn(l Ledger, now time.Time) Begun {
	first, err := l.FirstLinesDay(now)
	return BegunOf(first, err, now)
}

func (b Begun) Known() bool {
	return b.known
}

func (b Begun) Oldest(keep time.Duration, now time.Time) OldestDay {
	if !b.known {
		return OldestDay{}
	}
	return OldestKept(b.first, keep, now)
}

func (o OldestDay) reached(first LedgerDay) bool {
	return o.known() && !first.Start.After(o.Day.Start)
}

func (o OldestDay) known() bool {
	return o.Day.Date != ""
}
