package views

import (
	"cmp"
	"fmt"
	"iter"
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/events"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/status"
)

func readHeldBack(l Ledger, through func(date string) LogFilter, from string, s Stream, prices ledger.Table, now time.Time) (LogRead, HeldSessions) {
	return readBeside(l, HoldSessions(prices), through, from, s, now)
}

func readBeside(l Ledger, held HeldSessions, through func(date string) LogFilter, from string, s Stream, now time.Time) (LogRead, HeldSessions) {
	read := ReadLog(held.prices)
	take := func(day LogDay) {
		var fresh *HeldSessions
		if read, fresh = read.TakenBack(l, day, held, s, now); fresh != nil {
			held = held.With(*fresh)
		}
	}
	take(rawDay(l, Today(now).Date))
	for day := dayfile.DayStart(now, -1); dayfile.DateOf(day) >= from; day = dayfile.DayStart(day, -1) {
		date := dayfile.DateOf(day)
		take(ReadDay(l, date, through(date), PoolRead{}))
	}
	return read, held
}

func heldWhole(l Ledger, from string, s Stream, prices ledger.Table, now time.Time) LogRead {
	read, _ := readHeldBack(l, func(string) LogFilter { return LogFilter{} }, from, s, prices, now)
	return read
}

func shownThrough(l Ledger, read LogRead, f LogFilter, from string, s Stream, prices ledger.Table, now time.Time) []any {
	start, _, _ := dayfile.Day(from)
	table := LogRows(LogSources{
		From: start, Oldest: OldestDay{Day: dayOf(from), Keep: 30 * 24 * time.Hour}, Read: read, Stream: s,
		Totals: TotalsOn(l, dayfile.Span(start, dayfile.DayStart(now, 0)), now, prices), Filter: f, Now: now,
	})
	var shown []any
	for _, line := range table.All() {
		details, _ := line.Details()
		shown = append(shown, LogLine{Row: line.Row, Rule: line.Rule, Oldest: line.Oldest}, details)
	}
	today := Today(now)
	return append(shown, table.Count(today.Date), table.Awaited(today))
}

func widened(r *rand.Rand, f LogFilter, ids filterIDs) LogFilter {
	return LogFilter{
		Accounts: widenedChoice(r, f.Accounts, ids.accounts), Models: widenedChoice(r, f.Models, ids.models),
		Sessions: widenedChoice(r, f.Sessions, ids.sessions), Kinds: slices.DeleteFunc(RowKinds(), func(RowKind) bool { return r.IntN(2) == 0 }),
		Failed: f.Failed && r.IntN(2) == 0,
	}
}

func widenedChoice(r *rand.Rand, choice, ids []string) []string {
	switch {
	case len(choice) == 0 || r.IntN(3) == 0:
		if r.IntN(2) == 0 {
			return []string{}
		}
		return nil
	case r.IntN(2) == 0:
		choice = append(slices.Clone(choice), ids[r.IntN(len(ids))])
	}
	return slices.Compact(slices.Sorted(slices.Values(choice)))
}

func (c *digestChain) drawnStream(r *rand.Rand) Stream {
	if r.IntN(2) == 0 {
		return Stream{}
	}
	filed := filedDates(c.lines)
	return toldBack(c.lines, []string{filed[r.IntN(len(filed))]})
}

const (
	heldDropped  = "a past day held through a filter, dropping lines the read whole holds"
	heldNone     = "a past day held through a filter, holding none of its lines"
	heldTold     = "a past day read whole as the stream tells of a request on it, the filter not keeping every line"
	heldRefilter = "a past day held through a filter read again through its join with another"
)

const heldFilters = 4

func readsThrough(t *testing.T, check func(c *digestChain, f *ledger.Follower, r *rand.Rand)) {
	t.Helper()
	for _, w := range throughWorlds {
		c := w.chain(t)
		f, filed := c.follower(), filedDates(c.lines)
		last := filed[len(filed)-1]
		r := rand.New(rand.NewPCG(c.seed, 0xb2))
		for _, day := range c.days() {
			after := yesterdayOf(day) == last
			if after {
				c.by(day.Start.Add(30 * time.Minute))
				check(c, f, r)
			}
			c.by(day.Start.Add(90 * time.Minute))
			if after {
				check(c, f, r)
				break
			}
		}
	}
}

func TestAReadHeldThroughAFilterShowsThroughOneItServesWhatTheReadWholeShows(t *testing.T) {
	t.Parallel()
	met := make(map[string]bool)
	readsThrough(t, func(c *digestChain, f *ledger.Follower, r *rand.Rand) {
		from, ids, prices := filedDates(c.lines)[0], idsOf(c.lines), changingPrices()
		s := c.drawnStream(r)
		whole := heldWhole(f, from, s, prices, c.at)
		for range heldFilters {
			shows := drawnFilter(r, ids)
			within := widened(r, shows, ids)
			read, _ := readHeldBack(f, func(date string) LogFilter { return within.ThroughOn(s, date) }, from, s, prices, c.at)
			if got, want := shownThrough(f, read, shows, from, s, prices, c.at), shownThrough(f, whole, shows, from, s, prices, c.at); !reflect.DeepEqual(got, want) {
				c.t.Errorf("%s at %v: its past days held through %+v, the Log through %+v shows otherwise than held whole\n%s", c.name, c.at, within, shows, unlike(got, want))
			}
			notedHeld(met, read, whole, within, s)
		}
	})
	for _, moment := range []string{heldDropped, heldNone, heldTold} {
		if !met[moment] {
			t.Errorf("no world meets %s", moment)
		}
	}
}

