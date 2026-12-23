package idmove_test

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/events"
	"github.com/leeovery/switchboard/internal/identity"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/logs"
	"github.com/leeovery/switchboard/internal/status"
)

// Its primary's token record, by the new id, holds the old ids' tokens as former ones.
const adopted = `{"version": 1, "sessions": [], "tokens": {"` + workID + `": {"former": [` +
	`{"sha256": "aa", "replaced_at": "2026-11-08T09:00:00Z", "from": "work"}, ` +
	`{"sha256": "bb", "replaced_at": "2026-11-08T09:00:00Z", "from": "personal"}]}}}`

func appendDay(t *testing.T, files *dayfile.Files, date string, lines ...string) {
	t.Helper()
	file, err := os.OpenFile(filepath.Join(files.Dir, files.Prefix+"-"+date+".jsonl"), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range lines {
		if _, err := file.WriteString(line + "\n"); err != nil {
			t.Fatal(err)
		}
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}

func (f fixture) requestLines() *dayfile.Files {
	return ledger.Files(ledger.Dir(f.state), logs.For("test"))
}

func TestWhatOnlyFollowsTheConfigIsNoUseOfAnIDAnotherMacMoved(t *testing.T) {
	for _, tc := range []struct {
		name string
		put  func(t *testing.T, f fixture)
	}{
		{name: "its state file keeping the old ids' tokens under the primary's new id"},
		{name: "and an event naming the new ids", put: func(t *testing.T, f fixture) {
			putDay(t, events.Files(ledger.Dir(f.state), logs.For("test")), yesterday, false,
				event(yesterday, 1, status.Event{Kind: status.EventPin, Account: workID, Accounts: []string{workID, personalID}}))
		}},
		{name: "and a request line whose reason names a new id", put: func(t *testing.T, f fixture) {
			appendDay(t, f.requestLines(), today, line(today, "r8", personal, status.ReasonPinYields+workID+" "+status.WhyReserve, "", nil))
		}},
		{name: "and a request line moved from a new id, going out on none", put: func(t *testing.T, f fixture) {
			appendDay(t, f.requestLines(), today, line(today, "r8", "", status.ReasonNoRoom, workID, nil))
		}},
		// A session moved off the new id is no use of it either.
		{name: "and a request line moved from a new id, going out on none, its day summarised", put: func(t *testing.T, f fixture) {
			const ended = "2026-11-01"
			appendDay(t, f.requestLines(), ended, line(ended, "r8", "", status.ReasonNoRoom, workID, nil))
			summariseNaming(t, f, ended, workID)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			writeFile(t, f.config, movedConfig)
			writeFile(t, filepath.Join(f.state, "state.json"), adopted)
			if tc.put != nil {
				tc.put(t, f)
			}
			f.runBounded(t, answering())

			record := f.record(t)
			for was, want := range map[string]identity.Entry{
				work:     {ID: workID, Organization: workOrganization},
				personal: {ID: personalID, Organization: personalOrganization},
			} {
				if e, ok := record.ByWas(was); !ok || e.ID != want.ID || e.Organization != want.Organization || !e.Removed.IsZero() {
					t.Errorf("%s's token file joined %+v, want %s, its organization's, as the other Mac moved it", was, e, want.ID)
				}
			}
			for _, e := range record.Accounts {
				if e.Removed.IsZero() && e.ID != workID && e.ID != personalID {
					t.Errorf("the record holds %+v, want the accounts the other Mac moved alone", e)
				}
			}
		})
	}
}

func TestTheMoveWaitsForATokenFileThatMayJoinAnAccountAnotherMacMoved(t *testing.T) {
	const copied, job = "test-token-copy", "test-token-job"
	for _, tc := range []struct {
		name      string
		configure string
		state     string
		tokens    map[string]string
		put       func(t *testing.T, f fixture)
		orgs      func() *organizations
	}{
		{name: "the config another Mac moved, the state file naming the primary's new id", configure: movedConfig, state: adopted,
			orgs: func() *organizations {
				o := answering()
				o.silent = map[string]bool{workToken: true}
				return o
			}},
		{name: "the primary alone, the state file naming its new id", configure: primaryAlone, state: adopted,
			orgs: func() *organizations {
				o := answering()
				o.silent = map[string]bool{workToken: true}
				return o
			}},
		// Work's token file may be the former id of the account kept.
		{name: "the primary alone, its token given here, the API silent for work's", configure: primaryAlone,
			tokens: map[string]string{workID: "test-token-given"},
			orgs: func() *organizations {
				o := answering()
				o.of["test-token-given"] = workOrganization
				o.silent = map[string]bool{workToken: true}
				return o
			}},
		// Spare, named by nothing, would rank below work, which its label names.
		{name: "the accounts another Mac moved, each joined by a token file the API answered for, the API silent for one nothing names", configure: movedConfig,
			tokens: map[string]string{"spare": spareToken},
			orgs: func() *organizations {
				o := answering()
				o.silent = map[string]bool{spareToken: true}
				return o
			}},
		// Job, told of before work, would rank below it, as b6s7's label names work.
		{name: "the accounts another Mac moved, each joined by a token file the API answered for, the API silent for one the history names", configure: movedConfig,
			tokens: map[string]string{"job": job},
			put: func(t *testing.T, f fixture) {
				appendDay(t, f.requestLines(), yesterday, line(yesterday, "r9", "job", status.ReasonSticky, "", nil))
			},
			orgs: func() *organizations {
				o := answering()
				o.silent = map[string]bool{job: true}
				return o
			}},
		// Later's token takes the longer id. Its copy joins nothing, its organization held, so the
		// shorter id waits on the unanswered token.
		{name: "a copy of a configured account's token, the API silent for another",
			configure: fixtureConfig + "\n[[account]]\nid = \"later\"\n\n[[account]]\nid = \"" + clashingID + "\"\n\n[[account]]\nid = \"" + clashingLaterID + "\"\n",
			tokens:    map[string]string{"later": "test-token-later", "copy": copied, "spare": spareToken},
			orgs: func() *organizations {
				o := answering()
				o.of["test-token-later"], o.of[copied] = clashingLater, clashingLater
				o.silent = map[string]bool{spareToken: true}
				return o
			}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			writeFile(t, f.config, tc.configure)
			if tc.state != "" {
				writeFile(t, filepath.Join(f.state, "state.json"), tc.state)
			}
			for id, token := range tc.tokens {
				f.token(t, id, token)
			}
			if tc.put != nil {
				tc.put(t, f)
			}
			before := f.snapshot(t)
			ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
			defer cancel()
			if err := f.mover(tc.orgs()).Run(ctx); !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("Run() = %v, want it waiting for the API till its context ended", err)
			}
			if got := f.snapshot(t); !maps.Equal(got, before) {
				t.Errorf("waiting on the API, the install changed:\n%s", differences(before, got))
			}
		})
	}
}

