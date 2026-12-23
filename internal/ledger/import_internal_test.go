package ledger

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/logs"
	"github.com/leeovery/switchboard/internal/logs/logstest"
)

// A Monday.
var importedOn = time.Date(2026, 9, 28, 13, 12, 0, 0, time.UTC)

func runningLedger(t *testing.T) *Ledger {
	t.Helper()
	return runningLedgerOf(t, &asking{})
}

func runningLedgerOf(t *testing.T, history History) *Ledger {
	t.Helper()
	l := Open(t.TempDir(), 365*24*time.Hour, func() time.Time { return importedOn }, history, Caps{}, logs.For("router"))
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		l.Run(ctx)
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	settled(t, l)
	return l
}

func settled(t *testing.T, l *Ledger) {
	t.Helper()
	if err := l.writer.Do(t.Context(), func() {}); err != nil {
		t.Fatal(err)
	}
}

func staged(t *testing.T) StagedDay {
	t.Helper()
	dir := t.TempDir()
	date := dayfile.DateOf(importedOn.AddDate(0, 0, -10))
	var lines bytes.Buffer
	zw := gzip.NewWriter(&lines)
	if _, err := zw.Write([]byte(`{"request":"staged","kind":"message","account":"work"}` + "\n")); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	day := StagedDay{Date: date, Lines: filepath.Join(dir, "requests-"+date+".jsonl.gz"), Summary: SummaryFile(dir, date)}
	for path, data := range map[string][]byte{day.Lines: lines.Bytes(), day.Summary: []byte(`{"version":8,"day":"` + date + `","lines":1}` + "\n")} {
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return day
}

func holding(l *Ledger, day StagedDay) (lines, summary bool) {
	_, err := l.days.files.Stat(day.Date)
	_, summaryErr := os.Stat(SummaryFile(l.days.files.Dir, day.Date))
	return err == nil, summaryErr == nil
}

// It returns once the import is waiting on the round.
func inRound(t *testing.T, l *Ledger, day StagedDay) (imported <-chan error, cancel, endRound func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	l.summarising.Lock()
	endRound = sync.OnceFunc(l.summarising.Unlock)
	t.Cleanup(endRound)
	importing := importsUnderWay(l)
	answered := make(chan error, 1)
	go func() {
		_, err := l.Import(ctx, day)
		answered <- err
	}()
	takenUp(t, importing)
	return answered, cancel, endRound
}

// Call it before asking for the import.
func importsUnderWay(l *Ledger) <-chan struct{} {
	importing := make(chan struct{})
	l.importing = sync.OnceFunc(func() { close(importing) })
	return importing
}

func takenUp(t *testing.T, importing <-chan struct{}) {
	t.Helper()
	select {
	case <-importing:
	case <-time.After(5 * time.Second):
		t.Fatal("gave up waiting for the ledger's writer to take the day's take up")
	}
}

func TestADaysLinesAndSummaryAreTakenInOnlyOnceARoundUnderWayIsDone(t *testing.T) {
	logstest.Capture(t)
	l := runningLedger(t)
	day := staged(t)
	imported, _, endRound := inRound(t, l, day)

	// An import that didn't wait on the round would be done well within this.
	time.Sleep(50 * time.Millisecond)
	if lines, summary := holding(l, day); lines || summary {
		t.Errorf("as a round held the summaries, the day's lines were taken in %v, its summary %v; want neither till the round is done", lines, summary)
	}
	endRound()
	if err := <-imported; err != nil {
		t.Fatalf("Import() = %v", err)
	}
	if lines, summary := holding(l, day); !lines || !summary {
		t.Errorf("once the round was done and the day taken in, the ledger holds its lines %v, its summary %v; want both", lines, summary)
	}
}

// Its listing waits until let is closed, so the round holds summarising with the ledger's own days
// still to be listed.
type listingHeld struct {
	asking
	holding   atomic.Bool
	held, let chan struct{}
}

func (h *listingHeld) Dates() ([]string, error) {
	if h.holding.CompareAndSwap(true, false) {
		close(h.held)
		<-h.let
	}
	return nil, nil
}

func TestADayIsTakenInWholeOnceTheReadingsHistorysRoundIsDone(t *testing.T) {
	logstest.Capture(t)
	history := &listingHeld{held: make(chan struct{}), let: make(chan struct{})}
	l := runningLedgerOf(t, history)
	letGo := sync.OnceFunc(func() { close(history.let) })
	t.Cleanup(letGo)
	day := staged(t)
	stagedSummary, err := os.ReadFile(day.Summary)
	if err != nil {
		t.Fatal(err)
	}
	history.holding.Store(true)
	rounded := make(chan struct{})
	go func() {
		defer close(rounded)
		l.SummariseBeforePrune(importedOn, 400*24*time.Hour)
	}()
	select {
	case <-history.held:
	case <-time.After(5 * time.Second):
		t.Fatal("gave up waiting for the round to list the readings history")
	}
	type answer struct {
		imported ImportedDay
		err      error
	}
	importing := importsUnderWay(l)
	answered := make(chan answer, 1)
	go func() {
		imported, err := l.Import(t.Context(), day)
		answered <- answer{imported, err}
	}()
	takenUp(t, importing)
	if lines, _ := holding(l, day); lines {
		t.Error("the day's lines were taken in as the round held the summaries, want them taken in once it's done")
	}
	letGo()
	<-rounded

	if got := <-answered; got.err != nil || !got.imported.Summary {
		t.Errorf("Import() = %+v, %v; want the summary staged copied in, the day's lines taken in after the round", got.imported, got.err)
	}
	if held, err := l.days.held(day.Date); err != nil || string(held.written) != string(stagedSummary) {
		t.Errorf("once imported, the ledger's summary of the day holds %q (%v); want the one staged, %q", held.written, err, stagedSummary)
	}
}

func TestADayCutShortAsItsTakenInGetsBothItsLinesAndItsSummary(t *testing.T) {
	logstest.Capture(t)
	l := runningLedger(t)
	day := staged(t)
	imported, cancel, endRound := inRound(t, l, day)

	cancel()
	select {
	case err := <-imported:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("Import() as its context ended = %v, want the context's end", err)
		}
	case <-time.After(5 * time.Second):
		t.Error("Import() didn't return as its context ended, the summaries held")
	}
	endRound()
	settled(t, l)
	if lines, summary := holding(l, day); !lines || !summary {
		t.Errorf("once the import cut short had run its course, the ledger holds the day's lines: %v, its summary: %v; want both", lines, summary)
	}
}