func notedHeld(met map[string]bool, read, whole LogRead, within LogFilter, s Stream) {
	if read.Len() < whole.Len() {
		met[heldDropped] = true
	}
	for _, d := range read.days {
		switch {
		case !d.through.whole() && d.lines.len() == 0:
			met[heldNone] = true
		case d.through.whole() && !within.whole() && tellsOfLineOn(s, d.day.Date):
			met[heldTold] = true
		}
	}
}

func TestAReadRefilteredHoldsWhatTheReadAfreshThroughTheJoinHolds(t *testing.T) {
	t.Parallel()
	met := make(map[string]bool)
	readsThrough(t, func(c *digestChain, f *ledger.Follower, r *rand.Rand) {
		from, ids, prices := filedDates(c.lines)[0], idsOf(c.lines), changingPrices()
		s := c.drawnStream(r)
		whole := heldWhole(f, from, s, prices, c.at)
		for range heldFilters {
			was, shows := drawnFilter(r, ids), drawnFilter(r, ids)
			read, held := readHeldBack(f, func(date string) LogFilter { return was.ThroughOn(s, date) }, from, s, prices, c.at)
			refiltered, through := refilteredAll(f, read, held, shows, s, c.at)
			afresh, _ := readHeldBack(f, func(date string) LogFilter {
				if joined, ok := through[date]; ok {
					return joined
				}
				return was.ThroughOn(s, date)
			}, from, s, prices, c.at)
			if len(through) > 0 {
				met[heldRefilter] = true
			}
			said := fmt.Sprintf("%s at %v: held through %+v, refiltered for %+v", c.name, c.at, was, shows)
			if !refiltered.Serves(shows) || !refiltered.Serves(was) || refiltered.Same(read) != (len(through) == 0) {
				c.t.Errorf("%s: serves it %t, the one it was held through %t, the same read %t; want both served, another read where any day was read again",
					said, refiltered.Serves(shows), refiltered.Serves(was), refiltered.Same(read))
			}
			for _, by := range []LogFilter{shows, was, {}} {
				if got, want := shownThrough(f, refiltered, by, from, s, prices, c.at), shownThrough(f, afresh, by, from, s, prices, c.at); !reflect.DeepEqual(got, want) {
					c.t.Errorf("%s: through %+v it shows otherwise than read afresh\n%s", said, by, unlike(got, want))
				}
			}
			if got, want := shownThrough(f, refiltered, shows, from, s, prices, c.at), shownThrough(f, whole, shows, from, s, prices, c.at); !reflect.DeepEqual(got, want) {
				c.t.Errorf("%s: it shows otherwise than held whole\n%s", said, unlike(got, want))
			}
		}
	})
	if !met[heldRefilter] {
		t.Errorf("no world meets %s", heldRefilter)
	}
}

func refilteredAll(l Ledger, read LogRead, held HeldSessions, f LogFilter, s Stream, now time.Time) (LogRead, map[string]LogFilter) {
	through := make(map[string]LogFilter)
	for _, day := range read.Unserved(f) {
		through[day.Date] = read.RefilterThrough(day.Date, f, s)
		var fresh *HeldSessions
		if read, fresh, _ = read.Refiltered(l, ReadDay(l, day.Date, through[day.Date], PoolRead{}), held, s, now); fresh != nil {
			held = held.With(*fresh)
		}
	}
	return read, through
}

func throughDay(date string, f LogFilter, lines ...ledger.Held) LogDay {
	day := RecordsOf(lines)
	day.through, day.date = f.through(), date
	return day
}

func heldRequests(read LogRead) []string {
	var ids []string
	for l := range read.lines() {
		ids = append(ids, cmp.Or(l.flight.request, "-"))
	}
	return ids
}

