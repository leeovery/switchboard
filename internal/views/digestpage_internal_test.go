package views

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
)

const pageSeeds = 60

var nanosEnd = time.Unix(0, math.MaxInt64)

var pageWorlds = []struct {
	name  string
	lines func(seed uint64) []ledger.Line
}{
	{name: "generated", lines: generatedRun},
	{name: "paged", lines: func(seed uint64) []ledger.Line { lines, _ := pagedRun(seed); return lines }},
	{name: "a request going upstream again after midnight", lines: againRun},
	{name: "across the end of the nanoseconds' years", lines: func(seed uint64) []ledger.Line {
		return movedTo(promptedRun(seed), nanosEnd.Add(-3*time.Hour))
	}},
	{name: "before the nanoseconds' years", lines: func(seed uint64) []ledger.Line { return yearsBack(promptedRun(seed), 500) }},
}

func againRun(seed uint64) []ledger.Line {
	lines, _ := pagedRun(seed)
	first := lines[slices.IndexFunc(lines, func(l ledger.Line) bool { return l.Session == "s" })]
	midnight := dayfile.DayStart(first.At.Local(), 1)
	l := ledger.Line{
		Request: "again", At: midnight.Add(-10 * time.Minute).UTC(), Kind: ledger.KindMessage, Session: "s", Model: foldOpus, Account: "work",
		Reason: "sticky", Status: 200, Attempts: 1, TotalMS: (30 * time.Minute).Milliseconds(), Class: ledger.ClassMain, Prompt: "pagain",
		Usage: json.RawMessage(foldUsages[2]),
	}
	again := l
	again.At, again.TotalMS = midnight.Add(5*time.Minute).UTC(), 2000
	lines = append(lines, l, again)
	slices.SortStableFunc(lines, func(a, b ledger.Line) int { return ended(&a).Compare(ended(&b)) })
	return lines
}

func movedTo(lines []ledger.Line, at time.Time) []ledger.Line {
	by := at.Sub(lines[arrivalOrder(lines)[0]].At)
	for i := range lines {
		lines[i].At = lines[i].At.Add(by)
	}
	return lines
}

func yearsBack(lines []ledger.Line, years int) []ledger.Line {
	for i := range lines {
		lines[i].At = lines[i].At.AddDate(-years, 0, 0)
	}
	return lines
}

const (
	pageTurnAcross   = "a turn begun before D taking a request in on D, in two days' parts"
	pageAgentAcross  = "a subagent first seen before D, its requests going on on D"
	pageFlightAcross = "a request in flight across D's end, stored"
	pageAgain        = "a request going upstream again on D, in flight since before it, counted once"
	pageFar          = "times beyond the nanoseconds' years"
	pageFarAfter     = "times beyond the nanoseconds' years in D's part, after times within them in an earlier one"
	pageRefused      = "answers of D the points can't take in, the page folded whole again"
	pageGap          = "D after a day of none of the session's requests"
	pageIdle         = "an idle gap folded"
)

func TestAPageFoldedDayByDayThroughItsStatesAndPartsIsThePageFoldedWhole(t *testing.T) {
	t.Parallel()
	met := make(map[string]bool)
	for _, w := range pageWorlds {
		for seed := range uint64(pageSeeds) {
			c := newPageChain(t, fmt.Sprintf("%s %d", w.name, seed), w.lines(seed), met)
			for _, day := range c.days() {
				c.fold(day)
			}
		}
	}
	for _, moment := range []string{
		pageTurnAcross, pageAgentAcross, pageFlightAcross, pageAgain, pageFar, pageFarAfter, pageRefused, pageGap, pageIdle,
	} {
		if !met[moment] {
			t.Errorf("no chain meets %s", moment)
		}
	}
}

type pageChain struct {
	t       *testing.T
	name    string
	lines   []ledger.Line
	taken   takenAnswers
	answers map[string][]answered
	kept    *keptPage
	met     map[string]bool
}

type keptPage struct {
	day    LedgerDay
	state  json.RawMessage
	stored storedSession
	parts  []ledger.SessionPart
}

