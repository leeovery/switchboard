package views

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
)

type logGrowing struct {
	t      *testing.T
	seed   uint64
	lines  []ledger.Line
	prices ledger.Table
	read   LogRead
	held   HeldSessions
	tabled LogLines
	filter LogFilter
	filed  []bool
	from   time.Time
}

func (g *logGrowing) look(now time.Time, again bool) {
	g.t.Helper()
	today := Today(now)
	var gained []ledger.Held
	days := make(map[string][]ledger.Held)
	late := make(map[string]bool)
	filed := make([]bool, len(g.lines))
	for i := range g.lines {
		l := &g.lines[i]
		if filed[i] = !l.At.After(now) && !ended(l).After(now); !filed[i] {
			continue
		}
		switch date := dayfile.DateOf(l.At); {
		case date < today.Date:
			days[date] = append(days[date], ledger.Held{Line: *l})
			late[date] = late[date] || !g.filed[i]
		case again || !g.filed[i]:
			gained = append(gained, ledger.Held{Line: *l})
		}
	}
	maps.DeleteFunc(days, func(date string, _ []ledger.Held) bool { return !late[date] })
	g.filed = filed
	lines := []LogDay{g.read.RecordsToTake(gained)}
	for _, date := range slices.Sorted(maps.Keys(days)) {
		lines = append(lines, g.read.RecordsToTake(days[date]))
	}
	held, gains := g.held.Fed(filedLedger{lines: g.lines, now: now}, Took(gained, days), SessionsWanted{Log: g.read.Wanted(Stream{}, lines...)}, now)
	g.held = held
	t := LogTaking{Held: held, Gains: gains, Now: now}
	g.read = g.read.Taken(lines[0], again, t)
	t.Gains = nil
	for _, day := range lines[1:] {
		g.read = g.read.Taken(day, true, t)
	}
	src := LogSources{From: g.from, Read: g.read, Filter: g.filter, Now: now}
	g.tabled = LogLinesOf(g.tabled, src)
	if got, want := g.tabled.Rows(src), LogRows(src); !reflect.DeepEqual(shownLines(got), shownLines(want)) {
		g.t.Fatalf("run %d at %v: caught up, the lines tabled are\n%s\nwant them as tabled afresh\n%s\n%s", g.seed, now, linesSaid(got), linesSaid(want),
			unlike(shownLines(got), shownLines(want)))
	}
}

func (g *logGrowing) readAtOnce(now time.Time) LogRead {
	byDay := make(map[string][]ledger.Held)
	for i := range g.lines {
		if l := &g.lines[i]; !l.At.After(now) && !ended(l).After(now) {
			byDay[dayfile.DateOf(l.At)] = append(byDay[dayfile.DateOf(l.At)], ledger.Held{Line: *l})
		}
	}
	today := Today(now).Date
	var gained []ledger.Held
	days := make(map[string][]ledger.Held)
	for date, lines := range byDay {
		if date == today {
			gained = lines
			continue
		}
		days[date] = lines
	}
	read := ReadLog(g.prices)
	held, _ := HoldSessions(g.prices).Fed(filedLedger{lines: g.lines, now: now}, Took(gained, days), SessionsWanted{Log: []string{"s"}}, now)
	t := LogTaking{Held: held, Now: now}
	read = read.Taken(RecordsOf(gained), true, t)
	for _, date := range slices.Backward(slices.Sorted(maps.Keys(days))) {
		read = read.Taken(RecordsOf(days[date]), true, t)
	}
	return read
}

// As from a ledger before the router wrote ids, one line held twice.
func idless(r *rand.Rand, lines []ledger.Line) []ledger.Line {
	i := r.IntN(len(lines))
	lines[i].Request = ""
	j := r.IntN(len(lines))
	lines[j].Request = ""
	return slices.Insert(lines, j+1, lines[j])
}

func shownLines(table LogTable) []any {
	return shownOf(table, tableLinesOf(table))
}

// A grown read places rows of one moment in the order taken in, one read at once
// in the files' order.
func tiesSorted(table LogTable) []any {
	lines := tableLinesOf(table)
	for from := 0; from < len(lines); {
		to := from + 1
		for to < len(lines) && lines[from].IsRow() && lines[to].IsRow() && lines[to].Row.At.Equal(lines[from].Row.At) {
			to++
		}
		slices.SortStableFunc(lines[from:to], func(a, b LogLine) int { return strings.Compare(a.Row.Request, b.Row.Request) })
		from = to
	}
	return shownOf(table, lines)
}

func tableLinesOf(table LogTable) []LogLine {
	var lines []LogLine
	for _, l := range table.All() {
		lines = append(lines, LogLine{Row: l.Row, Rule: l.Rule, Oldest: l.Oldest})
	}
	return lines
}

func shownOf(table LogTable, lines []LogLine) []any {
	shown := make([]any, 0, 2*len(lines))
	for _, l := range lines {
		shown = append(shown, l)
		if l.IsRow() {
			shown = append(shown, table.Count(Today(l.Row.At).Date))
		}
	}
	return shown
}

