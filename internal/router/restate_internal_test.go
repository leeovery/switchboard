package router

import (
	"iter"
	"maps"
	"math"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/logs/logstest"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/readings"
	"github.com/leeovery/switchboard/internal/status"
)

func workReserving() accounts {
	return resolve(config.Accounts{{ID: "work", Label: "Work", Reserve: 0.1}, {ID: "side", Label: "Side"}}, testTokens.Read, unrecorded)
}

func pinTo(ids ...string) pins {
	if len(ids) == 0 {
		return nil
	}
	return pins{"": status.Pin{Accounts: ids, Since: start}}
}

// It drops the lines while dropping reports true. heard gives those queued
// since it was last called.
func readingsHeard(s *state, dropping func() bool) (heard func() []readings.Reading) {
	var read []readings.Reading
	queue := queueing(&read)
	s.history = func(r []readings.Reading) bool { return !dropping() && queue(r) }
	return func() []readings.Reading {
		got := read
		read = nil
		return got
	}
}

func queuesAll() bool { return false }

func TestAReadingRecordsTheReserveTheRouterHoldsItsAccountTo(t *testing.T) {
	tests := []struct {
		name string
		pin  pins
		want float64
	}{
		{name: "its own", want: 0.1},
		{name: "none, where the pool's pin names it and spends it", pin: pinTo("work")},
		{name: "its own, where the pool's pin names another", pin: pinTo("side"), want: 0.1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newState(workReserving(), unpooled(), testPolicy, claude.Provider{}.Family, at(start), unkept, unkept)
			s.repin(tt.pin)
			heard := readingsHeard(s, queuesAll)

			s.record("work", []quota.Window{session, week}, s.mark())
			s.recordProbe("work", probed(nil, fableWeek), nil, s.mark(), readings.FromProbe)

			for _, r := range heard() {
				if r.Reserve == nil || *r.Reserve != tt.want {
					t.Errorf("work's %s read off %s is recorded under %v, want %v", r.Key, r.Source, reserveRecorded(r.Reserve), tt.want)
				}
			}
		})
	}
}

func TestAPinThatSpendsAnAccountsReserveRestatesItsFreshWindows(t *testing.T) {
	ending := session
	ending.ResetsAt = start.Add(5 * time.Minute)
	tests := []struct {
		name          string
		before, after pins
		// Session and week if nil.
		held    []quota.Window
		at      time.Time
		want    []quota.Window
		reserve float64
	}{
		{name: "pinned, as the pin spends it", after: pinTo("work"), at: start, want: []quota.Window{session, week}},
		{name: "pinned no longer", before: pinTo("work"), at: start, want: []quota.Window{session, week}, reserve: 0.1},
		{name: "pinned among others still", before: pinTo("work"), after: pinTo("work", "side"), at: start},
		{name: "the pin naming another, which keeps none", after: pinTo("side"), at: start},
		{name: "pinned, its session reset by then left out", held: []quota.Window{ending, week}, after: pinTo("work"), at: start.Add(10 * time.Minute),
			want: []quota.Window{week}},
		{name: "pinned, read too long before to stand as read now", after: pinTo("work"), at: start.Add(staleAfter + time.Minute)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clock := &testClock{now: start}
			var changes changeCount
			s := newState(workReserving(), unpooled(), testPolicy, claude.Provider{}.Family, clock.read, changes.hear, unkept)
			heard := readingsHeard(s, queuesAll)
			held := tt.held
			if held == nil {
				held = []quota.Window{session, week}
			}
			s.record("work", held, s.mark())
			s.record("side", []quota.Window{session, week}, s.mark())
			s.repin(tt.before)
			heard()
			changes = 0
			clock.now = tt.at

			s.repin(tt.after)

			var want []readings.Reading
			if tt.want != nil {
				want = readings.Under(readings.Of("work", tt.want, tt.at, readings.FromReserve), tt.reserve)
			}
			if got := heard(); !reflect.DeepEqual(got, want) {
				t.Errorf("the history heard of %+v, want %+v: work's windows still running, as it holds them, read lately, where the reserve it's held "+
					"to changed", got, want)
			}
			if wantChanges := changeCount(min(len(tt.want), 1)); changes != wantChanges {
				t.Errorf("told of %d changes, want %d: the reserve work's windows are recorded under, for the state file, where it changed", changes, wantChanges)
			}
		})
	}
}