func TestATokenFileOfAnOrganizationAConfiguredAccountsTokenHoldsJoinsNothing(t *testing.T) {
	const later, copied = "test-token-later", "test-token-copy"
	f := newFixture(t)
	writeFile(t, f.config, fixtureConfig+"\n[[account]]\nid = \"later\"\n\n[[account]]\nid = \""+clashingID+"\"\n\n[[account]]\nid = \""+clashingLaterID+"\"\n")
	f.token(t, "later", later)
	f.token(t, "copy", copied)
	o := answering()
	o.of[later], o.of[copied] = clashingLater, clashingLater
	f.runBounded(t, o)

	record := f.record(t)
	if e, ok := record.ByWas("later"); !ok || e.ID != clashingLaterID || e.Organization != clashingLater {
		t.Errorf("later moved onto %+v, want %s, its organization's", e, clashingLaterID)
	}
	if e, ok := record.ByWas("copy"); ok {
		t.Errorf("the copy of later's token joined %+v, want it passed over", e)
	}
	if e, ok := record.ByID(clashingID); !ok || e.Organization != "" {
		t.Errorf("%s moved onto %+v, want its own id, its organization unknown", clashingID, e)
	}
}

func TestATokenFileJoinsNoAccountThisMacUsed(t *testing.T) {
	for _, tc := range []struct {
		name string
		use  func(t *testing.T, f fixture)
	}{
		{name: "a request going out on it", use: func(t *testing.T, f fixture) {
			appendDay(t, f.requestLines(), today, line(today, "r8", workID, status.ReasonSticky, "", nil))
		}},
		{name: "a request passing it over alone", use: func(t *testing.T, f fixture) {
			appendDay(t, f.requestLines(), today, line(today, "r8", personal, status.ReasonSticky, "", []ledger.Tried{{Account: workID, Why: status.WhyLimit}}))
		}},
		{name: "a reading of its windows alone", use: func(t *testing.T, f fixture) {
			appendDay(t, readingsFiles(f.state), today, reading(today, workID, 0.1))
		}},
		{name: "a day's summary alone, its lines gone", use: func(t *testing.T, f fixture) {
			const pruned = "2026-11-01"
			appendDay(t, f.requestLines(), pruned, line(pruned, "r8", workID, status.ReasonSticky, "", nil))
			summariseNaming(t, f, pruned, workID)
			for _, path := range []string{filepath.Join(f.requestLines().Dir, "requests-"+pruned+".jsonl"), f.requestLines().CompressedPath(pruned)} {
				if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
					t.Fatal(err)
				}
			}
		}},
		// The request went out on another account, so the summary shows only b6s7's reading.
		{name: "a day's summary of a reading alone, its readings gone", use: func(t *testing.T, f fixture) {
			const pruned = "2026-11-01"
			appendDay(t, f.requestLines(), pruned, line(pruned, "r8", personal, status.ReasonSticky, "", nil))
			putDay(t, readingsFiles(f.state), pruned, true, reading(pruned, workID, 0.1))
			summariseNaming(t, f, pruned, workID)
			if err := os.Remove(readingsFiles(f.state).CompressedPath(pruned)); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "a request going out on it, in another case", use: func(t *testing.T, f fixture) {
			appendDay(t, f.requestLines(), today, line(today, "r8", strings.ToUpper(workID), status.ReasonSticky, "", nil))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			writeFile(t, f.config, "[[account]]\nid = \"personal\"\n\n[[account]]\nid = \""+workID+"\"\n")
			tc.use(t, f)
			f.runBounded(t, answering())

			record := f.record(t)
			if e, ok := record.ByWas(work); !ok || e.ID == workID || e.Removed.IsZero() {
				t.Errorf("work's token file went into the record as %+v, want work removed, joining nothing", e)
			}
			if e, ok := record.ByWas(workID); !ok || e.ID == workID || e.Organization != "" || !identity.WellFormed(e.ID) {
				t.Errorf("%s moved onto %+v, want a random id, as one without a token", workID, e)
			}
		})
	}
}

