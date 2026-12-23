package views

import (
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/status"
)

// viewstest imports views, so tests that use it can't be in this package.
type TakenFacts struct {
	RunsOut time.Time
	Moved   int
	To      string
	Windows []string
}

func TakeFacts(name func(key string) string, events []status.Event) []TakenFacts {
	facts := eventFacts{name: name}
	taken := make([]TakenFacts, len(events))
	for i, e := range events {
		f := facts.take(e)
		taken[i] = TakenFacts{RunsOut: f.runsOut, Moved: f.moved, To: f.to, Windows: f.windows}
	}
	return taken
}

func RowOfLine(l ledger.Line, session []ledger.Line, prices ledger.Table, now time.Time) RequestRow {
	today := Today(now)
	rec := lineRecordOf(&l)
	r := lineRow(&rec.rowRecord, storyOf(pricedRequestsOf(session, prices, today.Date), prices, today))
	r.Worth = rec.worth(prices, today.Date)
	return r
}

func Retold(r LogRead) []string {
	if len(r.changes) == 0 {
		return nil
	}
	var ids []string
	for _, l := range r.changes[len(r.changes)-1].retold {
		ids = append(ids, l.flight.request)
	}
	slices.Sort(ids)
	return ids
}

func LinedDetails(row RequestRow, l ledger.Line) RequestDetails {
	rec := lineRecordOf(&l)
	d, _ := LogLine{Row: row, record: &rec}.Details()
	return d
}

func CountingPrices(r LogRead, priced map[string]int) LogRead {
	prices := r.prices
	r.price = func(rec *lineRecord, date string) Worth {
		priced[rec.request+" "+rec.arrived().String()]++
		return rec.worth(prices, date)
	}
	return r
}

func CountingLanes(judged *int) Lanes {
	return Lanes{then: func(m status.Moment, a status.AccountNow, read status.Readings, reach status.Reach, told []status.Span, t time.Time) status.Was {
		*judged++
		return m.Then(a, read, reach, told, t)
	}}
}

func countingRoom(judged *int) roomJudge {
	return func(m status.Moment, a status.AccountNow, read status.Readings, told []status.Span, key string, t time.Time) (float64, bool) {
		*judged++
		return m.RoomThen(a, read, told, key, t)
	}
}

func notingRoom(at *[]time.Time) roomJudge {
	return func(m status.Moment, a status.AccountNow, read status.Readings, told []status.Span, key string, t time.Time) (float64, bool) {
		*at = append(*at, t)
		return m.RoomThen(a, read, told, key, t)
	}
}

func CountingPoolStack(judged *int) PoolStack {
	return PoolStack{then: countingRoom(judged)}
}

func NotingPoolStack(at *[]time.Time) PoolStack {
	return PoolStack{then: notingRoom(at)}
}

func CountingPoolSpan(judged *int) PoolSpan {
	return PoolSpan{then: countingRoom(judged)}
}

func RowOfTold(t Told, now time.Time) RequestRow {
	return toldRow(t, now)
}

func (l Length) Spans(now time.Time, starts time.Weekday) (first, last string) {
	s := l.Now().SpanOn(now, starts)
	return s.First, s.Last
}

type SpanOf struct {
	First, Last string
	Gone        bool
	WeeksBack   int
}

func (p Period) SpanOn(now time.Time, starts time.Weekday) SpanOf {
	s := p.spanAt(dayfile.CivilOf(now), starts)
	return SpanOf{First: s.first.Format(time.DateOnly), Last: s.last.Format(time.DateOnly), Gone: s.gone, WeeksBack: s.weeksBack}
}

func YearsTwelveMonths(now time.Time, starts time.Weekday) (first, last string) {
	span := yearSpanOf(0, dayfile.CivilOf(now), starts)
	return span.first, span.last
}

func WhyRunning(m status.Moment, session string, sm SessionModel) status.Words {
	return whyRunning(m, session, status.Assignment{Model: sm.Model, Account: sm.Account, Reason: sm.Reason, AssignedAt: sm.Since})
}

func (t LogTable) Lines() []LogLine {
	lines := make([]LogLine, 0, t.Len())
	for _, l := range t.All() {
		lines = append(lines, l)
	}
	return lines
}

func NewSinceHeld(t, all LogTable) int {
	n := 0
	for _, l := range t.All() {
		if !l.IsRow() || !all.lines.first.Holds(l.day.Start) {
			continue
		}
		held := false
		for _, o := range all.All() {
			held = held || o.IsRow() && o.Row.Request == l.Row.Request && runSpanOf(o.Row).meets(runSpanOf(l.Row))
		}
		if !held {
			n++
		}
	}
	return n
}

func (p AccountsPage) Unfiled(m status.Moment) []string {
	var filed []string
	for _, r := range (Past{in: p.in, days: p.days}).unfiled(m) {
		filed = append(filed, r.account+" "+r.reset.Window)
	}
	return filed
}

func (p Past) Weeks() WeeksPage {
	return p.WeeksOver(weeksShown)
}