func TestAWindowNotRestatedIsRecordedAtItsNextReading(t *testing.T) {
	stale := start.Add(staleAfter + time.Minute)
	answered := func(s *state) { s.record("work", []quota.Window{session, week}, s.mark()) }
	probing := func(s *state) { s.recordProbe("work", probed(nil, session, week), nil, s.mark(), readings.FromProbe) }
	tests := []struct {
		name     string
		dropping bool
		pinnedAt time.Time
		read     func(*state)
		from     readings.Source
	}{
		{name: "the restatement dropped, the history's queue full", dropping: true, pinnedAt: start, read: answered, from: readings.FromAnswer},
		{name: "read too long before the pin to stand as read then", pinnedAt: stale, read: answered, from: readings.FromAnswer},
		{name: "read too long before the pin, then by a probe", pinnedAt: stale, read: probing, from: readings.FromProbe},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clock := &testClock{now: start}
			var changes changeCount
			s := newState(workReserving(), unpooled(), testPolicy, claude.Provider{}.Family, clock.read, changes.hear, unkept)
			dropping := false
			heard := readingsHeard(s, func() bool { return dropping })
			s.record("work", []quota.Window{session, week}, s.mark())
			heard()
			clock.now, dropping = tt.pinnedAt, tt.dropping

			s.repin(pinTo("work"))
			dropping = false
			if got := heard(); got != nil {
				t.Fatalf("the history queued %+v at the pin, want nothing", got)
			}
			changes = 0
			tt.read(s)

			want := readings.Under(readings.Of("work", []quota.Window{session, week}, tt.pinnedAt, tt.from), 0)
			if got := heard(); !reflect.DeepEqual(got, want) {
				t.Errorf("the history heard of %+v, want %+v: work's windows as read, under the reserve the pin left it", got, want)
			}
			if changes != 1 {
				t.Errorf("told of %d changes, want 1: the reserve work's windows are recorded under, for the state file, as news", changes)
			}
		})
	}
}

func TestAReadingRecordsEachWindowItReadOnceWhereItsReserveIsNew(t *testing.T) {
	busier := week
	busier.Utilization = 0.95
	tests := []struct {
		name string
		// If set, the pool's pin comes to name work once these are stale.
		held       []quota.Window
		read, want []quota.Window
		reserve    float64
	}{
		{name: "a first reading, each window new", read: []quota.Window{session, week}, want: []quota.Window{session, week}, reserve: 0.1},
		{name: "the week read alone, as it was, the pin set while both were stale", held: []quota.Window{session, week}, read: []quota.Window{week},
			want: []quota.Window{week}},
		{name: "the week read alone, otherwise, the pin set while both were stale", held: []quota.Window{session, week}, read: []quota.Window{busier},
			want: []quota.Window{busier}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clock := &testClock{now: start}
			s := newState(workReserving(), unpooled(), testPolicy, claude.Provider{}.Family, clock.read, unkept, unkept)
			heard := readingsHeard(s, queuesAll)
			if tt.held != nil {
				s.record("work", tt.held, s.mark())
				clock.now = start.Add(staleAfter + time.Minute)
				s.repin(pinTo("work"))
			}
			heard()
			clock.now = clock.now.Add(time.Minute)

			s.record("work", tt.read, s.mark())

			want := readings.Under(readings.Of("work", tt.want, clock.now, readings.FromAnswer), tt.reserve)
			if got := heard(); !reflect.DeepEqual(got, want) {
				t.Errorf("the history heard of %+v, want %+v: each window read once, where it reads otherwise or its last line recorded another "+
					"reserve", got, want)
			}
		})
	}
}

