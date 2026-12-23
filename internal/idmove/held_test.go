package idmove_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/identity"
	"github.com/leeovery/switchboard/internal/idmove"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/logs"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/readings"
	"github.com/leeovery/switchboard/internal/status"
)

// during is also told "starting life n" before the nth router settles. round is nil until that
// router has a ledger.
func (f fixture) heldLives(t *testing.T, during func(step string, round func()) error) {
	t.Helper()
	for life := 1; !idmove.Moved(f.state); life++ {
		if life > 6 {
			t.Fatalf("the move isn't done after %d routers", life-1)
		}
		m := f.mover(answering())
		m.Routing = f.configuredIDs(t)
		if during(fmt.Sprintf("starting life %d", life), nil) != nil {
			continue
		}
		if err := m.Settle(); err != nil {
			t.Logf("Settle() = %v, the router starting all the same", err)
		}
		h := f.historyOf(ledger.Holding(func() bool { return !idmove.Moved(f.state) }))
		f.live(t, m, h, life, during)
	}
}

func (f fixture) live(t *testing.T, m *idmove.Mover, h idmove.History, life int, during func(step string, round func()) error) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	var running sync.WaitGroup
	running.Go(func() { h.Ledger.Run(ctx) })
	defer func() {
		cancel()
		running.Wait()
	}()
	round := func() {
		if err := h.Ledger.RoundNow(ctx); err != nil {
			t.Fatalf("RoundNow() = %v", err)
		}
	}
	round()
	m.StopAfter(func(step string) error { return during(step, round) })
	if during(fmt.Sprintf("settled in life %d", life), round) != nil {
		return
	}
	err := m.RunBeside(ctx, h)
	switch {
	case errors.Is(err, errStopped):
		return
	case err != nil && !errors.Is(err, idmove.ErrAwaitingRestart):
		t.Fatalf("RunBeside() = %v", err)
	}
	round()
}

func ledgerDay(date string) string {
	return ledger.Files("", logs.For("test")).Name + " " + date
}

type betweenLinesAndSummary struct {
	t       *testing.T
	f       fixture
	held    string
	stopped bool
}

func (b *betweenLinesAndSummary) during(step string, _ func()) error {
	path := ledger.SummaryFile(ledger.Dir(b.f.state), yesterday)
	switch {
	case b.stopped:
	case step == ledgerDay(longAgo):
		b.held = readFile(b.t, path)
	case step == ledgerDay(yesterday):
		writeFile(b.t, path, b.held)
		b.stopped = true
		return errStopped
	}
	return nil
}

// lateLine is a request that arrived before midnight and ends once the router routes on work's
// new id, so its line is filed yesterday.
type lateLine struct {
	t     *testing.T
	f     fixture
	round bool
	filed bool
}