const primaryAlone = "[[account]]\nid = \"" + workID + "\"\nlabel = \"Work\"\nprimary = true\n"

func TestTheMoveWaitsForASilentTokenFileThatMayOutrankOneThatAnswered(t *testing.T) {
	for _, tc := range []struct {
		name, configure                    string
		silent, answered                   string
		wantJoins, wantRemoved, wantPassed string
	}{
		{name: "the history naming the silent one, the label naming neither", configure: strings.Replace(movedConfig, `"Work"`, `"Main"`, 1),
			silent: work, answered: "backup", wantJoins: work, wantPassed: "backup"},
		{name: "the label naming the silent one, the history the other", configure: strings.Replace(movedConfig, `"Work"`, `"Job"`, 1),
			silent: "job", answered: work, wantJoins: "job", wantRemoved: work},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			writeFile(t, f.config, tc.configure)
			tokenOf := func(name string) string {
				if name == work {
					return workToken
				}
				return "test-token-" + name
			}
			for _, name := range []string{tc.silent, tc.answered} {
				f.token(t, name, tokenOf(name))
			}
			before := f.snapshot(t)
			o := answering()
			o.of[tokenOf(tc.silent)], o.of[tokenOf(tc.answered)] = workOrganization, workOrganization
			o.silent = map[string]bool{tokenOf(tc.silent): true}
			ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
			defer cancel()
			if err := f.mover(o).Run(ctx); !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("Run() = %v, want it waiting for the API till its context ended", err)
			}
			if got := f.snapshot(t); !maps.Equal(got, before) {
				t.Errorf("waiting on the API, the install changed:\n%s", differences(before, got))
			}

			o.silent = nil
			f.runBounded(t, o)
			record := f.record(t)
			if e, ok := record.ByWas(tc.wantJoins); !ok || e.ID != workID {
				t.Errorf("%s went into the record as %+v, want it joining %s", tc.wantJoins, e, workID)
			}
			if e, ok := record.ByWas(tc.wantRemoved); tc.wantRemoved != "" && (!ok || e.ID == workID || e.Removed.IsZero()) {
				t.Errorf("%s went into the record as %+v, want it removed", tc.wantRemoved, e)
			}
			if e, ok := record.ByWas(tc.wantPassed); tc.wantPassed != "" && ok {
				t.Errorf("%s went into the record as %+v, want it passed over", tc.wantPassed, e)
			}
		})
	}
}

