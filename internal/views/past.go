package views

import (
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
)

type Past struct {
	in   HistoryInput
	days []Day
}

// NewPast takes the summaries oldest first. in.Began is given, never taken from
// the days, as the first held needn't be the ledger's first. in.Ledger goes
// unread.
func NewPast(in HistoryInput, days []ledger.Summary) Past {
	in.read = in.Now
	today := dayfile.DateOf(in.Now)
	v := versions{table: in.Prices, family: in.Family}
	return Past{in: in, days: pricedDays(days, in, today, v)}
}

// Since replaces the days from the first given on and prices only those, so a
// look that reads today alone prices today alone.
func (p Past) Since(days []ledger.Summary, now time.Time) Past {
	p.in.Now = now
	// The days held keep the time they were read at.
	if len(days) == 0 {
		return p
	}
	p.in.read = now
	today := dayfile.DateOf(now)
	before, _ := splitAt(p.days, days[0].Day)
	p.days = slices.Concat(before, pricedDays(days, p.in, today, p.versions()))
	return p
}

func (p Past) Begun(began time.Time) Past {
	p.in.Began = began
	return p
}

func (p Past) Year(ask YearAsk) YearPage {
	return p.year(ask)
}

func (p Past) Versions() []string {
	span := yearSpanOf(0, dayfile.CivilOf(p.in.Now), p.in.WeekStarts)
	return between(p.days, span.first, span.last).versions(p.versions())
}

func (p Past) versions() versions {
	return versions{table: p.in.Prices, family: p.in.Family}
}

func (p Past) counted(first time.Time) time.Time {
	return begunFrom(first, p.in.Began)
}

func begunFrom(first, began time.Time) time.Time {
	if began.IsZero() {
		return first
	}
	day, _ := dayfile.Civil(begunOn(first.Format(time.DateOnly), began))
	return day
}

// The one rule of where counting begins, for every page and history. A zero
// began isn't known.
func begunOn(first string, began time.Time) string {
	return max(first, beganOn(began))
}

func beganOn(began time.Time) string {
	if began.IsZero() {
		return ""
	}
	return dayfile.DateOf(began)
}

func (p Past) Summaries(first, last time.Time) []ledger.Summary {
	var held []ledger.Summary
	for _, d := range between(p.days, first.Format(time.DateOnly), last.Format(time.DateOnly)) {
		held = append(held, d.Summary)
	}
	return held
}

func (p Past) Days() DaysPage {
	return daysPageOf(p.in, p.days)
}
