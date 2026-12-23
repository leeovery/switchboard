package router_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/events"
	"github.com/leeovery/switchboard/internal/export"
	"github.com/leeovery/switchboard/internal/identity"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/logs/logstest"
	"github.com/leeovery/switchboard/internal/readings"
	"github.com/leeovery/switchboard/internal/router"
)

// Whole seconds, as any disk keeps them.
var stagedOn = time.Date(2026, 9, 20, 9, 30, 0, 0, time.UTC)

const keptFor = 30 * 24 * time.Hour

var discard = slog.New(slog.DiscardHandler)

type lineKind struct {
	name  string
	files func(root string) *dayfile.Files
	line  func(n int, date string) string
}

var (
	requestLines = lineKind{name: "request ledger", files: func(root string) *dayfile.Files { return ledger.Files(ledger.Dir(root), discard) }, line: requestLine}
	eventLines   = lineKind{name: "router's events", files: func(root string) *dayfile.Files { return events.Files(ledger.Dir(root), discard) }, line: eventLine}
	readingLines = lineKind{name: "readings history", files: func(root string) *dayfile.Files { return readings.Files(readings.Dir(root), discard) }, line: readingLine}
	lineKinds    = []lineKind{requestLines, eventLines, readingLines}
)

func requestLine(n int, date string) string {
	return fmt.Sprintf(`{"at":%q,"request":"staged-%d","kind":"message","session":%q,"dir":"~/Code/api/web","project":"~/Code/api",`+
		`"model":%q,"account":"work","reason":"sticky","status":200,"attempts":1,"total_ms":1000}`, atOn(date, n), n, sessionID, opus)
}

func eventLine(n int, date string) string {
	return fmt.Sprintf(`{"id":%d,"at":%q,"kind":"pin","account":"work","run":%q}`, n, atOn(date, n), atOn(date, 0))
}

func readingLine(n int, date string) string {
	return fmt.Sprintf(`{"at":%q,"account":"work","window":"5h","utilization":0.%d,"resets_at":%q,"status":"allowed","source":"answer"}`,
		atOn(date, n), n, atOn(date, 300))
}

func atOn(date string, n int) string {
	day, err := time.ParseInLocation(time.DateOnly, date, time.Local)
	if err != nil {
		panic(err)
	}
	return day.Add(12*time.Hour + time.Duration(n)*time.Minute).UTC().Format(time.RFC3339)
}

func (k lineKind) linesOf(date string, ns ...int) []string {
	lines := make([]string, len(ns))
	for i, n := range ns {
		lines[i] = k.line(n, date)
	}
	return lines
}

func dateOf(days int) string {
	return now.Local().AddDate(0, 0, -days).Format(time.DateOnly)
}

// Its record holds the account the lines name, so a folder with no record, as
// one exported before switchboard made ids, is taken in as it is.
func importConfig(t *testing.T) router.Config {
	t.Helper()
	cfg := runConfig(t, "http://127.0.0.1:1")
	cfg.Ledger.Keep, cfg.History.Keep = keptFor, keptFor
	putRecord(t, cfg.StateDir, identity.Entry{ID: "work", Organization: "test-org-work", Added: stagedOn})
	return cfg
}

func folder(cfg router.Config, n int) string {
	return filepath.Join(router.ImportDir(cfg.StateDir), strconv.Itoa(n))
}

func gzipOf(t *testing.T, lines ...string) []byte {
	t.Helper()
	var b bytes.Buffer
	zw := gzip.NewWriter(&b)
	for _, line := range lines {
		if _, err := io.WriteString(zw, line+"\n"); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func put(t *testing.T, path string, data []byte, modified time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, time.Time{}, modified); err != nil {
		t.Fatal(err)
	}
}

func stageLines(t *testing.T, folder string, kind lineKind, date string, lines ...string) []byte {
	t.Helper()
	data := gzipOf(t, lines...)
	put(t, kind.files(folder).CompressedPath(date), data, stagedOn)
	markOwn(t, folder)
	return data
}

// As a folder this install exported before switchboard made ids.
func markOwn(t *testing.T, folder string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(folder, "export.json")); err == nil {
		return
	}
	install, err := export.InstallID(filepath.Dir(filepath.Dir(folder)))
	if err != nil {
		t.Fatal(err)
	}
	stageManifest(t, folder, export.Manifest{Install: install})
}

func stageManifest(t *testing.T, folder string, m export.Manifest) {
	t.Helper()
	m.Version, m.ExportedAt = export.Version, stagedOn
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(folder, "export.json"), append(data, '\n'), stagedOn)
}

// compressed is the size of the lines' compressed file, which the summary is
// marked with.
func summaryOf(date string, lines int, compressed int) string {
	return fmt.Sprintf(`{"version":7,"day":%q,"lines":%d,"bytes":{"plain":0,"compressed":%d},"accounts":[]}`+"\n", date, lines, compressed)
}

func stamped(modified time.Time) time.Time {
	return modified.Add(6 * time.Second)
}