func newPageChain(t *testing.T, name string, lines []ledger.Line, met map[string]bool) *pageChain {
	byDate := linesByDate(lines)
	own := slices.DeleteFunc(slices.Clone(lines), func(l ledger.Line) bool { return l.Session != "s" })
	return &pageChain{t: t, name: name, lines: own, taken: answersTaken(byDate), answers: answersOf(byDate, "s"), met: met}
}

func (c *pageChain) days() []LedgerDay {
	var dates []string
	for _, l := range c.lines {
		if l.CountedSession() == "s" {
			dates = append(dates, dayfile.DateOf(l.At))
		}
	}
	var days []LedgerDay
	for _, date := range slices.Compact(slices.Sorted(slices.Values(dates))) {
		days = append(days, dayOf(date))
	}
	return days
}

func (c *pageChain) fold(day LedgerDay) {
	c.t.Helper()
	held, base := c.foldedOn(day, pageToFold)
	f := c.folded(day, held, base)
	wholeHeld, wholeBase := c.foldedOn(day, pageWhole)
	if whole := c.folded(day, wholeHeld, wholeBase); !bytes.Equal(f.State, whole.State) || !bytes.Equal(f.Part, whole.Part) || !bytes.Equal(f.Times, whole.Times) {
		c.t.Errorf("%s, folded at the end of %s, its page read to fold, keeps\n%s\n%s\n%s\nwant, as its page read whole\n%s\n%s\n%s",
			c.name, day.Date, f.State, f.Part, f.Times, whole.State, whole.Part, whole.Times)
	}
	var st storedSession
	if err := json.Unmarshal(f.State, &st); err != nil {
		c.t.Fatalf("%s, folded at the end of %s, reading back %s: %v", c.name, day.Date, f.State, err)
	}
	parts := []ledger.SessionPart{{Date: day.Date, Part: f.Part, Times: f.Times}}
	if base != nil {
		parts = append(slices.Clone(c.kept.parts), parts...)
	}
	c.partExactly(day, held.page, base, f)
	c.note(day, held.page, base, parts)
	c.kept = &keptPage{day: day, state: f.State, stored: st, parts: parts}
	c.check(day)
}

func (c *pageChain) folded(day LedgerDay, held *heldSession, base *pageTally) ledger.Folded {
	c.t.Helper()
	f, err := held.folded(base)
	if err != nil {
		c.t.Fatalf("%s, folded at the end of %s: %v", c.name, day.Date, err)
	}
	return f
}

func (c *pageChain) foldedOn(day LedgerDay, page pageRead) (*heldSession, *pageTally) {
	c.t.Helper()
	from, answers := c.from(day, page), datesThrough(c.taken, day.Date)
	held, base, err := heldResting("s", from, answers, ledger.Pricing, day, endOfDay(day), page)
	if err == nil {
		return held, base
	}
	if c.kept == nil {
		c.t.Fatalf("%s, folded whole at the end of %s: %v", c.name, day.Date, err)
	}
	if takes, restoring := takesSince("s", from, answers, day); takes || restoring != nil {
		c.t.Fatalf("%s, folded at the end of %s on the state of %s, refused: %v; its points take the answers since %t, restored with error %v; "+
			"want it refused only as they can't", c.name, day.Date, c.kept.day.Date, err, takes, restoring)
	}
	c.met[pageRefused] = true
	return c.whole(day), nil
}

func (c *pageChain) from(day LedgerDay, page pageRead) ledger.SessionFrom {
	if c.kept == nil {
		return ledger.SessionFrom{Lines: arrivedBefore(c.lines, endOfDay(day).time())}
	}
	parts := slices.Clone(c.kept.parts)
	if page != pageWhole {
		for i := range parts {
			parts[i].Times = nil
		}
	}
	return ledger.SessionFrom{Base: baseOf(c.kept.day.Date, c.kept.state), Parts: parts, Lines: c.since(day)}
}

func (c *pageChain) since(day LedgerDay) []ledger.Line {
	from, until := endOfDay(c.kept.day).time(), endOfDay(day).time()
	return slices.DeleteFunc(slices.Clone(c.lines), func(l ledger.Line) bool { return l.At.Before(from) || !l.At.Before(until) })
}