func TestADayHeldThroughAFilterKeepsWhatItKeepsAndToldLinesEachCountedFirst(t *testing.T) {
	at := time.Date(2026, 10, 7, 9, 0, 0, 0, time.Local)
	date, now := dayfile.DateOf(at), at.Add(48*time.Hour)
	line := func(id, account string, seconds int) ledger.Held {
		return ledger.Held{
			At: at.Add(time.Duration(seconds) * time.Second), Request: id, Kind: ledger.KindMessage, Session: "s", Model: foldOpus, Account: account, Status: 200,
			TotalMS: 1500,
		}
	}
	lasting := func(l ledger.Held, ms int64) ledger.Held {
		l.TotalMS = ms
		return l
	}
	told := func(l ledger.Held) Stream {
		return Stream{Requests: map[string]Told{l.Request: {Request: l.Request, Session: l.Session, Sent: l.At, Ended: l.At.Add(time.Second)}}}
	}
	ofWork := LogFilter{Accounts: []string{"work"}}
	tests := []struct {
		name        string
		read        []ledger.Held
		stream      Stream
		late        []ledger.Held
		want        []string
		lateChanged bool
		// The counted line that ended last.
		last ledger.Held
	}{
		{name: "the lines its filter keeps", read: []ledger.Held{line("r1", "work", 0), line("r2", "personal", 2)}, want: []string{"r1"},
			last: line("r2", "personal", 2)},
		{name: "a line its filter keeps not, of a request the stream tells of", read: []ledger.Held{line("r1", "work", 0), line("r2", "personal", 2)},
			stream: told(line("r2", "personal", 2)), want: []string{"r1", "r2"}, last: line("r2", "personal", 2)},
		{name: "a line with an id given twice", read: []ledger.Held{line("r1", "work", 0), line("r1", "work", 0)}, want: []string{"r1"}, last: line("r1", "work", 0)},
		{name: "a line without an id given twice", read: []ledger.Held{line("", "work", 0), line("", "work", 0), line("", "personal", 1), line("", "personal", 1)},
			want: []string{"-", "-"}, last: line("", "personal", 1)},
		{name: "two copies of a request, the first of an account its filter keeps not, the second ending later",
			read: []ledger.Held{line("r1", "personal", 0), lasting(line("r1", "work", 0), 3000)}, last: line("r1", "personal", 0)},
		{name: "a line read late onto it, its filter keeping it", read: []ledger.Held{line("r1", "work", 0)},
			late: []ledger.Held{line("r1", "work", 0), line("r3", "work", 3)}, want: []string{"r1", "r3"}, lateChanged: true, last: line("r3", "work", 3)},
		{name: "a line read late onto it, its filter keeping it not", read: []ledger.Held{line("r1", "work", 0)},
			late: []ledger.Held{line("r1", "work", 0), line("r4", "personal", 4)}, want: []string{"r1"}, lateChanged: true, last: line("r4", "personal", 4)},
		{name: "a line read late onto it, its filter keeping it not, ending before the last", read: []ledger.Held{line("r1", "work", 0)},
			late: []ledger.Held{line("r4", "personal", -1)}, want: []string{"r1"}, last: line("r1", "work", 0)},
		{name: "a line read late onto it, its filter keeping it not, of a request the stream tells of", read: []ledger.Held{line("r1", "work", 0)},
			stream: told(line("r4", "personal", 4)), late: []ledger.Held{line("r4", "personal", 4)}, want: []string{"r1", "r4"}, lateChanged: true,
			last: line("r4", "personal", 4)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			taking := LogTaking{Held: HoldSessions(ledger.Pricing), Stream: tt.stream, Now: now}
			read := ReadLog(ledger.Pricing).Taken(throughDay(date, ofWork, tt.read...), true, taking)
			got := read
			if tt.late != nil {
				got = read.Taken(RecordsOf(tt.late), true, taking)
				if changed := !got.Same(read); changed != tt.lateChanged {
					t.Errorf("read late onto the day, the read changed %t, want %t", changed, tt.lateChanged)
				}
			}
			if wrote, want := got.WrittenTo(), tt.last.At.Add(time.Duration(tt.last.TotalMS)*time.Millisecond); !wrote.Equal(want) {
				t.Errorf("the ledger last wrote at %v, the read says, want %v, the end of the last line counted", wrote, want)
			}
			if ids := heldRequests(got); !slices.Equal(ids, tt.want) {
				t.Errorf("held through %+v, the day holds %v, want %v", ofWork, ids, tt.want)
			}
			if !got.Serves(ofWork) || got.Serves(LogFilter{}) {
				t.Errorf("the read serves %+v %t, every line %t; want it to serve the one it's held through alone", ofWork, got.Serves(ofWork), got.Serves(LogFilter{}))
			}
		})
	}
}

type sessionsAsked struct {
	filedLedger
	ids *[]string
}

func (a sessionsAsked) Sessions(in ledger.RoutedIn, ids []string, rest func(string) ledger.Rest, take func(string, ledger.Line)) map[string]ledger.SessionFrom {
	*a.ids = append(*a.ids, ids...)
	return a.filedLedger.Sessions(in, ids, rest, take)
}

func (a sessionsAsked) SessionsOf(in ledger.RoutedIn, ids []string, rest func(string) ledger.Rest, take func(string, ledger.Line)) map[string]ledger.SessionFrom {
	*a.ids = append(*a.ids, ids...)
	return a.filedLedger.SessionsOf(in, ids, rest, take)
}

