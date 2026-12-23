package idmove_test

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/events"
	"github.com/leeovery/switchboard/internal/export"
	"github.com/leeovery/switchboard/internal/identity"
	"github.com/leeovery/switchboard/internal/idmove"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/logs"
)

const (
	thisInstall  = "0123456789abcdef"
	otherInstall = "fedcba9876543210"
)

const goneID = "h7c2"

func thisMac() identity.Record {
	return identity.Record{Accounts: []identity.Entry{
		{ID: workID, Organization: workOrganization, Added: now, Was: work},
		{ID: personalID, Organization: personalOrganization, Added: now, Was: personal},
		{ID: goneID, Label: gone, Added: now, Removed: now, Was: gone},
	}}
}

var here = idmove.Here{Install: func() (string, error) { return thisInstall, nil }}

var (
	thisBefore  = export.Manifest{Install: thisInstall}
	otherBefore = export.Manifest{Install: otherInstall}
	otherWithID = export.Manifest{Install: otherInstall, IDs: true, Accounts: true}
)

func newFolder(t *testing.T, m export.Manifest) fixture {
	t.Helper()
	f := newFixture(t)
	asFolder(t, f.state, m)
	return f
}

func asFolder(t *testing.T, state string, m export.Manifest) {
	t.Helper()
	kinds := []*dayfile.Files{readingsFiles(state), ledgerFiles(state), events.Files(ledger.Dir(state), logs.For("test"))}
	for _, files := range kinds {
		for _, date := range []string{yesterday, today} {
			plain := filepath.Join(files.Dir, files.Prefix+"-"+date+".jsonl")
			data, err := os.ReadFile(plain)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				t.Fatal(err)
			}
			putDay(t, files, date, true, strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")...)
			if err := os.Remove(plain); err != nil {
				t.Fatal(err)
			}
		}
	}
	m.Version, m.ExportedAt = cmp.Or(m.Version, export.Version), now
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(state, "export.json"), string(data)+"\n")
}

func ledgerFiles(state string) *dayfile.Files {
	return ledger.Files(ledger.Dir(state), logs.For("test"))
}

func (f fixture) joined(t *testing.T, record *identity.Record) {
	t.Helper()
	rename, err := idmove.JoinFolder(f.state, record, here)
	if err != nil {
		t.Fatalf("JoinFolder: %v", err)
	}
	if err := idmove.RenameFolder(t.Context(), f.state, rename); err != nil {
		t.Fatalf("RenameFolder: %v", err)
	}
}

func (f fixture) wantTallies(t *testing.T, before map[string]int, rename map[string]string) {
	t.Helper()
	want := make(map[string]int, len(before))
	for key, n := range before {
		kind, date, account := splitKey(key)
		want[kind+"|"+date+"|"+cmp.Or(rename[account], account)] += n
	}
	if got := f.tallies(t); !maps.Equal(got, want) {
		t.Errorf("the folder's days' totals by account are\n%v\nwant\n%v", got, want)
	}
}

func TestThisMacsFolderFromBeforeIDsIsRenamedByItsRecord(t *testing.T) {
	f := newFolder(t, thisBefore)
	before := f.tallies(t)
	record := thisMac()
	f.joined(t, &record)

	if !slices.Equal(record.Accounts, thisMac().Accounts) {
		t.Errorf("joined, the record is %+v, want it as it was", record.Accounts)
	}
	f.wantTallies(t, before, map[string]string{work: workID, personal: personalID, gone: goneID})
	moved := f.snapshotOf(t, "ledger", "history")
	f.joined(t, &record)
	if got := f.snapshotOf(t, "ledger", "history"); !maps.Equal(got, moved) {
		t.Errorf("joined again, the folder changed:\n%s", differences(moved, got))
	}
}

func TestAFolderExportedWithIDsWithoutARecordJoinsNothing(t *testing.T) {
	f := newFolder(t, export.Manifest{Install: otherInstall, IDs: true})
	before := f.snapshotOf(t, "ledger", "history")
	record := thisMac()
	f.joined(t, &record)

	if !slices.Equal(record.Accounts, thisMac().Accounts) {
		t.Errorf("joined, the record is %+v, want it as it was", record.Accounts)
	}
	if got := f.snapshotOf(t, "ledger", "history"); !maps.Equal(got, before) {
		t.Errorf("joined, the folder changed:\n%s", differences(before, got))
	}
}

func TestAFolderThatCantBeRenamedExactlyIsRefused(t *testing.T) {
	tests := []struct {
		name string
		m    export.Manifest
		want error
	}{
		{name: "another Mac's from before ids", m: otherBefore, want: idmove.ErrBeforeIDs},
		{name: "one whose record hasn't synced", m: otherWithID, want: idmove.ErrUnsynced},
		{name: "this Mac's whose record hasn't synced", m: export.Manifest{Install: thisInstall, IDs: true, Accounts: true}, want: idmove.ErrUnsynced},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFolder(t, tt.m)
			if err := idmove.Refusal(f.state, here); !errors.Is(err, tt.want) {
				t.Errorf("Refusal = %v, want %v", err, tt.want)
			}
			record := thisMac()
			_, err := idmove.JoinFolder(f.state, &record, here)
			if !errors.Is(err, tt.want) || !strings.Contains(err.Error(), "the folder mac-"+tt.m.Install+" can't be taken in") {
				t.Errorf("JoinFolder = %v, want %v, saying which folder", err, tt.want)
			}
			if !slices.Equal(record.Accounts, thisMac().Accounts) {
				t.Errorf("refused, the record is %+v, want it as it was", record.Accounts)
			}
		})
	}
}

