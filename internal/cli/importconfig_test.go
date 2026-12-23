package cli_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/leeovery/switchboard/internal/accounts"
	"github.com/leeovery/switchboard/internal/cli"
	"github.com/leeovery/switchboard/internal/export"
	"github.com/leeovery/switchboard/internal/identity"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/tokens"
)

const laidConfig = `[[account]]
id    = "b6s7"  # do not edit: links the account to its history
label = "Work"
pool  = "b2n8"

[[account]]
id    = "q8rt"  # do not edit: links the account to its history
label = "Acme"
pool  = "q7mt"

[[pool]]
id    = "b2n8"  # do not edit: links the pool to its history
label = "Default"

[[pool]]
id    = "q7mt"  # do not edit: links the pool to its history
label = "Acme"
dirs  = ["~/Code/acme"]
`

var laidAt = time.Date(2026, 8, 1, 9, 0, 0, 0, time.UTC)

var laidRecord = identity.Record{
	Accounts: []identity.Entry{
		{ID: "b6s7", Organization: "test-org-work", Label: "Work", Added: laidAt, Configured: true},
		{ID: "q8rt", Organization: "test-org-acme", Label: "Acme", Added: laidAt, Configured: true},
	},
	Pools: []identity.PoolEntry{
		{ID: "b2n8", Label: "Default", Added: laidAt, First: true, Configured: true},
		{ID: "q7mt", Label: "Acme", Added: laidAt, Configured: true},
	},
}

const unfencedAcme = `switchboard: ~/Code/acme isn't a directory, so no session starts in it yet: if it's on this Mac by another name, fence the pool "Acme" anew with switchboard pool edit q7mt --dirs` + "\n"

const ownConfig = "[[account]]\nid = \"m2x7\"\nlabel = \"Mine\"\n"

func newMacDeps(t *testing.T) (cli.Deps, string) {
	t.Helper()
	deps := testDeps(map[string]string{"XDG_STATE_HOME": shortTempDir(t)}, t.TempDir())
	deps.Root = fstest.MapFS{}
	return deps, stateDir(t, deps)
}

func hasConfig(t *testing.T, deps cli.Deps) string {
	t.Helper()
	path := configAt(t, deps)
	writeStateFile(t, filepath.Dir(path), filepath.Base(path), []byte(ownConfig))
	return path
}

func withConfig(t *testing.T, folder, text string) string {
	t.Helper()
	data, err := laidRecord.Encode()
	if err != nil {
		t.Fatal(err)
	}
	writeStateFile(t, folder, "accounts.json", data)
	writeStateFile(t, folder, "config.toml", []byte(text))
	writeStateFile(t, folder, "export.json", []byte(`{"version":3,"install":"`+strings.TrimPrefix(filepath.Base(folder), "mac-")+`","exported_at":"2026-10-09T14:42:07Z","ids":true,"accounts":true,"config":true}`+"\n"))
	return folder
}

func macFolder(t *testing.T, dir, install string) string {
	t.Helper()
	return importFolder(t, filepath.Join(dir, export.FolderName(install)))
}

func laidDown(path, install, again string) string {
	return "laid down the config of mac-" + install + " at " + path + ": 2 accounts in 2 pools\n" +
		"next, run switchboard setup to give each account its token and start the router, then " + again + " again to bring in the history, once the router has started and finished its first upgrade steps, which takes moments\n"
}

const laidCopy = `[[account]]
id = "b6s7"  # do not edit: links the account to its history
label = "Work"
pool = "b2n8"

[[account]]
id = "q8rt"  # do not edit: links the account to its history
label = "Acme"
pool = "q7mt"

[[pool]]
id = "b2n8"  # do not edit: links the pool to its history
label = "Default"

[[pool]]
dirs = ["~/Code/acme"]
id = "q7mt"  # do not edit: links the pool to its history
label = "Acme"
`

func wantLaid(t *testing.T, path string) {
	t.Helper()
	if got, err := os.ReadFile(path); err != nil || string(got) != laidCopy {
		t.Errorf("the config laid down holds %q (%v), want the folder's values, each id marked", got, err)
	}
}