func held(t *testing.T, files *dayfile.Files, date string) []string {
	t.Helper()
	var lines []string
	_, _, err := dayfile.ReadDay(files, date, func(line []byte) (string, bool) { return string(line), true }, func(line string) bool {
		lines = append(lines, line)
		return true
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("read the %s of %s: %v", files.Name, date, err)
	}
	return lines
}

type fileState struct {
	data     string
	modified int64
}

func stateOf(t *testing.T, path string) fileState {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return fileState{data: string(data), modified: info.ModTime().UnixNano()}
}

func filesUnder(t *testing.T, dir string) map[string]fileState {
	t.Helper()
	files := make(map[string]fileState)
	err := filepath.WalkDir(dir, func(path string, e fs.DirEntry, err error) error {
		if err == nil && e.Type().IsRegular() {
			files[path] = stateOf(t, path)
		}
		return err
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	return files
}

// It waits for the history's first round. The router answers before that round,
// which summarises days before it prunes, so it could come before the import or
// after it.
func importNow(t *testing.T, cfg router.Config) router.Imported {
	t.Helper()
	rt := newRouterFrom(t, cfg)
	runBuilt(t, rt, cfg)
	if err := rt.TendHistory(t.Context()); err != nil {
		t.Fatalf("TendHistory() error = %v", err)
	}
	imported, err := router.NewClient(router.SocketPath(cfg.StateDir)).Import(t.Context())
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}
	return imported
}

func checkUnstaged(t *testing.T, cfg router.Config) {
	t.Helper()
	if _, err := os.Stat(router.ImportDir(cfg.StateDir)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("once the import was done, what was staged: %v, want it removed", err)
	}
}

func TestAnImportTakesInADayOfEachKindOfLine(t *testing.T) {
	tests := []struct {
		name string
		days int
		// The lines' numbers.
		macs, staged []int
		want         router.Imported
		wantHeld     []int
	}{
		{
			name: "a day the Mac never saw is added", days: 10, staged: []int{1, 2},
			want: router.Imported{Folders: 1, Days: router.ImportedDays{Added: 1}}, wantHeld: []int{1, 2},
		},
		{
			name: "a day not yet compressed the Mac never saw is added", days: 1, staged: []int{1, 2},
			want: router.Imported{Folders: 1, Days: router.ImportedDays{Added: 1}}, wantHeld: []int{1, 2},
		},
		{
			name: "a day the Mac holds gains the lines it doesn't hold", days: 10, macs: []int{1}, staged: []int{1, 2},
			want: router.Imported{Folders: 1, Days: router.ImportedDays{Merged: 1}, Lines: 1}, wantHeld: []int{1, 2},
		},
		{
			name: "a day the Mac holds every line of counts for none", days: 10, macs: []int{1, 2}, staged: []int{1, 2},
			want: router.Imported{Folders: 1}, wantHeld: []int{1, 2},
		},
		{
			name: "a day past keeping is left out", days: 60, staged: []int{1, 2},
			want: router.Imported{Folders: 1, Days: router.ImportedDays{PastKeep: 1}},
		},
	}
	for _, kind := range lineKinds {
		for _, tt := range tests {
			t.Run(kind.name+": "+tt.name, func(t *testing.T) {
				cfg := importConfig(t)
				date := dateOf(tt.days)
				if len(tt.macs) > 0 {
					put(t, kind.files(cfg.StateDir).CompressedPath(date), gzipOf(t, kind.linesOf(date, tt.macs...)...), now)
				}
				stageLines(t, folder(cfg, 1), kind, date, kind.linesOf(date, tt.staged...)...)

				if got := importNow(t, cfg); !reflect.DeepEqual(got, tt.want) {
					t.Errorf("Import() = %+v, want %+v", got, tt.want)
				}
				if got, want := held(t, kind.files(cfg.StateDir), date), kind.linesOf(date, tt.wantHeld...); !slices.Equal(got, want) {
					t.Errorf("once imported, the %s of %s holds\n%s\nwant\n%s", kind.name, date, strings.Join(got, "\n"), strings.Join(want, "\n"))
				}
				checkUnstaged(t, cfg)
			})
		}
	}
}

func TestAnImportCountsADayOnceAcrossItsKindsAndFolders(t *testing.T) {
	cfg := importConfig(t)
	// The ledger's lines and the events are kept for 30.
	cfg.History.Keep = 5 * 24 * time.Hour
	merged, added, pastKeep, empty := dateOf(10), dateOf(9), dateOf(60), dateOf(8)
	// Its readings are past keeping, its requests added by the first folder,
	// then merged by the second, so it counts as merged.
	stageLines(t, folder(cfg, 1), readingLines, merged, readingLines.linesOf(merged, 1)...)
	stageLines(t, folder(cfg, 1), requestLines, merged, requestLines.linesOf(merged, 1)...)
	stageLines(t, folder(cfg, 2), requestLines, merged, requestLines.linesOf(merged, 1, 2)...)
	// Its readings are past keeping, so it counts as added.
	stageLines(t, folder(cfg, 1), eventLines, added, eventLines.linesOf(added, 1)...)
	stageLines(t, folder(cfg, 2), readingLines, added, readingLines.linesOf(added, 1)...)
	stageLines(t, folder(cfg, 2), requestLines, pastKeep, requestLines.linesOf(pastKeep, 1)...)
	stageLines(t, folder(cfg, 1), eventLines, pastKeep, eventLines.linesOf(pastKeep, 1)...)
	stageLines(t, folder(cfg, 1), requestLines, empty)

	want := router.Imported{Folders: 2, Days: router.ImportedDays{Added: 1, Merged: 1, PastKeep: 1}, Lines: 1}
	if got := importNow(t, cfg); !reflect.DeepEqual(got, want) {
		t.Errorf("Import() = %+v, want %+v: each day once, as merged where any kind of it merged, else added where any was, else past keeping", got, want)
	}
}

func TestASummaryOfADayTheMacNeverSawIsCopiedInWithItsStamp(t *testing.T) {
	cfg := importConfig(t)
	date := dateOf(10)
	lines := stageLines(t, folder(cfg, 1), requestLines, date, requestLines.linesOf(date, 1, 2)...)
	staged := summaryOf(date, 2, len(lines))
	put(t, ledger.SummaryFile(ledger.Dir(folder(cfg, 1)), date), []byte(staged), stamped(stagedOn))

	if got := importNow(t, cfg); got.Summaries != 1 {
		t.Errorf("Import() = %+v, want 1 summary copied in", got)
	}
	want := fileState{data: staged, modified: stamped(stagedOn).UnixNano()}
	if got := stateOf(t, ledger.SummaryFile(ledger.Dir(cfg.StateDir), date)); got.data != want.data || got.modified != want.modified {
		t.Errorf("once imported, and the round made, the day's summary is %+v, want the one staged, with its stamp, standing against its day's file copied in: %+v", got, want)
	}
}

func TestASummaryOfADayPastKeepingIsCopiedIn(t *testing.T) {
	cfg := importConfig(t)
	date := dateOf(60)
	lines := stageLines(t, folder(cfg, 1), requestLines, date, requestLines.linesOf(date, 1)...)
	staged := summaryOf(date, 1, len(lines))
	put(t, ledger.SummaryFile(ledger.Dir(folder(cfg, 1)), date), []byte(staged), stamped(stagedOn))

	want := router.Imported{Folders: 1, Days: router.ImportedDays{PastKeep: 1}, Summaries: 1}
	if got := importNow(t, cfg); !reflect.DeepEqual(got, want) {
		t.Errorf("Import() = %+v, want %+v", got, want)
	}
	if got := stateOf(t, ledger.SummaryFile(ledger.Dir(cfg.StateDir), date)); got.data != staged || got.modified != stamped(stagedOn).UnixNano() {
		t.Errorf("once imported, the day's summary is %+v, want the one staged, with its stamp: it's the day's only record", got)
	}
	if got := held(t, requestLines.files(cfg.StateDir), date); len(got) > 0 {
		t.Errorf("once imported, the request ledger holds %q of the day, want none: it's past keeping", got)
	}
}

func TestTheMacsOwnSummaryStandsAgainstOneStaged(t *testing.T) {
	cfg := importConfig(t)
	// Past keeping, so the Mac's summary is the day's only record.
	date := dateOf(60)
	macs := ledger.SummaryFile(ledger.Dir(cfg.StateDir), date)
	put(t, macs, []byte(summaryOf(date, 7, 0)), now)
	was := stateOf(t, macs)
	lines := stageLines(t, folder(cfg, 1), requestLines, date, requestLines.linesOf(date, 1)...)
	put(t, ledger.SummaryFile(ledger.Dir(folder(cfg, 1)), date), []byte(summaryOf(date, 1, len(lines))), stamped(stagedOn))

	if got := importNow(t, cfg); got.Summaries != 0 {
		t.Errorf("Import() = %+v, want no summary copied in", got)
	}
	if got := stateOf(t, macs); got != was {
		t.Errorf("once imported, the Mac's summary of the day is %+v, want its own, as it was: %+v", got, was)
	}
}

func TestTheMacsOwnSummaryOfADayItOnlyProbedGivesWayToOneStaged(t *testing.T) {
	cfg := importConfig(t)
	// Past keeping, and the Mac's summary, made from its readings alone, counts
	// none of its requests.
	date := dateOf(60)
	put(t, ledger.SummaryFile(ledger.Dir(cfg.StateDir), date), []byte(summaryOf(date, 0, 0)), now)
	lines := stageLines(t, folder(cfg, 1), requestLines, date, requestLines.linesOf(date, 1)...)
	staged := summaryOf(date, 1, len(lines))
	put(t, ledger.SummaryFile(ledger.Dir(folder(cfg, 1)), date), []byte(staged), stamped(stagedOn))

	if got := importNow(t, cfg); got.Summaries != 1 {
		t.Errorf("Import() = %+v, want 1 summary copied in", got)
	}
	if got := stateOf(t, ledger.SummaryFile(ledger.Dir(cfg.StateDir), date)); got.data != staged || got.modified != stamped(stagedOn).UnixNano() {
		t.Errorf("once imported, the day's summary is %+v, want the one staged, with its stamp, in place of the Mac's of no request", got)
	}
}

func TestOfTwoFoldersSummariesOfADayPastKeepingTheFirstsAloneIsCopiedIn(t *testing.T) {
	cfg := importConfig(t)
	date := dateOf(60)
	var summaries []string
	for n, numbers := range [][]int{{1}, {1, 2}} {
		staged := folder(cfg, n+1)
		lines := stageLines(t, staged, requestLines, date, requestLines.linesOf(date, numbers...)...)
		summaries = append(summaries, summaryOf(date, len(numbers), len(lines)))
		put(t, ledger.SummaryFile(ledger.Dir(staged), date), []byte(summaries[n]), stamped(stagedOn))
	}

	if got := importNow(t, cfg); got.Summaries != 1 {
		t.Errorf("Import() = %+v, want 1 summary copied in", got)
	}
	// The first counts its line once it's copied in. Two Macs' summaries can't
	// be merged, so the second is left out.
	if got := stateOf(t, ledger.SummaryFile(ledger.Dir(cfg.StateDir), date)).data; got != summaries[0] {
		t.Errorf("once imported, the day's summary is\n%s\nwant the first folder's\n%s", got, summaries[0])
	}
}

func TestASummaryOfADayTheMacHoldsLinesOfButNoSummaryYetIsntCopiedIn(t *testing.T) {
	cfg := importConfig(t)
	// Yesterday ended too lately for a round to summarise it.
	y, m, d := now.Local().Date()
	cfg.Now = func() time.Time { return time.Date(y, m, d, 0, 30, 0, 0, time.Local) }
	date := dateOf(1)
	put(t, requestLines.files(cfg.StateDir).CompressedPath(date), gzipOf(t, requestLines.linesOf(date, 1)...), now)
	lines := stageLines(t, folder(cfg, 1), requestLines, date, requestLines.linesOf(date, 1, 2)...)
	put(t, ledger.SummaryFile(ledger.Dir(folder(cfg, 1)), date), []byte(summaryOf(date, 2, len(lines))), stamped(stagedOn))

	if got, want := importNow(t, cfg), (router.Imported{Folders: 1, Days: router.ImportedDays{Merged: 1}, Lines: 1}); !reflect.DeepEqual(got, want) {
		t.Errorf("Import() = %+v, want %+v, no summary copied in", got, want)
	}
	if _, err := os.Stat(ledger.SummaryFile(ledger.Dir(cfg.StateDir), date)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("once imported, the Mac's summary of the day: %v, want none until its round makes one of its lines: it held lines of the day", err)
	}
}

func TestADayTheMacHeldLinesOfIsSummarisedAgainFromThemAll(t *testing.T) {
	cfg := importConfig(t)
	date := dateOf(10)
	put(t, requestLines.files(cfg.StateDir).CompressedPath(date), gzipOf(t, requestLines.linesOf(date, 1)...), now)
	lines := stageLines(t, folder(cfg, 1), requestLines, date, requestLines.linesOf(date, 1, 2)...)
	// It names no account, which tells it from a summary made from the lines.
	put(t, ledger.SummaryFile(ledger.Dir(folder(cfg, 1)), date), []byte(summaryOf(date, 2, len(lines))), stamped(stagedOn))
	summary := ledger.SummaryFile(ledger.Dir(cfg.StateDir), date)

	runRouter(t, cfg)
	waitUntil(t, "the router summarises the day it holds", func() bool {
		_, err := os.Stat(summary)
		return err == nil
	})
	imported, err := router.NewClient(router.SocketPath(cfg.StateDir)).Import(t.Context())
	if want := (router.Imported{Folders: 1, Days: router.ImportedDays{Merged: 1}, Lines: 1}); err != nil || !reflect.DeepEqual(imported, want) {
		t.Fatalf("Import() = %+v, %v, want %+v", imported, err, want)
	}
	data := stateOf(t, summary).data
	var got ledger.Summary
	if err := json.Unmarshal([]byte(data), &got); err != nil || got.Lines != 2 || len(got.Accounts) != 1 || got.Accounts[0].Account != "work" {
		t.Errorf("once imported, the day's summary is\n%s\nwant the Mac's own, made again by the round from both lines, of work's requests, not the one staged", data)
	}
}

func TestAStagedSummaryThatDoesntReadAsItsDaysIsLeftOut(t *testing.T) {
	date := dateOf(60)
	tests := []struct {
		name, summary string
	}{
		{name: "cut short, as it synced", summary: summaryOf(date, 1, 0)[:20]},
		{name: "of another day", summary: summaryOf(dateOf(61), 1, 0)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := importConfig(t)
			put(t, ledger.SummaryFile(ledger.Dir(folder(cfg, 1)), date), []byte(tt.summary), stamped(stagedOn))
			markOwn(t, folder(cfg, 1))

			if got := importNow(t, cfg); got.Summaries != 0 {
				t.Errorf("Import() = %+v, want no summary copied in", got)
			}
			if _, err := os.Stat(ledger.SummaryFile(ledger.Dir(cfg.StateDir), date)); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("once imported, the Mac's summary of the day: %v, want none: one that isn't the day's would stand in the way of the whole one imported later", err)
			}
		})
	}
}