func (c *pageChain) whole(day LedgerDay) *heldSession {
	end := endOfDay(day)
	return readOf(arrivedBefore(c.lines, end.time()), datesThrough(c.answers, day.Date), ledger.Pricing, day, end, true)
}

func (c *pageChain) check(day LedgerDay) {
	c.t.Helper()
	s, err := c.kept.stored.restoredPaged(ledger.Pricing, Today(endOfDay(day).time()), c.kept.parts, true)
	if err != nil {
		c.t.Fatalf("%s, kept at the end of %s, restored: %v", c.name, day.Date, err)
	}
	if whole := c.whole(day).page; !samePage(s.page, whole) {
		c.t.Errorf("%s, folded day by day to the end of %s, restored with %d parts, is\n%s\nwant, as folded whole\n%s",
			c.name, day.Date, len(c.kept.parts), pageSaid(s.page), pageSaid(whole))
	}
}

func (c *pageChain) partExactly(day LedgerDay, after, base *pageTally, f ledger.Folded) {
	c.t.Helper()
	part, sent := partRead(c.t, f.Part), timesRead(c.t, f.Times)
	if base == nil {
		base = newPageTally()
	}
	var want, got []int
	for i, t := range after.turns {
		if i >= len(base.turns) || !reflect.DeepEqual(t, base.turns[i]) {
			want = append(want, i)
		}
	}
	for _, t := range part.Turns {
		got = append(got, t.Index)
	}
	agents := maps.Clone(after.agents)
	maps.DeleteFunc(agents, func(agent, _ string) bool { _, known := base.agents[agent]; return known })
	times, err := sent.times()
	if !slices.Equal(got, want) || !maps.Equal(part.Agents, agents) || err != nil || len(times) != after.upstream.len()-base.upstream.len() {
		c.t.Errorf("%s, folded at the end of %s, has the part %s, its times %s, %v; want the turns %v, the agents %v, %d times",
			c.name, day.Date, f.Part, f.Times, err, want, agents, after.upstream.len()-base.upstream.len())
	}
}

func (c *pageChain) note(day LedgerDay, after, base *pageTally, parts []ledger.SessionPart) {
	end := endOfDay(day).time()
	c.met[pageFlightAcross] = c.met[pageFlightAcross] || slices.ContainsFunc(c.lines, func(l ledger.Line) bool { return l.At.Before(end) && !ended(&l).Before(end) })
	c.met[pageIdle] = c.met[pageIdle] || len(after.folds) > 0
	c.met[pageFar] = c.met[pageFar] || after.upstream.far != nil
	if base == nil {
		return
	}
	c.met[pageGap] = c.met[pageGap] || c.kept.day.Date < yesterdayOf(day)
	last := parts[len(parts)-1]
	part := partRead(c.t, last.Part)
	c.met[pageTurnAcross] = c.met[pageTurnAcross] || slices.ContainsFunc(part.Turns, func(t storedTurn) bool { return t.Index < len(base.turns) })
	for _, l := range c.since(day) {
		_, known := base.agents[l.AgentID]
		c.met[pageAgentAcross] = c.met[pageAgentAcross] || l.AgentID != "" && known
		c.met[pageAgain] = c.met[pageAgain] || slices.ContainsFunc(base.flying, func(f flight) bool {
			return f.request == l.Request && f.at != instantOf(l.At) && f.inFlightAt(l.At)
		})
	}
	if len(timesRead(c.t, last.Times).Far) > 0 && slices.ContainsFunc(parts[:len(parts)-1], func(p ledger.SessionPart) bool { return len(timesRead(c.t, p.Times).Nanos) > 0 }) {
		c.met[pageFarAfter] = true
	}
}

func partRead(t *testing.T, data json.RawMessage) storedPart {
	t.Helper()
	var part storedPart
	if err := json.Unmarshal(data, &part); err != nil {
		t.Fatalf("reading back the part %s: %v", data, err)
	}
	return part
}

func timesRead(t *testing.T, data json.RawMessage) storedTimes {
	t.Helper()
	var times storedTimes
	if err := json.Unmarshal(data, &times); err != nil {
		t.Fatalf("reading back the times %s: %v", data, err)
	}
	return times
}