func wantNoConfig(t *testing.T, deps cli.Deps) {
	t.Helper()
	if _, err := os.Lstat(configAt(t, deps)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the Mac's config: %v, want none laid down", err)
	}
}

func wantNoRecord(t *testing.T, state string) {
	t.Helper()
	if _, err := os.Lstat(identity.NewFile(state).Path()); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the Mac's accounts record: %v, want none laid down", err)
	}
}

func TestImportOnAMacWithNoConfigLaysDownTheFoldersConfig(t *testing.T) {
	deps, state := newMacDeps(t)
	dir := t.TempDir()
	withConfig(t, macFolder(t, dir, "0123456789abcdef"), laidConfig)
	path := configAt(t, deps)

	want := result{stdout: laidDown(path, "0123456789abcdef", "switchboard import "+dir), stderr: unfencedAcme}
	if got := run(t, deps, "import", dir); got != want {
		t.Errorf("switchboard import = %+v, want %+v", got, want)
	}
	wantLaid(t, path)
	if _, err := os.Stat(router.ImportDir(state)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("%s: %v, want nothing staged", router.ImportDir(state), err)
	}
}

func TestImportLooksForTheFencedFoldersOnTheFilesystemItsGiven(t *testing.T) {
	deps, _ := newMacDeps(t)
	home, err := deps.HomeDir()
	if err != nil {
		t.Fatal(err)
	}
	deps.Root = fstest.MapFS{strings.TrimPrefix(filepath.Join(home, "Code", "acme"), "/"): &fstest.MapFile{Mode: fs.ModeDir}}
	dir := t.TempDir()
	withConfig(t, macFolder(t, dir, "0123456789abcdef"), laidConfig)
	if _, err := os.Stat(filepath.Join(home, "Code", "acme")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("~/Code/acme: %v, want it absent on disk", err)
	}

	if got := run(t, deps, "import", dir); got.code != 0 || got.stderr != "" {
		t.Errorf("switchboard import = %+v, want it laid down, warning of nothing", got)
	}
}

func TestImportWarnsOfAFencedFolderMadeSafeToShow(t *testing.T) {
	deps, _ := newMacDeps(t)
	dir := t.TempDir()
	withConfig(t, macFolder(t, dir, "0123456789abcdef"), strings.Replace(laidConfig, `"~/Code/acme"`, `"~/Code/ac\u001b[2Jme"`, 1))

	got := run(t, deps, "import", dir)
	if got.code != 0 || strings.ContainsRune(got.stderr, '\x1b') || !strings.Contains(got.stderr, "isn't a directory, so no session starts in it yet") {
		t.Errorf("switchboard import = %+v, want it to warn of the folder, no control in it", got)
	}
}

func TestImportLaysDownTheAccountsRecordWithTheConfig(t *testing.T) {
	deps, state := newMacDeps(t)
	dir := t.TempDir()
	folder := withConfig(t, macFolder(t, dir, "0123456789abcdef"), laidConfig)
	theirs := identity.Record{
		Accounts: append(slices.Clone(laidRecord.Accounts), identity.Entry{ID: "r7kq", Organization: "test-org-old", Label: "Old", Added: laidAt, Removed: laidAt}),
		Pools:    append(slices.Clone(laidRecord.Pools), identity.PoolEntry{ID: "c1nt", Label: "Client", Added: laidAt}),
	}
	data, err := theirs.Encode()
	if err != nil {
		t.Fatal(err)
	}
	writeStateFile(t, folder, "accounts.json", data)

	if got := run(t, deps, "import", dir); got.code != 0 {
		t.Fatalf("switchboard import = %+v, want the config laid down", got)
	}
	record, err := identity.NewFile(state).Read()
	if err != nil {
		t.Fatal(err)
	}
	want := []identity.Entry{{ID: "b6s7", Organization: "test-org-work", Added: laidAt}, {ID: "q8rt", Organization: "test-org-acme", Added: laidAt}}
	if !slices.Equal(record.Accounts, want) {
		t.Errorf("the accounts record holds %+v, want %+v: each configured account's organization, no mark of the folder's", record.Accounts, want)
	}
	wantPools := []identity.PoolEntry{{ID: "b2n8", Added: laidAt}, {ID: "q7mt", Added: laidAt}}
	if !slices.EqualFunc(record.Pools, wantPools, identity.PoolEntry.Equal) {
		t.Errorf("the accounts record's pools are %+v, want %+v: the configured ones, none marked, as the router marks them", record.Pools, wantPools)
	}

	token, err := tokens.Parse("test-token-acme")
	if err != nil {
		t.Fatal(err)
	}
	registry := accounts.Registry{ConfigPath: configAt(t, deps), HomeDir: deps.HomeDir, Tokens: tokens.NewStore(state, os.Getuid()), Record: identity.NewFile(state)}
	err = registry.SetTokenChecked(t.Context(), "b6s7", token, accounts.Checked{Organization: "test-org-acme"})
	if other, ok := errors.AsType[*accounts.OtherSubscriptionError](err); !ok || other.OtherID != "q8rt" || !other.OtherConfigured {
		t.Errorf("giving Work Acme's token = %v, want it refused, naming Acme, configured here", err)
	}
}