func unlike(got, want []any) string {
	for i := range min(len(got), len(want)) {
		if !reflect.DeepEqual(got[i], want[i]) {
			return fmt.Sprintf("the first unlike is\n%+v\nwant\n%+v", got[i], want[i])
		}
	}
	return fmt.Sprintf("%d shown, want %d", len(got), len(want))
}

func linesSaid(table LogTable) string {
	var said []string
	for _, l := range table.All() {
		switch {
		case l.Rule != nil:
			said = append(said, "── "+l.Rule.Ended.Date)
		case l.IsRow():
			said = append(said, l.Row.At.Format(time.StampMilli)+" "+l.Row.Request+" "+l.Row.Account+" "+l.Row.Model)
		default:
			said = append(said, "oldest")
		}
	}
	return strings.Join(said, "\n")
}

// Prices hold across the run, as each line is priced on the day it's taken in.
func TestTheLogGrownLookByLookIsTheLogReadAtOnceOnGeneratedRuns(t *testing.T) {
	t.Parallel()
	prices := ledger.Pricing
	filters := []LogFilter{{}, LogOpening(), {Models: []string{foldOpus}}, {Accounts: []string{"work"}}}
	for seed := range uint64(120) {
		r := rand.New(rand.NewPCG(seed, 6))
		lines := generatedRun(seed)
		if seed%3 == 0 {
			lines = idless(r, lines)
		}
		g := &logGrowing{
			t: t, seed: seed, lines: lines, prices: prices, read: ReadLog(prices), held: HoldSessions(prices),
			filter: filters[seed%uint64(len(filters))], filed: make([]bool, len(lines)), from: lines[0].At.AddDate(0, 0, -1),
		}
		at := lines[0].At.Add(-time.Minute)
		g.look(at, true)
		for i := 0; i < len(lines); i += 1 + r.IntN(4) {
			at = later(instantOf(at), instantOf(ended(&lines[i]))).time().Add(time.Duration(r.IntN(5000)) * time.Millisecond)
			g.look(at, r.IntN(10) == 0)
		}
		at = ended(&lines[len(lines)-1]).Add(time.Minute)
		g.look(at, false)
		src := LogSources{From: g.from, Read: g.read, Filter: g.filter, Now: at}
		once := src
		once.Read = g.readAtOnce(at)
		if got, want := LogRows(src), LogRows(once); !reflect.DeepEqual(tiesSorted(got), tiesSorted(want)) {
			t.Fatalf("run %d: grown look by look, the table is\n%s\nwant it as read at once\n%s\n%s", seed, linesSaid(got), linesSaid(want), unlike(tiesSorted(got), tiesSorted(want)))
		}
	}
}

func TestTheRecordsToTakeLeaveOutOnlyTheLinesWithIDsTheReadHolds(t *testing.T) {
	at := time.Date(2026, 10, 7, 9, 0, 0, 0, time.Local)
	line := func(id string, seconds int) ledger.Held {
		return ledger.Held{At: at.Add(time.Duration(seconds) * time.Second), Request: id, Kind: ledger.KindMessage, Session: "s", Status: 200}
	}
	day := []ledger.Held{line("r1", 0), line("", 1), line("r2", 2)}
	taking := LogTaking{Held: HoldSessions(ledger.Pricing), Now: at.Add(time.Hour)}
	read := ReadLog(ledger.Pricing).Taken(RecordsOf(day), true, taking)
	again := append(slices.Clone(day), line("r3", 3), line("r1", 4), line("", 5))
	unheld := read.RecordsToTake(again)
	var kept []string
	for _, r := range unheld.records {
		kept = append(kept, fmt.Sprintf("%q at %v", r.request, r.arrived().Sub(at)))
	}
	if want := []string{`"" at 1s`, `"r3" at 3s`, `"r1" at 4s`, `"" at 5s`}; !slices.Equal(kept, want) {
		t.Errorf("of the day read again, RecordsToTake keeps %v, want %v", kept, want)
	}
	got, want := read.Taken(unheld, true, taking), read.Taken(RecordsOf(again), true, taking)
	if !reflect.DeepEqual(slices.Collect(got.lines()), slices.Collect(want.lines())) {
		t.Errorf("the read takes in of RecordsToTake's lines\n%s\nwant what it takes in of every line\n%s", readSaid(got), readSaid(want))
	}
	if !read.Taken(read.RecordsToTake(day), true, taking).Same(read) {
		t.Error("the read takes in a line of RecordsToTake's of the day it holds whole, want none")
	}
}

