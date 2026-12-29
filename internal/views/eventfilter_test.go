package views_test

import (
	"fmt"
	"iter"
	"maps"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/events"
	"github.com/leeovery/switchboard/internal/pace"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
	"github.com/leeovery/switchboard/internal/views/viewstest"
)

var filtered = []status.Event{
	{ID: 1, At: october(7, 9, 0), Kind: status.EventStarted, Account: "side", Session: older, Reason: status.ReasonNew},
	{ID: 2, At: october(7, 9, 30), Kind: status.EventMoved, Session: older, Model: opus, From: "side", To: "work", Reason: "moved: side is at its reserve"},
	{ID: 3, At: october(7, 10, 0), Kind: status.EventCap, Account: "work", Windows: []string{"5h"}, Reserve: 0.05},
	{ID: 4, At: october(7, 10, 30), Kind: status.EventPin, Account: "work", Accounts: []string{"work", "side", "personal"}, By: "cli"},
	{ID: 5, At: october(7, 11, 0), Kind: status.EventPin, Account: "side", Session: mover, By: "dashboard"},
	{ID: 6, At: october(7, 11, 30), Kind: status.EventAuto, Accounts: []string{"work", "side", "personal"}, By: "dashboard"},
	{ID: 7, At: october(7, 12, 0), Kind: status.EventHealth, Reason: "most requests failing"},
	{ID: 8, At: october(7, 12, 30), Kind: status.EventRestart, Reason: status.RestartForConfig},
	{ID: 9, At: october(7, 12, 45), Kind: status.EventPaced, Session: mover, Advice: pace.AdviceEase, Used: 0.0095, ComeTo: 0.0078},
}

func filteredBy(f views.EventFilter) views.EventsTable {
	newestFirst := slices.Clone(filtered)
	slices.Reverse(newestFirst)
	read := views.ReadEvents(nil, now, now).Look(liveAt(newestFirst, now), october(7, 8, 0))
	return views.LogEvents(views.LogEventSources{From: now, Events: read, Filter: f, Now: now})
}

func TestTheEventFilterKeepsThoseTickedOrEveryOneWhereNoneIs(t *testing.T) {
	tests := []struct {
		name   string
		filter views.EventFilter
		want   []int
	}{
		{name: "nothing ticked", want: []int{1, 2, 3, 4, 5, 6, 7, 8, 9}},
		{name: "a kind", filter: views.EventFilter{Kinds: []string{status.EventCap}}, want: []int{3}},
		{name: "the paces told", filter: views.EventFilter{Kinds: []string{status.EventPaced}}, want: []int{9}},
		{name: "two kinds", filter: views.EventFilter{Kinds: []string{status.EventStarted, status.EventMoved}}, want: []int{1, 2}},
		{name: "an account a move left", filter: views.EventFilter{Accounts: []string{"side"}}, want: []int{1, 2, 4, 5, 6}},
		{name: "an account the global pin alone names", filter: views.EventFilter{Accounts: []string{"personal"}}, want: []int{4, 6}},
		{name: "two accounts", filter: views.EventFilter{Accounts: []string{"personal", "work"}}, want: []int{2, 3, 4, 6}},
		{name: "a session", filter: views.EventFilter{Sessions: []string{older}}, want: []int{1, 2}},
		{name: "a session's own pin and the pace it was told", filter: views.EventFilter{Sessions: []string{mover}}, want: []int{5, 9}},
		{name: "a kind and an account", filter: views.EventFilter{Kinds: []string{status.EventPin}, Accounts: []string{"side"}}, want: []int{4, 5}},
		{name: "a kind and a session", filter: views.EventFilter{Kinds: []string{status.EventMoved}, Sessions: []string{older}}, want: []int{2}},
		{name: "choices none keeps", filter: views.EventFilter{Kinds: []string{status.EventCap}, Sessions: []string{older}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []int
			for _, row := range filteredBy(tt.filter).Rows {
				got = append(got, row.Key.ID)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("the filter %+v shows events %v, want %v", tt.filter, got, tt.want)
			}
		})
	}
}

