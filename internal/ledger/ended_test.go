package ledger_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/logs"
	"github.com/leeovery/switchboard/internal/logs/logstest"
)

func openedAt(dir, history string, at time.Time) *ledger.Ledger {
	return ledger.Open(dir, 400*24*time.Hour, func() time.Time { return at }, historyIn(history), caps, logs.For("router"))
}

func endedSince(ctx context.Context, l *ledger.Ledger, from, now time.Time) (lines []ledger.Line) {
	l.Ended(ctx, from, now, func(line *ledger.Line) { lines = append(lines, *line) })
	return lines
}

func sessionsOf(lines []ledger.Line) []string {
	of := make([]string, len(lines))
	for i, l := range lines {
		of[i] = l.Session
	}
	return of
}

func tookIn(session string, at time.Time, long time.Duration) ledger.Line {
	line := took(session, at, long)
	line.Session = session
	return line
}

func TestEndedGivesTheRequestsThatEndedSinceTheLastFiledFirst(t *testing.T) {
	_, dir, history := stateDirs(t)
	now := on(1, 1, 0)
	holdLines(t, dir, on(0, 0, 0).Format(time.DateOnly),
		tookIn("over before", on(0, 22, 0), 59*time.Minute),
		tookIn("ended just after", on(0, 22, 0), time.Hour+time.Minute),
		tookIn("clock set back", on(0, 20, 0), -time.Hour),
		tookIn("ended past midnight", on(0, 23, 58), 5*time.Minute),
	)
	holdLines(t, dir, on(1, 0, 0).Format(time.DateOnly), tookIn("today's first", on(1, 0, 1), time.Second), tookIn("today's last", on(1, 0, 59), time.Second))

	got := sessionsOf(endedSince(t.Context(), openedAt(dir, history, now), on(0, 23, 0), now))

	if want := []string{"today's last", "today's first", "ended past midnight", "ended just after"}; !slices.Equal(got, want) {
		t.Errorf("Ended() gives %q, want %q", got, want)
	}
}

func TestEndedGivesWhatWasFiledBeforeAnImportsOlderLines(t *testing.T) {
	_, dir, history := stateDirs(t)
	now := on(0, 12, 0)
	date := now.Format(time.DateOnly)
	imported := make([]ledger.Line, 2000)
	for i := range imported {
		imported[i] = tookIn("imported", on(0, 5, 0), time.Second)
	}
	holdLines(t, dir, date, tookIn("before the import", on(0, 11, 0), time.Second))
	holdLines(t, dir, date, imported...)
	holdLines(t, dir, date, tookIn("since the import", on(0, 11, 30), time.Second))

	got := sessionsOf(endedSince(t.Context(), openedAt(dir, history, now), on(0, 10, 0), now))

	if want := []string{"since the import", "before the import"}; !slices.Equal(got, want) {
		t.Errorf("Ended() gives %q, want %q", got, want)
	}
}

func TestEndedDecodesNoLineOfAnHourOrMoreBeforeItNeeds(t *testing.T) {
	log := logstest.Capture(t)
	_, dir, history := stateDirs(t)
	now := on(0, 12, 0)
	date := now.Format(time.DateOnly)
	undecodable := `{"at":"` + on(0, 9, 0).UTC().Format(time.RFC3339Nano) + `",` + "\n"
	appendTo(t, dir, "requests-"+date+".jsonl", undecodable)
	holdLines(t, dir, date, tookIn("wanted", on(0, 11, 0), time.Second))
	l := openedAt(dir, history, now)
	unread := []string{"level=WARN", `msg="request ledger lines unread"`, "lines=1"}

	if got := sessionsOf(endedSince(t.Context(), l, on(0, 10, 1), now)); !slices.Equal(got, []string{"wanted"}) || log.Has(unread...) {
		t.Errorf("Ended() gives %q, and the log reads\n%s\nwant the one that ended since, and nothing of the line an hour earlier", got, log)
	}
	if endedSince(t.Context(), l, on(0, 10, 0), now); !log.Has(unread...) {
		t.Errorf("log reads\n%s\nwant the line told of once it's decoded", log)
	}
}

