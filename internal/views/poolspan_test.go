package views_test

import (
	"slices"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/readings"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

// work's week is 3 days in and personal's 2, so the span is 8 days in 16
// columns of 12 hours, now on column 6.
var (
	spanWorkReset     = stackAt.Add(4 * quota.Day)
	spanPersonalReset = stackAt.Add(5 * quota.Day)
	spanStart         = spanWorkReset.Add(-7 * quota.Day)
)

const (
	spanColumns = 16
	spanNow     = 6
)

func spanRead(id string, at time.Time, used float64, reset time.Time) readings.Reading {
	return readings.Reading{At: at, Account: id, Key: claude.WeekWindow, Utilization: used, ResetsAt: reset, Source: readings.FromAnswer}
}

var spanReadings = []readings.Reading{
	spanRead("work", spanStart.Add(time.Hour), 0.2, spanWorkReset),
	spanRead("personal", spanPersonalReset.Add(-7*quota.Day+time.Hour), 0.1, spanPersonalReset),
	spanRead("work", stackAt, 0.6, spanWorkReset),
	spanRead("personal", stackAt, 0.3, spanPersonalReset),
}

func spanFrom(now time.Time, read []readings.Reading, accounts ...status.Account) views.PoolRoomFrom {
	doc := status.Document{GeneratedAt: now, Source: status.SourceRouter, Router: status.Health{Healthy: true}, Accounts: accounts}
	return views.PoolRoomFrom{Moment: doc.At(now, claude.Policy()), Readings: read, ReadThrough: now, Key: claude.WeekWindow, Columns: spanColumns}
}

func spanPool() []status.Account {
	return []status.Account{
		weekAccount("work", stackAt, 0.6, spanWorkReset), weekAccount("personal", stackAt, 0.3, spanPersonalReset),
	}
}

func TestThePoolsSpanRunsFromItsAccountsEarliestStartToTheirLatestReset(t *testing.T) {
	got := views.PoolSpan{}.Look(spanFrom(stackAt, spanReadings, spanPool()...))
	want := views.Timeline{Start: spanStart, End: spanPersonalReset, Columns: spanColumns, Now: stackAt}
	if !got.Timeline.Start.Equal(want.Start) || !got.Timeline.End.Equal(want.End) || got.Timeline.Columns != want.Columns || !got.Timeline.Now.Equal(want.Now) {
		t.Errorf("the span's timeline is %+v, want %+v", got.Timeline, want)
	}
	if got.Key != claude.WeekWindow || got.Of != 2 || len(got.Columns) != spanColumns || got.Timeline.NowColumn() != spanNow {
		t.Errorf("the span is keyed %q, of %d accounts, across %d columns, now in %d; want %q, 2, %d, %d",
			got.Key, got.Of, len(got.Columns), got.Timeline.NowColumn(), claude.WeekWindow, spanColumns, spanNow)
	}
}

func TestThePoolsSpanSumsEachAccountsRoomAsPoolCountsIt(t *testing.T) {
	got := views.PoolSpan{}.Look(spanFrom(stackAt, spanReadings, spanPool()...))
	// work falls 0.2 a day, running out 2 days on and resetting 4 days on. personal
	// falls 0.15 a day, running out 4⅔ days on.
	tests := []struct {
		col  int
		want float64
	}{
		// 6 hours into work's week, personal's not begun.
		{col: 0, want: 0.8},
		// 18 hours before now.
		{col: 4, want: 0.8 + 0.9},
		{col: spanNow, want: 0.4 + 0.7},
		// 18 hours on.
		{col: 7, want: (0.4 - 0.2*0.75) + (0.7 - 0.15*0.75)},
		// 54 hours on, work run out.
		{col: 10, want: 0 + (0.7 - 0.15*2.25)},
		// 114 hours on, work reset and personal run out.
		{col: 15, want: 1},
	}
	for _, tt := range tests {
		col := got.Columns[tt.col]
		if !col.Known || !near(col.Room, tt.want) || !near(col.Used, status.PoolUsed(tt.want, 2)) {
			t.Errorf("column %d is %+v, want room %v, used %v, known", tt.col, col, tt.want, status.PoolUsed(tt.want, 2))
		}
	}
}

func TestThePoolsSpanAgreesWithThePoolsStackColumnForColumn(t *testing.T) {
	from := spanFrom(stackAt, spanReadings, spanPool()...)
	got := views.PoolSpan{}.Look(from)
	m := from.Moment
	read := status.Index(spanReadings)
	for c, col := range got.Columns {
		var want float64
		for _, id := range m.Pool().Accounts {
			a, _ := m.Account(id)
			w, _ := a.Window(claude.WeekWindow)
			at := got.Timeline.Moment(c)
			switch {
			case c < spanNow:
				room, _ := m.RoomThen(a, read, m.Told(id), claude.WeekWindow, at)
				want += room
			case c == spanNow:
				want += w.Room
			default:
				ahead, _ := a.RoomAhead(claude.WeekWindow, at)
				want += max(ahead-(1-a.Floor), 0)
			}
		}
		if !near(col.Room, want) {
			t.Errorf("column %d holds %v, want %v, its accounts' summed", c, col.Room, want)
		}
	}
}

func TestThePoolsSpanIsNoneWithoutAPoolsSpan(t *testing.T) {
	unread := spanPool()
	for i := range unread {
		unread[i].FetchedAt, unread[i].Windows = time.Time{}, nil
	}
	noColumns := spanFrom(stackAt, spanReadings, spanPool()...)
	noColumns.Columns = 0
	otherWindow := spanFrom(stackAt, spanReadings, spanPool()...)
	otherWindow.Key = claude.FiveHourWindow
	tests := []struct {
		name string
		from views.PoolRoomFrom
	}{
		{name: "one account", from: spanFrom(stackAt, spanReadings, spanPool()[0])},
		{name: "no such window", from: otherWindow},
		{name: "nothing read", from: spanFrom(stackAt, nil, unread...)},
		{name: "no columns", from: noColumns},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := (views.PoolSpan{}).Look(tt.from); len(got.Columns) != 0 || got.Of != 0 {
				t.Errorf("the span has %d columns of %d accounts, want none", len(got.Columns), got.Of)
			}
		})
	}
}