func TestTheDaysImportedAreSummarisedBeforeTheImportIsAnswered(t *testing.T) {
	cfg := importConfig(t)
	date := dateOf(10)
	stageLines(t, folder(cfg, 1), requestLines, date, requestLines.linesOf(date, 1, 2, 3)...)

	importNow(t, cfg)
	data, err := os.ReadFile(ledger.SummaryFile(ledger.Dir(cfg.StateDir), date))
	var got ledger.Summary
	if err == nil {
		err = json.Unmarshal(data, &got)
	}
	if err != nil || got.Lines != 3 {
		t.Errorf("once imported, the day's summary is %s, %v, want one of its 3 lines, made by the round the import makes", data, err)
	}
}

func TestAFailedImportRemovesWhatWasStagedAndKeepsWhatItTookInBefore(t *testing.T) {
	cfg := importConfig(t)
	taken, unread := dateOf(9), dateOf(10)
	// With its record, the folder isn't first read for the accounts it names,
	// which the unread day would fail.
	putRecord(t, folder(cfg, 1), identity.Entry{ID: "work", Organization: "test-org-work", Added: stagedOn})
	stageLines(t, folder(cfg, 1), readingLines, taken, readingLines.linesOf(taken, 1)...)
	stageLines(t, folder(cfg, 1), requestLines, unread, requestLines.linesOf(unread, 1, 2)...)
	if err := os.Chmod(requestLines.files(folder(cfg, 1)).CompressedPath(unread), 0); err != nil {
		t.Fatal(err)
	}

	runRouter(t, cfg)
	_, err := router.NewClient(router.SocketPath(cfg.StateDir)).Import(t.Context())
	if err == nil || errors.Is(err, router.ErrNoImport) || !strings.Contains(err.Error(), unread) {
		t.Errorf("Import() error = %v, want why the day couldn't be taken in", err)
	}
	checkUnstaged(t, cfg)
	if got, want := held(t, readingLines.files(cfg.StateDir), taken), readingLines.linesOf(taken, 1); !slices.Equal(got, want) {
		t.Errorf("once the import failed, the readings history holds %q of the day taken in before, want %q", got, want)
	}
}