func TestImportLaysDownNoToken(t *testing.T) {
	const token = "sk-ant-oat01-fake_token-shaped"
	t.Run("in a comment", func(t *testing.T) {
		deps, _ := newMacDeps(t)
		folder := withConfig(t, macFolder(t, t.TempDir(), "0123456789abcdef"), "# "+token+"\n"+laidConfig)

		if got := run(t, deps, "import", folder); got.code != 0 || strings.Contains(got.stdout+got.stderr, "sk-ant-") {
			t.Fatalf("switchboard import = %+v, want the config laid down, saying no token", got)
		}
		wantLaid(t, configAt(t, deps))
	})
	t.Run("as a value", func(t *testing.T) {
		deps, state := newMacDeps(t)
		folder := withConfig(t, macFolder(t, t.TempDir(), "0123456789abcdef"), `upstream = "https://gateway.example.com/`+token+`"`+"\n"+laidConfig)

		if got := run(t, deps, "import", folder); got.code != 1 || strings.Contains(got.stdout+got.stderr, "sk-ant-") || !strings.Contains(got.stderr, "can't be laid down") {
			t.Errorf("switchboard import = %+v, want it refused, saying why without the token", got)
		}
		wantNoConfig(t, deps)
		wantNoRecord(t, state)
	})
}