func TestTheLogWantsOnlyTheSessionsOfTheLinesItsReadKeeps(t *testing.T) {
	at := time.Date(2026, 10, 7, 9, 0, 0, 0, time.Local)
	date, now := dayfile.DateOf(at), at.Add(48*time.Hour)
	line := func(id, session string, at time.Time) ledger.Line {
		return ledger.Line{At: at, Request: id, Kind: ledger.KindMessage, Session: session, Model: foldOpus, Account: "work", Status: 200}
	}
	a1, b1, c1, d1 := line("a1", "a", at), line("b1", "b", at.Add(time.Second)), line("c1", "c", at.Add(2*time.Second)), line("d1", "d", now.Add(-time.Hour))
	tellsOf := func(l ledger.Line) Stream {
		return Stream{Requests: map[string]Told{l.Request: {Request: l.Request, Session: l.Session, Sent: l.At}}}
	}
	ofA := LogFilter{Sessions: []string{"a"}}
	late := RecordsOf([]ledger.Held{{Line: c1}})
	tests := []struct {
		name       string
		stream     Stream
		back, late []string
	}{
		{name: "telling of none", back: []string{"a"}, late: []string{"a"}},
		{name: "telling of a request of b, its line dropped", stream: tellsOf(b1), back: []string{"a", "b"}, late: []string{"a", "b"}},
		{name: "telling of a request of c, its line read late", stream: tellsOf(c1), back: []string{"a"}, late: []string{"a", "c"}},
	}
	for _, tt := range tests {
		for _, today := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, today held %t", tt.name, today), func(t *testing.T) {
				var asks, also []string
				l := sessionsAsked{lines: []ledger.Line{a1, b1, c1, d1}, now: now, ids: &asks}
				read, held := ReadLog(ledger.Pricing), HoldSessions(ledger.Pricing)
				if today {
					var fresh *HeldSessions
					read, fresh = read.TakenBack(l, RecordsOf([]ledger.Held{{Line: d1}}), held, tt.stream, now)
					held, also, asks = held.With(*fresh), []string{"d"}, nil
				}
				read, fresh := read.TakenBack(l, throughDay(date, ofA, ledger.Held{Line: a1}, ledger.Held{Line: b1}), held, tt.stream, now)
				if fresh == nil || !slices.Equal(asks, tt.back) {
					t.Errorf("a day read back through %+v reads the store the sessions %v, want %v", ofA, asks, tt.back)
				}
				if got, want := read.Wanted(tt.stream), append(slices.Clone(tt.back), also...); !slices.Equal(got, want) {
					t.Errorf("a day held through %+v wants %v, want %v", ofA, got, want)
				}
				if got, want := read.Wanted(tt.stream, late), append(slices.Clone(tt.late), also...); !slices.Equal(got, want) {
					t.Errorf("a line of c read late onto a day held through %+v, the Log wants %v, want %v", ofA, got, want)
				}
			})
		}
	}
}

func heldThrough(now time.Time, days map[string]LogFilter) LogRead {
	line := func(at time.Time) ledger.Held {
		return ledger.Held{At: at, Request: "r-" + dayfile.DateOf(at), Kind: ledger.KindMessage, Session: "s", Model: foldOpus, Account: "work", Status: 200}
	}
	taking := LogTaking{Held: HoldSessions(ledger.Pricing), Now: now}
	read := ReadLog(ledger.Pricing).Taken(RecordsOf([]ledger.Held{line(now.Add(-time.Hour))}), true, taking)
	for date, f := range days {
		start, _, _ := dayfile.Day(date)
		read = read.Taken(throughDay(date, f, line(start.Add(12*time.Hour))), true, taking)
	}
	return read
}

func TestAReadServesAFilterEachDayItHoldsServes(t *testing.T) {
	now := time.Date(2026, 10, 9, 9, 0, 0, 0, time.Local)
	work, personal, s := []string{"work"}, []string{"personal"}, []string{"s"}
	read := heldThrough(now, map[string]LogFilter{
		"2026-10-07": {Sessions: s},
		"2026-10-08": {Accounts: work, Models: []string{}, Failed: true},
	})
	was := LogFilter{Sessions: s, Accounts: work, Failed: true}
	tests := []struct {
		name     string
		f        LogFilter
		unserved []string
	}{
		{"one within both", LogFilter{Sessions: s, Accounts: work, Models: []string{foldOpus}, Kinds: []RowKind{RowCheck}, Failed: true}, nil},
		{"one within both, ticking no model as empty", LogFilter{Sessions: s, Accounts: work, Models: []string{}, Failed: true}, nil},
		{"one keeping more than the failed", LogFilter{Sessions: s, Accounts: work}, []string{"2026-10-08"}},
		{"another account's", LogFilter{Sessions: s, Accounts: personal, Failed: true}, []string{"2026-10-08"}},
		{"every line", LogFilter{}, []string{"2026-10-08", "2026-10-07"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var unserved []string
			for _, d := range read.Unserved(tt.f) {
				unserved = append(unserved, d.Date)
			}
			if !slices.Equal(unserved, tt.unserved) || read.Serves(tt.f) != (len(tt.unserved) == 0) {
				t.Errorf("Unserved(%+v) = %v, Serves %t; want %v", tt.f, unserved, read.Serves(tt.f), tt.unserved)
			}
			want := was
			if len(tt.unserved) == 0 {
				want = tt.f
			}
			if got := read.Through(tt.f, was); !got.Equal(want) {
				t.Errorf("Through(%+v, %+v) = %+v, want %+v", tt.f, was, got, want)
			}
		})
	}
}

