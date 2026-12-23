package ledger

import (
	"encoding/json"
	"fmt"
	"iter"
	"log/slog"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/readings"
)

func TestAResetSummarisedAgainKeepsTheReserveOfItsHigherUse(t *testing.T) {
	at := time.Date(2026, 10, 5, 11, 0, 0, 0, time.UTC)
	tests := []struct {
		name                     string
		afreshBefore, heldBefore float64
		afresh, held             *float64
		want                     *float64
	}{
		{name: "the summary it replaces read higher", afreshBefore: 0.8, heldBefore: 0.85, afresh: new(0.3), held: new(0.1), want: new(0.1)},
		{name: "summarised afresh higher", afreshBefore: 0.85, heldBefore: 0.8, afresh: new(0.1), held: new(0.3), want: new(0.1)},
		{name: "both alike, the higher reserve", afreshBefore: 0.85, heldBefore: 0.85, afresh: new(0.1), held: new(0.3), want: new(0.3)},
		{name: "both alike, the one that recorded one", afreshBefore: 0.85, heldBefore: 0.85, held: new(0.2), want: new(0.2)},
		{name: "recorded by neither", afreshBefore: 0.85, heldBefore: 0.85},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := resetsKnowing([]Reset{{Window: "7d", At: at, Before: tt.afreshBefore, Reserve: tt.afresh}}, []Reset{{Window: "7d", At: at, Before: tt.heldBefore, Reserve: tt.held}})
			if len(got) != 1 || got[0].Before != 0.85 || (got[0].Reserve == nil) != (tt.want == nil) || tt.want != nil && *got[0].Reserve != *tt.want {
				t.Errorf("the resets are %+v, want one from 0.85 under %v", got, tt.want)
			}
		})
	}
}

// Every count of the account's by its path, those of nothing left out.
func countsByPath(w Work) map[string]int64 {
	counted := map[string]int64{"moved on": int64(w.MovedOn), "moved off": int64(w.MovedOff)}
	add := func(path string, n int64) { counted[path] += n }
	addUse := func(path string, u *use) {
		add(path+" upstream", int64(u.upstream))
		add(path+" no_usage", int64(u.noUsage))
		u.usage.each(path+" ", add)
	}
	for _, m := range w.Models {
		addUse(m.Model, m.use())
		for _, a := range m.Askers {
			addUse(m.Model+" "+string(a.Asker), a.use())
		}
	}
	maps.DeleteFunc(counted, func(_ string, n int64) bool { return n == 0 })
	return counted
}

func countsNoMore(counted, than map[string]int64) bool {
	for path, n := range counted {
		if n > than[path] {
			return false
		}
	}
	return true
}

// A day's files and summary, as the router has them over its releases. unknown are the lines whose
// class this release doesn't know. first is the first pool, "" until the move to pools is done, when
// lines name none. It never changes after: a day counts its lines that name none again in a new one.
type comingAndGoing struct {
	t       *testing.T
	r       *rand.Rand
	dir     string
	first   string
	lines   []Line
	unknown map[string]bool
}

const comingDate = "2026-10-05"

func (w *comingAndGoing) file() {
	l := Line{At: time.Date(2026, 10, 5, w.r.IntN(24), w.r.IntN(60), 0, 0, time.Local), Request: fmt.Sprint(len(w.lines)), Kind: KindMessage, Session: fmt.Sprint(w.r.IntN(3)),
		Model: []string{"claude-opus-5-5", "claude-haiku-4-5"}[w.r.IntN(2)], Account: []string{"work", "work", "side"}[w.r.IntN(3)], Pool: []string{"b2n8", "q7mt", ""}[w.r.IntN(3)],
		Class: []string{"main", "subagent", "workflow", "auxiliary", "compaction", ""}[w.r.IntN(6)], Status: 200, Attempts: 1}
	if w.first == "" {
		l.Pool = ""
	}
	if w.r.IntN(3) == 0 {
		l.From = map[string]string{"work": "side", "side": "work"}[l.Account]
	}
	if w.r.IntN(5) > 0 {
		l.Usage = fmt.Appendf(nil, `{"input_tokens":%d,"cache_creation":{"ephemeral_1h_input_tokens":%d}}`, w.r.IntN(1000), w.r.IntN(1000))
	}
	w.lines = append(w.lines, l)
}

