package views

import (
	"cmp"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
)

type TokensPeriod string

const (
	TokensByWeek  TokensPeriod = ""
	TokensByDay   TokensPeriod = "day"
	TokensByMonth TokensPeriod = "month"
)

func (p TokensPeriod) Name() string {
	return cmp.Or(string(p), "week")
}

// Total is nil where nothing is recorded. PeriodCost is nil where no plan is known or they cost
// nothing.
type TokensPage struct {
	Periods    []TokenPeriod
	Total      *TokenPeriod
	PricesAsOf string
	PeriodCost *ledger.Picodollars
}

// SoFar is never set on a past period.
type TokenPeriod struct {
	First    string
	Versions int
	Tokens
	Worth
	Against
	ByAccount []AccountTokens
	ByModel   []ModelTokens
	ByAsker   []AskerTokens
	ByKind    []KindWorth
	SoFar     bool
}

// Over today it has no rows, only the Total, which one row would repeat.
func (p Past) TokensOver(period Period) TokensPage {
	today := dayfile.CivilOf(p.in.Now)
	span := period.spanAt(today, p.in.WeekStarts)
	from := p.counted(span.first).Format(time.DateOnly)
	page, held := p.tokensFrom(span, from, period.length.Rows())
	known := plans{accounts: p.in.Accounts, table: p.in.Prices}
	whole := tokenPeriodsOf(held, known, p.in.names(), p.versions(), from, period.shape(today, p.in.WeekStarts))
	if len(whole) == 1 && len(whole[0].ByAccount) > 0 {
		whole[0].SoFar = !span.gone
		page.Total = &whole[0]
	}
	if period.length == LengthToday {
		page.Periods = nil
	}
	return page
}

// The days returned are those the rows shown hold. Of a span gone, the row its last day cuts is
// priced to that day.
func (p Past) tokensFrom(span periodSpan, from string, rows TokensPeriod) (TokensPage, []Day) {
	last := span.last.Format(time.DateOnly)
	by := rows.shape(p.in.WeekStarts)
	if span.gone {
		by.end = last
	}
	today, _ := by.of(dayfile.DateOf(p.in.Now))
	known := plans{accounts: p.in.Accounts, table: p.in.Prices}
	days := between(p.days, from, last)
	all := tokenPeriodsOf(days, known, p.in.names(), p.versions(), from, by)
	var periods []TokenPeriod
	shown := make(map[string]bool, len(all))
	for _, t := range slices.Backward(all) {
		if len(t.ByAccount) > 0 {
			t.SoFar = !span.gone && t.First == today
			periods = append(periods, t)
			shown[t.First] = true
		}
	}
	held := slices.DeleteFunc(slices.Clone(days), func(d Day) bool {
		key, ok := by.key(d)
		return !ok || !shown[key]
	})
	whole := known.against(nil, priced{share: by.share, at: dayfile.DateOf(p.in.Now)})
	page := TokensPage{Periods: periods, PricesAsOf: p.in.Prices.AsOf}
	if whole.Ratio != nil {
		page.PeriodCost = whole.Cost
	}
	return page, held
}

// end, where set, is the last date any period is priced to.
type periodShape struct {
	of    func(date string) (string, bool)
	dates func(key string) (first, last string)
	share monthPart
	end   string
}

func (by periodShape) priced(key, from string) priced {
	first, last := by.dates(key)
	if by.end == "" || last <= by.end {
		return pricedOver(first, last, from, by.share)
	}
	// Both dates are written from days, so they parse.
	start, _ := dayfile.Civil(first)
	end, _ := dayfile.Civil(by.end)
	return pricedOver(first, by.end, from, daysOver(start, end))
}

func (by periodShape) key(d Day) (string, bool) {
	return by.of(d.Day)
}

// A day costs 12/365 of a month, a week 12/52.
func (p TokensPeriod) shape(weekStarts time.Weekday) periodShape {
	switch p {
	case TokensByDay:
		return periodShape{
			of:    func(date string) (string, bool) { _, ok := dayfile.Civil(date); return date, ok },
			dates: func(key string) (string, string) { return key, key },
			share: days(1),
		}
	case TokensByMonth:
		return periodShape{
			of: monthOf,
			dates: func(key string) (string, string) {
				first, _ := dayfile.MonthStart(key)
				return first.Format(time.DateOnly), first.AddDate(0, 1, -1).Format(time.DateOnly)
			},
			share: aMonth,
		}
	}
	return periodShape{
		of: weekDate(weekStarts),
		dates: func(key string) (string, string) {
			first, _ := dayfile.Civil(key)
			return key, first.AddDate(0, 0, 6).Format(time.DateOnly)
		},
		share: aWeek,
	}
}