func TestADayIsRefilteredThroughTheJoinOfItsFilterAndTheOneShown(t *testing.T) {
	now := time.Date(2026, 10, 9, 9, 0, 0, 0, time.Local)
	work, personal := []string{"work"}, []string{"personal"}
	read := heldThrough(now, map[string]LogFilter{"2026-10-07": {Accounts: work}})
	start, _, _ := dayfile.Day("2026-10-07")
	told := Stream{Requests: map[string]Told{"r1": {Request: "r1", Session: "s", Sent: start.Add(12 * time.Hour)}}}
	shows := LogFilter{Accounts: personal, Kinds: []RowKind{RowCount}}
	tests := []struct {
		name, date string
		s          Stream
		want       LogFilter
	}{
		{"a day held through an account's", "2026-10-07", Stream{}, LogFilter{Accounts: []string{"work", "personal"}}},
		{"a day held through an account's, the stream telling of a request on it", "2026-10-07", told, LogFilter{}},
		{"today, held whole", "2026-10-09", Stream{}, LogFilter{}},
		{"a day not held", "2026-10-08", Stream{}, LogFilter{Accounts: personal}},
		{"a day not held, the stream telling of a request on it", "2026-10-08", Stream{Requests: map[string]Told{"r2": {Request: "r2", Session: "s", Sent: start.Add(36 * time.Hour)}}},
			LogFilter{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := read.RefilterThrough(tt.date, shows, tt.s); !got.Equal(tt.want) {
				t.Errorf("RefilterThrough(%s, %+v) = %+v, want %+v", tt.date, shows, got, tt.want)
			}
		})
	}
}

func TestARefilteredReadHoldsTheDayReadAgainInPlaceOfTheDayItHeld(t *testing.T) {
	now := time.Date(2026, 10, 9, 9, 0, 0, 0, time.Local)
	start, _, _ := dayfile.Day("2026-10-07")
	line := func(id, account string) ledger.Line {
		return ledger.Line{At: start.Add(12 * time.Hour), Request: id, Kind: ledger.KindMessage, Session: "s", Model: foldOpus, Account: account, Status: 200}
	}
	work, both := LogFilter{Accounts: []string{"work"}}, LogFilter{Accounts: []string{"work", "personal"}}
	lines := []ledger.Held{{Line: line("r1", "work")}, {Line: line("r2", "personal")}}
	l := filedLedger{lines: []ledger.Line{lines[0].Line, lines[1].Line}, now: now}
	read := heldThrough(now, map[string]LogFilter{"2026-10-08": work})
	read, _ = read.TakenBack(l, throughDay("2026-10-07", work, lines...), HoldSessions(ledger.Pricing), Stream{}, now)
	src := LogSources{From: start, Read: read, Filter: work, Now: now}
	tabled := LogLinesOf(LogLines{}, src)
	tests := []struct {
		name    string
		day     LogDay
		want    []string
		through []LogFilter
	}{
		{"read again through two accounts'", throughDay("2026-10-07", both, lines...), []string{"r1", "r2", "r-2026-10-08", "r-2026-10-09"},
			[]LogFilter{both, work, {}}},
		{"read again whole", throughDay("2026-10-07", LogFilter{}, lines...), []string{"r1", "r2", "r-2026-10-08", "r-2026-10-09"},
			[]LogFilter{{}, work, {}}},
		{"read again whole, of no line", throughDay("2026-10-07", LogFilter{}), []string{"r-2026-10-08", "r-2026-10-09"}, []LogFilter{work, {}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, _, ok := read.Refiltered(l, tt.day, HoldSessions(ledger.Pricing), Stream{}, now)
			if !ok {
				t.Fatal("refiltering a day the read holds, it refused")
			}
			var through []LogFilter
			for _, d := range got.days {
				through = append(through, d.through)
			}
			if ids := heldRequests(got); !slices.Equal(ids, tt.want) || !slices.EqualFunc(through, tt.through, LogFilter.Equal) {
				t.Errorf("refiltered, the read holds %v through %+v, want %v through %+v", ids, through, tt.want, tt.through)
			}
			if got.Same(read) {
				t.Error("refiltered, the read is the same read, want another")
			}
			refiltered := src
			refiltered.Read = got
			if caught, afresh := LogLinesOf(tabled, refiltered), linesOf(got, work, Today(start)); !reflect.DeepEqual(caught, afresh) {
				t.Errorf("the lines tabled of the read before, caught up with it refiltered, are\n%+v\nwant them tabled afresh\n%+v", caught, afresh)
			}
		})
	}
}