func TestADayWhoseOwnCompressedFileIsDamagedIsPassedOverAndTheFolderTakenIn(t *testing.T) {
	log := logstest.Capture(t)
	cfg := importConfig(t)
	damaged, other := dateOf(10), dateOf(9)
	// No member can be added after readings that are cut short.
	whole := gzipOf(t, readingLines.linesOf(damaged, 1)...)
	ownFile := readingLines.files(cfg.StateDir).CompressedPath(damaged)
	put(t, ownFile, whole[:len(whole)-4], now)
	was := stateOf(t, ownFile)
	stageLines(t, folder(cfg, 1), readingLines, damaged, readingLines.linesOf(damaged, 1, 2)...)
	stageLines(t, folder(cfg, 1), eventLines, other, eventLines.linesOf(other, 1)...)
	stageLines(t, folder(cfg, 1), requestLines, other, requestLines.linesOf(other, 1)...)

	if got, want := importNow(t, cfg), (router.Imported{Folders: 1, Days: router.ImportedDays{Added: 1}}); !reflect.DeepEqual(got, want) {
		t.Errorf("Import() = %+v, want %+v: the day damaged counted nowhere, the folder's other day added", got, want)
	}
	if got := stateOf(t, ownFile); got != was {
		t.Errorf("once imported, the Mac's damaged file of the day is %+v, want it as it was, %+v", got, was)
	}
	for _, kind := range []lineKind{eventLines, requestLines} {
		if got, want := held(t, kind.files(cfg.StateDir), other), kind.linesOf(other, 1); !slices.Equal(got, want) {
			t.Errorf("once imported, the %s holds %q of the other day, want %q", kind.name, got, want)
		}
	}
	if !log.Has("level=WARN", `msg="can't import into a day of the readings history whose own compressed file doesn't read; it's passed over"`, "day="+damaged) {
		t.Errorf("log reads\n%s\nwant the day passed over warned of, by its date", log)
	}
	checkUnstaged(t, cfg)
}

func TestAnImportWithNothingStagedIsRefused(t *testing.T) {
	tests := []struct {
		name  string
		stage map[string]string
	}{
		{name: "no import directory"},
		{name: "an import directory of nothing staged as a folder", stage: map[string]string{"1": "a file", "01/export.json": "{}", "a/export.json": "{}"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := importConfig(t)
			for name, data := range tt.stage {
				put(t, filepath.Join(router.ImportDir(cfg.StateDir), name), []byte(data), stagedOn)
			}
			runRouter(t, cfg)

			_, err := router.NewClient(router.SocketPath(cfg.StateDir)).Import(t.Context())
			if err == nil || !strings.Contains(err.Error(), "there's nothing staged to import") {
				t.Errorf("Import() error = %v, want it saying there's nothing staged", err)
			}
			checkUnstaged(t, cfg)
		})
	}
}