func TestThisMacsInstallIsAskedForOnlyWhereAFolderNeedsIt(t *testing.T) {
	broken := idmove.Here{Install: func() (string, error) { return "", fs.ErrPermission }}
	f := newFolder(t, otherWithID)
	putRecord(t, f.state, []identity.Entry{
		{ID: workID, Organization: workOrganization, Added: now, Was: work},
		{ID: "p4m2", Organization: "test-org-home", Label: "family", Added: now, Configured: true},
	})
	record := identity.Record{Accounts: append(thisMac().Accounts, identity.Entry{ID: "p4m2", Organization: "test-org-home", Label: "home", Added: now})}
	if _, err := idmove.JoinFolder(f.state, &record, broken); err != nil {
		t.Errorf("JoinFolder of another Mac's folder with its record, this Mac's install not to be had = %v, want it joined", err)
	}
	if e, _ := record.ByID("p4m2"); e.Label != "home" {
		t.Errorf("joined, this Mac's install not to be had, home is labelled %q, want its label here, home", e.Label)
	}
	if _, err := idmove.JoinFolder(newFolder(t, thisBefore).state, &record, broken); !errors.Is(err, fs.ErrPermission) {
		t.Errorf("JoinFolder of this Mac's folder from before ids, its install not to be had = %v, want why", err)
	}
}

func TestAFolderIsMovedOntoThisMacsIDsByTheRecordItCarries(t *testing.T) {
	f := newFolder(t, otherWithID)
	before := f.tallies(t)
	putRecord(t, f.state, []identity.Entry{
		{ID: workID, Organization: workOrganization, Added: now, Was: work},
		{ID: "z9k4", Organization: personalOrganization, Added: now, Was: personal},
		{ID: "r7kq", Label: gone, Added: now, Removed: now, Was: gone},
	})
	record := thisMac()
	f.joined(t, &record)

	f.wantTallies(t, before, map[string]string{work: workID, personal: personalID, gone: "r7kq"})
	got := record.Accounts
	if len(got) != 4 || !slices.Equal(got[:3], thisMac().Accounts) {
		t.Fatalf("joined, the record is\n%+v\nwant this Mac's accounts as they were, and the one removed there", got)
	}
	if e := got[3]; e.ID != "r7kq" || e.Label != gone || !e.Removed.Equal(now) || e.Was != "" {
		t.Errorf("joined, the account removed there is %+v, want it under r7kq, labelled %s, removed, no id before", e, gone)
	}
}

func TestALabelIsTakenFromAnotherMacsFolderAlone(t *testing.T) {
	home := identity.Entry{ID: "p4m2", Organization: "test-org-home", Label: "home", Added: now}
	for _, tt := range []struct {
		name    string
		install string
		want    string
	}{
		{name: "another Mac's", install: otherInstall, want: "family"},
		{name: "this Mac's", install: thisInstall, want: "home"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFolder(t, export.Manifest{Install: tt.install, IDs: true, Accounts: true})
			putRecord(t, f.state, []identity.Entry{{ID: "p4m2", Organization: "test-org-home", Label: "family", Added: now, Configured: true}})
			record := identity.Record{Accounts: append(thisMac().Accounts, home)}
			f.joined(t, &record)
			if e, _ := record.ByID("p4m2"); e.Label != tt.want {
				t.Errorf("joined, home is labelled %q, want %q", e.Label, tt.want)
			}
		})
	}
}

func TestThisMacsOwnFolderIsJoinedByItsIDs(t *testing.T) {
	configured := idmove.Here{Install: here.Install, Accounts: config.Accounts{{ID: "k3f9"}}}
	for _, tt := range []struct {
		name    string
		install string
		same    bool
	}{
		{name: "this Mac's", install: thisInstall, same: true},
		{name: "another Mac's", install: otherInstall, same: false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFolder(t, export.Manifest{Install: tt.install, IDs: true, Accounts: true})
			putRecord(t, f.state, []identity.Entry{{ID: "k3f9", Organization: "test-org-other", Added: now}})
			want := append(thisMac().Accounts, identity.Entry{ID: "k3f9", Organization: "test-org-spare", Added: now})
			record := identity.Record{Accounts: slices.Clone(want)}
			rename, err := idmove.JoinFolder(f.state, &record, configured)
			if err != nil {
				t.Fatalf("JoinFolder: %v", err)
			}
			if got := rename.Of("k3f9") == "k3f9" && slices.Equal(record.Accounts, want); got != tt.same {
				t.Errorf("joined, k3f9 is renamed %s, the record %+v; want it the account here, the record as it was: %t", rename.Of("k3f9"), record.Accounts, tt.same)
			}
		})
	}
}

