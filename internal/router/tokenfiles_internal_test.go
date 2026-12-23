package router

import (
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/logs/logstest"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/tokens"
	"github.com/leeovery/switchboard/internal/tokens/tokenstest"
)

const (
	personalToken = "test-token-personal"
	// More than a token.
	notAToken = "test-token-one test-token-two"
)

// side becomes the primary.
var withoutWork = config.Accounts{{ID: "side", Label: "Side", Primary: true}, {ID: "personal", Label: "Personal"}}

func TestTheTokensOfAnAccountThatLeftTheConfigAreThePrimarysOnce(t *testing.T) {
	log := logstest.Capture(t)
	f := newTestTokenFiles(testTokens, testTokens)
	clock := &testClock{now: start}
	f.now = clock.read
	side, _ := f.accounts.byID("side")

	f.retire(heirs{accounts: withoutWork})
	if !side.secret.was(workHash, start) || f.kept != 1 {
		t.Fatalf("work's token counts as side's: %v, and the state file heard %d changes, want true and 1", side.secret.was(workHash, start), f.kept)
	}
	if _, kept := f.accounts.kept()["work"]; kept {
		t.Error("the state file keeps work's tokens as its own, want them kept as side's alone")
	}

	// What work's file holds after work left isn't side's.
	f.files.set(tokenstest.Files{"work": renewedToken, "side": sideToken})
	f.look()
	f.retire(heirs{accounts: withoutWork})
	if side.secret.was(renewedHash, start) {
		t.Error("the token work's file came to hold after it left the config counts as side's, want not")
	}

	clock.now = start.Add(formerFor)
	f.accounts.forget(clock.now)
	f.retire(heirs{accounts: withoutWork})
	if side.secret.was(workHash, clock.now) {
		t.Error("a week on, work's token counts as side's again, want it forgotten")
	}
	if n := strings.Count(log.String(), `msg="account no longer configured; its tokens count as the primary's for a week"`); n != 1 {
		t.Errorf("log reads\n%s\nwant work's tokens taken up by side once, not %d times", log, n)
	}
	checkNoToken(t, log)
}

func TestAnAccountBackInTheConfigHasItsTokensBack(t *testing.T) {
	log := logstest.Capture(t)
	f := newTestTokenFiles(testTokens, testTokens)
	side, _ := f.accounts.byID("side")
	work, _ := f.accounts.byID("work")

	// The config was caught mid-edit, then work is back.
	f.retire(heirs{accounts: withoutWork})
	f.retire(heirs{accounts: config.Accounts(testConfigured)})
	if side.secret.was(workHash, start) {
		t.Error("work's token still counts as side's, want it work's alone once work is configured again")
	}
	if got, want := f.accounts.kept()["work"], (savedTokens{SHA256: workHash}); !got.equal(want) {
		t.Errorf("the state file keeps work's tokens as %+v, want %+v, its own again", got, want)
	}
	if a, ok := f.accounts.byToken(workToken, start); !ok || a.ID != work.ID {
		t.Errorf("a request carrying work's token is routed as %q (%v), want work's", a.ID, ok)
	}
	if f.kept != 2 {
		t.Errorf("the state file heard %d changes, want 2: work leaving, and work back", f.kept)
	}
	if !log.Has("level=INFO", `msg="account configured again; its tokens are its own again"`, "account=work") {
		t.Errorf("log reads\n%s\nwant work noted as configured again", log)
	}
}