func TestAnAccountMovedOutOfThePoolWhosePinNamedItIsRestated(t *testing.T) {
	clock := &testClock{now: start}
	cfg := testConfig(clock.read, &stubProber{}, poolTokens.Read)
	cfg.Accounts, cfg.Pools = pooledAccounts(), testPools
	cfg.Accounts[2].Reserve = 0.1
	r := newTestRouterOf(t, cfg)
	pinnedIn(t, r, defaultPool, status.Pin{Accounts: []string{"side"}})
	heard := readingsHeard(r.state, queuesAll)
	r.state.record("side", []quota.Window{session, week}, r.state.mark())
	if got := heard(); len(got) != 2 || got[0].Reserve == nil || *got[0].Reserve != 0 {
		t.Fatalf("the history heard of %+v, want side's windows under no reserve, its pool's pin spending it", got)
	}
	clock.now = start.Add(5 * time.Minute)

	moved := pooledAccounts()
	moved[2].Pool, moved[2].Reserve = acmePool, 0.1
	r.proxy.pools.follow(moved, testPools)

	want := readings.Under(readings.Of("side", []quota.Window{session, week}, clock.now, readings.FromReserve), 0.1)
	if got := heard(); !reflect.DeepEqual(got, want) {
		t.Errorf("the history heard of %+v, want %+v: side's windows under its own reserve, as it left the pin's pool", got, want)
	}
}

// Nothing was read when such a line was written, so a rise is spread over the
// time since the window was last read.
func TestARestartPassesOverTheWindowsRecordedAgainAsTheirReserveChanged(t *testing.T) {
	now := start.Add(2 * time.Hour)
	h := newHistory(config.History{}, at(now))
	h.open(t.TempDir())
	s := newTestState(&testClock{now: now})
	busier := session
	busier.Utilization = 0.43
	s.usage["work"].windows["5h"] = busier
	read := readings.Reading{At: start, Account: "work", Key: "5h", Utilization: 0.23, ResetsAt: session.ResetsAt, Source: readings.FromAnswer}
	restated, probedLater := read, read
	restated.At, restated.Source = start.Add(10*time.Minute), readings.FromReserve
	probedLater.At, probedLater.Utilization, probedLater.Source = now.Add(-time.Minute), 0.43, readings.FromProbe
	writeLines(t, h, read, restated, probedLater)

	s.seed(h.readBack(now))
	if pace, ok := s.usage["work"].pace(testPolicy, now); !ok || !pace.Recent || math.Abs(pace.Rate-0.1) > 1e-9 {
		t.Errorf("after the restart, work's session is used at %+v, %v, want 10%% an hour, its rise spread over the two hours since it was read", pace, ok)
	}
}

func TestTheRouterRestatesAsItStartsTheWindowsRecordedUnderAnotherReserve(t *testing.T) {
	lately := start.Add(-5 * time.Minute)
	now := map[string]float64{"5h": 0.1, "7d": 0.1}
	tests := []struct {
		name string
		// readAt is when the state file last had them read.
		kept     map[string]float64
		readAt   time.Time
		want     []quota.Window
		recorded map[string]float64
	}{
		{name: "changed", kept: map[string]float64{"5h": 0.2, "7d": 0.2}, readAt: lately, want: []quota.Window{session, week}, recorded: now},
		{name: "kept by a router from before, which recorded none", readAt: lately, want: []quota.Window{session, week}, recorded: now},
		{name: "as it was", kept: now, readAt: lately, recorded: now},
		{name: "one as it was", kept: map[string]float64{"5h": 0.1}, readAt: lately, want: []quota.Window{week}, recorded: now},
		{name: "read too long before the start to stand as read then", kept: map[string]float64{"7d": 0.2}, readAt: start.Add(-staleAfter - time.Minute),
			recorded: map[string]float64{"7d": 0.2}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var changes changeCount
			s := newState(workReserving(), unpooled(), testPolicy, claude.Provider{}.Family, at(start), changes.hear, unkept)
			readAt := map[string]time.Time{"5h": tt.readAt, "7d": tt.readAt}
			s.recall(savedUsage{Readings: map[string]savedReading{
				"work": {ReadAt: tt.readAt, Windows: []quota.Window{session, week}, WindowsReadAt: readAt, RecordedUnder: tt.kept},
				"side": {ReadAt: tt.readAt, Windows: []quota.Window{week}, WindowsReadAt: readAt, RecordedUnder: map[string]float64{"7d": 0}},
			}}, stillHeld)
			heard := readingsHeard(s, queuesAll)
			changes = 0

			s.restateNow()

			var want []readings.Reading
			if tt.want != nil {
				want = readings.Under(readings.Of("work", tt.want, start, readings.FromReserve), 0.1)
			}
			if got := heard(); !reflect.DeepEqual(got, want) {
				t.Errorf("the history heard of %+v, want %+v: work's windows read lately, under its reserve now, where it isn't the one they were "+
					"recorded under", got, want)
			}
			if kept, _ := s.usage["work"].saved(); !maps.Equal(kept.RecordedUnder, tt.recorded) {
				t.Errorf("the state file keeps work's windows as recorded under %v, want %v", kept.RecordedUnder, tt.recorded)
			}
			if wantChanges := changeCount(min(len(tt.want), 1)); changes != wantChanges {
				t.Errorf("told of %d changes, want %d: where a window was recorded afresh alone", changes, wantChanges)
			}
		})
	}
}