func summariseNaming(t *testing.T, f fixture, date, account string) {
	t.Helper()
	ledger.Open(ledger.Dir(f.state), dayfile.Forever, clock, ledger.HistoryIn(readingsFiles(f.state)), fixtureCaps, logs.For("test")).SummariseEnded(now)
	if summary := readFile(t, ledger.SummaryFile(ledger.Dir(f.state), date)); !strings.Contains(summary, `"`+account+`"`) {
		t.Fatalf("the day's summary reads %s, want it naming %s", summary, account)
	}
}

func TestAnAccountAnotherMacMovedGivenATokenHereKeepsItsIDAndItsHistory(t *testing.T) {
	const given = "test-token-given"
	for _, tc := range []struct {
		name          string
		configure     string
		record        []identity.Entry
		use           func(t *testing.T, f fixture)
		personalJoins bool
	}{
		{name: "both accounts configured, unused here", configure: movedConfig, personalJoins: true},
		{name: "both accounts configured, used here", configure: movedConfig, personalJoins: true, use: func(t *testing.T, f fixture) {
			appendDay(t, f.requestLines(), today, line(today, "r8", workID, status.ReasonSticky, "", nil))
			appendDay(t, readingsFiles(f.state), today, reading(today, workID, 0.1))
		}},
		{name: "the primary alone", configure: primaryAlone},
		{name: "the primary alone, the record holding it already", configure: primaryAlone,
			record: []identity.Entry{{ID: workID, Organization: workOrganization, Added: now}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			writeFile(t, f.config, tc.configure)
			if tc.record != nil {
				putRecord(t, f.state, tc.record)
			}
			f.token(t, workID, given)
			if tc.use != nil {
				tc.use(t, f)
			}
			o := answering()
			o.of[given] = workOrganization
			m := f.mover(o)
			m.Routing = f.configuredIDs(t)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			if err := m.Run(ctx); err != nil {
				t.Fatalf("Run() beside a router on the config's ids = %v, want the move done", err)
			}

			if got := readFile(t, f.config); got != tc.configure {
				t.Errorf("the config reads\n%s\nwant it as the other Mac moved it\n%s", got, tc.configure)
			}
			record := f.record(t)
			if e, ok := record.ByWas(work); !ok || e.ID != workID || e.Organization != workOrganization || !e.Removed.IsZero() {
				t.Errorf("work's token file went into the record as %+v, want %s's former id, as the other Mac has it", e, workID)
			}
			for _, e := range record.Accounts {
				if e.ID != workID && strings.EqualFold(e.Was, work) {
					t.Errorf("the record holds %+v, want work as %s alone", e, workID)
				}
			}
			wantTokens := []string{workID, workID + ".taken", personal, personal + ".taken", work, work + ".taken"}
			if e, ok := record.ByWas(personal); tc.personalJoins {
				wantTokens = []string{workID, workID + ".taken", personalID, personalID + ".taken", work, work + ".taken"}
				if !ok || e.ID != personalID || e.Organization != personalOrganization || !e.Removed.IsZero() {
					t.Errorf("personal's token file joined %+v, want %s, as the other Mac moved it", e, personalID)
				}
			} else if !ok || !identity.WellFormed(e.ID) || e.Organization != "" || e.Removed.IsZero() {
				t.Errorf("personal's token file went into the record as %+v, want personal removed, under a random id, its organization unknown", e)
			}
			if got := readFile(t, filepath.Join(f.requestLines().Dir, "requests-"+today+".jsonl")); strings.Contains(got, `"`+work+`"`) || !strings.Contains(got, `"`+workID+`"`) {
				t.Errorf("today's request lines read\n%s\nwant work's under %s", got, workID)
			}
			if got := tokenNames(t, f); !slices.Equal(got, wantTokens) {
				t.Errorf("the tokens directory holds %q, want %q", got, wantTokens)
			}
		})
	}
}