func TestTodaysEventsAreCountedByKindAccountAndSession(t *testing.T) {
	c := filteredBy(views.EventFilter{Accounts: []string{"personal"}}).Today
	want := views.EventCount{
		All: 9, Shown: 2,
		Kinds: map[string]int{
			status.EventStarted: 1, status.EventMoved: 1, status.EventCap: 1, status.EventPin: 2, status.EventAuto: 1,
			status.EventHealth: 1, status.EventRestart: 1, status.EventPaced: 1,
		},
		Accounts: map[string]int{"work": 4, "side": 5, "personal": 2},
		Sessions: map[string]int{older: 2, mover: 2},
	}
	if c.All != want.All || c.Shown != want.Shown || c.Hidden() != 7 ||
		!maps.Equal(c.Kinds, want.Kinds) || !maps.Equal(c.Accounts, want.Accounts) || !maps.Equal(c.Sessions, want.Sessions) {
		t.Errorf("today's events count %+v, hiding %d; want %+v, hiding 7", c, c.Hidden(), want)
	}
}

func TestTodaysEventsCountAsTheRowsOfTodayAtEachHardMoment(t *testing.T) {
	for _, hm := range viewstest.EventMoments() {
		t.Run(hm.Name, func(t *testing.T) {
			table := eventsOf(hm, eventsRead(hm, filedIn(t, hm)))
			c, today := table.Today, views.Today(hm.Now)
			var rows, sessioned, named int
			for _, row := range table.Rows {
				if today.Holds(row.At) {
					rows, named = rows+1, named+len(row.Accounts)
					if row.Session != "" {
						sessioned++
					}
				}
			}
			if c.All != rows || c.Shown != rows || sum(c.Kinds) != rows {
				t.Errorf("today counts %d events, %d shown, its kinds %d; want the %d rows of today", c.All, c.Shown, sum(c.Kinds), rows)
			}
			if sum(c.Sessions) != sessioned || sum(c.Accounts) != named {
				t.Errorf("today's sessions count %d events and accounts %d, want %d of a session and %d named", sum(c.Sessions), sum(c.Accounts), sessioned, named)
			}
		})
	}
}

func TestAnEventFreeTodayCountsNoneThoughItShowsYesterdays(t *testing.T) {
	hm := momentNamed(t, "an event-free today, filled from yesterday")
	table := eventsOf(hm, eventsRead(hm, filedIn(t, hm)))
	if len(table.Rows) != 4 || table.Today.All != 0 || len(table.Today.Kinds) != 0 {
		t.Errorf("an event-free today shows %d rows and counts %+v, want yesterday's 4, and none", len(table.Rows), table.Today)
	}
}

func sum(counts map[string]int) int {
	n := 0
	for _, c := range counts {
		n += c
	}
	return n
}

func TestTheEventsReachTheFirstDayTheRouterFiledEventsOn(t *testing.T) {
	tests := []struct {
		name  string
		from  time.Time
		filed views.OldestDay
		want  bool
	}{
		{name: "after the first day filed", from: october(6, 0, 0), filed: views.OldestKept(october(5, 0, 0), 0, now)},
		{name: "on it", from: october(5, 0, 0), filed: views.OldestKept(october(5, 0, 0), 0, now), want: true},
		{name: "none filed, today the first", from: now, filed: views.OldestKept(time.Time{}, 0, now), want: true},
		{name: "not known", from: october(6, 0, 0), want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			table := views.LogEvents(views.LogEventSources{From: tt.from, Filed: tt.filed, Now: now})
			if got := table.Reached(); got != tt.want {
				t.Errorf("from %s, the Events reach as far back as they read: %v, want %v", tt.from.Format(time.DateOnly), got, tt.want)
			}
		})
	}
}

type handedOn struct {
	filedLines
	handed *int
}

func (f handedOn) Between(from, to time.Time) iter.Seq[events.Line] {
	return func(yield func(events.Line) bool) {
		for l := range f.filedLines.Between(from, to) {
			*f.handed++
			if !yield(l) {
				return
			}
		}
	}
}

