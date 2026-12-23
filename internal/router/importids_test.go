package router_test

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/export"
	"github.com/leeovery/switchboard/internal/identity"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/logs/logstest"
	"github.com/leeovery/switchboard/internal/router"
)

// The id made for the account the tests' lines name as work.
const workID = "b6s7"

const otherInstall = "fedcba9876543210"

var movedWork = identity.Entry{ID: workID, Organization: "test-org-work", Added: stagedOn, Was: "work"}

func putRecord(t *testing.T, root string, accounts ...identity.Entry) {
	t.Helper()
	data, err := identity.Record{Accounts: accounts}.Encode()
	if err != nil {
		t.Fatal(err)
	}
	put(t, identity.NewFile(root).Path(), data, stagedOn)
}

// The router keeps its record in step with its config as it starts, so accounts
// its record is to hold live must be configured.
func configuring(cfg *router.Config, ids ...string) {
	cfg.Accounts = make([]config.Account, len(ids))
	for i, id := range ids {
		cfg.Accounts[i] = config.Account{ID: id, Label: id}
	}
}

func readRecord(t *testing.T, root string) identity.Record {
	t.Helper()
	record, err := identity.NewFile(root).Read()
	if err != nil {
		t.Fatal(err)
	}
	return record
}

func wantRecord(t *testing.T, root string, want ...identity.Entry) {
	t.Helper()
	got := readRecord(t, root).Accounts
	same := len(got) == len(want)
	for i := 0; same && i < len(got); i++ {
		g, w := got[i], want[i]
		same = g.ID == w.ID && g.Organization == w.Organization && g.Label == w.Label && g.Removed.Equal(w.Removed) && g.Was == w.Was
	}
	if !same {
		t.Errorf("the Mac's accounts record is\n%+v\nwant\n%+v", got, want)
	}
}

func named(lines []string, id string) []string {
	renamed := make([]string, len(lines))
	for i, line := range lines {
		renamed[i] = strings.ReplaceAll(line, `"account":"work"`, `"account":"`+id+`"`)
	}
	return renamed
}

func asMoved(lines []string) []string {
	return named(lines, workID)
}