func samePage(a, b *pageTally) bool {
	if !slices.Equal(timesOf(a.upstream), timesOf(b.upstream)) ||
		!reflect.DeepEqual(a.points.worked(), b.points.worked()) || !reflect.DeepEqual(a.points.taken(), b.points.taken()) {
		return false
	}
	x, y := *a, *b
	for _, p := range []*pageTally{&x, &y} {
		p.own, p.ownMaps, p.upstream, p.points = nil, false, upstreamTimes{}, nil
	}
	return reflect.DeepEqual(x, y)
}

func timesOf(u upstreamTimes) []time.Time {
	times := make([]time.Time, u.len())
	for i := range times {
		times[i] = u.at(i)
	}
	return times
}

func pageSaid(p *pageTally) string {
	if p == nil {
		return "none"
	}
	part, times := p.partOver(nil)
	said, err := json.Marshal(struct {
		Carried storedPage
		Part    storedPart
		Times   storedTimes
		Points  map[string]map[string]int
		Shares  map[string]map[string]float64
	}{p.carried(), part, times, p.points.worked(), p.points.taken()})
	if err != nil {
		return err.Error()
	}
	return string(said)
}

// pinnedPage holds a value of every stored key. Only a tally told on holds a
// request pending.
func pinnedPage() *pageTally {
	at := func(minutes int) time.Time { return time.Date(2026, 10, 7, 12, minutes, 0, 0, time.UTC) }
	var spent ledger.Spent
	spent.Add(foldOpus, "us", ledger.SpendOf(&ledger.Line{Kind: ledger.KindMessage, Usage: json.RawMessage(`{"input_tokens":10,"output_tokens":300}`)}))
	end := func(minutes int, stop string) turnEnd {
		return turnEnd{end: at(minutes), lined: stop != "", stop: stop, set: true}
	}
	return &pageTally{
		turns: []*turnTally{
			{
				prompt: "p1", started: at(0), last: end(1, "tool_use"), lastMain: end(1, "tool_use"), requests: 2, tools: map[string]int{"Read": 2},
				read: 90000, written: 2000, out: 300, spent: spent, accounts: []string{"work"}, mainAccounts: []string{"work"},
			},
			{
				prompt: "p2", started: at(70), last: end(71, ""), lastMain: turnEnd{set: true}, requests: 2, tools: map[string]int{}, accounts: []string{},
				mainAccounts: []string{}, pending: true, mainPending: true,
			},
		},
		prompts: map[string]int{"p1": 0, "p2": 1}, agents: map[string]string{"a1": "p2"}, inNone: true,
		begun: true, first: at(0), last: at(70), folds: []Fold{{From: at(1), To: at(70)}}, resumed: at(70), byMain: true,
		stretched: [2]stretching{
			{stretches: []Stretch{{Account: "work", From: at(0)}, {From: at(70)}}, open: true},
			{stretches: []Stretch{{Account: "work", From: at(0)}}},
		},
		goes:     []SessionModel{{Model: foldOpus, Account: "work"}},
		accounts: []accountSums{{account: "work", from: at(0), to: at(1), requests: 2, spent: spent}},
		kept:     map[string]keptLines{foldOpus: {account: "work", came: "new", kept: "sticky"}},
		totals:   sessionSums{requests: 2, spent: spent, read: 90000, sent: 92010},
		upstream: upstreamTimes{}.with([]time.Time{at(0), at(0).Add(1500 * time.Millisecond), at(70)}),
		flying:   []flight{{request: "r3", at: instantOf(at(70)), end: instantOf(at(71))}},
		points:   &pointing{days: []string{"2026-10-07"}, folded: map[string]int{"2026-10-07": 3}},
	}
}