func TestTheLogTakesALineGivenAgainAsTheReadCountsIt(t *testing.T) {
	at := time.Date(2026, 10, 7, 9, 0, 0, 0, time.Local)
	idless := ledger.Held{At: at, Kind: ledger.KindMessage, Session: "s", Status: 200}
	id := idless
	id.Request = "r1"
	taking := LogTaking{Held: HoldSessions(ledger.Pricing), Now: at.Add(time.Hour)}
	tests := []struct {
		name        string
		held, given []ledger.Held
		whole       bool
		want        int
	}{
		{name: "one without an id held, given in a tail", held: []ledger.Held{idless}, given: []ledger.Held{idless}, want: 2},
		{name: "one without an id held, given in the day whole", held: []ledger.Held{idless}, given: []ledger.Held{idless}, whole: true, want: 1},
		{name: "one without an id held, given twice in the day whole", held: []ledger.Held{idless}, given: []ledger.Held{idless, idless}, whole: true, want: 2},
		{name: "one without an id held twice, given in the day whole", held: []ledger.Held{idless, idless}, given: []ledger.Held{idless}, whole: true, want: 2},
		{name: "one with an id held, given in a tail", held: []ledger.Held{id}, given: []ledger.Held{id, id}, want: 1},
		{name: "one with an id held, given in the day whole", held: []ledger.Held{id}, given: []ledger.Held{id, id}, whole: true, want: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			read := ReadLog(ledger.Pricing).Taken(RecordsOf(tt.held), true, taking)

			got := read.Taken(RecordsOf(tt.given), tt.whole, taking)

			if got.Len() != tt.want {
				t.Errorf("holding %d lines, given %d, whole %t, the read holds\n%swant %d lines", read.Len(), len(tt.given), tt.whole, readSaid(got), tt.want)
			}
		})
	}
}

func readSaid(r LogRead) string {
	var said strings.Builder
	for l := range r.lines() {
		fmt.Fprintf(&said, "%d %q at %v\n", l.seq, l.flight.request, l.flight.arrived().Format(time.TimeOnly))
	}
	return said.String()
}

func TestADayTakenInWholeCopiesAChunkForEachChunkOfItsLines(t *testing.T) {
	at := time.Date(2026, 10, 7, 9, 0, 0, 0, time.Local)
	lines := make([]ledger.Held, 3000)
	for i := range lines {
		lines[i] = ledger.Held{At: at.Add(time.Duration(i) * time.Second), Request: fmt.Sprintf("r%05d", i), Kind: ledger.KindMessage, Session: "s", Status: 200}
	}
	taking := LogTaking{Held: HoldSessions(ledger.Pricing), Now: at.Add(time.Hour)}
	whole, tail := lines[:2990], lines[2990:]
	read := ReadLog(ledger.Pricing).Taken(RecordsOf(whole), true, taking)
	if copied, most := read.days[0].lines.copied, (len(whole)+chunkRows-1)/chunkRows; copied > most {
		t.Errorf("a day of %d lines taken in whole copied %d chunks, want %d at most, one for each %d lines", len(whole), copied, most, chunkRows)
	}
	grown := read.Taken(RecordsOf(tail), false, taking)
	if copied := grown.days[0].lines.copied - read.days[0].lines.copied; copied > 1 {
		t.Errorf("a read of the tail gaining %d lines copied %d chunks, want one at most", len(tail), copied)
	}
	var got, want []string
	for _, l := range grown.days[0].lines.all() {
		got = append(got, l.flight.request)
	}
	for _, h := range lines {
		want = append(want, h.Request)
	}
	if !slices.Equal(got, want) {
		t.Errorf("the read holds %d lines, want the %d taken in, in order", len(got), len(want))
	}
}

func TestLinesTakenInEitherSideOfACollectionShareTheirWords(t *testing.T) {
	at := time.Date(2026, 10, 7, 9, 0, 0, 0, time.Local)
	lineOf := func(id string, at time.Time) ledger.Held {
		l := ledger.Line{At: at, Request: id, Kind: ledger.KindMessage, Session: fmt.Sprint("s-", 7), Dir: fmt.Sprint("/code/", "x"), Model: fmt.Sprint("model-", 7),
			Account: fmt.Sprint("acct-", 7), Reason: fmt.Sprint("reason-", 7), Status: 200}
		l.Answer.Model = fmt.Sprint("served-", 7)
		return ledger.Held{Line: l}
	}
	taking := LogTaking{Held: HoldSessions(ledger.Pricing), Now: at.Add(time.Hour)}
	read := ReadLog(ledger.Pricing).Taken(RecordsOf([]ledger.Held{lineOf("r1", at)}), false, taking)
	runtime.GC()
	runtime.GC()
	read = read.Taken(RecordsOf([]ledger.Held{lineOf("r2", at.Add(time.Second))}), false, taking)
	lines := slices.Collect(read.lines())
	if len(lines) != 2 {
		t.Fatalf("the read holds %d lines, want 2", len(lines))
	}
	a, b := lines[0], lines[1]
	words := map[string][2]string{
		"session": {a.row.Session, b.row.Session}, "directory": {a.row.Dir, b.row.Dir}, "model": {a.row.Model, b.row.Model},
		"account": {a.row.Account, b.row.Account}, "reason": {a.routed.reason, b.routed.reason}, "served": {a.shown.served, b.shown.served},
	}
	for name, w := range words {
		if unsafe.StringData(w[0]) != unsafe.StringData(w[1]) {
			t.Errorf("the lines' %s, %q, are two copies, want one shared", name, w[0])
		}
	}
}
