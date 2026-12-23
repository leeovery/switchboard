package views_test

import (
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/views"
)

func TestEachPeriodBeginsOnItsFirstDay(t *testing.T) {
	thursday := time.Date(2026, 10, 1, 14, 42, 7, 0, time.Local)
	tests := []struct {
		name   string
		period views.Length
		now    time.Time
		starts time.Weekday
		want   time.Time
	}{
		{name: "today", period: views.LengthToday, now: thursday, starts: time.Monday, want: on("2026-10-01")},
		{name: "this week from Monday", period: views.LengthThisWeek, now: thursday, starts: time.Monday, want: on("2026-09-28")},
		{name: "this week from Sunday", period: views.LengthThisWeek, now: thursday, starts: time.Sunday, want: on("2026-09-27")},
		{name: "30 days", period: views.LengthThirtyDays, now: thursday, starts: time.Monday, want: on("2026-09-02")},
		{name: "12 weeks from Monday", period: views.LengthTwelveWeeks, now: thursday, starts: time.Monday, want: on("2026-07-13")},
		{name: "12 weeks from Sunday", period: views.LengthTwelveWeeks, now: thursday, starts: time.Sunday, want: on("2026-07-12")},
		{name: "today at a second to midnight", period: views.LengthToday, now: on("2026-10-02").Add(-time.Second), starts: time.Monday, want: on("2026-10-01")},
		{name: "today at a second after midnight", period: views.LengthToday, now: on("2026-10-02").Add(time.Second), starts: time.Monday, want: on("2026-10-02")},
		{name: "this week at midnight on its first day", period: views.LengthThisWeek, now: on("2026-10-05"), starts: time.Monday, want: on("2026-10-05")},
		{name: "this week a second before its first day", period: views.LengthThisWeek, now: on("2026-10-05").Add(-time.Second), starts: time.Monday, want: on("2026-09-28")},
		{name: "12 months", period: views.LengthTwelveMonths, now: thursday, starts: time.Monday, want: on("2025-10-02")},
		{name: "12 months at a second after midnight", period: views.LengthTwelveMonths, now: on("2026-10-02").Add(time.Second), starts: time.Monday, want: on("2025-10-03")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.period.Now().From(tt.now, tt.starts); !got.Equal(tt.want) {
				t.Errorf("%q.Now().From(%v, %v) = %v, want %v", tt.period, tt.now, tt.starts, got, tt.want)
			}
		})
	}
}

func TestEachPeriodIsNamedTitledAndPriced(t *testing.T) {
	tests := []struct {
		period                    views.Length
		name, title, unit, within string
	}{
		{period: views.LengthToday, name: "today", title: "TODAY", unit: "day", within: "today"},
		{period: views.LengthThisWeek, name: "this week", title: "THIS WEEK", unit: "week", within: "this week"},
		{period: views.LengthThirtyDays, name: "30 days", title: "LAST 30 DAYS", unit: "month", within: "in the last 30 days"},
		{period: views.LengthTwelveWeeks, name: "12 weeks", title: "LAST 12 WEEKS", unit: "12 weeks", within: "in the last 12 weeks"},
		{period: views.LengthTwelveMonths, name: "12 months", title: "LAST 12 MONTHS", unit: "12 months", within: "in the last 12 months"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := [4]string{tt.period.Name(), tt.period.Title(), tt.period.Unit(), tt.period.Within()}
			if want := [4]string{tt.name, tt.title, tt.unit, tt.within}; got != want {
				t.Errorf("%q is named, titled, priced and said within %q, want %q", tt.period, got, want)
			}
			if !tt.period.Known() {
				t.Errorf("%q isn't known", tt.period)
			}
		})
	}
	if views.Length("a fortnight").Known() {
		t.Error("a period read back that isn't one is known")
	}
	if got, want := len(views.Lengths()), len(tests); got != want {
		t.Errorf("there are %d periods, want %d, each named here", got, want)
	}
}

func TestALengthsPeriodNowIsOfThatLength(t *testing.T) {
	seen := map[views.Period]views.Length{}
	for _, length := range views.Lengths() {
		period := length.Now()
		if got := period.Length(); got != length {
			t.Errorf("%q.Now() is of %q", length, got)
		}
		if other, ok := seen[period]; ok {
			t.Errorf("%q.Now() is %q.Now()", length, other)
		}
		seen[period] = length
	}
}

func TestThePeriodStepsShorterAndLongerStoppingAtTheEnds(t *testing.T) {
	tests := []struct {
		period          views.Length
		shorter, longer views.Length
		shortened       bool
		lengthened      bool
	}{
		{period: views.LengthToday, shorter: views.LengthToday, longer: views.LengthThisWeek, lengthened: true},
		{period: views.LengthThisWeek, shorter: views.LengthToday, shortened: true, longer: views.LengthThirtyDays, lengthened: true},
		{period: views.LengthThirtyDays, shorter: views.LengthThisWeek, shortened: true, longer: views.LengthTwelveWeeks, lengthened: true},
		{period: views.LengthTwelveWeeks, shorter: views.LengthThirtyDays, shortened: true, longer: views.LengthTwelveMonths, lengthened: true},
		{period: views.LengthTwelveMonths, shorter: views.LengthTwelveWeeks, shortened: true, longer: views.LengthTwelveMonths},
	}
	for _, tt := range tests {
		t.Run(tt.period.Name(), func(t *testing.T) {
			if got, ok := tt.period.Stepped(-1); got != tt.shorter || ok != tt.shortened {
				t.Errorf("%q.Stepped(-1) = %q, %v, want %q, %v", tt.period, got, ok, tt.shorter, tt.shortened)
			}
			if got, ok := tt.period.Stepped(1); got != tt.longer || ok != tt.lengthened {
				t.Errorf("%q.Stepped(1) = %q, %v, want %q, %v", tt.period, got, ok, tt.longer, tt.lengthened)
			}
		})
	}
}