func TestARefilteredReadRefusesADayItDoesntHold(t *testing.T) {
	now := time.Date(2026, 10, 9, 9, 0, 0, 0, time.Local)
	start, _, _ := dayfile.Day("2026-10-06")
	line := ledger.Line{At: start.Add(12 * time.Hour), Request: "r0", Kind: ledger.KindMessage, Session: "s", Model: foldOpus, Account: "work", Status: 200}
	var asks []string
	l := sessionsAsked{lines: []ledger.Line{line}, now: now, ids: &asks}
	read := heldThrough(now, map[string]LogFilter{"2026-10-08": {Accounts: []string{"work"}}})
	for _, day := range []LogDay{throughDay("2026-10-06", LogFilter{}, ledger.Held{Line: line}), RecordsOf([]ledger.Held{{Line: line}})} {
		got, fresh, ok := read.Refiltered(l, day, HoldSessions(ledger.Pricing), Stream{}, now)
		if ok || !got.Same(read) || fresh != nil || len(asks) > 0 || !slices.Equal(heldRequests(got), heldRequests(read)) {
			t.Errorf("refiltering a day of %q it doesn't hold, the read took it %t, is the same read %t, read the store %v, holds %v; want it refused, as it was",
				day.date, ok, got.Same(read), asks, heldRequests(got))
		}
	}
}

func TestAFilterKeepsARecordAsItChoosesItsRow(t *testing.T) {
	for seed := range uint64(60) {
		lines := generatedRun(seed)
		r := rand.New(rand.NewPCG(seed, 0xb2))
		for range 10 {
			f := drawnFilter(r, idsOf(lines))
			for i := range lines {
				rec := lineRecordOf(&lines[i])
				row := lineFacts(&rec.rowRecord, nil)
				if f.keeps(&rec) != f.chose(&row) {
					t.Fatalf("run %d: %+v keeps the record of %s %t, chooses its row %t", seed, f, lines[i].Request, f.keeps(&rec), f.chose(&row))
				}
			}
		}
	}
}

func TestLinesTabledSayTheFilterTheyreTabledThrough(t *testing.T) {
	f := LogFilter{Sessions: []string{"s"}, Kinds: []RowKind{RowRequest}}
	if got := LogLinesOf(LogLines{}, LogSources{Read: ReadLog(ledger.Pricing), Filter: f, Now: time.Now()}).Filter(); !got.Equal(f) {
		t.Errorf("lines tabled through %+v say %+v", f, got)
	}
	if got := (LogLines{}).Filter(); !got.Equal(LogFilter{}) {
		t.Errorf("lines never tabled say %+v, want the zero LogFilter", got)
	}
}

type eventFiles []events.Line

func (f eventFiles) Between(from, to time.Time) iter.Seq[events.Line] {
	return func(yield func(events.Line) bool) {
		for _, l := range f {
			if !l.At.Before(from) && l.At.Before(to) && !yield(l) {
				return
			}
		}
	}
}

func (f eventFiles) FirstDay() (time.Time, error) {
	return Today(f[0].At).Start, nil
}

func eventsShown(src LogEventSources) []any {
	table := LogEvents(src)
	shown := []any{table.Rows, table.Lines, table.Today}
	for _, e := range table.told {
		details, _ := table.Details(e.row.Key, src.Read)
		shown = append(shown, details)
	}
	return shown
}