func TestTokenFilesAreTakenUpAsTheyChange(t *testing.T) {
	tests := []struct {
		name string
		// before is testTokens if nil. after is what the files hold at two
		// looks.
		before, after tokenstest.Files
		// wantWork is the token work goes out on.
		wantSendable   []string
		wantWork       string
		wantWorkRouted bool
		wantLog        []string
		// wantKept is whether the state file hears of the change, and
		// wantReplanned whether priming is planned again.
		wantKept, wantReplanned bool
		// wantReplaced go out on another token, wantGained have one again, and
		// wantLost have none.
		wantReplaced, wantGained, wantLost []string
	}{
		{
			name:           "none changed",
			after:          testTokens,
			wantSendable:   []string{"work", "side"},
			wantWork:       workToken,
			wantWorkRouted: true,
		},
		{
			name:           "work's holding another token",
			after:          tokenstest.Files{"work": renewedToken, "side": sideToken},
			wantSendable:   []string{"work", "side"},
			wantWork:       renewedToken,
			wantWorkRouted: true,
			wantLog:        []string{"level=INFO", `msg="token replaced; the one before still counts as the account's"`, "account=work"},
			wantKept:       true,
			wantReplaced:   []string{"work"},
		},
		{
			name:           "personal's appearing",
			after:          tokenstest.Files{"work": workToken, "personal": personalToken, "side": sideToken},
			wantSendable:   []string{"work", "personal", "side"},
			wantWork:       workToken,
			wantWorkRouted: true,
			wantLog:        []string{"level=INFO", `msg="account has a usable token; requests can go out on it"`, "account=personal"},
			wantKept:       true,
			wantReplanned:  true,
			wantGained:     []string{"personal"},
		},
		{
			name:           "personal's put right",
			before:         tokenstest.Files{"work": workToken, "personal": notAToken, "side": sideToken},
			after:          tokenstest.Files{"work": workToken, "personal": personalToken, "side": sideToken},
			wantSendable:   []string{"work", "personal", "side"},
			wantWork:       workToken,
			wantWorkRouted: true,
			wantLog:        []string{"level=INFO", `msg="account has a usable token; requests can go out on it"`, "account=personal"},
			wantKept:       true,
			wantReplanned:  true,
			wantGained:     []string{"personal"},
		},
		{
			name:         "work's gone",
			after:        tokenstest.Files{"side": sideToken},
			wantSendable: []string{"side"},
			wantWork:     workToken,
			wantLog: []string{"level=INFO", `msg="account has no usable token; nothing will go out on it until it's back"`, "account=work",
				`error="` + tokenstest.Missing("work").Error() + `"`},
			wantKept:      true,
			wantReplanned: true,
			wantLost:      []string{"work"},
		},
		{
			name:         "work's holding more than a token",
			after:        tokenstest.Files{"work": notAToken, "side": sideToken},
			wantSendable: []string{"side"},
			wantWork:     workToken,
			wantLog: []string{"level=INFO", `msg="account has no usable token; nothing will go out on it until it's back"`, "account=work",
				`error="` + tokens.ErrNotAToken.Error() + `"`},
			wantKept:      true,
			wantReplanned: true,
			wantLost:      []string{"work"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			log := logstest.Capture(t)
			before := tt.before
			if before == nil {
				before = testTokens
			}
			f := newTestTokenFiles(before, tt.after)

			f.look()
			f.look()
			if got := f.accounts.sendable().configured().IDs(); !slices.Equal(got, tt.wantSendable) {
				t.Errorf("requests can go out on %q, want %q", got, tt.wantSendable)
			}
			if work, _ := f.accounts.byID("work"); work.token().Reveal() != tt.wantWork {
				t.Errorf("work holds %q, want %q", work.token().Reveal(), tt.wantWork)
			}
			if _, routed := f.accounts.byToken(workToken, start); routed != tt.wantWorkRouted {
				t.Errorf("a request carrying work's token as it was is routed as an account's: %v, want %v", routed, tt.wantWorkRouted)
			}
			if tt.wantLog != nil && !log.Has(tt.wantLog...) {
				t.Errorf("log reads\n%s\nwant a line with %q", log, tt.wantLog)
			}
			if tt.wantLog == nil && log.Has("component=router") {
				t.Errorf("log reads\n%s\nwant nothing of the router's", log)
			}
			if (f.kept > 0) != tt.wantKept || (f.replanned > 0) != tt.wantReplanned {
				t.Errorf("the state file heard of %d changes, and the schedule %d, want any: %v and %v", f.kept, f.replanned, tt.wantKept, tt.wantReplanned)
			}
			if !slices.Equal(f.renewed, tt.wantReplaced) {
				t.Errorf("heard %q go out on another token, want %q", f.renewed, tt.wantReplaced)
			}
			if !slices.Equal(f.regained, tt.wantGained) {
				t.Errorf("heard %q have a usable token again, want %q", f.regained, tt.wantGained)
			}
			if !slices.Equal(f.forgone, tt.wantLost) {
				t.Errorf("heard %q have no usable token, want %q", f.forgone, tt.wantLost)
			}
			checkNoToken(t, log)
		})
	}
}