// The lines the files hold now, some lost, as they're read back, and whether the files changed size,
// the only change a round looks for.
func (w *comingAndGoing) filed() (kept []Line, changed bool) {
	w.t.Helper()
	path := filepath.Join(w.dir, "requests-"+comingDate+".jsonl")
	var size int64
	if was, err := os.Stat(path); err == nil {
		size = was.Size()
	}
	all := w.r.IntN(2) == 0
	var data []byte
	for _, l := range w.lines {
		if !all && w.r.IntN(3) == 0 {
			continue
		}
		if w.unknown[l.Request] {
			l.Class = "teammate"
		}
		kept = append(kept, l)
		written, err := json.Marshal(l)
		if err != nil {
			w.t.Fatal(err)
		}
		data = append(append(data, written...), '\n')
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		w.t.Fatal(err)
	}
	return kept, int64(len(data)) != size
}

// Another release took over: it may know other classes, and it summarises the day again. held is as
// one before askers left it, or one that kept them, and is given so.
func (w *comingAndGoing) released(held *Summary) *Summary {
	w.t.Helper()
	w.unknown = make(map[string]bool)
	for _, l := range w.lines {
		w.unknown[l.Request] = w.r.IntN(4) == 0
	}
	if held == nil {
		return nil
	}
	old := *held
	if old.Version = 7; w.r.IntN(2) == 0 {
		old = beforeAskers(w.t, old)
	}
	data, err := json.Marshal(old)
	if err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(SummaryFile(w.dir, comingDate), append(data, '\n'), 0o600); err != nil {
		w.t.Fatal(err)
	}
	return &old
}

func (w *comingAndGoing) made(lines []Line) Summary {
	w.t.Helper()
	none := func(time.Time, time.Time) iter.Seq[readings.Reading] { return readNone }
	s, err := Summarise(comingDate, slices.Values(lines), none, nil, Caps{}, comingNow)
	if err != nil {
		w.t.Fatal(err)
	}
	return s
}

var comingNow = time.Date(2026, 10, 8, 10, 0, 0, 0, time.Local)

func (w *comingAndGoing) summarised() Summary {
	w.t.Helper()
	l := Open(w.dir, 400*24*time.Hour, func() time.Time { return comingNow }, HistoryIn(nil), Caps{}, slog.New(slog.DiscardHandler), FirstPool(func() string { return w.first }))
	l.SummariseEnded(comingNow)
	held, err := l.days.held(comingDate)
	if err != nil {
		w.t.Fatal(err)
	}
	return held.Summary
}

func TestADayWrittenAgainAsItsLinesComeAndGoCountsNoneTwiceAndItsPoolsAddUp(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 8))
	var remade, whole, alone int
	for range 75 {
		w := &comingAndGoing{t: t, r: r, dir: t.TempDir(), first: []string{"", "b2n8"}[r.IntN(2)]}
		var held *Summary
		for range 8 {
			for range max(0, r.IntN(5)-2) {
				w.file()
			}
			released := r.IntN(3) == 0
			if released {
				held = w.released(held)
			}
			if r.IntN(4) == 0 {
				w.first = "b2n8"
			}
			kept, changed := w.filed()
			if len(kept) == 0 {
				continue
			}
			again := w.summarised()
			again.neverOver(t, w.made(w.lines))
			if held != nil {
				again.neverUnder(t, *held, "the summary before it")
			}
			if held == nil || released || len(kept) > held.Lines {
				again.neverUnder(t, w.made(kept), "its lines now")
				remade++
			}
			// Every line is back, and its class known, so each is under its own asker, none unknown.
			if len(kept) == len(w.lines) && changed && !slices.ContainsFunc(kept, func(l Line) bool { return l.Class == "teammate" }) {
				every := w.made(w.lines)
				if held != nil && !released && len(kept) <= held.Lines {
					alone++
					if !held.leavesUnknown() {
						every.movedAsIn(*held)
					}
				}
				again.neverUnder(t, every, "every line filed")
				whole++
			}
			held = &again
		}
	}
	if remade < 150 || whole < 40 || alone < 5 {
		t.Fatalf("the days were remade %d times, and held every line %d times, %d as lines came back alone; want enough of each to tell by", remade, whole, alone)
	}
}