func TestAPagesCarriedStateAndPartAreAllItHoldsByShortKeys(t *testing.T) {
	p := pinnedPage()
	carried, err := json.Marshal(p.carried())
	spent := `[{"m":"claude-opus-5-5","g":"us","i":10,"o":300,"c":true}]`
	want := `{"tn":2,"ag":1,"tm":3,"nn":true,"b":true,"f":{"s":1791374400},"l":{"s":1791378600},"fd":[{"f":{"s":1791374460},"t":{"s":1791378600}}],` +
		`"rs":{"s":1791378600},` +
		`"bm":true,"st":[{"s":[{"a":"work","f":{"s":1791374400}},{"f":{"s":1791378600}}],"o":true},{"s":[{"a":"work","f":{"s":1791374400}}]}],` +
		`"g":[{"m":"claude-opus-5-5","a":"work"}],"a":[{"ac":"work","f":{"s":1791374400},"t":{"s":1791374460},"r":2,"sp":` + spent + `}],` +
		`"k":{"claude-opus-5-5":{"a":"work","c":"new","k":"sticky"}},"tt":{"r":2,"sp":` + spent + `,"rd":90000,"s":92010},` +
		`"fl":[{"r":"r3","a":{"s":1791378600},"e":{"s":1791378660}}],"pt":{"d":["2026-10-07"],"f":{"2026-10-07":3}}}`
	if err != nil || string(carried) != want {
		t.Errorf("carried as\n%s, %v, want\n%s", carried, err, want)
	}
	part, times := put(t, p, nil)
	want = `{"t":[{"p":"p1","s":{"s":1791374400},"l":{"e":{"s":1791374460},"l":true,"s":"tool_use"},"lm":{"e":{"s":1791374460},"l":true,"s":"tool_use"},` +
		`"r":2,"tl":{"Read":2},"rd":90000,"w":2000,"o":300,"sp":` + spent + `,"a":["work"],"ma":["work"]},` +
		`{"i":1,"p":"p2","s":{"s":1791378600},"l":{"e":{"s":1791378660}},"lm":{},"r":2,"pn":true,"mp":true}],"a":{"a1":"p2"}}`
	if string(part) != want {
		t.Errorf("its part, folded on none, put as\n%s, want\n%s", part, want)
	}
	if want := `{"n":[1791374400000000000,1500000000,4198500000000]}`; string(times) != want {
		t.Errorf("its part's times put as\n%s, want\n%s", times, want)
	}
	restored, err := (&storedSession{Date: "2026-10-07", Page: carried}).pageOf([]ledger.SessionPart{{Part: part, Times: times}}, true)
	if err != nil {
		t.Fatalf("restored with error %v", err)
	}
	if !samePage(restored, p) || restored.own != nil || restored.ownMaps {
		t.Errorf("restored as\n%s, owning %v, its maps %t; want\n%s, owning nothing", pageSaid(restored), restored.own, restored.ownMaps, pageSaid(p))
	}
}

func put(t *testing.T, p, base *pageTally) (json.RawMessage, json.RawMessage) {
	t.Helper()
	part, times := p.partOver(base)
	putPart, err := json.Marshal(part)
	if err != nil {
		t.Fatal(err)
	}
	putTimes, err := json.Marshal(times)
	if err != nil {
		t.Fatal(err)
	}
	return putPart, putTimes
}

func TestAPagesPartIsWhatItsFoldAddedToTheTallyItRestedOn(t *testing.T) {
	base := pinnedPage()
	at := time.Date(2026, 10, 8, 9, 0, 0, 0, time.UTC)
	after := *base
	after.turns = slices.Clone(base.turns)
	after.turns[1] = base.turns[1].cloned()
	after.turns[1].requests++
	after.turns = append(after.turns, &turnTally{prompt: "p3", started: at, tools: map[string]int{}, accounts: []string{}, mainAccounts: []string{}})
	after.prompts = map[string]int{"p1": 0, "p2": 1, "p3": 2}
	after.agents = map[string]string{"a1": "p2", "a2": "p3"}
	after.upstream = base.upstream.with([]time.Time{at, at.Add(2 * time.Second)})
	part, times := put(t, &after, base)
	want := `{"t":[{"i":1,"p":"p2","s":{"s":1791378600},"l":{"e":{"s":1791378660}},"lm":{},"r":3,"pn":true,"mp":true},{"i":2,"p":"p3","s":{"s":1791450000}}],` +
		`"a":{"a2":"p3"}}`
	if string(part) != want {
		t.Errorf("its part over its base put as\n%s, want\n%s", part, want)
	}
	if want := `{"n":[1791450000000000000,2000000000]}`; string(times) != want {
		t.Errorf("its part's times over its base put as\n%s, want\n%s", times, want)
	}
	carried, err := json.Marshal(after.carried())
	if err != nil {
		t.Fatal(err)
	}
	root, rootTimes := put(t, base, nil)
	restored, err := (&storedSession{Date: "2026-10-08", Page: carried}).pageOf([]ledger.SessionPart{{Part: root, Times: rootTimes}, {Part: part, Times: times}}, true)
	if err != nil || !samePage(restored, &after) {
		t.Errorf("laid over its base's part, restored with error %v as\n%s\nwant\n%s", err, pageSaid(restored), pageSaid(&after))
	}
}