func TestAnAccountLosesItsTokenOnlyOnceItsFileHoldsNoneTwoLooksInARow(t *testing.T) {
	tests := []struct {
		name   string
		caught tokenstest.Files
	}{
		{name: "emptied, as a writer does before it writes the token", caught: tokenstest.Files{"work": "", "side": sideToken}},
		{name: "gone", caught: tokenstest.Files{"side": sideToken}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			log := logstest.Capture(t)
			f := newTestTokenFiles(testTokens, tt.caught)
			work, _ := f.accounts.byID("work")
			for i, files := range []tokenstest.Files{tt.caught, testTokens, tt.caught} {
				f.files.set(files)
				f.look()
				if !work.hasToken() || work.token().Reveal() != workToken {
					t.Fatalf("at look %d, work has a token: %v, holding %q, want its own still: its file held it at the look before", i+1, work.hasToken(), work.token().Reveal())
				}
			}
			if f.kept > 0 || f.replanned > 0 || log.Has("level=INFO") {
				t.Errorf("log reads\n%s\nand the state file heard of %d changes, and the schedule %d, want none", log, f.kept, f.replanned)
			}
			missed := []string{"level=DEBUG", `msg="token file holds no usable token; the account keeps its own unless the next look finds none either"`, "account=work"}
			if !log.Has(missed...) {
				t.Errorf("log reads\n%s\nwant a line with %q", log, missed)
			}

			f.look()
			if work.hasToken() {
				t.Error("work, its token file holding none two looks in a row, has a token, want none")
			}
			lost := []string{"level=INFO", `msg="account has no usable token; nothing will go out on it until it's back"`, "account=work"}
			if !log.Has(lost...) {
				t.Errorf("log reads\n%s\nwant a line with %q", log, lost)
			}
			if f.kept == 0 || f.replanned == 0 {
				t.Errorf("the state file heard of %d changes, and the schedule %d, want both to hear work's token lost", f.kept, f.replanned)
			}
			checkNoToken(t, log)
		})
	}
}

func TestAnAccountWhoseTokenFileIsBackGoesOutOnWhatItHolds(t *testing.T) {
	log := logstest.Capture(t)
	f := newTestTokenFiles(testTokens, tokenstest.Files{"side": sideToken})
	f.look()
	f.look()
	work, _ := f.accounts.byID("work")
	if work.hasToken() || work.problem() != tokenstest.Missing("work").Error() {
		t.Fatalf("work, its token file gone, has a token: %v, or a problem of %q, want none, and why", work.hasToken(), work.problem())
	}

	f.files.set(testTokens)
	f.look()
	if !work.hasToken() || work.token().Reveal() != workToken || work.problem() != "" {
		t.Errorf("work, its token file back as it was, has a token: %v, holding %q, with a problem of %q, want %q alone", work.hasToken(), work.token().Reveal(), work.problem(), workToken)
	}
	if log.Has(`msg="token replaced; the one before still counts as the account's"`) {
		t.Errorf("log reads\n%s\nwant no token replaced: work's file is back as it was", log)
	}

	f.files.set(tokenstest.Files{"side": sideToken})
	f.look()
	f.look()
	f.files.set(tokenstest.Files{"work": renewedToken, "side": sideToken})
	f.look()
	if !work.hasToken() || work.token().Reveal() != renewedToken {
		t.Errorf("work, its token file back with another token, has a token: %v, holding %q, want %q", work.hasToken(), work.token().Reveal(), renewedToken)
	}
	if a, ok := f.accounts.byToken(workToken, start); !ok || a.ID != "work" {
		t.Errorf("a request carrying work's token as it was is routed as %q (%v), want work's: it counts as work's for a week", a.ID, ok)
	}
	for _, want := range [][]string{
		{"level=INFO", `msg="token replaced; the one before still counts as the account's"`, "account=work"},
		{"level=INFO", `msg="account has a usable token; requests can go out on it"`, "account=work"},
	} {
		if !log.Has(want...) {
			t.Errorf("log reads\n%s\nwant a line with %q", log, want)
		}
	}
	if n := strings.Count(log.String(), `msg="account has a usable token; requests can go out on it"`); n != 2 {
		t.Errorf("log reads\n%s\nwant work's token back twice, not %d times", log, n)
	}
	checkNoToken(t, log)
}