func (s Summary) neverOver(t *testing.T, truth Summary) {
	t.Helper()
	for _, a := range s.Accounts {
		all := accountIn(truth, a.Account)
		got := countsByPath(a.Work)
		if want := countsByPath(all.Work); !countsNoMore(got, want) {
			t.Fatalf("%q's day counts\n%v\nwant no more than every line filed\n%v", a.Account, got, want)
		}
		pools := got
		if len(a.Pools) > 1 {
			pools = countsByPath(wholeOf(a.Pools))
			// They count sessions, so they don't add up.
			pools["moved on"], pools["moved off"] = got["moved on"], got["moved off"]
			maps.DeleteFunc(pools, func(_ string, n int64) bool { return n == 0 })
		}
		if !maps.Equal(pools, got) {
			t.Fatalf("%q's pools add up to\n%v\nwant its whole\n%v", a.Account, pools, got)
		}
		for _, p := range a.Pools {
			if p.MovedOn > a.MovedOn || p.MovedOff > a.MovedOff {
				t.Fatalf("%q's pool %q counts %d sessions moved on and %d off, want no more than its whole's %d and %d", a.Account, p.Pool, p.MovedOn, p.MovedOff, a.MovedOn, a.MovedOff)
			}
		}
		for _, m := range a.Models {
			m.hoursFit(t, a, all)
		}
	}
}

// A day that knows who asked for every request stands, so a session's move that comes back isn't
// counted.
func (s Summary) movedAsIn(held Summary) {
	for i, a := range s.Accounts {
		was := accountIn(held, a.Account)
		s.Accounts[i].MovedOn, s.Accounts[i].MovedOff = was.MovedOn, was.MovedOff
	}
}

func accountIn(s Summary, id string) AccountDay {
	i := slices.IndexFunc(s.Accounts, func(a AccountDay) bool { return a.Account == id })
	if i < 0 {
		return AccountDay{}
	}
	return s.Accounts[i]
}

func (m ModelDay) hoursFit(t *testing.T, a, all AccountDay) {
	t.Helper()
	known := func(w Work) (hours *[24]int, some bool) {
		i := slices.IndexFunc(w.Models, func(o ModelDay) bool { return o.key() == m.key() })
		if i < 0 {
			return nil, false
		}
		return w.Models[i].Hours, true
	}
	if m.Hours == nil {
		if slices.ContainsFunc(a.poolDays(), func(p PoolDay) bool { hours, some := known(p.Work); return some && hours == nil }) {
			return
		}
		t.Fatalf("%q's hours of %s are unknown, though every pool of it knows its own: %+v", a.Account, m.Model, a)
	}
	truth, _ := known(all.Work)
	sum := 0
	for hour, n := range m.Hours {
		if sum += n; n > truth[hour] {
			t.Fatalf("%q's hours of %s are %v, want no more than every line's, %v", a.Account, m.Model, m.Hours, truth)
		}
	}
	if sum != m.Upstream {
		t.Fatalf("%q's hours of %s sum to %d, want its %d requests upstream", a.Account, m.Model, sum, m.Upstream)
	}
}

func (s Summary) neverUnder(t *testing.T, least Summary, whose string) {
	t.Helper()
	for _, a := range least.Accounts {
		if got, want := countsByPath(accountIn(s, a.Account).Work), countsByPath(a.Work); !countsNoMore(want, got) {
			t.Fatalf("%q's day counts\n%v\nwant no less than %s\n%v", a.Account, got, whose, want)
		}
	}
}

func beforeAskers(t *testing.T, s Summary) Summary {
	t.Helper()
	data, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	var old Summary
	if err := json.Unmarshal(data, &old); err != nil {
		t.Fatal(err)
	}
	for i := range old.Accounts {
		works := []*Work{&old.Accounts[i].Work}
		for j := range old.Accounts[i].Pools {
			works = append(works, &old.Accounts[i].Pools[j].Work)
		}
		for _, w := range works {
			for k := range w.Models {
				w.Models[k].Askers = nil
			}
		}
	}
	return old
}