func TestAPagesPartIsPutAlikeOverAPageRestoredToFold(t *testing.T) {
	near := time.Date(2026, 10, 8, 9, 0, 0, 0, time.UTC)
	far := time.Date(2400, 3, 1, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name         string
		before, more []time.Time
		want         string
	}{
		{name: "within the years after within them", before: []time.Time{near}, more: []time.Time{near.Add(time.Second)}, want: `{"n":[1791450001000000000]}`},
		{name: "within the years after beyond them", before: []time.Time{far}, more: []time.Time{near}, want: `{"n":[1791450000000000000]}`},
		{name: "beyond the years after within them", before: []time.Time{near}, more: []time.Time{far, near}, want: `{"f":[{"s":13574692800},{"s":1791450000}]}`},
		{name: "none after within the years", before: []time.Time{near}, want: `{}`},
		{name: "none after beyond the years", before: []time.Time{far}, want: `{}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			base := pinnedPage()
			base.upstream = upstreamTimes{}.with(tt.before)
			carried, err := json.Marshal(base.carried())
			if err != nil {
				t.Fatal(err)
			}
			root, rootTimes := put(t, base, nil)
			restored := make(map[bool]*pageTally)
			for _, times := range []bool{true, false} {
				if restored[times], err = (&storedSession{Date: "2026-10-07", Page: carried}).pageOf([]ledger.SessionPart{{Part: root, Times: rootTimes}}, times); err != nil {
					t.Fatalf("restored with every time %t, with error %v", times, err)
				}
				after := *restored[times]
				after.upstream = after.upstream.with(tt.more)
				if _, got := put(t, &after, restored[times]); string(got) != tt.want {
					t.Errorf("over the page restored with every time %t, its part's times put as %s; want %s", times, got, tt.want)
				}
			}
			whole, folding := *restored[true], *restored[false]
			if held := folding.upstream; held.len() != len(tt.before) || held.nanos != nil || held.far != nil {
				t.Errorf("restored to fold, its times are %+v; want %d, none held", held, len(tt.before))
			}
			whole.upstream, folding.upstream = upstreamTimes{}, upstreamTimes{}
			if !samePage(&folding, &whole) {
				t.Errorf("restored to fold, as\n%s\nwant, but its times, as restored with every time\n%s", pageSaid(&folding), pageSaid(&whole))
			}
		})
	}
}

func TestAPagesZeroTimesAreLeftOutAndTheEpochKept(t *testing.T) {
	epoch := time.Unix(0, 0).UTC()
	begun := newPageTally()
	begun.begun, begun.first, begun.last = true, epoch, epoch
	tests := []struct {
		name string
		page *pageTally
		want string
	}{
		{name: "not begun", page: newPageTally(), want: `{"pt":{}}`},
		{name: "begun at the epoch", page: begun, want: `{"b":true,"f":{},"l":{},"pt":{}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.page.points = &pointing{}
			carried, err := json.Marshal(tt.page.carried())
			if err != nil || string(carried) != tt.want {
				t.Errorf("carried as %s, %v, want %s", carried, err, tt.want)
			}
			restored, err := (&storedSession{Date: "2026-10-07", Page: carried}).pageOf([]ledger.SessionPart{{Part: json.RawMessage(`{}`)}}, true)
			if err != nil || !samePage(restored, tt.page) {
				t.Errorf("restored with error %v as\n%s\nwant\n%s", err, pageSaid(restored), pageSaid(tt.page))
			}
		})
	}
}