func TestImportLaysDownOneConfigOrSaysWhy(t *testing.T) {
	const several = "Error: this Mac has no config, and {dir} holds the folders of several Macs, mac-0123456789abcdef and mac-fedcba9876543210, so none is laid down: import from the folder of the Mac whose config to lay down, such as switchboard import {dir}/mac-0123456789abcdef\n"
	other := strings.Replace(laidConfig, `"Work"`, `"Office"`, 1)
	tests := []struct {
		name string
		put  func(t *testing.T, dir string)
		// "" for dir itself.
		at   string
		want result
	}{
		{name: "none held, as an export from before the config was copied", put: func(t *testing.T, dir string) {
			macFolder(t, dir, "0123456789abcdef")
		}, want: result{stderr: "Error: this Mac has no config, and {dir}/mac-0123456789abcdef holds none to lay down, as a switchboard from before exports copied the config exported it: if that Mac still runs, upgrade switchboard there, export again, and import that; else run switchboard setup to make a config, then import again, its history then kept in pools of its own\n", code: 1}},
		{name: "several that differ", put: func(t *testing.T, dir string) {
			withConfig(t, macFolder(t, dir, "0123456789abcdef"), laidConfig)
			withConfig(t, macFolder(t, dir, "fedcba9876543210"), other)
		}, want: result{stderr: several, code: 1}},
		{name: "several holding one config, as Macs sharing it", put: func(t *testing.T, dir string) {
			withConfig(t, macFolder(t, dir, "0123456789abcdef"), laidConfig)
			withConfig(t, macFolder(t, dir, "fedcba9876543210"), laidConfig)
		}, want: result{stderr: several, code: 1}},
		{name: "an old Mac's from before the config was copied, beside another Mac's", put: func(t *testing.T, dir string) {
			macFolder(t, dir, "0123456789abcdef")
			withConfig(t, macFolder(t, dir, "fedcba9876543210"), laidConfig)
		}, want: result{stderr: several, code: 1}},
		{name: "no export", put: func(*testing.T, string) {}, want: result{
			stderr: "Error: this Mac has no config, and none is laid down: there's nothing to import in {dir}: it holds no Mac's folder, one with the export.json export writes\n", code: 1,
		}},
		{name: "a folder that isn't there", put: func(*testing.T, string) {}, at: "mistyped", want: result{
			stderr: "Error: this Mac has no config, and none is laid down: can't import from {dir}/mistyped: open {dir}/mistyped: no such file or directory\n", code: 1,
		}},
		{name: "one not synced", put: func(t *testing.T, dir string) {
			folder := withConfig(t, macFolder(t, dir, "0123456789abcdef"), laidConfig)
			if err := os.Remove(filepath.Join(folder, "config.toml")); err != nil {
				t.Fatal(err)
			}
		}, want: result{stderr: "switchboard: passed over {dir}/mac-0123456789abcdef: its config hasn't synced yet: import it again once it has\n" +
			"Error: this Mac has no config, and none is laid down while a folder in {dir} is passed over: import again once each reads, or import from the folder of the Mac whose config to lay down alone\n", code: 1}},
		{name: "one beside a folder passed over", put: func(t *testing.T, dir string) {
			withConfig(t, macFolder(t, dir, "0123456789abcdef"), laidConfig)
			writeStateFile(t, filepath.Join(dir, "mac-fedcba9876543210"), "export.json", []byte(`{"version":3,"install":"fedc`))
		}, want: result{stderr: "switchboard: passed over {dir}/mac-fedcba9876543210: its export.json doesn't read\n" +
			"Error: this Mac has no config, and none is laid down while a folder in {dir} is passed over: import again once each reads, or import from the folder of the Mac whose config to lay down alone\n", code: 1}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deps, state := newMacDeps(t)
			dir := t.TempDir()
			tt.put(t, dir)

			got := run(t, deps, "import", filepath.Join(dir, tt.at))
			want := tt.want
			want.stderr = strings.ReplaceAll(want.stderr, "{dir}", dir)
			if got != want {
				t.Errorf("switchboard import = %+v, want %+v", got, want)
			}
			wantNoConfig(t, deps)
			wantNoRecord(t, state)
		})
	}
}

func TestImportLaysNoConfigDownBesideAHistoryOfTheMacsOwn(t *testing.T) {
	tests := []struct {
		name string
		mac  func(t *testing.T) (cli.Deps, string)
	}{
		{name: "its accounts record", mac: importDeps},
		{name: "a day of its ledger, and no record", mac: func(t *testing.T) (cli.Deps, string) {
			deps, state := newMacDeps(t)
			markDone(t, state, idsMark, poolsMark)
			writeStateFile(t, ledger.Dir(state), "requests-2026-10-02.jsonl", []byte(`{"n":1}`+"\n"))
			return deps, state
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deps, state := tt.mac(t)
			was, wasErr := os.ReadFile(identity.NewFile(state).Path())
			folder := withConfig(t, macFolder(t, t.TempDir(), "0123456789abcdef"), laidConfig)

			want := result{stderr: "Error: this Mac has no config, but its state directory holds a history of its own, an accounts record or a day of it, which another Mac's config would leave in pools it doesn't have, so none is laid down: run switchboard setup to make a config, then import again\n", code: 1}
			if got := run(t, deps, "import", folder); got != want {
				t.Errorf("switchboard import = %+v, want %+v", got, want)
			}
			wantNoConfig(t, deps)
			if got, err := os.ReadFile(identity.NewFile(state).Path()); string(got) != string(was) || errors.Is(err, fs.ErrNotExist) != errors.Is(wasErr, fs.ErrNotExist) {
				t.Errorf("the accounts record holds %s (%v), want it as it was (%v)", got, err, wasErr)
			}
		})
	}
}

