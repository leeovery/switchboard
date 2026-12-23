package ledger

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"iter"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/readings"
)

// It reads as a Follower of a ledger with no lines.
type Empty struct {
	now  func() time.Time
	caps Caps
}

func NewEmpty(now func() time.Time, caps Caps) Empty {
	return Empty{now: now, caps: caps}
}

func (e Empty) Days(time.Time) []Summary {
	now := e.now()
	// Span gives only dates, so Summarise can't fail.
	today, _ := Summarise(dayfile.Span(now, now)[0], func(func(Line) bool) {}, readings.Empty{}.Between, nil, e.caps, now)
	return []Summary{today}
}

func (e Empty) DaysOn(dates []string) []Summary {
	if !slices.Contains(dates, dayfile.DateOf(e.now())) {
		return nil
	}
	return e.Days(e.now())
}

func (Empty) DaysHeldOn([]string) ([]Summary, bool) {
	return nil, true
}

// It's afresh for the zero Mark, as a Follower's first read is.
func (Empty) Today(mark Mark) (lines []Held, next Mark, afresh bool) {
	return nil, Mark{gen: 1}, mark == Mark{}
}

func (Empty) Day(string) []Held {
	return nil
}

func (Empty) DaySide(string, int) (json.RawMessage, bool) {
	return nil, false
}

func (Empty) DayRows(string, int) (DayRows, bool) {
	return DayRows{}, false
}

func (Empty) RowChunk(date string, _ RowsChunk) ([]byte, error) {
	return nil, fmt.Errorf("a chunk of the rows of %s: %w", date, fs.ErrNotExist)
}

func (Empty) FirstLinesDay(time.Time) (time.Time, error) {
	return time.Time{}, errNoLines
}

func (Empty) Session(string, ...Span) iter.Seq[Held] {
	return func(func(Held) bool) {}
}

func (Empty) Sessions(RoutedIn, []string, func(string) Rest, func(string, Line)) map[string]SessionFrom {
	return map[string]SessionFrom{}
}

func (Empty) SessionsOf(RoutedIn, []string, func(string) Rest, func(string, Line)) map[string]SessionFrom {
	return map[string]SessionFrom{}
}