func TestTheLogsEventsReadOnlyTheDaysItsReadHoldsWhole(t *testing.T) {
	now := time.Date(2026, 10, 9, 9, 0, 0, 0, time.Local)
	today, yesterday, before := Today(now), Today(dayfile.DayStart(now, -1)), Today(dayfile.DayStart(now, -2))
	capped := today.Start.Add(30 * time.Minute)
	line := func(id, session string, at time.Time) ledger.Line {
		return ledger.Line{
			At: at, Request: id, Kind: ledger.KindMessage, Session: session, Model: foldOpus, Account: "work", Status: 200, Dir: "/work/" + session,
		}
	}
	lines := []ledger.Line{
		line("a5", "a", before.Start.Add(12*time.Hour)),
		line("a7", "a", capped.Add(-55*time.Minute)), line("b7", "b", capped.Add(-50*time.Minute)),
		line("c9", "c", capped.Add(-20*time.Minute)),
	}
	event := func(id int, e status.Event) events.Line {
		e.ID = id
		return events.Line{Event: e, Run: before.Start}
	}
	files := eventFiles{
		event(1, status.Event{At: before.Start.Add(13 * time.Hour), Kind: status.EventPressure, Account: "work"}),
		event(2, status.Event{At: yesterday.Start.Add(20 * time.Hour), Kind: status.EventLimit, Account: "personal"}),
		event(3, status.Event{At: capped, Kind: status.EventCap, Account: "work"}),
		event(4, status.Event{At: capped.Add(5 * time.Minute), Kind: status.EventMoved, Session: "c", From: "work", To: "personal"}),
	}
	l := filedLedger{lines: lines, now: now}
	on := func(day LedgerDay, f LogFilter) LogDay {
		var held []ledger.Held
		for _, line := range lines {
			if day.Holds(line.At) {
				held = append(held, ledger.Held{Line: line})
			}
		}
		return throughDay(day.Date, f, held...)
	}
	readBack := func(days ...LogDay) (LogRead, HeldSessions) {
		read, held := ReadLog(ledger.Pricing), HoldSessions(ledger.Pricing)
		for _, day := range days {
			var fresh *HeldSessions
			if read, fresh = read.TakenBack(l, day, held, Stream{}, now); fresh != nil {
				held = held.With(*fresh)
			}
		}
		return read, held
	}
	read := ReadEvents(files, before.Start, now)
	shown := func(from LedgerDay, r LogRead, held HeldSessions) []any {
		return eventsShown(LogEventSources{
			From: from.Start, Events: read, Held: held, Read: r, Oldest: OldestDay{Day: before, Keep: 30 * 24 * time.Hour}, Now: now,
		})
	}
	ofA := LogFilter{Sessions: []string{"a"}}
	through, throughHeld := readBack(on(today, LogFilter{}), on(yesterday, ofA), on(before, LogFilter{}))
	todays, todaysHeld := readBack(on(today, LogFilter{}))
	whole, wholeHeld := readBack(on(today, LogFilter{}), on(yesterday, LogFilter{}), on(before, LogFilter{}))
	got := shown(before, through, throughHeld)
	if want := shown(today, todays, todaysHeld); !reflect.DeepEqual(got, want) {
		t.Errorf("of a read holding yesterday through %+v, the Events show otherwise than of the read without it\n%s", ofA, unlike(got, want))
	}
	if rows := got[0].([]LogEvent); len(rows) != 2 || rows[1].Dir != "/work/c" {
		t.Errorf("of a read holding yesterday through %+v, the Events show %+v, want the cap and the move of c, its directory told", ofA, rows)
	}
	refiltered, fresh, ok := through.Refiltered(l, on(yesterday, LogFilter{}), throughHeld, Stream{}, now)
	if !ok {
		t.Fatalf("refiltering yesterday, the read held through %+v refused it", ofA)
	}
	if fresh != nil {
		throughHeld = throughHeld.With(*fresh)
	}
	got, want := shown(before, refiltered, throughHeld), shown(before, whole, wholeHeld)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("yesterday refiltered whole, the Events show otherwise than of the read whole\n%s", unlike(got, want))
	}
	if card := want[len(want)-2].(EventDetails); len(want[0].([]LogEvent)) != len(files) || card.Then == nil || card.Then.Sessions != 3 {
		t.Errorf("of the read whole, the Events show %+v, the cap's card %+v; want every event, its card counting a, b and c", want[0], card)
	}
}

func TestAReadServesAFilterFromTheDayAfterTheNewestDayThatDoesnt(t *testing.T) {
	now := time.Date(2026, 10, 9, 9, 0, 0, 0, time.Local)
	ofA, ofB, failed, whole := LogFilter{Sessions: []string{"a"}}, LogFilter{Sessions: []string{"b"}}, LogFilter{Failed: true}, LogFilter{}
	tests := []struct {
		name string
		days map[string]LogFilter
		f    LogFilter
		from string
	}{
		{"every day whole, a's", map[string]LogFilter{"2026-10-07": whole, "2026-10-08": whole}, ofA, ""},
		{"yesterday through a's, a's", map[string]LogFilter{"2026-10-07": whole, "2026-10-08": ofA}, ofA, ""},
		{"yesterday through a's, every line", map[string]LogFilter{"2026-10-07": whole, "2026-10-08": ofA}, whole, "2026-10-09"},
		{"a's either side of a whole day, b's", map[string]LogFilter{"2026-10-06": ofA, "2026-10-07": whole, "2026-10-08": ofA}, ofB, "2026-10-09"},
		{"a's before a whole day, b's", map[string]LogFilter{"2026-10-06": ofA, "2026-10-07": ofA, "2026-10-08": whole}, ofB, "2026-10-08"},
		{"the failed alone between whole days, a's", map[string]LogFilter{"2026-10-06": whole, "2026-10-07": failed, "2026-10-08": whole}, ofA, "2026-10-08"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			day, ok := heldThrough(now, tt.days).ServedFrom(tt.f)
			if day.Date != tt.from || ok != (tt.from != "") {
				t.Errorf("a read holding %v serves %+v from %q, %t; want from %q", tt.days, tt.f, day.Date, ok, tt.from)
			}
		})
	}
}

