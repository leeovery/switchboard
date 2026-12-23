package views

import (
	"fmt"
	"iter"
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
)

type readsEveryDay struct {
	noRows
	l LedgerSession
}

func (e readsEveryDay) Session(id string, _ ...ledger.Span) iter.Seq[ledger.Held] {
	return e.l.Session(id)
}

type datesGiven struct {
	LedgerSession
	dates map[string]bool
}

func (d datesGiven) Session(id string, within ...ledger.Span) iter.Seq[ledger.Held] {
	return func(yield func(ledger.Held) bool) {
		for held := range d.LedgerSession.Session(id, within...) {
			d.dates[dayfile.DateOf(held.At)] = true
			if !yield(held) {
				return
			}
		}
	}
}

func TestEveryTurnOpenedShowsTheRowsReadOfEveryDay(t *testing.T) {
	t.Parallel()
	prices := changingPrices()
	met := metOfSeeds(t, 60, func(t *testing.T, seed uint64, met map[string]bool) {
		lines, late := pagedRun(seed)
		r := rand.New(rand.NewPCG(seed, 12))
		first := slices.IndexFunc(lines, func(l ledger.Line) bool { return l.Session == "s" })
		at := lines[first].At
		p := &paging{t: t, seed: seed, lines: lines, late: late, prices: prices, met: make(map[string]bool), fed: at, untold: untoldOf(lines, seed)}
		p.page = ReadPage(filedLedger{lines: lines, now: at}, "s", p.streamAt(at), prices, 0, at)
		p.store = HoldSessions(prices).With(p.page.Found())
		p.page = p.page.Joined(p.store)
		for i := first; i < len(lines); i += 1 + r.IntN(6) {
			now := later(instantOf(at), instantOf(ended(&lines[i]))).time().Add(time.Duration(r.IntN(5000)) * time.Millisecond)
			p.look(now, false)
			p.everyTurn(now, met)
			at = now
		}
		last := ended(&lines[len(lines)-1])
		afters := []time.Duration{3 * time.Hour, 7 * 24 * time.Hour, 30 * 24 * time.Hour}
		for i, after := range afters {
			p.lookLater(i, last.Add(after), i == len(afters)-1, met)
		}
	})
	for _, moment := range []string{
		"a turn across midnight", "a subagent's request of a turn on a later day than it began", "a turn pending",
		"a turn passing over a day of its session's lines", "a turn done holding a subagent's request filed since the feed, on the horizon's day",
		"a turn done whose last request ended days after it began", "a turn pending with a line days from its start and the horizon",
	} {
		if !met[moment] {
			t.Errorf("no generated run meets %s", moment)
		}
	}
}