func TestImportRestoresTheConfigOfThisMacsOwnFolder(t *testing.T) {
	deps, state := importDeps(t)
	deps.Root = fstest.MapFS{}
	writeStateFile(t, state, "install-id", []byte("0123456789abcdef\n"))
	writeStateFile(t, ledger.Dir(state), "requests-2026-10-02.jsonl", []byte(`{"n":1}`+"\n"))
	was, err := os.ReadFile(identity.NewFile(state).Path())
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	withConfig(t, macFolder(t, dir, "0123456789abcdef"), laidConfig)
	withConfig(t, macFolder(t, dir, "fedcba9876543210"), strings.Replace(laidConfig, `"Work"`, `"Office"`, 1))

	want := result{stdout: laidDown(configAt(t, deps), "0123456789abcdef", "switchboard import "+dir), stderr: unfencedAcme}
	if got := run(t, deps, "import", dir); got != want {
		t.Errorf("switchboard import = %+v, want %+v", got, want)
	}
	wantLaid(t, configAt(t, deps))
	if got, err := os.ReadFile(identity.NewFile(state).Path()); err != nil || string(got) != string(was) {
		t.Errorf("the accounts record holds %s (%v), want it as it was, this Mac's own", got, err)
	}
}

func TestImportLaysTheConfigDownAgainOnceARestoreWasCutShort(t *testing.T) {
	for _, history := range []bool{false, true} {
		t.Run(map[bool]string{false: "no history", true: "a day of history"}[history], func(t *testing.T) {
			deps, state := newMacDeps(t)
			dir := t.TempDir()
			withConfig(t, macFolder(t, dir, "0123456789abcdef"), laidConfig)
			if got := run(t, deps, "import", dir); got.code != 0 {
				t.Fatalf("switchboard import = %+v, want the config laid down", got)
			}
			seeded, err := os.ReadFile(identity.NewFile(state).Path())
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(configAt(t, deps)); err != nil {
				t.Fatal(err)
			}
			if history {
				markDone(t, state, idsMark, poolsMark)
				writeStateFile(t, ledger.Dir(state), "requests-2026-10-02.jsonl", []byte(`{"n":1}`+"\n"))
			}

			got := run(t, deps, "import", dir)
			if history {
				if got.code != 1 || !strings.Contains(got.stderr, "holds a history of its own") {
					t.Errorf("switchboard import = %+v, want it refused, the Mac's history its own", got)
				}
				wantNoConfig(t, deps)
			} else {
				if got.code != 0 {
					t.Errorf("switchboard import = %+v, want the config laid down again", got)
				}
				wantLaid(t, configAt(t, deps))
			}
			if again, err := os.ReadFile(identity.NewFile(state).Path()); err != nil || string(again) != string(seeded) {
				t.Errorf("the accounts record holds %s (%v), want it as seeded, %s", again, err, seeded)
			}
		})
	}
}

func TestImportSaysWhatIsAtTheConfigsPathWhereItIsntAConfig(t *testing.T) {
	deps, state := newMacDeps(t)
	path := configAt(t, deps)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	gone := filepath.Join(t.TempDir(), "dotfiles", "config.toml")
	if err := os.Symlink(gone, path); err != nil {
		t.Fatal(err)
	}
	folder := withConfig(t, macFolder(t, t.TempDir(), "0123456789abcdef"), laidConfig)

	want := result{stderr: "Error: import lays a config down only where there's none, and " + path + " is a link to " + gone + ", which isn't there: put it right, or move it aside, then import again\n", code: 1}
	if got := run(t, deps, "import", folder); got != want {
		t.Errorf("switchboard import = %+v, want %+v", got, want)
	}
	if target, err := os.Readlink(path); err != nil || target != gone {
		t.Errorf("the config's path holds a link to %q (%v), want it as it was", target, err)
	}
	wantNoRecord(t, state)
}

func TestImportLaysTheConfigDownWhereConfigSaysAndSaysToRunWithIt(t *testing.T) {
	deps, _ := newMacDeps(t)
	dir := filepath.Join(t.TempDir(), "Mobile Documents")
	withConfig(t, macFolder(t, dir, "0123456789abcdef"), laidConfig)
	path := filepath.Join(t.TempDir(), "elsewhere.toml")

	got := run(t, deps, "import", "--config", path, dir)
	next := "next, run switchboard setup --config " + path + " to give each account its token and start the router, then switchboard import --config " + path + " '" + dir + "' again to bring in the history, once the router has started and finished its first upgrade steps, which takes moments\n"
	if got.code != 0 || !strings.HasSuffix(got.stdout, next) || !strings.Contains(got.stderr, "switchboard pool edit --config "+path+" q7mt --dirs") {
		t.Errorf("switchboard import --config = %+v, want it to say to run\n%s", got, next)
	}
	wantLaid(t, path)
	wantNoConfig(t, deps)
}