func TestAPagesChainOfPartsIsLaidOverWhatItsStateCarries(t *testing.T) {
	none := []chainPart{{part: `{}`}}
	tests := []struct {
		name       string
		page       string
		parts      []chainPart
		turns      []int
		agents     []string
		times      []int64
		refused    bool
		timesAlone bool
	}{
		{
			name: "a turn as its newest part has it", page: `{"tn":2}`,
			parts: []chainPart{{part: `{"t":[{"p":"p1","r":1},{"i":1,"p":"p2","r":1}]}`}, {part: `{"t":[{"p":"p1","r":3}]}`}}, turns: []int{3, 1},
		},
		{
			name: "every agent first seen", page: `{"ag":2}`, parts: []chainPart{{part: `{"a":{"a1":"p1"}}`}, {part: `{}`}, {part: `{"a":{"a2":"p1"}}`}},
			agents: []string{"a1", "a2"},
		},
		{
			name: "every part's times in turn", page: `{"tm":4}`,
			parts: []chainPart{{part: `{}`, times: `{"n":[1000,5]}`}, {part: `{}`}, {part: `{}`, times: `{"n":[2000]}`}, {part: `{}`, times: `{"f":[{"n":3000}]}`}},
			times: []int64{1000, 1005, 2000, 3000},
		},
		{name: "no page", parts: none, refused: true},
		{name: "a page that isn't one", page: `{"tn":"two"}`, parts: none, refused: true},
		{name: "a part that isn't one", page: `{}`, parts: []chainPart{{part: `{"t":{}}`}}, refused: true},
		{name: "more turns than any room", page: `{"tn":9000000000000000000}`, parts: none, refused: true},
		{name: "more turns than its parts hold", page: `{"tn":2}`, parts: []chainPart{{part: `{"t":[{"p":"p1"}]}`}}, refused: true},
		{name: "fewer turns than none", page: `{"tn":-1}`, parts: none, refused: true},
		{name: "a turn below the count in no part", page: `{"tn":2}`, parts: []chainPart{{part: `{"t":[{"p":"p1"}]}`}, {part: `{"t":[{"p":"p1"}]}`}}, refused: true},
		{name: "a turn beyond the count", page: `{"tn":1}`, parts: []chainPart{{part: `{"t":[{"p":"p1"},{"i":1,"p":"p2"}]}`}}, refused: true},
		{name: "more agents than its parts give", page: `{"ag":2}`, parts: []chainPart{{part: `{"a":{"a1":"p1"}}`}}, refused: true},
		{name: "fewer agents than its parts give", page: `{"ag":1}`, parts: []chainPart{{part: `{"a":{"a1":"p1"}}`}, {part: `{"a":{"a2":"p1"}}`}}, refused: true},
		{name: "more times than its parts give", page: `{"tm":3}`, parts: []chainPart{{part: `{}`, times: `{"n":[1000,5]}`}}, refused: true, timesAlone: true},
		{name: "times of a part of none", page: `{"tm":1}`, parts: none, refused: true, timesAlone: true},
		{name: "fewer times than none", page: `{"tm":-1}`, parts: none, refused: true},
		{name: "times that aren't JSON", page: `{"tm":1}`, parts: []chainPart{{part: `{}`, times: `{"n":[1000`}}, refused: true, timesAlone: true},
		{name: "times that aren't any", page: `{"tm":1}`, parts: []chainPart{{part: `{}`, times: `{"n":["now"]}`}}, refused: true, timesAlone: true},
		{
			name: "a chain without its whole part, a later one holding every turn", page: `{"tn":1,"ag":1,"tm":3}`,
			parts: []chainPart{{part: `{"t":[{"p":"p1","r":2}]}`, times: `{"n":[2000]}`}}, refused: true,
		},
		{name: "a turn before the first", page: `{"tn":1}`, parts: []chainPart{{part: `{"t":[{"i":-1,"p":"p1"}]}`}}, refused: true},
		{name: "two turns serving one prompt", page: `{"tn":2}`, parts: []chainPart{{part: `{"t":[{"p":"p1"},{"i":1,"p":"p1"}]}`}}, refused: true},
		{
			name: "times as nanoseconds and instants at once", page: `{}`, parts: []chainPart{{part: `{}`, times: `{"n":[1000],"f":[{"n":2000}]}`}},
			refused: true, timesAlone: true,
		},
		{name: "points whose days aren't dates", page: `{"pt":{"d":["7 October"]}}`, parts: none, refused: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st := storedSession{Date: "2026-10-07"}
			if tt.page != "" {
				st.Page = json.RawMessage(tt.page)
			}
			parts := make([]ledger.SessionPart, len(tt.parts))
			for i, p := range tt.parts {
				parts[i].Part = json.RawMessage(p.part)
				if p.times != "" {
					parts[i].Times = json.RawMessage(p.times)
				}
			}
			for _, times := range []bool{true, false} {
				p, err := st.pageOf(parts, times)
				if refused := tt.refused && (times || !tt.timesAlone); (err != nil) != refused {
					t.Fatalf("restored with every time %t, with error %v; want it refused %t", times, err, refused)
				}
				if err != nil {
					continue
				}
				var turns []int
				for _, turn := range p.turns {
					turns = append(turns, turn.requests)
				}
				if agents := slices.Sorted(maps.Keys(p.agents)); !slices.Equal(turns, tt.turns) || !slices.Equal(agents, tt.agents) {
					t.Errorf("restored with every time %t, with turns of %v requests, the agents %v; want %v, %v", times, turns, agents, tt.turns, tt.agents)
				}
				if times {
					checkTimes(t, p.upstream, tt.times)
					continue
				}
				var carried storedPage
				if err := json.Unmarshal(st.Page, &carried); err != nil || p.upstream.len() != carried.Times || p.upstream.len() != p.upstream.unheld {
					t.Errorf("restored to fold, its times are %+v; want the %d it carries, none held", p.upstream, carried.Times)
				}
			}
		})
	}
}