func TestAnAccountTheHistorySpellsInTwoCasesIsRemovedOnce(t *testing.T) {
	const earlier = "2026-11-02"
	f := newFixture(t)
	spelled := strings.ToUpper(gone)
	appendDay(t, readingsFiles(f.state), earlier, reading(earlier, spelled, 0.4))
	f.runBounded(t, answering())

	var removed []identity.Entry
	for _, e := range f.record(t).Accounts {
		if strings.EqualFold(e.Was, gone) {
			removed = append(removed, e)
		}
	}
	added, _, _ := dayfile.Day(earlier)
	if len(removed) != 1 || removed[0].Label != spelled || !removed[0].Added.Equal(added) || removed[0].Removed.IsZero() {
		t.Errorf("the record holds %+v of %s, want one account, removed, labelled %q, added at %s", removed, gone, spelled, added)
	}
}

func TestAMoveOfAMacsOwnAccountsAsksOfTheirTokensAlone(t *testing.T) {
	f := newFixture(t)
	f.token(t, "spare", spareToken)
	o := answering()
	o.silent = map[string]bool{spareToken: true}
	f.runBounded(t, o)

	if o.asked != 2 || o.askedFor[workToken] != 1 || o.askedFor[personalToken] != 1 || o.askedFor[spareToken] != 0 {
		t.Errorf("the API was asked %d times, %v, want once for each configured account's token and never for the stray", o.asked, o.askedFor)
	}
}

func TestATokenFileOfARemovedAccountsOrganizationIsNoFormerID(t *testing.T) {
	const given, side, sideToken, sideOrganization, removedID = "test-token-given", "side", "test-token-side", "test-org-side", "k3f9"
	f := newFixture(t)
	writeFile(t, f.config, primaryAlone)
	putRecord(t, f.state, []identity.Entry{{ID: removedID, Organization: sideOrganization, Label: side, Added: now.Add(-48 * time.Hour), Removed: now.Add(-24 * time.Hour)}})
	f.token(t, workID, given)
	f.token(t, side, sideToken)
	appendDay(t, f.requestLines(), today, line(today, "r8", side, status.ReasonSticky, "", nil))
	o := answering()
	o.of[given], o.of[sideToken] = workOrganization, sideOrganization
	f.runBounded(t, o)

	record := f.record(t)
	if e, ok := record.ByID(removedID); !ok || e.Was != "" {
		t.Errorf("the removed account is %+v, want it with no former id", e)
	}
	if e, ok := record.ByWas(side); !ok || e.ID == removedID || e.Organization != "" || e.Removed.IsZero() {
		t.Errorf("side's token file went into the record as %+v, want side removed, under a random id, apart", e)
	}
}

func labelledAs(label string) string {
	return "[[account]]\nid = \"" + workID + "\"\nlabel = \"" + label + "\"\nprimary = true\n"
}