func TestAnImportAskedOfARouterNotKeepingItsHistoryIsRefused(t *testing.T) {
	rec := httptest.NewRecorder()

	newRouter(t, "http://127.0.0.1:1").Control().ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/import", nil))
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "isn't keeping its history yet") {
		t.Errorf("POST /import of a router not running answered %d %s, want 503, saying it isn't keeping its history yet", rec.Code, rec.Body)
	}
}

func TestImportingTheSameFolderAgainAddsNothing(t *testing.T) {
	cfg := importConfig(t)
	whole, appended, pastKeep := dateOf(10), dateOf(1), dateOf(60)
	stage := func() {
		for _, kind := range lineKinds {
			for _, date := range []string{whole, appended, pastKeep} {
				stageLines(t, folder(cfg, 1), kind, date, kind.linesOf(date, 1, 2)...)
			}
		}
		put(t, ledger.SummaryFile(ledger.Dir(folder(cfg, 1)), pastKeep), []byte(summaryOf(pastKeep, 2, 0)), stamped(stagedOn))
	}
	// Only the days staged, as the router's own of today may change meanwhile.
	daysStaged := func() map[string]fileState {
		files := filesUnder(t, ledger.Dir(cfg.StateDir))
		maps.Copy(files, filesUnder(t, readings.Dir(cfg.StateDir)))
		maps.DeleteFunc(files, func(path string, _ fileState) bool {
			return !strings.Contains(path, whole) && !strings.Contains(path, appended) && !strings.Contains(path, pastKeep)
		})
		return files
	}
	stage()
	runRouter(t, cfg)
	client := router.NewClient(router.SocketPath(cfg.StateDir))
	first, err := client.Import(t.Context())
	if want := (router.Imported{Folders: 1, Days: router.ImportedDays{Added: 2, PastKeep: 1}, Summaries: 1}); err != nil || !reflect.DeepEqual(first, want) {
		t.Fatalf("Import() = %+v, %v, want %+v", first, err, want)
	}
	before := daysStaged()

	stage()
	second, err := client.Import(t.Context())
	if want := (router.Imported{Folders: 1, Days: router.ImportedDays{PastKeep: 1}}); err != nil || !reflect.DeepEqual(second, want) {
		t.Errorf("Import() again = %+v, %v, want %+v: nothing new, but the day past keeping left out again", second, err, want)
	}
	if after := daysStaged(); !maps.Equal(after, before) {
		t.Errorf("once imported again, the days' files are\n%v\nwant them as the first import left them\n%v", after, before)
	}
}

func TestImportingSummariesOfNoRequestAgainCopiesNoneAgain(t *testing.T) {
	cfg := importConfig(t)
	// The other Mac only probed on these days, one kept and one past keeping.
	kept, pastKeep := dateOf(10), dateOf(60)
	stage := func() {
		for _, date := range []string{kept, pastKeep} {
			stageLines(t, folder(cfg, 1), readingLines, date, readingLines.linesOf(date, 1)...)
			put(t, ledger.SummaryFile(ledger.Dir(folder(cfg, 1)), date), []byte(summaryOf(date, 0, 0)), stamped(stagedOn))
		}
	}
	stage()
	runRouter(t, cfg)
	client := router.NewClient(router.SocketPath(cfg.StateDir))
	if first, err := client.Import(t.Context()); err != nil || first.Summaries != 2 {
		t.Fatalf("Import() = %+v, %v, want the 2 summaries copied in", first, err)
	}
	summaries := make(map[string]fileState)
	for _, date := range []string{kept, pastKeep} {
		path := ledger.SummaryFile(ledger.Dir(cfg.StateDir), date)
		summaries[path] = stateOf(t, path)
	}

	stage()
	second, err := client.Import(t.Context())
	if want := (router.Imported{Folders: 1, Days: router.ImportedDays{PastKeep: 1}}); err != nil || !reflect.DeepEqual(second, want) {
		t.Errorf("Import() again = %+v, %v, want %+v: no summary of no request copied over another", second, err, want)
	}
	for path, was := range summaries {
		if got := stateOf(t, path); got != was {
			t.Errorf("once imported again, %s is %+v, want it as the first import left it, %+v", path, got, was)
		}
	}
}

// member is one of the line's members as it's written.
func pooledAfter(line, member, pool string) string {
	return strings.Replace(line, member, member+`,"pool":"`+pool+`"`, 1)
}

func workSummaryOf(version int, date, pool string) string {
	in := ""
	if pool != "" {
		in = `"pool":"` + pool + `",`
	}
	return fmt.Sprintf(`{"version":%d,"day":%q,"lines":2,"accounts":[{"account":"work",%s"models":[{"model":%q,"upstream":2,"sessions":1}],"sessions":1}]}`+"\n",
		version, date, in, opus)
}