func TestAnAccountThatGoesOutOnAnotherTokenIsNoLongerHeldBackByTheRefusalOfItsLast(t *testing.T) {
	tests := []struct {
		name   string
		takeUp func(r *Router)
	}{
		{name: "as the router looks at the token files", takeUp: func(r *Router) { r.upkeep.tokens.look() }},
		{
			name: "as the upstream refuses the token a request went out on",
			takeUp: func(r *Router) {
				work, _ := r.accounts.byID("work")
				(&replay{p: r.proxy, ex: &exchange{account: work}, sent: work.token()}).renewed()
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clock := &testClock{now: start}
			files := &changingFiles{files: testTokens}
			r := newTestRouterReading(t, clock.read, &stubProber{}, files.read)
			until := start.Add(refusedFor)
			r.state.refuse("work", http.StatusUnauthorized, someRequest, r.state.mark())
			r.state.forbid("work", "opus", http.StatusForbidden, someRequest)
			r.recent.hear(Refused{Account: "work", Status: http.StatusUnauthorized, Until: until, Request: someRequest})
			r.recent.hear(Refused{Account: "work", Status: http.StatusForbidden, Family: "opus", Until: until, Request: someRequest})
			tt.takeUp(r)
			if work, _ := r.Status().Account("work"); work.Refused.Status != http.StatusUnauthorized {
				t.Fatalf("work's refusal is %+v, want its token's still: its file holds the token refused", work.Refused)
			}

			clock.now = start.Add(time.Minute)
			files.set(tokenstest.Files{"work": renewedToken, "side": sideToken})
			tt.takeUp(r)
			want := status.Refusal{Until: until, Status: http.StatusForbidden, Family: "opus"}
			if work, _ := r.Status().Account("work"); work.Refused != want {
				t.Errorf("work's refusal is %+v, want %+v: its token's gone with the token, and its opus requests' stands", work.Refused, want)
			}
			wantEvents := []status.Event{
				{ID: 2, At: start, Kind: status.EventRefused, Account: "work", Until: until, Status: http.StatusForbidden, Family: "opus"},
				{ID: 1, At: start, Kind: status.EventRefused, Account: "work", Until: start.Add(time.Minute), Status: http.StatusUnauthorized},
			}
			if got := r.Status().Events; !reflect.DeepEqual(got, wantEvents) {
				t.Errorf("the events are\n%+v\nwant\n%+v: the token's refusal ending as it lifted", got, wantEvents)
			}
		})
	}
}

func TestTokenFilesAreTakenUpForTheStateFile(t *testing.T) {
	f := newTestTokenFiles(testTokens, tokenstest.Files{"work": renewedToken, "side": sideToken})
	was := f.accounts.kept()

	f.look()
	kept := f.accounts.kept()
	if kept["work"].SHA256 != hash(renewedToken) {
		t.Errorf("the state file keeps work's token as %q, want the new one's hash", kept["work"].SHA256)
	}
	if former := kept["work"].Former; len(former) != 1 || former[0].SHA256 != was["work"].SHA256 || !former[0].ReplacedAt.Equal(start) {
		t.Errorf("the state file keeps work's former tokens as %+v, want the one before, replaced now", former)
	}

	f.files.set(tokenstest.Files{"side": sideToken})
	f.look()
	f.look()
	if got := f.accounts.kept()["work"]; !got.equal(kept["work"]) {
		t.Errorf("the state file keeps %+v of work, its token file gone, want %+v still: the tokens it had count as they did", got, kept["work"])
	}
}

type testTokenFiles struct {
	*tokenFiles
	files           *changingFiles
	kept, replanned int
	// By token, as the records beside the files say. A token without one has
	// none.
	records map[string]time.Time
	// renewed go out on another token, regained have one again, and forgone
	// have none.
	renewed, regained, forgone []string
}

// The files were read first as before has them, at start.
func newTestTokenFiles(before, after tokenstest.Files) *testTokenFiles {
	f := &testTokenFiles{files: &changingFiles{files: after}}
	f.tokenFiles = &tokenFiles{
		accounts: resolve(testConfigured, before.Read, unrecorded),
		read:     f.files.read,
		taken: func(id string, token tokens.Token) (time.Time, error) {
			return recordsOf(f.records)(id, token)
		},
		now:      at(start),
		kept:     func() { f.kept++ },
		sendable: func() { f.replanned++ },
		replaced: func(id string) { f.renewed = append(f.renewed, id) },
		gained:   func(id string) { f.regained = append(f.regained, id) },
		lost:     func(id string) { f.forgone = append(f.forgone, id) },
	}
	return f
}

type changingFiles struct {
	files tokenstest.Files
}

func (c *changingFiles) set(files tokenstest.Files) {
	c.files = files
}

func (c *changingFiles) read(id string) (tokens.Token, error) {
	return c.files.Read(id)
}

func checkNoToken(t *testing.T, log *logstest.Log) {
	t.Helper()
	for _, token := range []string{workToken, sideToken, renewedToken, personalToken} {
		if strings.Contains(log.String(), token) {
			t.Errorf("log reads\n%s\nwhich shows a token", log)
		}
	}
}