func TestADayCutShortBeforeItsTakenInGetsNeitherItsLinesNorItsSummary(t *testing.T) {
	logstest.Capture(t)
	l := runningLedger(t)
	day := staged(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if _, err := l.Import(ctx, day); !errors.Is(err, context.Canceled) {
		t.Errorf("Import() with its context ended = %v, want the context's end", err)
	}
	settled(t, l)
	if lines, summary := holding(l, day); lines || summary {
		t.Errorf("once the import cut short, the ledger holds the day's lines: %v, its summary: %v; want neither", lines, summary)
	}
}

func TestTheLedgerHoldsNoLineOfADayAsItsTakeOrElseItsFilesTell(t *testing.T) {
	date := dayfile.DateOf(importedOn.AddDate(0, 0, -10))
	tests := []struct {
		name string
		took dayfile.Taken
		held bool
		want bool
	}{
		{name: "a day added, its lines just taken in", took: dayfile.Added, held: true, want: true},
		{name: "a day merged", took: dayfile.Merged, held: true},
		{name: "a day past keeping, of no file", took: dayfile.PastKeep, want: true},
		{name: "a day past keeping, of a file", took: dayfile.PastKeep, held: true},
		{name: "a day staged of no line, or of its summary alone, of no file", want: true},
		{name: "a day staged of no line, or of its summary alone, of a file", held: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logger := logs.For("router")
			d := days{files: Files(t.TempDir(), logger), logger: logger}
			if tt.held {
				if err := os.WriteFile(filepath.Join(d.files.Dir, "requests-"+date+".jsonl"), []byte(`{"request":"own"}`+"\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}

			got, err := d.holdsNoLine(date, dayfile.Imported{Taken: tt.took})
			if err != nil || got != tt.want {
				t.Errorf("holdsNoLine(%s) = %v, %v, want %v", date, got, err, tt.want)
			}
		})
	}
}

func TestASummaryStagedThatCanBeNeitherCopiedNorCarriedFromIsLeftUnread(t *testing.T) {
	logger := logs.For("router")
	d := days{files: Files(t.TempDir(), logger), logger: logger}
	date := dayfile.DateOf(importedOn.AddDate(0, 0, -10))
	day := StagedDay{Date: date, Summary: filepath.Join(t.TempDir(), "gone.json")}

	if copied, err := d.copyOver(day, dayfile.Imported{Taken: dayfile.Merged, Lines: 1}); err != nil || copied {
		t.Errorf("copyOver() = %v, %v; want nothing copied, and no failure", copied, err)
	}
}

func TestASummaryGivesWayWhereItsNoneOrOfTheReadingsAloneAndTheOneStagedCountsALine(t *testing.T) {
	date := dayfile.DateOf(importedOn.AddDate(0, 0, -10))
	tests := []struct {
		name string
		// "" for none.
		summary string
		// How many lines the staged summary counts.
		staged int
		want   bool
	}{
		{name: "none", staged: 2, want: true},
		{name: "none, against one staged of the readings alone", want: true},
		{name: "one of the readings alone", summary: `{"version":8,"day":"` + date + `","lines":0}` + "\n", staged: 2, want: true},
		{name: "one of the readings alone, against another", summary: `{"version":8,"day":"` + date + `","lines":0}` + "\n"},
		{name: "one counting a line", summary: `{"version":8,"day":"` + date + `","lines":3}` + "\n", staged: 5},
		{name: "one cut short, which may have counted some", summary: `{"version":8,"day":"` + date + `","li`, staged: 2},
		{name: "one of another day", summary: `{"version":8,"day":"2026-09-17","lines":0}` + "\n", staged: 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logger := logs.For("router")
			d := days{files: Files(t.TempDir(), logger), logger: logger}
			if tt.summary != "" {
				if err := os.WriteFile(SummaryFile(d.files.Dir, date), []byte(tt.summary), 0o600); err != nil {
					t.Fatal(err)
				}
			}

			got, err := d.givesWay(date, tt.staged)
			if err != nil || got != tt.want {
				t.Errorf("givesWay(%s, %d) = %v, %v, want %v", date, tt.staged, got, err, tt.want)
			}
		})
	}
}

func stagedSummaryAlone(t *testing.T, lines int, stamp time.Time) StagedDay {
	t.Helper()
	date := dayfile.DateOf(importedOn.AddDate(0, 0, -10))
	day := StagedDay{Date: date, Summary: SummaryFile(t.TempDir(), date)}
	if err := os.WriteFile(day.Summary, []byte(`{"version":8,"day":"`+date+`","lines":`+strconv.Itoa(lines)+`}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(day.Summary, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	return day
}

func TestASummaryStagedAloneOfADayTheLedgerNeverSawIsCopiedInWithItsStamp(t *testing.T) {
	logstest.Capture(t)
	l := runningLedger(t)
	stamp := importedOn.AddDate(0, 0, -9)
	day := stagedSummaryAlone(t, 2, stamp)
	staged, err := os.ReadFile(day.Summary)
	if err != nil {
		t.Fatal(err)
	}

	if got, err := l.Import(t.Context(), day); err != nil || got != (ImportedDay{Summary: true}) {
		t.Fatalf("Import() = %+v, %v; want the summary alone copied in", got, err)
	}
	path := SummaryFile(l.days.files.Dir, day.Date)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("once imported, the ledger's summary of the day: %v, want the one staged", err)
	}
	if held, err := os.ReadFile(path); err != nil || string(held) != string(staged) || !info.ModTime().Equal(stamp) {
		t.Errorf("once imported, the ledger's summary of the day holds %q (%v), modified at %v; want the one staged, %q, with its stamp, %v", held, err, info.ModTime(), staged, stamp)
	}
}

func TestASummaryStagedAloneOfADayTheLedgerHoldsLinesOfIsntCopiedIn(t *testing.T) {
	date := dayfile.DateOf(importedOn.AddDate(0, 0, -10))
	tests := []struct {
		name string
		// "" for none.
		held string
	}{
		{name: "of no summary"},
		{name: "of a summary counting no line", held: `{"version":8,"day":"` + date + `","lines":0}` + "\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logstest.Capture(t)
			l := runningLedger(t)
			if err := os.MkdirAll(l.days.files.Dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(l.days.files.Dir, "requests-"+date+".jsonl"), []byte(`{"request":"own"}`+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			summary := SummaryFile(l.days.files.Dir, date)
			if tt.held != "" {
				if err := os.WriteFile(summary, []byte(tt.held), 0o600); err != nil {
					t.Fatal(err)
				}
			}

			if got, err := l.Import(t.Context(), stagedSummaryAlone(t, 2, importedOn.AddDate(0, 0, -9))); err != nil || got != (ImportedDay{}) {
				t.Errorf("Import() = %+v, %v; want nothing taken in: the ledger holds lines of the day", got, err)
			}
			held, err := os.ReadFile(summary)
			if tt.held == "" && !errors.Is(err, fs.ErrNotExist) || tt.held != "" && string(held) != tt.held {
				t.Errorf("once imported, the ledger's summary of the day holds %q (%v); want it as it was, %q: the lines it holds are its round's to summarise", held, err, tt.held)
			}
		})
	}
}

func TestAnImportedSummaryFromBeforeAskersTakesThePlaceOfOneOfTheReadingsAlone(t *testing.T) {
	const (
		askers = `"askers":[{"asker":"subagents","upstream":2,"no_usage":0,"usage":{"input_tokens":20}}]`
		model  = `"model":"claude-opus-5-5","upstream":2,"no_usage":0,"unsent":0,"checks":0,"counts":0,"sessions":0,"usage":{"input_tokens":20}`
		work   = `"accounts":[{"account":"work","models":[{%s}],"sessions":0,"moved_on":0,"moved_off":0}]`
	)
	date := dayfile.DateOf(importedOn.AddDate(0, 0, -10))
	staged := `{"version":7,"day":"` + date + `","lines":2,` + fmt.Sprintf(work, model) + `}` + "\n"
	tests := []struct {
		name, held string
		// copied is whether the staged one is to take the held one's place.
		copied bool
		want   []AskerDay
	}{
		{
			name: "one that counted its lines, now gone", held: `{"version":8,"day":"` + date + `","lines":2,` + fmt.Sprintf(work, model+","+askers) + `}` + "\n",
			want: []AskerDay{{Asker: AskerSubagents, Upstream: 2, Usage: []byte(`{"input_tokens":20}`)}},
		},
		{
			name: "one of the readings alone", held: `{"version":8,"day":"` + date + `","lines":0}` + "\n", copied: true,
			want: []AskerDay{{Asker: AskerUnknown, Upstream: 2, Usage: []byte(`{"input_tokens":20}`)}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logstest.Capture(t)
			l := runningLedger(t)
			if err := os.MkdirAll(l.days.files.Dir, 0o700); err != nil {
				t.Fatal(err)
			}
			held(t, SummaryFile(l.days.files.Dir, date), []byte(tt.held))
			day := StagedDay{Date: date, Summary: SummaryFile(t.TempDir(), date)}
			held(t, day.Summary, []byte(staged))

			if got, err := l.Import(t.Context(), day); err != nil || got.Summary != tt.copied {
				t.Fatalf("Import() = %+v, %v; want the summary copied in %t", got, err, tt.copied)
			}
			got, err := l.days.held(date)
			if err != nil {
				t.Fatal(err)
			}
			if askers := got.Accounts[0].Models[0].byAsker(); !reflect.DeepEqual(askers, tt.want) {
				t.Errorf("once imported, the day is of the askers %+v, want %+v", askers, tt.want)
			}
		})
	}
}

func TestADayACompressStoppedPartwayLeftSummarisesEachLineOnceImported(t *testing.T) {
	logstest.Capture(t)
	l := runningLedger(t)
	date := dayfile.DateOf(importedOn.AddDate(0, 0, -10))
	line := func(request string) string {
		return `{"request":"` + request + `","kind":"message","account":"work"}` + "\n"
	}
	dir := l.days.files.Dir
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	// As a compress stopped before it removed the plain file leaves it: line two is in both.
	held(t, filepath.Join(dir, "requests-"+date+".jsonl.gz"), append(gzippedText(t, line("one")), gzippedText(t, line("two"))...))
	held(t, filepath.Join(dir, "requests-"+date+".jsonl"), []byte(line("two")))
	staged := filepath.Join(t.TempDir(), "requests-"+date+".jsonl.gz")
	held(t, staged, gzippedText(t, line("one")+line("two")+line("three")))

	got, err := l.Import(t.Context(), StagedDay{Date: date, Lines: staged})
	if err != nil || got != (ImportedDay{Lines: dayfile.Imported{Taken: dayfile.Merged, Lines: 1}}) {
		t.Fatalf("Import() = %+v, %v; want the day merged, gaining the one line it didn't hold", got, err)
	}
	l.SummariseEnded(importedOn)
	if summary, err := l.days.held(date); err != nil || summary.Lines != 3 {
		t.Errorf("summarised before its next compress, the day's summary counts %d lines (%v), want its 3, each once", summary.Lines, err)
	}
}

func TestDaysOfNoWorkCarriedIntoASummaryKeepEveryFieldAsWritten(t *testing.T) {
	const (
		head    = `{"version":8,"day":"2026-10-05","lines":1,"later":{"kept":true},"accounts":`
		idleOf  = `{"account":"%s","pool":"%s","sessions":0,"moved_on":0,"moved_off":0}`
		noPool  = `{"account":"side","sessions":0,"moved_on":0,"moved_off":0,"later":1}`
		worked  = `{"account":"work","models":[{"model":"m","upstream":1,"sessions":1}],"sessions":1,"moved_on":0,"moved_off":0}`
		spaced  = `{"account":"side", "pool":"l3ft", "sessions":0,"moved_on":0,"moved_off":0, "later":1}`
		another = `{"account":"x9x9","pool":"c1nt","sessions":0,"moved_on":0,"moved_off":0,"later":2}`
	)
	idle := func(account, pool string) string { return fmt.Sprintf(idleOf, account, pool) }
	summary := func(accounts ...string) string { return head + "[" + strings.Join(accounts, ",") + "]}" }
	tests := []struct {
		name, into, from, want string
	}{
		{
			name: "an account it holds no day of, whole",
			into: summary(spaced, worked),
			from: summary(idle("side", "c1nt"), `{"account":"spare","sessions":0,"moved_on":0,"moved_off":0}`, another, idle("x9x9", "q7mt")),
			want: summary(spaced, worked, another),
		},
		{
			name: "a pool alone, into a day of no work naming none",
			into: summary(noPool, worked),
			from: summary(idle("side", "c1nt"), idle("work", "c1nt")),
			want: summary(`{"account":"side","pool":"c1nt","sessions":0,"moved_on":0,"moved_off":0,"later":1}`, worked),
		},
		{
			name: "none, against days naming none and a worked day",
			into: summary(spaced, worked),
			from: summary(noPool, idle("work", "c1nt")),
			want: summary(spaced, worked),
		},
		{
			name: "into the accounts written last, as Go reads them",
			into: `{"accounts":[],"accounts":[` + noPool + `]}`,
			from: summary(idle("side", "c1nt")),
			want: `{"accounts":[],"accounts":[{"account":"side","pool":"c1nt","sessions":0,"moved_on":0,"moved_off":0,"later":1}]}`,
		},
		{
			name: "into a summary of no accounts",
			into: `{"version":8,"day":"2026-10-05","lines":0}`,
			from: summary(another),
			want: `{"version":8,"day":"2026-10-05","lines":0,"accounts":[` + another + `]}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, took, err := carriedIdle([]byte(tt.into), []byte(tt.from))
			if wantTook := tt.want != tt.into; err != nil || took != wantTook || string(got) != tt.want {
				t.Errorf("carriedIdle() = %s, %v, %v; want %s, %v", got, took, err, tt.want, wantTook)
			}
			if again, took, err := carriedIdle(got, []byte(tt.from)); err != nil || took || string(again) != string(got) {
				t.Errorf("carriedIdle() again = %s, %v, %v; want the summary as it was, nothing taken", again, took, err)
			}
		})
	}
}
