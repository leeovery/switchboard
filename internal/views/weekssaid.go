package views

import (
	"slices"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
)

const (
	NotEnoughWeeks = "not enough weeks yet"
	ReplayAsNow    = "as now: "
	ReplayOneFewer = "with one fewer: "
	ReplayTwoFewer = "with two fewer: "
	ReplayOneMore  = "with one more: "
	WithoutTheRest = "without it, the rest: "
)

func (c Capacity) Estimate(now time.Time) string {
	weeks := prose.Counted(c.Weeks, "whole week")
	if len(c.Judged) > 0 {
		if first, ok := dayfile.Civil(c.Judged[0]); ok {
			weeks += " since " + prose.DayMonthAt(now, first)
		}
	}
	return "an estimate, from replaying " + weeks + " with one account fewer or more"
}

func CountedWords(n int, noun string) status.Words {
	count := prose.Grouped(n)
	return status.Words{status.Figure(count), status.Plain(strings.TrimPrefix(prose.Counted(n, noun), count))}
}

func Headline(accounts int, verdict string) status.Words {
	return status.Words{status.Figure(prose.Number(accounts)), status.Plain(" is " + verdict)}
}

func ShortOn(n int) status.Words {
	return status.Words{status.Plain("short on "), shortCount(n)}
}

func shortCount(n int) status.Part {
	if n == 0 {
		return status.Plain("none")
	}
	return status.Figure(prose.Grouped(n))
}

func ShortOfWeeks(n, weeks int) status.Words {
	return slices.Concat(ShortOn(n), status.Words{status.Plain(" of ")}, CountedWords(weeks, "week"))
}

func OutOf(n, of int) status.Words {
	return status.Words{status.Figure(prose.Grouped(n)), status.Plain(" of "), status.Figure(prose.Grouped(of))}
}

func LimitHit(limits, weeks int) status.Words {
	return limitHit(limits, " of ", weeks)
}

func LimitHitOfTheLast(limits, weeks int) status.Words {
	return limitHit(limits, " of the last ", weeks)
}

func limitHit(limits int, of string, weeks int) status.Words {
	return slices.Concat(status.Words{status.Plain("limit hit "), status.Figure(prose.Grouped(limits)), status.Plain(of)},
		CountedWords(weeks, "week"))
}

func (p AccountsPage) WeeksShown(n int, now time.Time) string {
	if p.atNow() || p.ThisWeek {
		return "the last " + prose.Number(n) + " weeks"
	}
	return "the " + prose.Number(n) + " weeks to " + prose.DayAt(now, p.WholeTo)
}

func (p AccountsPage) LimitHitOver(limits, weeks int, now time.Time) (full, short status.Words) {
	if p.atNow() {
		return LimitHitOfTheLast(limits, weeks), LimitHit(limits, weeks)
	}
	to := status.Words{status.Plain(" to " + prose.DayAt(now, p.WholeTo))}
	return slices.Concat(limitHit(limits, " of the ", weeks), to), slices.Concat(LimitHit(limits, weeks), to)
}

// WholeTo is zero only at now.
func (p AccountsPage) atNow() bool {
	return p.WholeTo.IsZero()
}

func LimitHitOutOf(limits, weeks int) status.Words {
	return slices.Concat(status.Words{status.Plain("limit hit ")}, OutOf(limits, weeks))
}

func ShortOnOutOf(n, weeks int) status.Words {
	return slices.Concat(ShortOn(n), status.Words{status.Plain(" of "), status.Figure(prose.Grouped(weeks))})
}

func Left(share float64) status.Words {
	return status.Words{status.Figure(prose.Percent(share)), status.Plain(" left")}
}

func LeftOnAverage(share float64) status.Words {
	return append(LeftAtAReset(share), status.Plain(", on average"))
}

func LeftAtAReset(share float64) status.Words {
	return status.Words{status.Figure(prose.Percent(share)), status.Plain(" left at a reset")}
}

func ToDrop(name string) string {
	return name + " is the one to drop"
}

func DateNamed(date string) string {
	day, ok := dayfile.Civil(date)
	if !ok {
		return ""
	}
	return prose.Day(day)
}

func DaysInARow(days int) string {
	if days == 0 {
		return ""
	}
	return prose.Counted(days, "day")
}