func TestTheEventsShowFromTheDayAfterTheNewestHeldThroughAFilter(t *testing.T) {
	now := time.Date(2026, 10, 9, 9, 0, 0, 0, time.Local)
	from, _, _ := dayfile.Day("2026-10-06")
	ofA, whole := LogFilter{Sessions: []string{"a"}}, LogFilter{}
	tests := []struct {
		name  string
		days  map[string]LogFilter
		first string
	}{
		{"every day whole", map[string]LogFilter{"2026-10-06": whole, "2026-10-07": whole, "2026-10-08": whole}, "2026-10-06"},
		{"yesterday through a filter", map[string]LogFilter{"2026-10-06": whole, "2026-10-07": whole, "2026-10-08": ofA}, "2026-10-09"},
		{"two days through a filter, a whole day newer than both", map[string]LogFilter{"2026-10-06": ofA, "2026-10-07": ofA, "2026-10-08": whole}, "2026-10-08"},
		{"days through a filter either side of a whole day", map[string]LogFilter{"2026-10-06": ofA, "2026-10-07": whole, "2026-10-08": ofA}, "2026-10-09"},
		{"a day through the failed alone between whole days", map[string]LogFilter{"2026-10-06": whole, "2026-10-07": {Failed: true}, "2026-10-08": whole}, "2026-10-08"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			table := LogEvents(LogEventSources{From: from, Read: heldThrough(now, tt.days), Now: now})
			if table.first.Date != tt.first {
				t.Errorf("the Events of a read holding %v show from %s, want %s", tt.days, table.first.Date, tt.first)
			}
		})
	}
}

func TestADayReadAgainSincePausedAddsNoneOfItsLinesToThoseComeSince(t *testing.T) {
	now := time.Date(2026, 10, 9, 9, 0, 0, 0, time.Local)
	today, yesterday, before := Today(now), Today(dayfile.DayStart(now, -1)), Today(dayfile.DayStart(now, -2))
	line := func(id, session string, at time.Time) ledger.Line {
		return ledger.Line{At: at, Request: id, Kind: ledger.KindMessage, Session: session, Model: foldOpus, Account: "work", Status: 200}
	}
	lines := []ledger.Line{
		line("a2", "a", before.Start.Add(12*time.Hour)), line("b2", "b", before.Start.Add(13*time.Hour)),
		line("a1", "a", yesterday.Start.Add(12*time.Hour)), line("b1", "b", yesterday.Start.Add(13*time.Hour)),
		line("a0", "a", today.Start.Add(8*time.Hour)),
	}
	l := filedLedger{lines: lines, now: now}
	on := func(day LedgerDay, f LogFilter) LogDay {
		var held []ledger.Held
		for _, line := range lines {
			if Today(line.At).Date == day.Date {
				held = append(held, ledger.Held{Line: line})
			}
		}
		return throughDay(day.Date, f, held...)
	}
	ofA := LogFilter{Sessions: []string{"a"}}
	readBack := func(through LogFilter) LogRead {
		read, held := ReadLog(ledger.Pricing), HoldSessions(ledger.Pricing)
		for _, day := range []LogDay{on(today, LogFilter{}), on(yesterday, through), on(before, through)} {
			var fresh *HeldSessions
			if read, fresh = read.TakenBack(l, day, held, Stream{}, now); fresh != nil {
				held = held.With(*fresh)
			}
		}
		return read
	}
	table := func(read LogRead, f LogFilter) LogTable {
		return LogRows(LogSources{From: before.Start, Read: read, Filter: f, Now: now})
	}
	read, whole := readBack(ofA), readBack(LogFilter{})
	marked, wholeMarked := table(read, ofA).Mark(), table(whole, ofA).Mark()
	readAgain := func(day LedgerDay) func() {
		return func() {
			read, _, _ = read.Refiltered(l, on(day, LogFilter{}), HoldSessions(ledger.Pricing), Stream{}, now)
		}
	}
	came := func(c ledger.Line) func() {
		taking := LogTaking{Held: HoldSessions(ledger.Pricing), Now: now}
		return func() {
			read = read.Taken(RecordsOf([]ledger.Held{{Line: c}}), true, taking)
			whole = whole.Taken(RecordsOf([]ledger.Held{{Line: c}}), true, taking)
		}
	}
	steps := []struct {
		name string
		step func()
		want int
	}{
		{"yesterday read again whole", readAgain(yesterday), 0},
		{"a line of today taken in", came(line("a9", "a", now.Add(-time.Minute))), 1},
		{"the day before read again whole", readAgain(before), 1},
		{"a line taken in late onto yesterday", came(line("c1", "c", yesterday.Start.Add(23*time.Hour))), 2},
	}
	for _, s := range steps {
		s.step()
		if got, want := table(read, LogFilter{}).NewSince(marked), table(whole, LogFilter{}).NewSince(wholeMarked); got != s.want || want != s.want {
			t.Errorf("%s since the Requests paused, %d rows come since, %d read whole; want %d", s.name, got, want, s.want)
		}
	}
	if !read.Serves(LogFilter{}) {
		t.Error("each past day read again whole, the read serves not every line")
	}
}