type chainPart struct {
	part, times string
}

func checkTimes(t *testing.T, u upstreamTimes, want []int64) {
	t.Helper()
	var times []int64
	for _, at := range timesOf(u) {
		times = append(times, at.UnixNano())
	}
	if !slices.Equal(times, want) {
		t.Errorf("restored with the times %v, want %v", times, want)
	}
}

func TestASessionsPageJSONCantCarryIsLeftOutOfItsState(t *testing.T) {
	day, end := digestDay()
	held := readOf(arrivedBefore(generatedSession(2), end), nil, ledger.Pricing, day, instantOf(end), true)
	held.page = held.page.pointed(&pointing{done: map[string]map[string]float64{"work": {"5h": math.NaN()}}})
	f, err := held.folded(nil)
	if err != nil || f.Part != nil || f.Times != nil {
		t.Fatalf("folded with error %v, the part %s, its times %s; want it folded, no part", err, f.Part, f.Times)
	}
	var st storedSession
	if err := json.Unmarshal(f.State, &st); err != nil || st.Page != nil || st.Counts[day.Date] == 0 {
		t.Fatalf("its state, %s, reads with error %v; want it read, its counts and no page", f.State, err)
	}
	next := Today(end)
	if s, err := st.restored(ledger.Pricing, next); err != nil || s.page != nil {
		t.Errorf("its state restored with error %v, its page tallied %t; want it restored untallied", err, err == nil && s.page != nil)
	}
	if _, err := st.restoredPaged(ledger.Pricing, next, nil, true); err == nil {
		t.Error("its state restored paged, want it refused")
	}
}

func TestASessionsStateRestoredForItsStoryNeverReadsItsPage(t *testing.T) {
	day, end := digestDay()
	st, err := readOf(arrivedBefore(generatedSession(2), end), nil, ledger.Pricing, day, instantOf(end), false).stored()
	if err != nil {
		t.Fatal(err)
	}
	st.Page = json.RawMessage(`{"tn":"two"}`)
	if _, err := st.restored(ledger.Pricing, Today(end)); err != nil {
		t.Errorf("restored with error %v, want it restored", err)
	}
	if _, err := st.restoredPaged(ledger.Pricing, Today(end), []ledger.SessionPart{{Part: json.RawMessage(`{}`)}}, true); err == nil {
		t.Error("restored paged, want it refused")
	}
}