func TestEndedPassesOverADayCompressed(t *testing.T) {
	_, dir, history := stateDirs(t)
	now := on(0, 1, 0)
	line, err := json.Marshal(tookIn("compressed", on(-1, 23, 0), time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "requests-"+on(-1, 0, 0).Format(time.DateOnly)+".jsonl.gz"), gzipped(t, string(line)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	holdLines(t, dir, now.Format(time.DateOnly), tookIn("today's", on(0, 0, 30), time.Second))

	if got := sessionsOf(endedSince(t.Context(), openedAt(dir, history, now), on(-1, 12, 0), now)); !slices.Equal(got, []string{"today's"}) {
		t.Errorf("Ended() gives %q, want today's alone", got)
	}
}

func TestEndedStopsAsItsContextEnds(t *testing.T) {
	_, dir, history := stateDirs(t)
	now := on(0, 12, 0)
	for range 3 {
		holdLines(t, dir, now.Format(time.DateOnly), tookIn("one", on(0, 11, 0), time.Second))
	}
	ctx, cancel := context.WithCancel(t.Context())
	taken := 0
	openedAt(dir, history, now).Ended(ctx, on(0, 10, 0), now, func(*ledger.Line) { taken++; cancel() })
	if taken != 1 {
		t.Errorf("Ended() gave %d requests, want none after its context ended", taken)
	}
}

func TestEndedGivesALineThatSaysWhoseItWasAndPricesAsItsOwn(t *testing.T) {
	_, dir, history := stateDirs(t)
	now := on(0, 12, 0)
	plain := tookIn("one", on(0, 11, 0), time.Second)
	plain.Account = "work"
	plain.Name, plain.Pool, plain.AgentID = "API build", "b2n8", "a1"
	inTheUS, check, unmetered, unknown := plain, plain, plain, plain
	inTheUS.Shape.InferenceGeo = "us"
	inTheUS.Usage = usage(`{"input_tokens":10,"output_tokens":20,"cache_creation_input_tokens":30,"cache_creation":{"ephemeral_1h_input_tokens":30}}`)
	check.Kind = ledger.KindCheck
	unmetered.Usage = nil
	unknown.Model = "claude-test-2"
	filed := []ledger.Line{plain, inTheUS, check, unmetered, unknown}
	holdLines(t, dir, now.Format(time.DateOnly), filed...)

	got := endedSince(t.Context(), openedAt(dir, history, now), on(0, 10, 0), now)

	slices.Reverse(got)
	if len(got) != len(filed) {
		t.Fatalf("Ended() gives %d lines, want %d", len(got), len(filed))
	}
	for i, line := range got {
		want := filed[i]
		if line.Session != want.Session || line.Name != want.Name || line.Pool != want.Pool || line.Account != want.Account || line.AgentID != want.AgentID || line.Kind != want.Kind ||
			!line.EndedAt().Equal(want.EndedAt()) {
			t.Errorf("Ended() gives %+v, want whose %+v was", line, want)
		}
		worth, priced := ledger.Pricing.Request(&line, now.Format(time.DateOnly))
		wantWorth, wantPriced := ledger.Pricing.Request(&want, now.Format(time.DateOnly))
		if worth.Cost != wantWorth.Cost || !slices.Equal(worth.Unpriced, wantWorth.Unpriced) || priced != wantPriced {
			t.Errorf("the line of %s is worth %+v, %t; want %+v, %t", want.Model, worth, priced, wantWorth, wantPriced)
		}
	}
}

// Four hours of a day at 2,500 requests an hour.
func BenchmarkEnded(b *testing.B) {
	_, dir, history := stateDirs(b)
	now := time.Date(2026, 10, 6, 23, 59, 59, 0, time.Local)
	date := now.Format(time.DateOnly)
	if err := os.WriteFile(filepath.Join(dir, "requests-"+date+".jsonl"), heavyLines(b, date, 16000), 0o600); err != nil {
		b.Fatal(err)
	}
	l := openedAt(dir, history, now)
	b.ReportAllocs()
	for b.Loop() {
		taken := 0
		l.Ended(b.Context(), now.Add(-14*time.Hour), now, func(*ledger.Line) { taken++ })
		b.ReportMetric(float64(taken), "lines")
	}
}