// The first import gives the day to this Mac's first pool, so the other Mac's
// first pool must count none of it.
func TestAnotherMacsFolderTakenInAgainAfterItsMoveToPoolsCountsEachDayOnce(t *testing.T) {
	const firstHere, firstThere = "q7mt", "b2n8"
	cfg := importConfig(t)
	if err := identity.NewFile(cfg.StateDir).Update(func(r *identity.Record) error {
		r.Pools = []identity.PoolEntry{{ID: firstHere, Added: stagedOn, First: true}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	kept, pastKeep := dateOf(10), dateOf(60)
	requests, pin := requestLines.linesOf(kept, 1, 2), eventLines.linesOf(kept, 1)
	runRouter(t, cfg)
	client := router.NewClient(router.SocketPath(cfg.StateDir))

	beforePools := fmt.Sprintf(`{"version":2,"install":%q,"exported_at":"2026-09-20T09:30:00Z","ids":true}`+"\n", otherInstall)
	put(t, filepath.Join(folder(cfg, 1), "export.json"), []byte(beforePools), stagedOn)
	stageLines(t, folder(cfg, 1), requestLines, kept, requests...)
	stageLines(t, folder(cfg, 1), eventLines, kept, pin...)
	stageLines(t, folder(cfg, 1), requestLines, pastKeep, requestLines.linesOf(pastKeep, 1, 2)...)
	put(t, ledger.SummaryFile(ledger.Dir(folder(cfg, 1)), pastKeep), []byte(workSummaryOf(6, pastKeep, "")), stamped(stagedOn))
	if first, err := client.Import(t.Context()); err != nil || first.Summaries != 1 {
		t.Fatalf("Import() of the folder before pools = %+v, %v, want the summary of the day past keeping copied in", first, err)
	}

	stageManifest(t, folder(cfg, 1), export.Manifest{Install: otherInstall, IDs: true})
	moved := make([]string, len(requests))
	for i, line := range requests {
		moved[i] = pooledAfter(line, `"model":"`+opus+`"`, firstThere)
	}
	stageLines(t, folder(cfg, 1), requestLines, kept, moved...)
	stageLines(t, folder(cfg, 1), eventLines, kept, pooledAfter(pin[0], `"account":"work"`, firstThere))
	put(t, ledger.SummaryFile(ledger.Dir(folder(cfg, 1)), pastKeep), []byte(workSummaryOf(7, pastKeep, firstThere)), stamped(stagedOn))
	second, err := client.Import(t.Context())
	if err != nil || second.Lines != 0 || second.Summaries != 0 {
		t.Errorf("Import() again, after the other Mac's move = %+v, %v, want no line nor summary taken in: each the same as one held, but for its pool", second, err)
	}

	if got := held(t, requestLines.files(cfg.StateDir), kept); len(got) != 2 {
		t.Errorf("once imported again, the request ledger of %s holds\n%s\nwant its two requests once", kept, strings.Join(got, "\n"))
	}
	if got := held(t, eventLines.files(cfg.StateDir), kept); len(got) != 1 {
		t.Errorf("once imported again, the router's events of %s hold\n%s\nwant its pin once", kept, strings.Join(got, "\n"))
	}
	for _, date := range []string{kept, pastKeep} {
		var summary ledger.Summary
		if err := json.Unmarshal([]byte(stateOf(t, ledger.SummaryFile(ledger.Dir(cfg.StateDir), date)).data), &summary); err != nil {
			t.Fatal(err)
		}
		upstream := func(s ledger.Summary) int {
			for _, a := range s.Accounts {
				if a.Account == "work" && len(a.Models) > 0 {
					return a.Models[0].Upstream
				}
			}
			return 0
		}
		whole, here, there := upstream(summary), upstream(summary.InPool(firstHere, firstHere)), upstream(summary.InPool(firstThere, firstHere))
		if whole != 2 || here != 2 || there != 0 {
			t.Errorf("once imported again, work's requests upstream on %s are %d in all, %d in this Mac's first pool, %d in the other's; want 2, 2, 0",
				date, whole, here, there)
		}
	}
}

func takingOver(t *testing.T, firstHere, firstThere, client string) (router.Config, string) {
	t.Helper()
	cfg := importConfig(t)
	cfg.Accounts, cfg.Pools = config.Accounts{{ID: "work", Label: "Work", Pool: firstHere}}, config.Pools{{ID: firstHere, Label: "Default"}}
	if err := identity.NewFile(cfg.StateDir).Update(func(r *identity.Record) error {
		r.Pools = []identity.PoolEntry{{ID: firstHere, Added: stagedOn, First: true, Here: true}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return cfg, theirFolder(t, cfg, firstThere, client)
}

// Its config and record have work in firstThere, its first pool, and x9x9,
// which this router doesn't configure, in client.
func theirFolder(t *testing.T, cfg router.Config, firstThere, client string) string {
	t.Helper()
	staged := folder(cfg, 1)
	stageManifest(t, staged, export.Manifest{Install: otherInstall, IDs: true, Accounts: true, Config: true})
	data, err := identity.Record{
		Accounts: []identity.Entry{{ID: "work", Organization: "test-org-work", Added: stagedOn, Configured: true}, {ID: "x9x9", Organization: "test-org-client", Added: stagedOn, Configured: true}},
		Pools:    []identity.PoolEntry{{ID: firstThere, Label: "Default", Added: stagedOn, First: true, Configured: true}, {ID: client, Label: "Client", Added: stagedOn, Configured: true}},
	}.Encode()
	if err != nil {
		t.Fatal(err)
	}
	put(t, identity.NewFile(staged).Path(), data, stagedOn)
	theirConfig := "[[account]]\nid = \"work\"\npool = \"" + firstThere + "\"\n\n[[account]]\nid = \"x9x9\"\npool = \"" + client + "\"\n"
	put(t, export.ConfigFile(staged), []byte(theirConfig), stagedOn)
	return staged
}

// The pool here is found by its accounts, whatever id each Mac gave its pool.
// client is kept apart, as this Mac configures none of its accounts.
func TestAnotherMacsFolderHoldingItsConfigIsTakenInAsThePoolHereHoldingItsAccounts(t *testing.T) {
	const firstHere, firstThere, client = "q7mt", "b2n8", "c1nt"
	cfg, staged := takingOver(t, firstHere, firstThere, client)
	date := dateOf(10)
	lines := requestLines.linesOf(date, 1, 2)
	model := `"model":"` + opus + `"`
	stageLines(t, staged, requestLines, date, pooledAfter(lines[0], model, firstThere), pooledAfter(lines[1], model, client))

	want := router.Imported{Folders: 1, Days: router.ImportedDays{Added: 1}, Apart: []router.ApartPool{{Install: otherInstall, Pool: client, Label: "Client", Why: identity.ApartNoneHere}}}
	if got := importNow(t, cfg); !reflect.DeepEqual(got, want) {
		t.Errorf("Import() = %+v, want %+v", got, want)
	}
	wantHeld(t, cfg, date, []string{pooledAfter(lines[0], model, firstHere), pooledAfter(lines[1], model, client)})
	if _, held := readRecord(t, cfg.StateDir).PoolByID(firstThere); held {
		t.Errorf("once imported, the record holds the other Mac's first pool, want it taken in as %s alone", firstHere)
	}
}

func TestAnotherMacsDayOfNoWorkIsTakenInNamingThePoolsTheImportGivesIt(t *testing.T) {
	const firstHere, firstThere, client = "q7mt", "b2n8", "c1nt"
	cfg, staged := takingOver(t, firstHere, firstThere, client)
	date := dateOf(10)
	idle := `{"version":7,"day":%q,"lines":0,"accounts":[{"account":"work","pool":%q,"sessions":0,"moved_on":0,"moved_off":0,"highest":{"5h":1}},` +
		`{"account":"x9x9","pool":%q,"sessions":0,"moved_on":0,"moved_off":0,"highest":{"5h":1}}]}` + "\n"
	put(t, ledger.SummaryFile(ledger.Dir(staged), date), fmt.Appendf(nil, idle, date, firstThere, client), stamped(stagedOn))

	if got := importNow(t, cfg); got.Summaries != 1 {
		t.Fatalf("Import() = %+v, want the summary copied in", got)
	}
	var summary ledger.Summary
	if err := json.Unmarshal([]byte(stateOf(t, ledger.SummaryFile(ledger.Dir(cfg.StateDir), date)).data), &summary); err != nil {
		t.Fatal(err)
	}
	pools := make(map[string]string)
	for _, a := range summary.Accounts {
		pools[a.Account] = a.IdlePool()
	}
	if want := map[string]string{"work": firstHere, "x9x9": client}; !maps.Equal(pools, want) {
		t.Errorf("once imported, the day's accounts' days of no work name the pools %v, want %v", pools, want)
	}
}

const (
	idleHere, idleThere, idleClient, idleLeft = "q7mt", "b2n8", "c1nt", "l3ft"
)

// The pools are by account id, "" for a day that names none.
func idleDays(pools map[string]string) []string {
	var days []string
	for _, account := range slices.Sorted(maps.Keys(pools)) {
		pool := ""
		if pools[account] != "" {
			pool = fmt.Sprintf(`"pool":%q,`, pools[account])
		}
		days = append(days, fmt.Sprintf(`{"account":%q,%s"sessions":0,"moved_on":0,"moved_off":0,"highest":{"5h":0.1}}`, account, pool))
	}
	return days
}

// "" for pool names none.
func daySummary(date string, lines int, pool string, idle ...string) string {
	accounts := idle
	if lines > 0 {
		accounts = append(accounts, fmt.Sprintf(`{"account":"work","pool":%q,"models":[{"model":%q,"upstream":%d,"sessions":1}],"sessions":1}`, pool, opus, lines))
	}
	return fmt.Sprintf(`{"version":7,"day":%q,"lines":%d,"accounts":[%s]}`+"\n", date, lines, strings.Join(accounts, ","))
}

func readingOf(account, date string) string {
	return strings.Replace(readingLine(1, date), `"account":"work"`, `"account":"`+account+`"`, 1)
}

func idlePools(t *testing.T, cfg router.Config, date string) (map[string]string, int) {
	t.Helper()
	var summary ledger.Summary
	if err := json.Unmarshal([]byte(stateOf(t, ledger.SummaryFile(ledger.Dir(cfg.StateDir), date)).data), &summary); err != nil {
		t.Fatal(err)
	}
	pools, upstream := make(map[string]string), 0
	for _, a := range summary.Accounts {
		if pool := a.IdlePool(); pool != "" {
			pools[a.Account] = pool
		}
		for _, m := range a.Models {
			upstream += m.Upstream
		}
	}
	return pools, upstream
}

// side keeps the pool it was in when this Mac first summarised the day, though
// it has moved since and the other Mac's summary names another. Only the other
// Mac had x9x9, so it takes the pool that Mac's summary named, as the import
// renames it.
func TestADayMergedByAnImportKeepsThePoolsItsDaysOfNoWorkNamed(t *testing.T) {
	tests := []struct {
		name        string
		there, want string
	}{
		{name: "x9x9's pool kept apart", there: idleClient, want: idleClient},
		{name: "x9x9's pool the other Mac's first, this Mac's first", there: idleThere, want: idleHere},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, staged := takingOver(t, idleHere, idleThere, idleClient)
			cfg.Accounts = append(cfg.Accounts, config.Account{ID: "side", Label: "Side", Pool: idleHere})
			date := dateOf(10)
			model := `"model":"` + opus + `"`
			put(t, requestLines.files(cfg.StateDir).CompressedPath(date), gzipOf(t, pooledAfter(requestLine(1, date), model, idleHere)), now)
			put(t, readingLines.files(cfg.StateDir).CompressedPath(date), gzipOf(t, readingOf("side", date)), now)
			put(t, ledger.SummaryFile(ledger.Dir(cfg.StateDir), date), []byte(daySummary(date, 1, idleHere, idleDays(map[string]string{"side": idleLeft})...)), now)
			stageLines(t, staged, requestLines, date, pooledAfter(requestLine(2, date), model, idleThere))
			stageLines(t, staged, readingLines, date, readingOf("x9x9", date))
			put(t, ledger.SummaryFile(ledger.Dir(staged), date), []byte(daySummary(date, 1, idleThere, idleDays(map[string]string{"side": idleClient, "x9x9": tt.there})...)), stamped(stagedOn))

			if got := importNow(t, cfg); got.Days.Merged != 1 {
				t.Fatalf("Import() = %+v, want the day merged", got)
			}
			want := map[string]string{"side": idleLeft, "x9x9": tt.want}
			if pools, upstream := idlePools(t, cfg, date); upstream != 2 || !maps.Equal(pools, want) {
				t.Fatalf("once imported, the day's days of no work name the pools %v, of %d requests; want %v, summarised again of both Macs' 2", pools, upstream, want)
			}

			// It comes from a later import, to the router still running.
			later := theirFolder(t, cfg, idleThere, idleClient)
			stageLines(t, later, requestLines, date, pooledAfter(requestLine(3, date), model, idleThere))
			put(t, ledger.SummaryFile(ledger.Dir(later), date), []byte(daySummary(date, 1, idleThere)), stamped(stagedOn))
			if _, err := router.NewClient(router.SocketPath(cfg.StateDir)).Import(t.Context()); err != nil {
				t.Fatalf("Import() again = %v", err)
			}
			if pools, upstream := idlePools(t, cfg, date); upstream != 3 || !maps.Equal(pools, want) {
				t.Errorf("a line later, the day's days of no work name the pools %v, of %d requests; want %v still, of 3", pools, upstream, want)
			}
		})
	}
}

// With no lines staged, the day isn't summarised again. Its summary takes
// x9x9's day whole, as only the other Mac had it, and only the pool of side's,
// as this Mac's names none.
func TestADaySummaryStagedAloneCarriesTheOtherMacsDaysOfNoWork(t *testing.T) {
	tests := []struct {
		name string
		held map[string]string
	}{
		{name: "an account this Mac's summary holds no day of", held: map[string]string{}},
		{name: "a day of no work this Mac's summary names no pool for", held: map[string]string{"side": ""}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, staged := takingOver(t, idleHere, idleThere, idleClient)
			cfg.Accounts = append(cfg.Accounts, config.Account{ID: "side", Label: "Side", Pool: idleHere})
			date := dateOf(10)
			put(t, requestLines.files(cfg.StateDir).CompressedPath(date), gzipOf(t, pooledAfter(requestLine(1, date), `"model":"`+opus+`"`, idleHere)), now)
			put(t, ledger.SummaryFile(ledger.Dir(cfg.StateDir), date), []byte(daySummary(date, 1, idleHere, idleDays(tt.held)...)), now)
			put(t, ledger.SummaryFile(ledger.Dir(staged), date), []byte(daySummary(date, 0, "", idleDays(map[string]string{"side": idleClient, "x9x9": idleClient})...)), stamped(stagedOn))

			importNow(t, cfg)
			want := map[string]string{"side": idleClient, "x9x9": idleClient}
			if pools, upstream := idlePools(t, cfg, date); upstream != 1 || !maps.Equal(pools, want) {
				t.Errorf("once imported, the day's days of no work name the pools %v, of %d requests; want %v, of this Mac's 1", pools, upstream, want)
			}
		})
	}
}

// This Mac's summary is one of readings alone, so the staged one is copied over
// it. side's day is then kept whole if the copy has none of side, and only its
// pool if the copy's names none.
func TestASummaryCopiedInKeepsThisMacsDaysOfNoWork(t *testing.T) {
	tests := []struct {
		name   string
		theirs map[string]string
	}{
		{name: "an account the copy holds no day of", theirs: map[string]string{}},
		{name: "a day of no work the copy names no pool for", theirs: map[string]string{"side": ""}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, staged := takingOver(t, idleHere, idleThere, idleClient)
			cfg.Accounts = append(cfg.Accounts, config.Account{ID: "side", Label: "Side", Pool: idleHere})
			date := dateOf(10)
			put(t, ledger.SummaryFile(ledger.Dir(cfg.StateDir), date), []byte(daySummary(date, 0, "", idleDays(map[string]string{"side": idleLeft})...)), now)
			lines := stageLines(t, staged, requestLines, date, pooledAfter(requestLine(1, date), `"model":"`+opus+`"`, idleThere))
			copied := strings.Replace(daySummary(date, 1, idleThere, idleDays(tt.theirs)...), `"lines":1,`, fmt.Sprintf(`"lines":1,"bytes":{"plain":0,"compressed":%d},`, len(lines)), 1)
			put(t, ledger.SummaryFile(ledger.Dir(staged), date), []byte(copied), stamped(stagedOn))

			if got := importNow(t, cfg); got.Summaries != 1 {
				t.Fatalf("Import() = %+v, want the summary staged copied in", got)
			}
			want := map[string]string{"side": idleLeft}
			if pools, upstream := idlePools(t, cfg, date); upstream != 1 || !maps.Equal(pools, want) {
				t.Errorf("once imported, the day's days of no work name the pools %v, of %d requests; want %v, of the copy's 1", pools, upstream, want)
			}
		})
	}
}

func TestAnImportBesideRoutedRequestsLosesNoLine(t *testing.T) {
	up := newUpstream(t, answerWith(http.StatusOK, session, week))
	cfg := importConfig(t)
	cfg.Upstream = up.URL
	today := dateOf(0)
	staged := requestLines.linesOf(today, numbers(50)...)
	stageLines(t, folder(cfg, 1), requestLines, today, staged...)
	// They keep the import running a while beside the requests.
	for days := 1; days <= 20; days++ {
		for _, kind := range lineKinds {
			stageLines(t, folder(cfg, 1), kind, dateOf(days), kind.linesOf(dateOf(days), 1)...)
		}
	}
	stop := runRouter(t, cfg)
	const requests = 40
	answers := make([]string, requests)
	var imported error
	var wg sync.WaitGroup
	wg.Go(func() { _, imported = router.NewClient(router.SocketPath(cfg.StateDir)).Import(t.Context()) })
	for i := range requests {
		wg.Go(func() { answers[i] = post("http://" + cfg.Listen + "/v1/messages") })
	}
	wg.Wait()
	if imported != nil {
		t.Fatalf("Import() error = %v", imported)
	}
	for i, answer := range answers {
		if !strings.HasPrefix(answer, "200 ") {
			t.Fatalf("request %d was answered %s, want 200", i, answer)
		}
	}
	if err := stop(); err != nil {
		t.Fatalf("Run() = %v", err)
	}

	routed := 0
	times := make(map[string]int)
	for _, line := range held(t, requestLines.files(cfg.StateDir), today) {
		if slices.Contains(staged, line) {
			times[line]++
		} else {
			routed++
		}
	}
	if routed != requests {
		t.Errorf("today's ledger holds %d lines of requests routed, want %d", routed, requests)
	}
	for _, line := range staged {
		if times[line] != 1 {
			t.Errorf("today's ledger holds %s %d times, want once", line, times[line])
		}
	}
}

func numbers(n int) []int {
	ns := make([]int, n)
	for i := range ns {
		ns[i] = i
	}
	return ns
}

func TestTheClientsImportCallsOfARouterFromBeforeImport(t *testing.T) {
	calls := []struct {
		name string
		call func(ctx context.Context, c *router.Client) error
	}{
		{name: "Import", call: func(ctx context.Context, c *router.Client) error {
			_, err := c.Import(ctx)
			return err
		}},
		{name: "ImportRunning", call: func(ctx context.Context, c *router.Client) error {
			_, err := c.ImportRunning(ctx)
			return err
		}},
	}
	for _, c := range calls {
		t.Run(c.name, func(t *testing.T) {
			path := filepath.Join(shortTempDir(t), "control.sock")
			mux := http.NewServeMux()
			mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, `{"ok": true}`) })
			serveOn(t, path, mux)

			if err := c.call(t.Context(), router.NewClient(path)); !errors.Is(err, router.ErrNoImport) {
				t.Errorf("%s() of a router from before POST /import: %v, want ErrNoImport", c.name, err)
			}
		})
	}
}
