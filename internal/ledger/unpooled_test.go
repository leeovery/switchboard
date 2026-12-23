package ledger_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/logs"
)

// As the move to pools rewrites a line.
func givenFirst(t *testing.T) func([]byte) []byte {
	return func(data []byte) []byte {
		var l ledger.Line
		if err := json.Unmarshal(data, &l); err != nil {
			t.Fatal(err)
		}
		if l.Pool != "" {
			return data
		}
		l.Pool = first
		pooled, err := json.Marshal(l)
		if err != nil {
			t.Fatal(err)
		}
		return pooled
	}
}

func summaryHeld(t *testing.T, dir string) ledger.Summary {
	t.Helper()
	var s ledger.Summary
	if err := json.Unmarshal([]byte(heldSummary(t, dir, date)), &s); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestADaysWorkInNoPoolRenamedIsTheFirstPoolsAndSummarisedAgainAddsUpToTheWhole(t *testing.T) {
	for _, pruned := range []bool{false, true} {
		t.Run(map[bool]string{false: "its lines kept", true: "its lines gone"}[pruned], func(t *testing.T) {
			dir := t.TempDir()
			plainLines(t, dir)
			markOfVersion(t, dir, ofVersion(summaryOf(date, 2, windowsRead{highest: `{"5h":0.9}`}, theTwo...), 6), 6)
			if pruned {
				if err := os.Remove(dayFile(dir, on(0, 9, 0))); err != nil {
					t.Fatal(err)
				}
			}
			l := openedIn(dir, on(3, 10, 0))
			if err := l.RenameDay(date, givenFirst(t), ledger.Renaming{Unpooled: first}); err != nil {
				t.Fatalf("RenameDay() = %v", err)
			}
			if got := summaryHeld(t, dir); got.Version != 6 || got.Accounts[0].Pool != first {
				t.Fatalf("renamed, the summary is %s, want work's day in %q, of its own version, 6", heldSummary(t, dir, date), first)
			}

			l.SummariseEnded(on(3, 10, 0))
			work := summaryHeld(t, dir).Accounts[0]
			if work.Pool != first || work.Pools != nil || work.Models[0].Upstream != 2 {
				t.Errorf("summarised again, the summary is %s, want work's two requests in %q alone, its pools adding up to its whole",
					heldSummary(t, dir, date), first)
			}
		})
	}
}

func TestASummarysWorkInNoPoolRenamedIsItsLinesInThatPool(t *testing.T) {
	lines, history := busyDay()
	for _, tt := range splits {
		t.Run(tt.name, func(t *testing.T) {
			routed := pooled(lines, tt.pool)
			given := pooled(lines, func(i int) string {
				if pool := tt.pool(i); pool != "" {
					return pool
				}
				return first
			})
			_, dir, _ := stateDirs(t)
			writeFile(t, dir, "day-"+date+".json", append(summaryJSON(t, history, routed...), '\n'))

			if err := openedIn(dir, on(3, 10, 0)).RenameSummary(date, ledger.Renaming{Unpooled: first}); err != nil {
				t.Fatalf("RenameSummary() = %v", err)
			}
			if got, want := summaryHeld(t, dir), summarised(t, history, given...); !reflect.DeepEqual(got, want) {
				t.Errorf("renamed, the summary is\n%+v\nwant that of its lines given %q where they named no pool\n%+v", got, first, want)
			}
		})
	}
}

func TestAnAccountsDayOfNoWorkIsGivenNoPool(t *testing.T) {
	history := readingsOf(personalRead(on(0, 9, 0), "5h", 0.3, on(0, 13, 0)))
	_, dir, _ := stateDirs(t)
	writeFile(t, dir, "day-"+date+".json", append(summaryJSON(t, history, asked("1", on(0, 9, 0))), '\n'))

	if err := openedIn(dir, on(3, 10, 0)).RenameSummary(date, ledger.Renaming{Unpooled: first}); err != nil {
		t.Fatalf("RenameSummary() = %v", err)
	}
	got := summaryHeld(t, dir)
	if personal := accountOf(got, "personal"); personal.Pool != "" || personal.Pools != nil {
		t.Errorf("personal's day, of its windows alone, is %+v, want it in no pool, as it did no work", personal)
	}
	if work := accountOf(got, "work"); work.Pool != first {
		t.Errorf("work's day is %+v, want its work in %q", work, first)
	}
}

func upstreamByPool(a ledger.AccountDay) map[string]int {
	pools := make(map[string]int)
	for _, p := range a.Pools {
		pools[p.Pool] = p.Models[0].Upstream
	}
	if a.Pools == nil && len(a.Models) > 0 {
		pools[a.Pool] = a.Models[0].Upstream
	}
	return pools
}

// knowsFirst is as once the move to pools is done, knowsNone as before.
var (
	knowsFirst = ledger.FirstPool(func() string { return first })
	knowsNone  = ledger.FirstPool(func() string { return "" })
)

// As a downgrade leaves a day: its summary holds all its work in no pool.
func TestASummaryBeforePoolsIsSplitAsItsLinesAreAddingUpToItsWhole(t *testing.T) {
	tests := []struct {
		name  string
		lines []ledger.Line
		// moved is want once the move to pools is done.
		want, moved map[string]int
	}{
		{
			name:  "its lines in the first pool",
			lines: []ledger.Line{inPool(asked("1", on(0, 9, 0)), first), inPool(asked("2", on(0, 10, 0)), first)},
			want:  map[string]int{first: 2}, moved: map[string]int{first: 2},
		},
		{
			name:  "its lines in no pool, as a release before pools writes them",
			lines: []ledger.Line{asked("1", on(0, 9, 0)), asked("2", on(0, 10, 0))},
			want:  map[string]int{"": 2}, moved: map[string]int{first: 2},
		},
		{
			name:  "one in the first pool, one written while downgraded",
			lines: []ledger.Line{inPool(asked("1", on(0, 9, 0)), first), asked("2", on(0, 10, 0))},
			want:  map[string]int{first: 1, "": 1}, moved: map[string]int{first: 2},
		},
		{
			name:  "one lost since",
			lines: []ledger.Line{inPool(asked("1", on(0, 9, 0)), first)},
			want:  map[string]int{"": 2}, moved: map[string]int{first: 2},
		},
	}
	for _, tt := range tests {
		for _, by := range summarisers {
			for _, moved := range []bool{false, true} {
				t.Run(tt.name+", by "+by+map[bool]string{false: ", before the move", true: ", moved"}[moved], func(t *testing.T) {
					state, dir, _ := stateDirs(t)
					holdLines(t, dir, date, tt.lines...)
					writeFile(t, dir, "day-"+date+".json", []byte(ofVersion(summaryOf(date, 2, windowsRead{}, theTwo...), 6)+"\n"))
					knows, want := knowsNone, tt.want
					if moved {
						knows, want = knowsFirst, tt.moved
					}

					work := againBy(t, by, state, dir, knows).Accounts[0]
					if got := upstreamByPool(work); work.Models[0].Upstream != 2 || !maps.Equal(got, want) {
						t.Errorf("summarised again, work's day is %+v, its requests upstream by pool %v; want 2 in all, %v", work, got, want)
					}
				})
			}
		}
	}
}

// As a router draining while another takes over files one.
func TestALineInNoPoolFiledOnceTheMoveIsDoneIsTheFirstPools(t *testing.T) {
	for _, by := range summarisers {
		t.Run(by, func(t *testing.T) {
			state, dir, _ := stateDirs(t)
			holdLines(t, dir, date, inPool(asked("1", on(0, 9, 0)), first), inPool(asked("2", on(0, 10, 0)), first), asked("3", on(0, 11, 0)))

			work := againBy(t, by, state, dir, knowsFirst).Accounts[0]
			if got := upstreamByPool(work); work.Models[0].Upstream != 3 || !maps.Equal(got, map[string]int{first: 3}) {
				t.Errorf("summarised, work's day is %+v, its requests upstream by pool %v; want its three in %q alone", work, got, first)
			}
		})
	}
}

func TestASessionThatMovesInTwoPoolsMovesOnceHoweverOftenItsDayIsSummarised(t *testing.T) {
	moving := func(request, pool string, minute int) ledger.Line {
		l := inPool(asked(request, on(0, 9, minute)), pool)
		l.From = "personal"
		return l
	}
	tests := []struct {
		name  string
		lines []ledger.Line
	}{
		{name: "in two pools", lines: []ledger.Line{moving("1", first, 0), moving("2", acme, 1)}},
		{name: "in no pool, in the first and in another", lines: []ledger.Line{moving("1", "", 0), moving("2", first, 1), moving("3", acme, 2)}},
	}
	for _, tt := range tests {
		for _, by := range summarisers {
			t.Run(tt.name+", by "+by, func(t *testing.T) {
				state, dir, _ := stateDirs(t)
				holdLines(t, dir, date, tt.lines...)
				againBy(t, "the router", state, dir, knowsFirst)
				writeFile(t, dir, "day-"+date+".json", []byte(ofVersion(heldSummary(t, dir, date), 7)))

				got := againBy(t, by, state, dir, knowsFirst)
				if on, off := accountOf(got, "work").MovedOn, accountOf(got, "personal").MovedOff; on != 1 || off != 1 {
					t.Errorf("summarised again, %d sessions moved onto work and %d off personal, want the one", on, off)
				}
				for _, p := range slices.Concat(accountOf(got, "work").Pools, accountOf(got, "personal").Pools) {
					if p.MovedOn > 1 || p.MovedOff > 1 {
						t.Errorf("in pool %q, %d sessions moved on and %d off, want no more than the one", p.Pool, p.MovedOn, p.MovedOff)
					}
				}
			})
		}
	}
}

// As if the move stopped between a day's lines and its summary.
func TestASummaryWhoseLinesWereMovedBeforeItIsTheFirstPoolsSummarisedAgain(t *testing.T) {
	for _, by := range summarisers {
		t.Run(by, func(t *testing.T) {
			state, dir, _ := stateDirs(t)
			holdLines(t, dir, date, inPool(asked("1", on(0, 9, 0)), first), inPool(asked("2", on(0, 10, 0)), first), inPool(asked("3", on(0, 11, 0)), first))
			writeFile(t, dir, "day-"+date+".json", []byte(summaryOf(date, 2, windowsRead{}, theTwo...)+"\n"))

			work := againBy(t, by, state, dir, knowsNone).Accounts[0]
			if got := upstreamByPool(work); work.Models[0].Upstream != 3 || !maps.Equal(got, map[string]int{first: 3}) {
				t.Errorf("summarised again, work's day is %+v, its requests upstream by pool %v; want its three in %q alone", work, got, first)
			}
			if by != "the router" {
				return
			}
			if err := openedIn(dir, on(3, 10, 0)).RenameSummary(date, ledger.Renaming{Unpooled: first}); err != nil {
				t.Fatal(err)
			}
			if got := upstreamByPool(summaryHeld(t, dir).Accounts[0]); !maps.Equal(got, map[string]int{first: 3}) {
				t.Errorf("renamed after, work's requests upstream by pool are %v, want its three in %q, counted once", got, first)
			}
		})
	}
}

// Splitting it as its lines are, once the first pool is known, would hide Acme's lost lines behind
// those filed in the first since.
func TestASummarysWorkInNoPoolBesideAnothersIsSplitAsItsLinesOnlyWhileTheFirstPoolIsntKnown(t *testing.T) {
	held := append(linesIn("", 5, 9), linesIn(acme, 3, 10)...)
	tests := []struct {
		name  string
		knows ledger.Option
		lines []ledger.Line
		// want is work's requests upstream in every pool.
		want  int
		pools map[string]int
	}{
		{
			name:  "the first pool known, two of Acme's lost and three more filed in the first",
			knows: knowsFirst,
			lines: append(linesIn(first, 8, 9), linesIn(acme, 1, 10)...),
			want:  11, pools: map[string]int{first: 8, acme: 3},
		},
		{
			name:  "the first pool not known, one more filed in the first",
			knows: knowsNone,
			lines: append(linesIn(first, 6, 9), linesIn(acme, 3, 10)...),
			want:  9, pools: map[string]int{first: 6, acme: 3},
		},
	}
	for _, tt := range tests {
		for _, by := range summarisers {
			t.Run(tt.name+", by "+by, func(t *testing.T) {
				state, dir, _ := stateDirs(t)
				writeFile(t, dir, "day-"+date+".json", append(summaryJSON(t, noReadings, held...), '\n'))
				holdLines(t, dir, date, tt.lines...)

				work := againBy(t, by, state, dir, tt.knows).Accounts[0]
				if got := upstreamByPool(work); work.Models[0].Upstream != tt.want || !maps.Equal(got, tt.pools) {
					t.Errorf("summarised again, work's day is %+v, its requests upstream by pool %v; want %d in all, %v", work, got, tt.want, tt.pools)
				}
			})
		}
	}
}

func linesIn(pool string, n, hour int) []ledger.Line {
	lines := make([]ledger.Line, n)
	for i := range lines {
		lines[i] = inPool(asked(fmt.Sprintf("%s-%d-%d", pool, hour, i), on(0, hour, i)), pool)
	}
	return lines
}

var summarisers = []string{"the router", "a follower", "a reader"}

func againBy(t *testing.T, by, state, dir string, opt ledger.Option) ledger.Summary {
	t.Helper()
	at := func() time.Time { return on(3, 10, 0) }
	var days []ledger.Summary
	switch by {
	case "the router":
		ledger.Open(dir, 400*24*time.Hour, at, noReadings, caps, logs.For("router"), opt).SummariseEnded(at())
		return summaryHeld(t, dir)
	case "a follower":
		days = ledger.NewFollower(state, at, caps, digestBody, logs.For("cli"), opt).Days(on(0, 0, 0))
	default:
		days = ledger.NewReader(state, at, caps, logs.For("cli"), opt).Days(on(0, 0, 0))
	}
	if len(days) == 0 || days[0].Day != date {
		t.Fatalf("%s read %+v, want the tests' day first", by, days)
	}
	return days[0]
}