func TestATurnReadsItsOwnSpanAndTheHorizons(t *testing.T) {
	now := time.Date(2026, 10, 19, 15, 0, 0, 0, time.Local)
	started, ended := now.AddDate(0, 0, -7), now.AddDate(0, 0, -6)
	horizon := instantOf(now.Add(-time.Hour))
	tests := []struct {
		name    string
		horizon instant
		ended   time.Time
		pending bool
		want    []ledger.Span
	}{
		{"done", horizon, ended, false, []ledger.Span{{From: started.Add(-arrivesWithin), To: ended.UTC()}, {From: horizon.time(), To: now}}},
		{"pending", horizon, ended, true, []ledger.Span{{From: started.Add(-arrivesWithin), To: now}, {From: horizon.time(), To: now}}},
		{
			"done, its last request ending days before it began", horizon, started.AddDate(0, 0, -5), false,
			[]ledger.Span{{From: started.Add(-arrivesWithin), To: started.UTC()}, {From: horizon.time(), To: now}},
		},
		{"its horizon before every moment", unsealed, ended, false, nil},
	}
	for _, tt := range tests {
		w := worked{rec: &heldSession{horizon: tt.horizon}, live: PageLive{Now: now}}
		turn := &turnTally{started: started, last: turnEnd{end: tt.ended, set: true}, pending: tt.pending}
		if got := w.turnSpans(turn); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%s: a turn reads within %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestATurnGivesARawLineArrivingAsItsRowsDayEnds(t *testing.T) {
	day, _ := dayfile.DayBounds("2026-10-12")
	line := func(request string, at time.Time) ledger.Line {
		return ledger.Line{At: at, Request: request, Kind: ledger.KindMessage, Session: "s", Model: foldOpus, Account: "work"}
	}
	restored := line("restored", day.End.Add(-time.Nanosecond))
	d := turnDays{rowDays: []dayfile.Bounds{day}, restored: []lineRecord{lineRecordOf(&restored)}}
	raw := []ledger.Held{{Line: line("midnight", day.End)}, {Line: restored}, {Line: line("before", day.Start.Add(-time.Nanosecond))}}
	var got []string
	for l := range d.read(slices.Values(raw)) {
		r := l.record()
		got = append(got, fmt.Sprintf("%s restored %t", r.request, l.rec != nil))
	}
	if want := []string{"midnight restored false", "restored restored true", "before restored false"}; !slices.Equal(got, want) {
		t.Errorf("a turn across the end of a day read from its rows gives %q, want %q", got, want)
	}
}

func (p *paging) lookLater(i int, now time.Time, pending bool, met map[string]bool) {
	p.t.Helper()
	added := laterLines(i, now, p.fed.Add(time.Minute), pending)
	p.untold[added[2].Request] = true
	slices.SortStableFunc(added, func(a, b ledger.Line) int { return ended(&a).Compare(ended(&b)) })
	p.lines = append(p.lines, added...)
	p.look(now.Add(-7*time.Minute), false)
	p.everyTurn(now, met)
}

func laterLines(i int, now, after time.Time, pending bool) []ledger.Line {
	own := ledger.Line{
		Request: fmt.Sprintf("later%d", i), At: now.Add(-10 * time.Minute).Truncate(time.Millisecond).UTC(), Kind: ledger.KindMessage, Session: "s",
		Model: foldOpus, Account: "work", Reason: "sticky", Status: 200, Attempts: 1, TotalMS: 3000, Class: ledger.ClassMain,
		Prompt: fmt.Sprintf("plater%d", i),
	}
	agent := func(name string, at time.Time) ledger.Line {
		l := own
		l.Request, l.At, l.Class, l.AgentID, l.Prompt = fmt.Sprintf("%s%d", name, i), at.Truncate(time.Millisecond).UTC(), "subagent", fmt.Sprintf("a-%s%d", name, i), "p1"
		return l
	}
	lines := []ledger.Line{agent("fed", later(instantOf(after), instantOf(now.Add(-72*time.Hour))).time()), own, agent("untold", now.Add(-5*time.Minute))}
	if pending {
		lines = append(lines, pendingFor(own, i, now.Add(-120*time.Hour))...)
	}
	return lines
}

// One in flight for sixty days keeps the turn pending, with a line over a day from its first.
func pendingFor(own ledger.Line, i int, begun time.Time) []ledger.Line {
	turn := make([]ledger.Line, 3)
	for j, at := range []time.Time{begun, begun.Add(60 * time.Hour), begun.Add(60*time.Hour + time.Minute)} {
		turn[j] = own
		turn[j].Request, turn[j].At, turn[j].Prompt = fmt.Sprintf("pending%d-%d", i, j), at.Truncate(time.Millisecond).UTC(), fmt.Sprintf("ppending%d", i)
	}
	turn[2].TotalMS = (60 * 24 * time.Hour).Milliseconds()
	return turn
}

func (p *paging) everyTurn(now time.Time, met map[string]bool) {
	p.t.Helper()
	live := PageLive{Stream: p.streamAt(now), Now: now}
	l := filedLedger{lines: p.lines, now: now}
	w := p.page.worked(live)
	for n, turn := range w.tally.turns {
		read := datesGiven{LedgerSession: l, dates: make(map[string]bool)}
		got, want := p.turnRows(n+1, read, live), p.turnRows(n+1, readsEveryDay{l: l}, live)
		if !reflect.DeepEqual(rowsOf(got), rowsOf(want)) {
			p.t.Fatalf("session %d's turn %d, opened at %v, has the rows\n%+v\nwant\n%+v, as it reads every day", p.seed, n+1, now, rowsOf(got), rowsOf(want))
		}
		if turn.pending {
			met["a turn pending"] = true
			notePending(turn, want, w, met)
			continue
		}
		p.heldToItsDays(n+1, turn, want, read.dates, w, l, met)
	}
}

func notePending(turn *turnTally, rows []LogLine, w worked, met map[string]bool) {
	if w.rec.horizon == unsealed {
		return
	}
	near := slices.Concat(dayfile.Dates(turn.started, turn.started), dayfile.Dates(w.rec.horizon.time(), w.live.Now))
	for _, r := range rows {
		if r.record != nil && !slices.Contains(near, dayfile.DateOf(r.record.arrived())) {
			met["a turn pending with a line days from its start and the horizon"] = true
		}
	}
}

func (p *paging) heldToItsDays(n int, turn *turnTally, rows []LogLine, read map[string]bool, w worked, l filedLedger, met map[string]bool) {
	p.t.Helper()
	end := turn.started
	for _, r := range rows {
		if r.record == nil {
			continue
		}
		end = later(instantOf(end), r.record.end).time()
		if r.record.agentID != "" && dayfile.DateOf(r.record.arrived()) > dayfile.DateOf(turn.started) {
			met["a subagent's request of a turn on a later day than it began"] = true
		}
		if !w.rec.linedAt(r.record.request, r.record.arrived()) && !slices.Contains(dayfile.Dates(turn.started, turn.last.end), dayfile.DateOf(r.record.arrived())) {
			met["a turn done holding a subagent's request filed since the feed, on the horizon's day"] = true
		}
	}
	if dayfile.DateOf(end) > dayfile.DateOf(turn.started) {
		met["a turn across midnight"] = true
	}
	if !slices.Contains(dayfile.Dates(turn.started, turn.started), dayfile.DateOf(turn.last.end)) {
		met["a turn done whose last request ended days after it began"] = true
	}
	if w.rec.horizon == unsealed {
		return
	}
	own := slices.Concat(dayfile.Dates(turn.started.Add(-arrivesWithin), end), dayfile.Dates(w.rec.horizon.time(), w.live.Now))
	for date := range read {
		if !slices.Contains(own, date) {
			p.t.Fatalf("session %d's turn %d, opened at %v, read a line of %s, want its own days and the horizon's alone, %v", p.seed, n, w.live.Now, date, own)
		}
	}
	for _, line := range l.filed() {
		if date := dayfile.DateOf(line.At); line.Session == "s" && !slices.Contains(own, date) {
			met["a turn passing over a day of its session's lines"] = true
		}
	}
}

func (p *paging) turnRows(n int, l LedgerSession, live PageLive) []LogLine {
	page := p.page.Opening(n, live)
	page = page.Turned(page.ReadTurn(l, live))
	rows, loading := page.worked(live).turnRequests(n)
	if loading {
		p.t.Fatalf("session %d's turn %d, read at %v, reads its requests still, want them read", p.seed, n, live.Now)
	}
	return rows
}

func rowsOf(lines []LogLine) []RequestRow {
	rows := make([]RequestRow, len(lines))
	for i, l := range lines {
		rows[i] = l.Row
	}
	return rows
}
