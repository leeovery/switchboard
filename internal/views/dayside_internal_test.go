package views

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/score"
)

type sidesRead struct {
	Ledger
	sides, raw map[string]bool
}

func readingSides(l Ledger) *sidesRead {
	return &sidesRead{Ledger: l, sides: make(map[string]bool), raw: make(map[string]bool)}
}

func (r *sidesRead) DaySide(date string, body int) (json.RawMessage, bool) {
	side, ok := r.Ledger.DaySide(date, body)
	if ok {
		r.sides[date] = true
	}
	return side, ok
}

func (r *sidesRead) Day(date string) []ledger.Held {
	r.raw[date] = true
	return r.Ledger.Day(date)
}

type noSides struct {
	Ledger
}

func (noSides) DaySide(string, int) (json.RawMessage, bool) {
	return nil, false
}

var findTyped = []string{"", "s", "other"}

func findWalked(l Ledger, now time.Time) FindSources {
	src := FindSources{Read: make(map[string][]DaySession), Now: now}
	first, err := l.FirstLinesDay(now)
	if err != nil {
		return src
	}
	src.Oldest = OldestKept(first, 0, now)
	src.Summaries = l.Days(src.Oldest.Day.Start)
	for found := FindSessions(src); !found.Done(); found = FindSessions(src) {
		src.Read[found.Next] = DaySessionsOn(l, found.Next, PoolRead{})
	}
	return src
}

func foundTyped(src FindSources) []Found {
	found := make([]Found, len(findTyped))
	for i, typed := range findTyped {
		src.Typed = typed
		found[i] = FindSessions(src)
	}
	return found
}

func sidesRaw(r *sidesRead) []string {
	var both []string
	for date := range r.raw {
		if r.sides[date] {
			both = append(both, date)
		}
	}
	slices.Sort(both)
	return both
}

func TestADaysSideIsItsSessionsReadRaw(t *testing.T) {
	t.Parallel()
	var stood int
	for _, w := range chainWorlds {
		for seed := range uint64(chainSeeds) {
			c := newDigestChain(t, fmt.Sprintf("%s %d", w.name, seed), seed, w.lines(seed))
			c.digestDayByDay(func(LedgerDay) {})
			f := ledger.NewFollower(c.state, func() time.Time { return c.at }, ledger.CapsOf(nil, nil), DigestVersion, quiet)
			for _, date := range filedDates(c.lines) {
				side, ok := f.DaySide(date, RowsVersion)
				if !ok {
					t.Errorf("%s: the side of %s doesn't stand at %v, its head built", c.name, date, c.at)
					continue
				}
				stood++
				got, err := daySessionsIn(side, PoolRead{})
				if want := DaySessions(RecordsOf(f.Day(date))); err != nil || !reflect.DeepEqual(got, want) {
					t.Errorf("%s: the side of %s holds\n%+v (%v)\nwant, as its lines read raw give\n%+v", c.name, date, got, err, want)
				}
			}
			sides := readingSides(f)
			if got, want := foundTyped(findWalked(sides, c.at)), foundTyped(findWalked(noSides{f}, c.at)); !reflect.DeepEqual(got, want) {
				t.Errorf("%s: the find over the sides finds\n%+v\nwant, as over the days read raw\n%+v", c.name, got, want)
			}
			if len(sides.raw) > 0 {
				t.Errorf("%s: the find over the sides read the lines of %v, want none, every side standing", c.name, slices.Sorted(maps.Keys(sides.raw)))
			}
		}
	}
	if stood == 0 {
		t.Error("no day's side stood, want every day's")
	}
}

func TestADaysSideOfItsRecordsIsTheSideOfItsLines(t *testing.T) {
	var days [][]ledger.Held
	for _, w := range chainWorlds {
		for seed := range uint64(chainSeeds) {
			byDay := make(map[string][]ledger.Held)
			for _, l := range w.lines(seed) {
				byDay[dayfile.DateOf(l.At)] = append(byDay[dayfile.DateOf(l.At)], ledger.Held{Line: l})
			}
			for _, date := range slices.Sorted(maps.Keys(byDay)) {
				days = append(days, byDay[date])
			}
		}
	}
	at := time.Date(2026, 10, 8, 9, 0, 0, 0, time.UTC)
	days = append(days, []ledger.Held{
		{At: at.In(time.FixedZone("east", 5*60*60+30*60)).Add(123_456_789), Session: "s", Kind: ledger.KindMessage, Dir: "/code/app/web", Project: "/code/app"},
		{At: at.Add(time.Minute), Session: "s", Kind: ledger.KindCheck, Dir: "/code/check"},
		{At: at.Add(2 * time.Minute), Session: "s", Kind: ledger.KindCount, Pool: "q7mt"},
		{At: at.Add(3 * time.Minute), Session: "t", Dir: "/code/other/.claude/worktrees/fix", Project: "/code/other", Pool: "b2n8"},
		{At: at.Add(4 * time.Minute), Session: "t", Kind: ledger.KindMessage, Dir: "/code/elsewhere"},
		{Session: "u", Kind: ledger.KindMessage},
	})
	for i, day := range days {
		b := Digests{}.Day()
		for _, held := range day {
			b.Take(held.Line)
		}
		got, err := b.Built()
		want, wantErr := daySideOf(sessionsOfLines(day))
		if err != nil || wantErr != nil || !bytes.Equal(got.Side, want) {
			t.Errorf("day %d: the side of its records is\n%s (%v)\nwant the side of its lines\n%s (%v)", i, got.Side, err, want, wantErr)
		}
	}
}