func TestAReserveChangedAcrossARestartSplitsTheDay(t *testing.T) {
	tests := []struct {
		name          string
		before, after float64
		// Work was read again ten minutes before the restart, not an hour.
		lately bool
		// Never if zero.
		readAfter time.Duration
		restated  bool
		atCap     int
	}{
		{name: "taken off, as the router starts", before: 0.1, lately: true, restated: true, atCap: 60},
		{name: "given, as the router starts", after: 0.1, lately: true, restated: true, atCap: 60},
		{name: "as it was", before: 0.1, after: 0.1, lately: true, atCap: 120},
		{name: "taken off, read too long before the start, at the next reading", before: 0.1, readAfter: 30 * time.Minute, atCap: 90},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logstest.Capture(t)
			ten := time.Date(2026, 9, 28, 10, 0, 0, 0, time.Local)
			capped := quota.Window{Key: "7d", Label: "Week", Utilization: 0.93, ResetsAt: ten.AddDate(0, 0, 3).UTC(), Status: quota.StatusAllowed}
			stateDir, clock := t.TempDir(), &setClock{now: ten}
			started := func(reserve float64) *Router {
				cfg := testConfig(clock.read, &stubProber{}, testTokens.Read)
				cfg.StateDir, cfg.Accounts = stateDir, config.Accounts{{ID: "work", Label: "Work", Reserve: reserve}}
				r := newTestRouterOf(t, cfg)
				r.file.load(filepath.Join(stateDir, stateFileName))
				r.openHistory()
				return r
			}
			first := started(tt.before)
			first.state.record("work", []quota.Window{capped}, first.state.mark())
			if tt.lately {
				clock.set(ten.Add(50 * time.Minute))
				first.state.record("work", []quota.Window{capped}, first.state.mark())
			}
			keeping(t, first.history)()
			first.file.save()
			clock.set(ten.Add(time.Hour))

			second := started(tt.after)
			if tt.readAfter > 0 {
				clock.set(ten.Add(time.Hour + tt.readAfter))
				second.state.record("work", []quota.Window{capped}, second.state.mark())
			}
			keeping(t, second.history)()

			history := func(from, to time.Time) iter.Seq[readings.Reading] {
				return readings.Between(second.history.files, from, to, nil)
			}
			read := slices.Collect(history(ten, ten.Add(2*time.Hour)))
			if got := slices.ContainsFunc(read, func(r readings.Reading) bool { return r.Source == readings.FromReserve }); got != tt.restated {
				t.Errorf("the history holds %+v; restated as the router started: %v, want %v", read, got, tt.restated)
			}
			caps := ledger.CapsOf(config.Accounts{{ID: "work", Reserve: tt.after}}, testPolicy.Shared)
			s, err := ledger.Summarise(dayfile.DateOf(ten), slices.Values([]ledger.Line(nil)), history, nil, caps, ten.Add(2*time.Hour))
			if err != nil {
				t.Fatal(err)
			}
			if len(s.Accounts) != 1 {
				t.Fatalf("the day's summary holds %+v, want work's day alone", s.Accounts)
			}
			if at := s.Accounts[0].MinutesAtCap; at == nil || *at != tt.atCap {
				t.Errorf("work spent %v minutes at its cap, want %d, by the reserve in force before the change and after it", minutesSaid(at), tt.atCap)
			}
		})
	}
}

func minutesSaid(n *int) any {
	if n == nil {
		return "never read"
	}
	return *n
}

func reserveRecorded(reserve *float64) any {
	if reserve == nil {
		return "none recorded"
	}
	return *reserve
}