func TestImportWarnsOfAnExportFolderNotOnThisMac(t *testing.T) {
	tests := []struct {
		name string
		dir  func(tmp string) string
		warn bool
	}{
		{name: "under another home", dir: func(tmp string) string { return filepath.Join(tmp, "other", "Dropbox", "switchboard") }, warn: true},
		{name: "in this home, its folder not there", dir: func(string) string { return "~/Dropbox/switchboard" }, warn: true},
		{name: "in this home, its folder there", dir: func(string) string { return "~/switchboard" }},
		{name: "there", dir: func(tmp string) string { return tmp }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deps, _ := newMacDeps(t)
			dir, exportDir := t.TempDir(), tt.dir(t.TempDir())
			withConfig(t, macFolder(t, dir, "0123456789abcdef"), laidConfig+"\n[export]\ndir = \""+exportDir+"\"\n")

			got := run(t, deps, "import", dir)
			want := unfencedAcme
			if tt.warn {
				want += "switchboard: " + exportDir + " isn't on this Mac, so the router exports nothing until that folder, or the folder it goes in, is there\n"
			}
			if got.code != 0 || got.stderr != want {
				t.Errorf("switchboard import = %+v, want it to warn\n%s", got, want)
			}
		})
	}
}

func TestImportSaysEachPoolItKeptApart(t *testing.T) {
	deps, state := importDeps(t)
	imported := router.Imported{Folders: 1, Days: router.ImportedDays{Added: 1}, Apart: []router.ApartPool{
		{Install: "fedcba9876543210", Pool: "c1nt", Label: "Client", Why: identity.ApartSplit},
		{Install: "fedcba9876543210", Pool: "h0me", Label: "Home", Why: identity.ApartNoneHere},
		{Install: "0123456789abcdef", Pool: "0ld1", Label: "Old", Why: identity.ApartNoConfig},
		{Install: "0123456789abcdef", Pool: "e4e4", Label: "Spare", Why: identity.ApartEmpty},
		{Install: "0123456789abcdef", Pool: "n0p1", Label: "Lone", Why: identity.ApartNoPoolsHere},
		{Install: "fedcba9876543210", Pool: "w0rk", Label: "Office", Why: identity.ApartBefore},
	}}
	(&imports{post: answering(imported)}).serve(t, state)

	want := result{
		stdout: "imported 1 folder: 1 day added\n",
		stderr: `switchboard: kept the pool "Client" (c1nt) of mac-fedcba9876543210 apart, as its accounts are in more than one pool here: read it with --pool c1nt` + "\n" +
			`switchboard: kept the pool "Home" (h0me) of mac-fedcba9876543210 apart, as none of its accounts is configured here: read it with --pool h0me` + "\n" +
			`switchboard: kept the pool "Old" (0ld1) of mac-0123456789abcdef apart, as its folder holds no copy of that Mac's config to match its accounts by: read it with --pool 0ld1` + "\n" +
			`switchboard: kept the pool "Spare" (e4e4) of mac-0123456789abcdef apart, as that Mac's config puts no account in it: read it with --pool e4e4` + "\n" +
			`switchboard: kept the pool "Lone" (n0p1) of mac-0123456789abcdef apart, as this Mac's config has no pools: read it with --pool n0p1` + "\n" +
			`switchboard: the pool "Office" (w0rk) of mac-fedcba9876543210 goes to the pool here holding its accounts now, but the days an import took in before, if any, stay under w0rk: read them with --pool w0rk` + "\n",
	}
	if got := run(t, deps, "import", importFolder(t, t.TempDir())); got != want {
		t.Errorf("switchboard import = %+v, want %+v", got, want)
	}
}