func TestAFolderWhoseRecordLinksToNothingIsUnsynced(t *testing.T) {
	f := newFolder(t, otherWithID)
	if err := os.Symlink(filepath.Join(t.TempDir(), "gone.json"), identity.NewFile(f.state).Path()); err != nil {
		t.Fatal(err)
	}
	if err := idmove.Refusal(f.state, here); !errors.Is(err, idmove.ErrUnsynced) {
		t.Errorf("Refusal = %v, want ErrUnsynced", err)
	}
	record := thisMac()
	if _, err := idmove.JoinFolder(f.state, &record, here); !errors.Is(err, idmove.ErrUnsynced) {
		t.Errorf("JoinFolder = %v, want ErrUnsynced", err)
	}
	if !slices.Equal(record.Accounts, thisMac().Accounts) {
		t.Errorf("refused, the record is %+v, want it as it was", record.Accounts)
	}
}

func TestAFolderWhoseRecordDoesntReadIsRefused(t *testing.T) {
	f := newFolder(t, otherWithID)
	writeFile(t, identity.NewFile(f.state).Path(), "not a record\n")
	if err := idmove.Refusal(f.state, here); !errors.Is(err, idmove.ErrStagedRecord) || !idmove.Refused(err) {
		t.Errorf("Refusal = %v, want ErrStagedRecord", err)
	}
	record := thisMac()
	if _, err := idmove.JoinFolder(f.state, &record, here); !errors.Is(err, idmove.ErrStagedRecord) || !strings.Contains(err.Error(), "the folder mac-"+otherInstall+" can't be taken in") {
		t.Errorf("JoinFolder = %v, want ErrStagedRecord, saying which folder", err)
	}
	if !slices.Equal(record.Accounts, thisMac().Accounts) {
		t.Errorf("refused, the record is %+v, want it as it was", record.Accounts)
	}
}

func TestADayNamingNoAccountRenamedIsLeftAsItIs(t *testing.T) {
	f := newFolder(t, thisBefore)
	date := "2026-11-01"
	putDay(t, readingsFiles(f.state), date, true, reading(date, workID, 0.1))
	path := readingsFiles(f.state).CompressedPath(date)
	was, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	record := thisMac()
	f.joined(t, &record)

	if got, err := os.Stat(path); err != nil || !got.ModTime().Equal(was.ModTime()) || got.Size() != was.Size() {
		t.Errorf("the day naming no account renamed was written anew (%v), want it left as it is", err)
	}
}

func gzipOf(t *testing.T, lines ...string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	for _, l := range lines {
		if _, err := w.Write([]byte(l + "\n")); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestADayCutShortIsRenamedUpToTheDamage(t *testing.T) {
	f := newFolder(t, thisBefore)
	date := "2026-11-01"
	kept := []string{line(date, "r1", work, "new", "", nil), line(date, "r2", personal, "new", "", nil)}
	after := gzipOf(t, line(date, "r3", work, "new", "", nil))
	path := ledgerFiles(f.state).CompressedPath(date)
	writeFile(t, path, string(append(gzipOf(t, kept...), after[:12]...)))
	record := thisMac()
	f.joined(t, &record)

	text := readFile(t, path)
	want := strings.Join([]string{
		strings.Replace(kept[0], `"account":"work"`, `"account":"`+workID+`"`, 1),
		strings.Replace(kept[1], `"account":"personal"`, `"account":"`+personalID+`"`, 1),
	}, "\n") + "\n"
	if text != want {
		t.Errorf("the day cut short reads\n%s\nwant its two lines before the damage alone, under the new ids\n%s", text, want)
	}
	if got := readFile(t, ledgerFiles(f.state).CompressedPath(yesterday)); strings.Contains(got, `"account":"work"`) {
		t.Errorf("the day after the one cut short reads\n%s\nwant it moved too", got)
	}
}

func TestADayThatReadsNoLineHasItsSummaryRenamedAlone(t *testing.T) {
	f := newFolder(t, thisBefore)
	date := "2026-11-01"
	path := ledgerFiles(f.state).CompressedPath(date)
	writeFile(t, path, "not gzip at all")
	summary := ledger.SummaryFile(ledger.Dir(f.state), date)
	writeFile(t, summary, `{"version":6,"day":"`+date+`","lines":1,"accounts":[{"account":"work"}]}`+"\n")
	record := thisMac()
	f.joined(t, &record)

	if got := readFile(t, path); got != "not gzip at all" {
		t.Errorf("the day that reads no line holds %q, want it as it was", got)
	}
	if got := readFile(t, summary); strings.Contains(got, `"account":"work"`) || !strings.Contains(got, `"account":"`+workID+`"`) {
		t.Errorf("the day's summary reads %s, want its account renamed", got)
	}
}

func putRecord(t *testing.T, dir string, accounts []identity.Entry) {
	t.Helper()
	data, err := identity.Record{Accounts: accounts}.Encode()
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, identity.NewFile(dir).Path(), string(data))
}