func TestTheTokenFileAnAccountTakesIsTheOneItsLabelOrHistoryNames(t *testing.T) {
	const given, backup, job = "test-token-given", "backup", "job"
	namedOn := func(date, stray string) func(t *testing.T, f fixture) {
		return func(t *testing.T, f fixture) {
			appendDay(t, f.requestLines(), date, line(date, "r9", stray, status.ReasonSticky, "", nil))
		}
	}
	for _, tc := range []struct {
		name      string
		configure string
		// given is set if the account has a token here, so it keeps its id.
		given bool
		// copies are token files holding test-token-<name>, of work's organization. workGone leaves
		// work's own token file out.
		copies      []string
		workGone    bool
		history     func(t *testing.T, f fixture)
		wantFormer  string
		wantRemoved []string
		wantPassed  []string
	}{
		{name: "kept, a copy the history names none of sorting first", configure: primaryAlone, given: true, copies: []string{backup},
			wantFormer: work, wantPassed: []string{backup}},
		{name: "kept, a copy the history names none of alone", configure: primaryAlone, given: true, copies: []string{backup}, workGone: true,
			wantRemoved: []string{work}, wantPassed: []string{backup}},
		{name: "kept, job and work told of on one day, the label naming work", configure: primaryAlone, given: true, copies: []string{job},
			history: namedOn(today, job), wantFormer: work, wantRemoved: []string{job}},
		{name: "kept, job told of before work, the label naming job", configure: labelledAs("Job"), given: true, copies: []string{job},
			history: namedOn(yesterday, job), wantFormer: job, wantRemoved: []string{work}},
		{name: "kept, job told of before work, the label naming neither", configure: labelledAs("Main"), given: true, copies: []string{job},
			history: namedOn(yesterday, job), wantFormer: work, wantRemoved: []string{job}},
		{name: "joined, a copy the history names none of sorting first", configure: movedConfig, copies: []string{backup},
			wantFormer: work, wantPassed: []string{backup}},
		{name: "joined, a copy the history names none of alone", configure: movedConfig, copies: []string{backup}, workGone: true,
			wantFormer: backup, wantRemoved: []string{work}},
		{name: "joined, job told of before work, the label naming job", configure: strings.Replace(movedConfig, `"Work"`, `"Job"`, 1), copies: []string{job},
			history: namedOn(yesterday, job), wantFormer: job, wantRemoved: []string{work}},
		{name: "joined, job told of before work, the label naming neither", configure: strings.Replace(movedConfig, `"Work"`, `"Main"`, 1), copies: []string{job},
			history: namedOn(yesterday, job), wantFormer: work, wantRemoved: []string{job}},
		// Job is another account's label, which doesn't count for work.
		{name: "kept, job told of before work, another account labelled job", configure: labelledAs("Main") + "\n[[account]]\nid = \"" + personalID + "\"\nlabel = \"Job\"\n",
			given: true, copies: []string{job}, history: namedOn(yesterday, job), wantFormer: work, wantRemoved: []string{job}},
		// The state file names copy, which outranks a token file nothing names.
		{name: "joined, a copy the state file names and one nothing names", configure: movedConfig, copies: []string{backup, "copy"}, workGone: true,
			history: func(t *testing.T, f fixture) {
				writeFile(t, filepath.Join(f.state, "state.json"), `{"version": 1, "sessions": [], "readings": {"copy": {"read_at": "2026-11-08T11:00:00Z"}}}`)
			},
			wantFormer: "copy", wantRemoved: []string{work}, wantPassed: []string{backup}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			writeFile(t, f.config, tc.configure)
			o := answering()
			if tc.given {
				f.token(t, workID, given)
				o.of[given] = workOrganization
			}
			for _, name := range tc.copies {
				f.token(t, name, "test-token-"+name)
				o.of["test-token-"+name] = workOrganization
			}
			if tc.workGone {
				if err := os.Remove(f.tokens.Path(work)); err != nil {
					t.Fatal(err)
				}
			}
			if tc.history != nil {
				tc.history(t, f)
			}
			f.runBounded(t, o)

			record := f.record(t)
			if e, ok := record.ByID(workID); !ok || e.Organization != workOrganization || !strings.EqualFold(e.Was, tc.wantFormer) {
				t.Errorf("%s is %+v in the record, want it of its organization, its former id %q", workID, e, tc.wantFormer)
			}
			for _, name := range tc.wantRemoved {
				if e, ok := record.ByWas(name); !ok || e.ID == workID || e.Removed.IsZero() {
					t.Errorf("%s went into the record as %+v, want it removed, under an id of its own", name, e)
				}
			}
			for _, name := range tc.wantPassed {
				if e, ok := record.ByWas(name); ok {
					t.Errorf("%s went into the record as %+v, want it passed over", name, e)
				}
			}
			wantToken := given
			switch {
			case tc.given:
			case tc.wantFormer == work:
				wantToken = workToken
			default:
				wantToken = "test-token-" + tc.wantFormer
			}
			if token, err := f.tokens.Read(workID); err != nil || token.Reveal() != wantToken {
				t.Errorf("%s's token file holds %v, want the token of the file it took", workID, err)
			}
		})
	}
}

func TestAnAccountRemovedBeforeIDsIsRemovedOnTheDayTheHistoryLastNamesIt(t *testing.T) {
	const past, lastDay = "past", "2026-11-04"
	_, end, _ := dayfile.Day(lastDay)
	for _, tc := range []struct {
		name     string
		days     []string
		want     time.Time
		wantSaid string
	}{
		{name: "named last on a day long done", days: []string{longAgo, lastDay}, want: end.Add(-time.Second), wantSaid: "removed 4 Nov"},
		{name: "named last today", days: []string{lastDay, today}, want: now, wantSaid: "removed 8 Nov"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			for _, date := range tc.days {
				appendDay(t, f.requestLines(), date, line(date, "r9", past, status.ReasonSticky, "", nil))
			}
			f.runBounded(t, answering())

			e, ok := f.record(t).ByWas(past)
			said := status.RemovedAccount{ID: e.ID, Label: e.Label, Removed: e.Removed}.Said()
			if !ok || !e.Removed.Equal(tc.want) || said != tc.wantSaid {
				t.Errorf("the account removed before is %+v, said %q, want removed at %s, said %q", e, said, tc.want, tc.wantSaid)
			}
		})
	}
}