func TestAnEventFilterReachesTheEarliestEventItKeepsAsTheRouterFiledIt(t *testing.T) {
	filed := filedLines{
		{ID: 1, At: october(3, 9, 0), Kind: status.EventPin, Accounts: []string{"work"}},
		{ID: 2, At: october(4, 9, 0), Kind: status.EventLimit, Account: "personal", Session: older},
		{ID: 3, At: october(5, 23, 30), Kind: status.EventMoved, From: "work", To: "side", Session: older},
		{ID: 4, At: october(6, 9, 0), Kind: status.EventLimit, Account: "side"},
	}
	tests := []struct {
		name    string
		shows   views.EventFilter
		unfiled bool
		bounds  bool
		want    string
		handed  int
	}{
		{name: "a kind", shows: views.EventFilter{Kinds: []string{status.EventLimit}}, bounds: true, want: "2026-10-04", handed: 2},
		{name: "an account a move names", shows: views.EventFilter{Accounts: []string{"side"}}, bounds: true, want: "2026-10-05", handed: 3},
		{name: "a kind and an account", shows: views.EventFilter{Kinds: []string{status.EventLimit}, Accounts: []string{"side"}}, bounds: true, want: "2026-10-06", handed: 4},
		{name: "a kind, of a session of none", shows: views.EventFilter{Kinds: []string{status.EventLimit}, Sessions: []string{mover}}, bounds: true, want: "2026-10-04", handed: 2},
		{name: "a kind none was filed of", shows: views.EventFilter{Kinds: []string{status.EventCap}}, bounds: true, handed: 4},
		{name: "no files", shows: views.EventFilter{Kinds: []string{status.EventLimit}}, unfiled: true, bounds: true},
		{name: "a session alone", shows: views.EventFilter{Sessions: []string{older}}, want: "2026-10-03", handed: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handed := 0
			var files views.Events
			if !tt.unfiled {
				files = handedOn{filedLines: filed, handed: &handed}
			}
			if got := tt.shows.Bounds(); got != tt.bounds {
				t.Errorf("the filter bounds the Events by the files: %t, want %t", got, tt.bounds)
			}
			if got := tt.shows.FiledFrom(files, october(1, 0, 0), now); got != tt.want {
				t.Errorf("the events it keeps reach %q, want %q", got, tt.want)
			}
			if handed != tt.handed {
				t.Errorf("the files handed on %d events, want %d", handed, tt.handed)
			}
		})
	}
}

func TestTheEventsLinesRuleTheirDaysAsTheRequestsDo(t *testing.T) {
	from := october(5, 0, 0)
	read := views.ReadEvents(nil, from, now).Look(liveAt([]status.Event{
		{ID: 1, At: october(5, 22, 0), Kind: status.EventStarted, Account: "side", Session: older, Reason: status.ReasonNew},
		{ID: 2, At: october(5, 23, 0), Kind: status.EventPin, Account: "work", Accounts: []string{"work"}, By: "cli"},
		{ID: 3, At: october(6, 9, 0), Kind: status.EventCap, Account: "work", Windows: []string{"5h"}, Reserve: 0.05},
		{ID: 4, At: october(7, 9, 0), Kind: status.EventPin, Account: "side", Accounts: []string{"side"}, By: "cli"},
	}, now), october(5, 8, 0))
	fifth := views.DayTotals{Date: "2026-10-05", Requests: 12, Sessions: 2}
	tests := []struct {
		name   string
		oldest views.OldestDay
		want   []string
	}{
		{
			name: "short of the oldest day", oldest: views.OldestKept(october(1, 0, 0), 0, now),
			want: []string{"1", "2", "rule 2026-10-05 2026-10-06 12", "3", "rule 2026-10-06 2026-10-07 0", "4"},
		},
		{
			name: "at the oldest day", oldest: views.OldestKept(from, 0, now),
			want: []string{"oldest 2026-10-05", "1", "2", "rule 2026-10-05 2026-10-06 12", "3", "rule 2026-10-06 2026-10-07 0", "4"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			table := views.LogEvents(views.LogEventSources{From: from, Events: read, Totals: []views.DayTotals{fifth}, Oldest: tt.oldest, Now: now})
			var got []string
			for _, l := range table.Lines {
				switch {
				case l.Row != nil:
					got = append(got, strconv.Itoa(l.Row.Key.ID))
				case l.Rule != nil:
					got = append(got, fmt.Sprintf("rule %s %s %d", l.Rule.Totals.Date, l.Rule.Began.Date, l.Rule.Totals.Requests))
				default:
					got = append(got, "oldest "+l.Oldest.Day.Date)
				}
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("the Events' lines are %v, want %v", got, tt.want)
			}
		})
	}
}