// sessionsOfLines folds lines as they are, the reference a side built of
// records is held to.
func sessionsOfLines(day []ledger.Held) []foldedSession {
	sessions := newDaySessions(false)
	requests := make(map[string][]heldRequest)
	for i := range day {
		l := &day[i].Line
		id := l.CountedSession()
		if id == "" {
			continue
		}
		s, ok := sessions.held[id]
		if !ok {
			s = &foldedSession{ID: id}
			sessions.held[id] = s
		}
		s.Lines++
		at := l.At.UTC()
		s.Last = score.Later(s.Last, at)
		if l.Dir != "" || l.Project != "" {
			s.Dir, s.Project = cmp.Or(l.Dir, s.Dir), l.Project
		}
		s.pools = append(s.pools, l.Pool)
		if !isRequest(l) {
			continue
		}
		if s.FirstRequest.IsZero() || at.Before(s.FirstRequest) {
			s.FirstRequest = at
		}
		s.LastRequest = score.Later(s.LastRequest, at)
		s.naming.see(l.Model, l.Account, l.Class, at)
		s.Uses = usedOfLine(s.Uses, l)
		requests[id] = append(requests[id], heldRequestOf(l))
	}
	for _, s := range sessions.held {
		slices.Sort(s.pools)
		s.pools = slices.Compact(s.pools)
	}
	folded := sessions.folded()
	for i := range folded {
		folded[i].moves = latestMoves(requests[folded[i].ID])
	}
	return folded
}

func usedOfLine(uses []SessionUse, l *ledger.Line) []SessionUse {
	i := slices.IndexFunc(uses, func(u SessionUse) bool { return u.Account == l.Account && u.Model == l.Model })
	if i < 0 {
		uses = append(uses, SessionUse{Account: l.Account, Model: l.Model})
		slices.SortFunc(uses, func(a, b SessionUse) int {
			return cmp.Or(cmp.Compare(a.Account, b.Account), cmp.Compare(a.Model, b.Model))
		})
		i = slices.IndexFunc(uses, func(u SessionUse) bool { return u.Account == l.Account && u.Model == l.Model })
	}
	u := &uses[i]
	u.Requests++
	u.Spent.Add(l.Model, l.Shape.InferenceGeo, ledger.SpendOf(l))
	if tokens, ok := l.Tokens(); ok {
		u.Tokens.Input += tokens.Input
		u.Tokens.Output += tokens.Output
		u.Tokens.CacheRead += tokens.CacheRead
		u.Tokens.CacheWrite += tokens.CacheWrite
	}
	return uses
}

func filedDates(lines []ledger.Line) []string {
	var dates []string
	for _, l := range lines {
		dates = append(dates, dayfile.DateOf(l.At))
	}
	slices.Sort(dates)
	return slices.Compact(dates)
}

func TestTheFindReadsADaysSideOnlyWhereItStands(t *testing.T) {
	const date = "2026-10-08"
	lines := []ledger.Held{{At: time.Date(2026, 10, 8, 9, 0, 0, 0, time.UTC), Session: "s", Kind: ledger.KindMessage, Dir: "/code/app"}}
	raw := DaySessions(RecordsOf(lines))
	stale := []DaySession{{ID: "s", Dir: "/code/old", Lines: 7, Last: time.Date(2026, 10, 8, 8, 0, 0, 0, time.UTC)}}
	staleSide, err := daySideOf([]foldedSession{{DaySession: stale[0]}})
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name   string
		side   json.RawMessage
		stands bool
		want   []DaySession
		read   bool
	}{
		{name: "a side standing", side: staleSide, stands: true, want: stale},
		{name: "a side not standing", side: staleSide, want: raw, read: true},
		{name: "a side standing that won't read", side: json.RawMessage(`{"id":"s"}`), stands: true, want: raw, read: true},
		{name: "no side", want: raw, read: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := readingSides(sided{Ledger: dayHeld{date: date, lines: lines}, side: tt.side, stands: tt.stands})
			if got := DaySessionsOn(l, date, PoolRead{}); !reflect.DeepEqual(got, tt.want) || l.raw[date] != tt.read {
				t.Errorf("DaySessionsOn(%s) = %+v, its lines read %t; want %+v, read %t", date, got, l.raw[date], tt.want, tt.read)
			}
		})
	}
}

type sided struct {
	Ledger
	side   json.RawMessage
	stands bool
}

func (s sided) DaySide(string, int) (json.RawMessage, bool) {
	return s.side, s.stands
}

type dayHeld struct {
	Ledger
	date  string
	lines []ledger.Held
}

func (d dayHeld) Day(date string) []ledger.Held {
	if date != d.date {
		return nil
	}
	return d.lines
}