func TestALookJudgesThePoolsSpanOnceWhileWhatItsJudgedFromStands(t *testing.T) {
	var judged int
	first := views.CountingPoolSpan(&judged).Look(spanFrom(stackAt, spanReadings, spanPool()...))
	if judged != 2*spanNow {
		t.Errorf("the first look judged %d times, want %d", judged, 2*spanNow)
	}
	judged = 0
	later := spanFrom(stackAt.Add(time.Second), spanReadings, spanPool()...)
	then := first.Look(spanFrom(stackAt, spanReadings, spanPool()[0])).Look(later)
	if judged != 0 {
		t.Errorf("the looks after judged %d times, want none, through a look without a pool", judged)
	}
	if fresh := (views.PoolSpan{}).Look(later); !slices.Equal(then.Columns, fresh.Columns) {
		t.Errorf("the next look's span is %+v, want %+v, as a first look builds it", then.Columns, fresh.Columns)
	}
}

func TestThePoolsSpanIsOfTheAccountsWithItsWindow(t *testing.T) {
	m := windowsMoment(nil, fiveHourAccount("work"), fiveHourAccount("personal"), ultraAccount("side"))
	got := views.PoolSpan{}.Look(views.PoolRoomFrom{Moment: m, ReadThrough: stackAt, Key: claude.FiveHourWindow, Columns: spanColumns})
	if got.Of != 2 || len(m.Pool().Accounts) != 3 {
		t.Fatalf("the 5-hour's span is of %d accounts of the pool's %d, want 2 of 3", got.Of, len(m.Pool().Accounts))
	}
	now := got.Columns[got.Timeline.NowColumn()]
	if !now.Known || !near(now.Room, 0.8+0.8) || !near(now.Used, status.PoolUsed(now.Room, 2)) {
		t.Errorf("now's column is %+v, want room 1.6, used %v, of two", now, status.PoolUsed(1.6, 2))
	}
}

func TestThePoolsSpanIsNoneOfAWindowThePoolLacks(t *testing.T) {
	m := windowsMoment(nil, ultraAccount("work"), ultraAccount("personal"), fiveHourAccount("side"))
	if !m.PoolLacks(claude.FiveHourWindow) {
		t.Fatal("the pool doesn't lack the 5-hour, want it to, of one account with it among three")
	}
	got := views.PoolSpan{}.Look(views.PoolRoomFrom{Moment: m, ReadThrough: stackAt, Key: claude.FiveHourWindow, Columns: spanColumns})
	if len(got.Columns) != 0 || got.Of != 0 {
		t.Errorf("the 5-hour's span has %d columns of %d accounts, want none", len(got.Columns), got.Of)
	}
}