func (l *lateLine) during(step string, round func()) error {
	routable := strings.HasPrefix(step, "settled in life") || step == "give"
	if l.filed || !routable || !slices.Contains(l.f.configuredIDs(l.t), workID) {
		return nil
	}
	if _, err := l.f.tokens.Read(workID); err != nil {
		return nil
	}
	file, err := os.OpenFile(filepath.Join(ledger.Dir(l.f.state), "requests-"+yesterday+".jsonl"), os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	_, err = file.WriteString(line(yesterday, "r8", workID, status.ReasonNew, "", nil) + "\n")
	if err := errors.Join(err, file.Close()); err != nil {
		return err
	}
	l.filed = true
	if l.round {
		round()
	}
	return nil
}

type midMove struct {
	step    string
	rounded bool
}

func (m *midMove) during(step string, round func()) error {
	if !m.rounded && step == m.step && round != nil {
		round()
		m.rounded = true
	}
	return nil
}

const sideID = "side-1"

// No configured id changes here: only sideID's history is left to move.
func historyAlone(t *testing.T, f fixture) {
	t.Helper()
	f.moved(t, answering())
	if err := os.Remove(filepath.Join(f.state, "accounts.moved")); err != nil {
		t.Fatal(err)
	}
	if err := identity.NewFile(f.state).Update(func(r *identity.Record) error {
		for i := range r.Accounts {
			r.Accounts[i].Was = ""
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	appendDay(t, f.requestLines(), yesterday, line(yesterday, "r9", sideID, status.ReasonNew, "", nil))
	acrossMidnight(sideID, 0.2, 0.4)(t, f)
}

// A use of 1 is rejected. A window rejected as the day began reaches no limit in it.
func acrossMidnight(account string, late, early float64) func(t *testing.T, f fixture) {
	return func(t *testing.T, f fixture) {
		t.Helper()
		const dayBefore = "2026-11-06"
		resets := time.Date(2026, 11, 7, 2, 0, 0, 0, time.Local)
		read := func(at time.Time, use float64) string {
			r := readings.Reading{At: at, Account: account, Key: "five_hour", Utilization: use, ResetsAt: resets, Status: quota.StatusAllowed,
				Source: readings.FromAnswer}
			if use >= 1 {
				r.Status = quota.StatusRejected
			}
			return jsonOf(r)
		}
		files := readingsFiles(f.state)
		putDay(t, files, dayBefore, false, read(time.Date(2026, 11, 6, 23, 30, 0, 0, time.Local), late))
		kept := strings.TrimSuffix(readFile(t, filepath.Join(files.Dir, files.Prefix+"-"+yesterday+".jsonl")), "\n")
		putDay(t, files, yesterday, false, read(time.Date(2026, 11, 7, 0, 30, 0, 0, time.Local), early), kept)
		for _, date := range []string{dayBefore, yesterday} {
			if err := os.Remove(ledger.SummaryFile(ledger.Dir(f.state), date)); err != nil && !errors.Is(err, os.ErrNotExist) {
				t.Fatal(err)
			}
		}
		f.historyOf().Ledger.SummariseEnded(now)
	}
}

func midMoveDuring(t *testing.T, f fixture) (func(string, func()) error, func() bool) {
	l, m := &lateLine{t: t, f: f}, &midMove{step: ledgerDay(longAgo)}
	return together(l.during, m.during), func() bool { return l.filed && m.rounded }
}

func together(durings ...func(step string, round func()) error) func(step string, round func()) error {
	return func(step string, round func()) error {
		for _, during := range durings {
			if err := during(step, round); err != nil {
				return err
			}
		}
		return nil
	}
}

func TestARouterHoldingItsRoundsThroughTheMoveCountsEachDayOnce(t *testing.T) {
	tests := []struct {
		name   string
		lay    func(t *testing.T, f fixture)
		during func(t *testing.T, f fixture) (func(step string, round func()) error, func() bool)
	}{
		{
			name: "stopped between a day's lines and its summary",
			during: func(t *testing.T, f fixture) (func(string, func()) error, func() bool) {
				l, b := &lateLine{t: t, f: f}, &betweenLinesAndSummary{t: t, f: f}
				return together(l.during, b.during), func() bool { return l.filed && b.stopped }
			},
		},
		{
			name: "stopped so, the next router starting unable to read the config",
			during: func(t *testing.T, f fixture) (func(string, func()) error, func() bool) {
				l, b := &lateLine{t: t, f: f}, &betweenLinesAndSummary{t: t, f: f}
				broken, mended := false, false
				unreadable := func(step string, _ func()) error {
					switch {
					case b.stopped && !broken && strings.HasPrefix(step, "starting life"):
						broken = true
						chmod(t, f.config, 0)
					case broken && !mended && strings.HasPrefix(step, "settled in life"):
						mended = true
						chmod(t, f.config, 0o600)
					}
					return nil
				}
				return together(l.during, unreadable, b.during), func() bool { return l.filed && b.stopped && mended }
			},
		},
		{
			name: "yesterday summarised again as the move runs, its window read across midnight",
			lay:  acrossMidnight(work, 0.2, 0.4),
			during: func(t *testing.T, f fixture) (func(string, func()) error, func() bool) {
				l := &lateLine{t: t, f: f, round: true}
				return l.during, func() bool { return l.filed }
			},
		},
		{
			name: "yesterday summarised again so, its window rejected across midnight",
			lay:  acrossMidnight(work, 1, 1),
			during: func(t *testing.T, f fixture) (func(string, func()) error, func() bool) {
				l := &lateLine{t: t, f: f, round: true}
				return l.during, func() bool { return l.filed }
			},
		},
		{
			name: "on a Mac joining the config another Mac moved, a round made as the move runs",
			lay: func(t *testing.T, f fixture) {
				writeFile(t, f.config, movedConfig)
				acrossMidnight(work, 0.2, 0.4)(t, f)
			},
			during: midMoveDuring,
		},
		{
			name:   "no configured id changing, an account the history alone names renamed, a round made as the move runs",
			lay:    historyAlone,
			during: midMoveDuring,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			if tt.lay != nil {
				tt.lay(t, f)
			}
			before := f.tallies(t)
			during, reached := tt.during(t, f)
			f.heldLives(t, during)
			if !reached() {
				t.Fatal("the move never came to the moment the test makes")
			}

			rename := f.renamer(t)
			want := make(map[string]int, len(before))
			for key, n := range before {
				kind, date, account := splitKey(key)
				want[kind+"|"+date+"|"+rename(account)] += n
			}
			for _, kind := range []string{"requests.account", "summary", "summary.pools"} {
				want[kind+"|"+yesterday+"|"+workID]++
			}
			want["summary.input|"+yesterday+"|"+workID] += 10
			want["requests.from|"+yesterday+"|"]++
			if got := f.tallies(t); !maps.Equal(got, want) {
				t.Errorf("once the move's done, the days' totals by account differ from those before it, renamed:\n%s", tallyDifferences(want, got))
			}
		})
	}
}

func chmod(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func tallyDifferences(want, got map[string]int) string {
	keys := slices.Concat(slices.Collect(maps.Keys(want)), slices.Collect(maps.Keys(got)))
	slices.Sort(keys)
	var said []string
	for _, key := range slices.Compact(keys) {
		if want[key] != got[key] {
			said = append(said, fmt.Sprintf("%s: want %d, got %d", key, want[key], got[key]))
		}
	}
	return strings.Join(said, "\n")
}