func TestADaysSideHoldsTheProjectTheLastLineToNameAPlaceNamed(t *testing.T) {
	at := time.Date(2026, 10, 8, 9, 0, 0, 0, time.UTC)
	b := Digests{}.Day()
	for _, l := range []ledger.Line{
		{At: at, Session: "s", Kind: ledger.KindMessage, Dir: "/code/app/web", Project: "/code/app"},
		{At: at.Add(time.Minute), Session: "s", Kind: ledger.KindMessage, Dir: "/code/elsewhere"},
		{At: at.Add(2 * time.Minute), Session: "t", Kind: ledger.KindMessage, Dir: "/code/site/.claude/worktrees/fix", Project: "/code/site"},
		{At: at.Add(3 * time.Minute), Session: "t", Kind: ledger.KindCount},
	} {
		b.Take(l)
	}
	built, err := b.Built()
	if err != nil {
		t.Fatal(err)
	}
	sessions, err := daySessionsIn(built.Side, PoolRead{})
	var got []DaySession
	for _, s := range sessions {
		got = append(got, DaySession{ID: s.ID, Dir: s.Dir, Project: s.Project, Lines: s.Lines, Last: s.Last})
	}
	want := []DaySession{
		{ID: "t", Dir: "/code/site/.claude/worktrees/fix", Project: "/code/site", Lines: 2, Last: at.Add(3 * time.Minute)},
		{ID: "s", Dir: "/code/elsewhere", Lines: 2, Last: at.Add(time.Minute)},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("the day's side %s holds\n%+v (%v)\nwant\n%+v", built.Side, got, err, want)
	}
}

func TestADaysSessionRestoresExactly(t *testing.T) {
	east := time.FixedZone("east", 5*60*60+30*60)
	tests := []struct {
		name string
		s    DaySession
	}{
		{
			name: "to the nanosecond, in another zone",
			s:    DaySession{ID: "s", Dir: "/code/app/web", Project: "/code/app", Lines: 3, Last: time.Date(2026, 10, 8, 9, 0, 0, 123_456_789, east)},
		},
		{name: "no project", s: DaySession{ID: "s", Dir: "/code/app", Lines: 3, Last: time.Date(2026, 10, 8, 9, 0, 0, 0, time.UTC)}},
		{name: "no directory", s: DaySession{ID: "s", Lines: 1, Last: time.Date(2026, 10, 8, 23, 59, 59, 999_999_999, time.UTC)}},
		{name: "all but its id zero", s: DaySession{ID: "s"}},
		{name: "its requests, what names it and its moves", s: usedSession(time.Date(2026, 10, 8, 9, 0, 0, 123_456_789, time.UTC))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			side, err := daySideOf([]foldedSession{{DaySession: tt.s}})
			if err != nil {
				t.Fatal(err)
			}
			want := tt.s
			if !want.Last.IsZero() {
				want.Last = want.Last.UTC()
			}
			if got, err := daySessionsIn(side, PoolRead{}); err != nil || !reflect.DeepEqual(got, []DaySession{want}) {
				t.Errorf("%+v, stored as %s, restores as %+v (%v), want %+v", tt.s, side, got, err, want)
			}
		})
	}
}

func usedSession(at time.Time) DaySession {
	opus := ledger.Line{Model: foldOpus, Usage: json.RawMessage(`{"input_tokens":3,"cache_creation_input_tokens":2000,"cache_read_input_tokens":90000,"output_tokens":400}`)}
	other := ledger.Line{Model: "claude-opus-9", Usage: json.RawMessage(`{"input_tokens":8,"output_tokens":1,"server_tool_use":{"web_search_requests":1}}`)}
	other.Shape.InferenceGeo = "us"
	var onWork, onSide, rewrite ledger.Spent
	onWork.Add(foldOpus, "", ledger.SpendOf(&opus))
	onSide.Add("claude-opus-9", "us", ledger.SpendOf(&other))
	rewrite.AddCacheWrites(foldOpus, "", ledger.SpendOf(&opus))
	return DaySession{
		ID: "s", Dir: "/code/app/web", Project: "/code/app", Lines: 4, Last: at.Add(3 * time.Minute),
		FirstRequest: at, LastRequest: at.Add(2 * time.Minute),
		Uses: []SessionUse{
			{Account: "side", Model: "claude-opus-9", Requests: 1, Spent: onSide, Tokens: quota.Tokens{Input: 8, Output: 1}},
			{Account: "work", Model: foldOpus, Requests: 2, Spent: onWork, Tokens: quota.Tokens{Input: 3, Output: 400, CacheRead: 90_000, CacheWrite: 2000}},
		},
		naming: naming{
			main:   sighting{model: foldOpus, account: "work", at: at.Add(time.Minute)},
			latest: sighting{model: "claude-opus-9", account: "side", at: at.Add(2 * time.Minute)},
		},
		moves: []dayMove{{
			at: at.Add(time.Minute), model: foldOpus, from: "side", to: "work", reason: "moved: side hit its limit",
			tried: []ledger.Tried{{Account: "side", Why: "hit its limit"}}, rewrite: &rewrite,
		}},
	}
}