func TestTwelveMonthsAreTheYearsLastTwelveMonths(t *testing.T) {
	tests := []struct {
		name        string
		now         time.Time
		first, last string
	}{
		{name: "a Thursday", now: on("2026-10-01").Add(14 * time.Hour), first: "2025-10-02", last: "2026-10-01"},
		{name: "in a week begun mid-month", now: on("2026-10-15").Add(9 * time.Hour), first: "2025-10-16", last: "2026-10-15"},
		{name: "on the first of a month", now: on("2027-03-01").Add(time.Hour), first: "2026-03-02", last: "2027-03-01"},
		{name: "on a 29 February", now: on("2028-02-29").Add(12 * time.Hour), first: "2027-03-01", last: "2028-02-29"},
		{name: "on the day after a 29 February", now: on("2028-03-01").Add(12 * time.Hour), first: "2027-03-02", last: "2028-03-01"},
		{name: "on a 28 February, from the 29th a year back", now: on("2029-02-28").Add(12 * time.Hour), first: "2028-02-29", last: "2029-02-28"},
	}
	for _, tt := range tests {
		for _, starts := range []time.Weekday{time.Monday, time.Sunday, time.Wednesday} {
			t.Run(tt.name+" from "+starts.String(), func(t *testing.T) {
				first, last := views.LengthTwelveMonths.Spans(tt.now, starts)
				yearFirst, yearLast := views.YearsTwelveMonths(tt.now, starts)
				if got, want := [2]string{first, last}, [2]string{tt.first, tt.last}; got != want {
					t.Errorf("12 months at %v run %v, want %v", tt.now, got, want)
				}
				if got, want := [2]string{first, last}, [2]string{yearFirst, yearLast}; got != want {
					t.Errorf("12 months at %v run %v, the Year's %v", tt.now, got, want)
				}
			})
		}
	}
}

func TestAPeriodsPlansArePricedWhole(t *testing.T) {
	ultra, _ := ledger.Pricing.Plan("ultra")
	monthly := ultra.Price("2026-10-05")
	tests := []struct {
		name   string
		period views.Length
		now    time.Time
		want   string
	}{
		{name: "today", period: views.LengthToday, now: on("2026-10-05").Add(time.Hour), want: "$7"},
		{name: "this week on its first day", period: views.LengthThisWeek, now: on("2026-10-05").Add(time.Hour), want: "$46"},
		{name: "this week on its last day", period: views.LengthThisWeek, now: on("2026-10-11").Add(time.Hour), want: "$46"},
		{name: "30 days", period: views.LengthThirtyDays, now: on("2026-10-05").Add(time.Hour), want: "$200"},
		{name: "12 weeks", period: views.LengthTwelveWeeks, now: on("2026-10-05").Add(time.Hour), want: "$554"},
		{name: "12 months", period: views.LengthTwelveMonths, now: on("2026-10-05").Add(time.Hour), want: "$2,400"},
		{name: "12 months holding a 29 February", period: views.LengthTwelveMonths, now: on("2028-03-01").Add(time.Hour), want: "$2,400"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			days := daysTo(tt.now.AddDate(-1, -1, 0).Format(time.DateOnly), tt.now)
			in := input(days)
			in.Now = tt.now
			plan := views.NewPast(in, days).Accounts(tt.period.Now()).Rows[0].Plan
			if plan.Price == nil || *plan.Price != monthly || plan.Cost == nil || plan.Cost.GroupedDollars() != tt.want {
				t.Errorf("work's plan over %s costs %v of %v a month, want %s of %v", tt.name, plan.Cost, plan.Price, tt.want, monthly)
			}
		})
	}
}

// A window with no length counts as an hour's: 8,785 in 366 days that begin
// part-way through one.
func TestLimitsAreHitAtMostOnceAWindowOverTheLongestPeriod(t *testing.T) {
	for key, want := range map[string]int{"5h": 1758, "7d": 54, "7d_oi": 54, "1d": 367, "session": 8785} {
		if got := views.LimitsHitMost(key); got != want {
			t.Errorf("LimitsHitMost(%q) = %d, want %d", key, got, want)
		}
	}
}

func TestLimitsHitMostIsTheMostWindows366DaysTouch(t *testing.T) {
	span := 366 * 24 * time.Hour
	for key, length := range map[string]time.Duration{"5h": 5 * time.Hour, "7d": 7 * 24 * time.Hour, "1d": 24 * time.Hour} {
		most := 0
		for offset := time.Duration(0); offset < length; offset += time.Minute {
			// From the window the days begin in to the one holding their last minute.
			most = max(most, int((offset+span-time.Minute)/length)+1)
		}
		if got := views.LimitsHitMost(key); got != most {
			t.Errorf("LimitsHitMost(%q) = %d, but 366 days touch %d windows at most", key, got, most)
		}
	}
}