func wantHeld(t *testing.T, cfg router.Config, date string, want []string) {
	t.Helper()
	if got := held(t, requestLines.files(cfg.StateDir), date); !slices.Equal(got, want) {
		t.Errorf("once imported, the request ledger of %s holds\n%s\nwant\n%s", date, strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// accounts is whether it's an export of this build, holding its record, else
// one from before switchboard made ids.
func stageOthers(t *testing.T, cfg router.Config, accounts bool) {
	t.Helper()
	stageManifest(t, folder(cfg, 1), export.Manifest{Install: otherInstall, IDs: accounts, Accounts: accounts})
}

// A line held under the new id is the same line as one staged under the old.
func TestThisMacsFolderExportedBeforeTheMoveIsTakenInUnderTheNewIDs(t *testing.T) {
	cfg := importConfig(t)
	putRecord(t, cfg.StateDir, movedWork)
	configuring(&cfg, workID)
	date, pastKeep := dateOf(10), dateOf(60)
	for _, kind := range lineKinds {
		put(t, kind.files(cfg.StateDir).CompressedPath(date), gzipOf(t, asMoved(kind.linesOf(date, 1))...), now)
		stageLines(t, folder(cfg, 1), kind, date, kind.linesOf(date, 1, 2)...)
	}
	summary := `{"version":7,"day":"` + pastKeep + `","lines":1,"bytes":{"plain":0,"compressed":0},"accounts":[{"account":"work"}]}` + "\n"
	put(t, ledger.SummaryFile(ledger.Dir(folder(cfg, 1)), pastKeep), []byte(summary), stamped(stagedOn))

	want := router.Imported{Folders: 1, Days: router.ImportedDays{Merged: 1}, Lines: 3, Summaries: 1}
	if got := importNow(t, cfg); !reflect.DeepEqual(got, want) {
		t.Errorf("Import() = %+v, want %+v", got, want)
	}
	for _, kind := range lineKinds {
		if got, want := held(t, kind.files(cfg.StateDir), date), asMoved(kind.linesOf(date, 1, 2)); !slices.Equal(got, want) {
			t.Errorf("once imported, the %s of %s holds\n%s\nwant\n%s", kind.name, date, strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	}
	var copied ledger.Summary
	if err := json.Unmarshal([]byte(stateOf(t, ledger.SummaryFile(ledger.Dir(cfg.StateDir), pastKeep)).data), &copied); err != nil {
		t.Fatal(err)
	}
	if len(copied.Accounts) != 1 || copied.Accounts[0].Account != workID {
		t.Errorf("once imported, the summary of %s counts %+v, want the account under %s", pastKeep, copied.Accounts, workID)
	}
	wantRecord(t, cfg.StateDir, movedWork)
	checkUnstaged(t, cfg)
}

// It kept days from before the move under the old ids, and its record moves
// them. The account joins without its old id, which is only that Mac's name for
// it.
func TestAFolderExportedAfterTheMoveIsTakenInByTheRecordItCarries(t *testing.T) {
	cfg := importConfig(t)
	putRecord(t, cfg.StateDir)
	configuring(&cfg)
	before, after := dateOf(20), dateOf(10)
	stageOthers(t, cfg, true)
	putRecord(t, folder(cfg, 1), movedWork)
	stageLines(t, folder(cfg, 1), requestLines, before, requestLines.linesOf(before, 1)...)
	stageLines(t, folder(cfg, 1), requestLines, after, asMoved(requestLines.linesOf(after, 2))...)

	want := router.Imported{Folders: 1, Days: router.ImportedDays{Added: 2}}
	if got := importNow(t, cfg); !reflect.DeepEqual(got, want) {
		t.Errorf("Import() = %+v, want %+v", got, want)
	}
	wantHeld(t, cfg, before, asMoved(requestLines.linesOf(before, 1)))
	wantHeld(t, cfg, after, asMoved(requestLines.linesOf(after, 2)))
	wantRecord(t, cfg.StateDir, identity.Entry{ID: workID, Organization: "test-org-work"})
}

// Its ids are that Mac's own names, so only an export with its record can be
// told apart.
func TestAnotherMacsFolderFromBeforeTheMoveIsRefusedUntilExportedAgain(t *testing.T) {
	cfg := importConfig(t)
	putRecord(t, cfg.StateDir, movedWork)
	configuring(&cfg, workID)
	date := dateOf(10)
	lines := named(requestLines.linesOf(date, 1, 2), "team")
	runRouter(t, cfg)
	client := router.NewClient(router.SocketPath(cfg.StateDir))

	stageOthers(t, cfg, false)
	stageLines(t, folder(cfg, 1), requestLines, date, lines...)
	_, err := client.Import(t.Context())
	if err == nil || !strings.Contains(err.Error(), "nothing was imported, as the folder mac-"+otherInstall+" can't be taken in: another Mac exported it before switchboard made account ids") {
		t.Errorf("Import() of another Mac's folder from before the move = %v, want it refused, saying to export it again", err)
	}
	wantHeld(t, cfg, date, nil)
	wantRecord(t, cfg.StateDir, movedWork)

	stageOthers(t, cfg, true)
	putRecord(t, folder(cfg, 1), identity.Entry{ID: "r7kq", Label: "team", Added: stagedOn, Removed: stagedOn, Was: "team"})
	stageLines(t, folder(cfg, 1), requestLines, date, lines...)
	if _, err := client.Import(t.Context()); err != nil {
		t.Fatalf("Import() of the folder exported again: %v", err)
	}
	wantHeld(t, cfg, date, named(requestLines.linesOf(date, 1, 2), "r7kq"))
	wantRecord(t, cfg.StateDir, movedWork, identity.Entry{ID: "r7kq", Label: "team", Removed: stagedOn})
}

func TestThisMacsFolderBeforeAndAfterTheMoveCountsADayOnce(t *testing.T) {
	cfg := importConfig(t)
	team := identity.Entry{ID: "h7c2", Label: "team", Added: stagedOn, Removed: stagedOn, Was: "team"}
	putRecord(t, cfg.StateDir, movedWork, team)
	configuring(&cfg, workID)
	date := dateOf(10)
	worked, teamed := requestLines.linesOf(date, 1), requestLines.linesOf(date, 2)
	runRouter(t, cfg)
	client := router.NewClient(router.SocketPath(cfg.StateDir))

	stageLines(t, folder(cfg, 1), requestLines, date, slices.Concat(worked, named(teamed, "team"))...)
	if _, err := client.Import(t.Context()); err != nil {
		t.Fatalf("Import() of the folder from before the move: %v", err)
	}
	install, err := export.InstallID(cfg.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	stageManifest(t, folder(cfg, 1), export.Manifest{Install: install, Accounts: true})
	putRecord(t, folder(cfg, 1), movedWork, team)
	stageLines(t, folder(cfg, 1), requestLines, date, slices.Concat(asMoved(worked), named(teamed, "h7c2"))...)
	if _, err := client.Import(t.Context()); err != nil {
		t.Fatalf("Import() of the folder from after the move: %v", err)
	}
	wantHeld(t, cfg, date, slices.Concat(asMoved(worked), named(teamed, "h7c2")))
	wantRecord(t, cfg.StateDir, movedWork, team)
}

func TestAFolderWhoseRecordHasntSyncedIsRefusedUntilItHas(t *testing.T) {
	cfg := importConfig(t)
	putRecord(t, cfg.StateDir, movedWork)
	date := dateOf(10)
	runRouter(t, cfg)
	client := router.NewClient(router.SocketPath(cfg.StateDir))

	stageOthers(t, cfg, true)
	stageLines(t, folder(cfg, 1), requestLines, date, asMoved(requestLines.linesOf(date, 1))...)
	_, err := client.Import(t.Context())
	if err == nil || !strings.Contains(err.Error(), "nothing was imported, as the folder mac-"+otherInstall+" can't be taken in: its accounts record hasn't synced yet") {
		t.Errorf("Import() of a folder whose record hasn't synced = %v, want it refused, saying so", err)
	}
	wantHeld(t, cfg, date, nil)

	stageOthers(t, cfg, true)
	putRecord(t, folder(cfg, 1), movedWork)
	stageLines(t, folder(cfg, 1), requestLines, date, asMoved(requestLines.linesOf(date, 1))...)
	if _, err := client.Import(t.Context()); err != nil {
		t.Fatalf("Import() once the record synced: %v", err)
	}
	wantHeld(t, cfg, date, asMoved(requestLines.linesOf(date, 1)))
}

func TestAnInstallIDThatDoesntReadFailsNoImportThatDoesntNeedIt(t *testing.T) {
	cfg := importConfig(t)
	putRecord(t, cfg.StateDir, movedWork)
	put(t, filepath.Join(cfg.StateDir, "install-id"), []byte("not an id\n"), stagedOn)
	date := dateOf(10)
	stageOthers(t, cfg, true)
	putRecord(t, folder(cfg, 1), movedWork)
	stageLines(t, folder(cfg, 1), requestLines, date, asMoved(requestLines.linesOf(date, 1))...)

	importNow(t, cfg)
	wantHeld(t, cfg, date, asMoved(requestLines.linesOf(date, 1)))
}

// The config file has added an account since the router started, so it takes no
// label or organization from another Mac.
func TestAnImportJudgesTheAccountsConfiguredByTheConfigTheRecordFollows(t *testing.T) {
	cfg := importConfig(t)
	putRecord(t, cfg.StateDir, movedWork)
	configuring(&cfg, workID)
	path := filepath.Join(t.TempDir(), "config.toml")
	put(t, path, []byte("[[account]]\nid = \""+workID+"\"\n\n[[account]]\nid = \"h7c2\"\n"), now)
	cfg.ConfigFile = router.Watch(path)
	stageOthers(t, cfg, true)
	putRecord(t, folder(cfg, 1), identity.Entry{ID: "h7c2", Organization: "test-org-team", Label: "Team", Added: stagedOn, Configured: true})

	importNow(t, cfg)
	wantRecord(t, cfg.StateDir, movedWork, identity.Entry{ID: "h7c2"})
}

func TestAnAccountUnderAnotherIDThereIsTakenInUnderThisMacsByItsOrganization(t *testing.T) {
	cfg := importConfig(t)
	personal := identity.Entry{ID: "qgr2", Organization: "test-org-personal", Added: stagedOn, Was: "personal"}
	putRecord(t, cfg.StateDir, personal)
	configuring(&cfg, personal.ID)
	before, after := dateOf(20), dateOf(10)
	put(t, requestLines.files(cfg.StateDir).CompressedPath(after), gzipOf(t, named(requestLines.linesOf(after, 1), "qgr2")...), now)
	stageOthers(t, cfg, true)
	putRecord(t, folder(cfg, 1), identity.Entry{ID: "z9k4", Organization: "test-org-personal", Added: stagedOn, Was: "home"})
	stageLines(t, folder(cfg, 1), requestLines, before, named(requestLines.linesOf(before, 1), "home")...)
	stageLines(t, folder(cfg, 1), requestLines, after, named(requestLines.linesOf(after, 1, 2), "z9k4")...)

	importNow(t, cfg)
	wantHeld(t, cfg, before, named(requestLines.linesOf(before, 1), "qgr2"))
	wantHeld(t, cfg, after, named(requestLines.linesOf(after, 1, 2), "qgr2"))
	wantRecord(t, cfg.StateDir, personal)
}

// The lines before the damage are taken in, and none after it.
func TestADayStagedCutShortIsTakenInUnderTheNewIDsUpToTheDamage(t *testing.T) {
	log := logstest.Capture(t)
	cfg := importConfig(t)
	putRecord(t, cfg.StateDir, movedWork)
	date := dateOf(10)
	after := gzipOf(t, requestLines.linesOf(date, 3)...)
	staged := append(gzipOf(t, requestLines.linesOf(date, 1, 2)...), after[:12]...)
	put(t, requestLines.files(folder(cfg, 1)).CompressedPath(date), staged, stagedOn)
	markOwn(t, folder(cfg, 1))

	importNow(t, cfg)
	wantHeld(t, cfg, date, asMoved(requestLines.linesOf(date, 1, 2)))
	if !log.Has("level=WARN", "staged to import read short") {
		t.Errorf("log reads\n%s\nwant the day cut short warned of", log)
	}
	checkUnstaged(t, cfg)
}

func TestAFolderWhoseAccountsRecordDoesntReadIsRefused(t *testing.T) {
	cfg := importConfig(t)
	date := dateOf(10)
	stageOthers(t, cfg, true)
	put(t, identity.NewFile(folder(cfg, 1)).Path(), []byte("not a record\n"), stagedOn)
	stageLines(t, folder(cfg, 1), requestLines, date, requestLines.linesOf(date, 1)...)
	runRouter(t, cfg)

	_, err := router.NewClient(router.SocketPath(cfg.StateDir)).Import(t.Context())
	if err == nil || !strings.Contains(err.Error(), "nothing was imported, as the folder mac-"+otherInstall+" can't be taken in: its accounts record doesn't read") {
		t.Errorf("Import() error = %v, want it refused, saying the folder's accounts record doesn't read", err)
	}
	wantHeld(t, cfg, date, nil)
	checkUnstaged(t, cfg)
}
