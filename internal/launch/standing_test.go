package launch_test

import (
	"errors"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/logs/logstest"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/tokens"
	"github.com/leeovery/switchboard/internal/tokens/tokenstest"
)

const (
	personalToken = "test-token-personal"
	renewedToken  = "test-token-work-renewed"
)

var everyToken = tokenstest.Files{"work": workToken, "personal": personalToken, "side": sideToken}

var docBuilt = time.Date(2026, 11, 17, 15, 0, 0, 0, time.UTC)

// An account that stands doesn't name has a token and nothing holding it back.
func (r *fakeRouter) routing(ids []string, stands map[string]status.Account) *fakeRouter {
	r.doc = status.Document{GeneratedAt: docBuilt}
	for _, id := range ids {
		a, given := stands[id]
		if !given {
			a = status.Account{TokenSet: true}
		}
		a.ID, a.Label = id, id
		r.doc.Accounts = append(r.doc.Accounts, a)
	}
	return r
}

func readRefused(refused quota.ReadRefusal) status.Account {
	return status.Account{TokenSet: true, RefusedRead: refused}
}

// Each hold is on the token everyToken gives the account. On any other token
// there's none.
type keptHolds struct {
	held  map[string]router.KeptHold
	reads int
}

func (k *keptHolds) of(id string, token tokens.Token) router.KeptHold {
	k.reads++
	if token.Reveal() != everyToken[id] {
		return router.KeptHold{}
	}
	return k.held[id]
}

func TestClaudeCodesOwnTokenPassesOverAnAccountTheRouterHoldsBack(t *testing.T) {
	ended := map[string]status.Account{"work": readRefused(quota.SubscriptionEnded)}
	everyEnded := map[string]status.Account{
		"work": readRefused(quota.SubscriptionEnded), "personal": readRefused(quota.TokenRefused), "side": readRefused(quota.SubscriptionEnded),
	}
	keptEnded := map[string]router.KeptHold{"work": {RefusedRead: quota.SubscriptionEnded}}
	all := []string{"work", "personal", "side"}
	tests := []struct {
		name string
		// nil routes means every account. If down, kept is used in place of
		// routes and stands.
		down   bool
		routes []string
		stands map[string]status.Account
		kept   map[string]router.KeptHold
		docErr error
		// nil means everyToken.
		tokens  tokenstest.Files
		account string
		want    string
	}{
		{name: "routed, the primary's", want: workToken},
		{name: "routed, the primary's subscription ended: the first held back by nothing", stands: ended, want: personalToken},
		{name: "routed, the primary's read's token refused: the first held back by nothing", stands: map[string]status.Account{"work": readRefused(quota.TokenRefused)}, want: personalToken},
		{
			name:   "routed, the primary's token refused on a request: the first held back by nothing",
			stands: map[string]status.Account{"work": {TokenSet: true, Refused: status.Refusal{Until: docBuilt.Add(10 * time.Minute), Status: 401}}},
			want:   personalToken,
		},
		{
			name:   "routed, a model family refused on the primary: the primary's",
			stands: map[string]status.Account{"work": {TokenSet: true, Refused: status.Refusal{Until: docBuilt.Add(10 * time.Minute), Status: 403, Family: "opus"}}},
			want:   workToken,
		},
		{name: "routed, the primary's token another subscription's: the first held back by nothing", stands: map[string]status.Account{"work": {TokenForeign: true}}, want: personalToken},
		{name: "routed, the router without a usable token for the primary: the first held back by nothing", stands: map[string]status.Account{"work": {}}, want: personalToken},
		{name: "routed, the primary held, pinned: the pinned account's", stands: ended, account: "side", want: sideToken},
		{
			name:    "routed, the primary and the pinned account held: the first held back by nothing",
			stands:  map[string]status.Account{"work": readRefused(quota.SubscriptionEnded), "side": readRefused(quota.TokenRefused)},
			account: "side",
			want:    personalToken,
		},
		{name: "routed, the primary not routed yet: the first the router routes", routes: []string{"personal", "side"}, want: personalToken},
		{name: "routed, the primary not routed yet, pinned: the pinned account's", routes: []string{"personal", "side"}, account: "side", want: sideToken},
		{name: "routed, the primary held, pinned to an account not routed yet: the first the router routes", routes: []string{"work", "personal"}, stands: ended, account: "side", want: personalToken},
		{name: "routed, every account held: the primary's, as if nothing were known", stands: everyEnded, want: workToken},
		{name: "routed, every account held, pinned: the primary's, as if nothing were known", stands: everyEnded, account: "side", want: workToken},
		{
			name:    "routed, every account held, the primary without a token, pinned: the pinned account's, as if nothing were known",
			stands:  everyEnded,
			tokens:  tokenstest.Files{"personal": personalToken, "side": sideToken},
			account: "side",
			want:    sideToken,
		},
		{
			name:   "routed, every account held, the primary without a token: the first with one, as if nothing were known",
			stands: everyEnded,
			tokens: tokenstest.Files{"personal": personalToken, "side": sideToken},
			want:   personalToken,
		},
		{name: "routed, the router routing none: the primary's, as if nothing were known", routes: []string{}, want: workToken},
		{name: "routed, a refusal this build doesn't know: the primary's", stands: map[string]status.Account{"work": readRefused("something_new")}, want: workToken},
		{name: "routed, the router's document not to be had: the primary's", stands: ended, docErr: errors.New("no answer within 5s"), want: workToken},
		{name: "routed, the primary held, the first held back by nothing without a token: the next", stands: ended, tokens: tokenstest.Files{"work": workToken, "side": sideToken}, want: sideToken},
		{name: "direct, the primary's", down: true, want: workToken},
		{name: "direct, the primary's read kept refused: the first kept by nothing", down: true, kept: keptEnded, want: personalToken},
		{name: "direct, the primary's token kept as another subscription's: the first kept by nothing", down: true, kept: map[string]router.KeptHold{"work": {Foreign: true}}, want: personalToken},
		{
			name:   "direct, the primary's read kept refused on a token since replaced: the primary's new one",
			down:   true,
			kept:   keptEnded,
			tokens: tokenstest.Files{"work": renewedToken, "personal": personalToken, "side": sideToken},
			want:   renewedToken,
		},
		{name: "direct, pinned to an account kept refused: the pinned account's, as asked", down: true, kept: map[string]router.KeptHold{"side": {RefusedRead: quota.SubscriptionEnded}}, account: "side", want: sideToken},
		{
			name: "direct, every account kept held: the primary's, as if nothing were known",
			down: true,
			kept: map[string]router.KeptHold{"work": {RefusedRead: quota.SubscriptionEnded}, "personal": {Foreign: true}, "side": {RefusedRead: quota.TokenRefused}},
			want: workToken,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t)
			routes, files := tt.routes, tt.tokens
			if routes == nil {
				routes = all
			}
			if files == nil {
				files = everyToken
			}
			rt := healthy().routing(routes, tt.stands)
			rt.docErr = tt.docErr
			if tt.down {
				rt = notRunning()
			}
			kept := &keptHolds{held: tt.kept}
			r := route(rt, tt.account)
			r.Document, r.Held, r.Token = rt.Status, kept.of, files.Read

			if err := h.launcher.Run(t.Context(), r, nil); err != nil {
				t.Fatalf("Run() error = %v", err)
			}
			if got := h.environment(t)["CLAUDE_CODE_OAUTH_TOKEN"]; got != tt.want {
				t.Errorf("started on %q, want %q", got, tt.want)
			}
			switch {
			case tt.down && len(rt.docsOf) > 0:
				t.Errorf("with the router down, its document asked for, of the pools %q, want none", rt.docsOf)
			case !tt.down && !slices.Equal(rt.docsOf, []string{""}):
				t.Errorf("routed, the router's document asked for of the pools %q, want once, of none, as without pools", rt.docsOf)
			case !tt.down && kept.reads > 0:
				t.Errorf("routed, the state file read %d times, want none: the router says how the accounts stand", kept.reads)
			}
		})
	}
}

func TestALaunchWaitsASecondAtMostForTheRoutersDocument(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		rt := healthy().routing([]string{"work", "personal", "side"}, map[string]status.Account{"work": readRefused(quota.SubscriptionEnded)})
		rt.docWait = time.Minute
		r := route(rt, "")
		r.Document, r.Token = rt.Status, everyToken.Read

		began := time.Now()
		if err := h.launcher.Run(t.Context(), r, nil); err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		if waited := time.Since(began); waited > time.Second {
			t.Errorf("the launch waited %s on the router, want a second at most", waited)
		}
		if got := h.environment(t)["CLAUDE_CODE_OAUTH_TOKEN"]; got != workToken {
			t.Errorf("started on %q, want %q, the primary's, as if nothing were known", got, workToken)
		}
	})
}

func TestPassingOverAnAccountForClaudeCodesOwnTokenSaysWhyInTheLog(t *testing.T) {
	failed := "HTTP 503 · overloaded"
	refused := status.Refusal{Until: docBuilt.Add(10 * time.Minute), Status: 401}
	tests := []struct {
		name   string
		down   bool
		routes []string
		stands map[string]status.Account
		kept   map[string]router.KeptHold
		want   []string
	}{
		{
			name:   "not routed yet",
			routes: []string{"personal", "side"},
			want:   []string{"level=INFO", `msg="passing over an account for Claude Code's own token"`, "account=work", `chosen="the primary"`, `reason="the router doesn't route it yet"`},
		},
		{
			name:   "its read refused",
			stands: map[string]status.Account{"work": {TokenSet: true, RefusedRead: quota.SubscriptionEnded, Error: failed}},
			want:   []string{"level=INFO", `msg="passing over an account for Claude Code's own token"`, "account=work", `reason="its last read was refused (subscription_ended)"`},
		},
		{
			name:   "its token refused on a request",
			stands: map[string]status.Account{"work": {TokenSet: true, Refused: refused, Error: failed}},
			want:   []string{"level=INFO", "account=work", `reason="the upstream refused its token"`},
		},
		{
			name:   "its token another subscription's",
			stands: map[string]status.Account{"work": {TokenForeign: true, Error: failed}},
			want:   []string{"level=INFO", "account=work", `reason="its token is another subscription's"`},
		},
		{
			name:   "no usable token at the router",
			stands: map[string]status.Account{"work": {Error: failed}},
			want:   []string{"level=INFO", "account=work", `reason="the router has no usable token for it"`},
		},
		{
			name: "its read kept refused",
			down: true,
			kept: map[string]router.KeptHold{"work": {RefusedRead: quota.SubscriptionEnded}},
			want: []string{"level=INFO", "account=work", `reason="the router kept its last read refused (subscription_ended)"`},
		},
		{
			name: "its token kept another subscription's",
			down: true,
			kept: map[string]router.KeptHold{"work": {Foreign: true}},
			want: []string{"level=INFO", "account=work", `reason="the router kept its token as another subscription's"`},
		},
		{
			name:   "every account passed over",
			routes: []string{},
			want:   []string{"level=WARN", `msg="every account Claude Code could start on is passed over; starting as if nothing held any back"`, "account=work", `chosen="the primary"`},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			log := logstest.Capture(t)
			h := newHarness(t)
			routes := tt.routes
			if routes == nil {
				routes = []string{"work", "personal", "side"}
			}
			rt := healthy().routing(routes, tt.stands)
			if tt.down {
				rt = notRunning()
			}
			kept := &keptHolds{held: tt.kept}
			r := route(rt, "")
			r.Document, r.Held, r.Token = rt.Status, kept.of, everyToken.Read

			if err := h.launcher.Run(t.Context(), r, nil); err != nil {
				t.Fatalf("Run() error = %v", err)
			}
			if !log.Has(tt.want...) {
				t.Errorf("log reads\n%s\nwant a line with %q", log, tt.want)
			}
		})
	}
}

func TestRunUnreadPassesOverAnAccountTheRouterHoldsBack(t *testing.T) {
	h := newHarness(t, "HOME=/home/tester")
	rt := healthy().naming("side", accounts...)
	rt.doc.Accounts[2].RefusedRead = quota.SubscriptionEnded

	if err := h.launcher.RunUnread(t.Context(), unreadRoute(rt, ""), nil, errUnread); err != nil {
		t.Fatalf("RunUnread() error = %v", err)
	}
	if got := h.environment(t)["CLAUDE_CODE_OAUTH_TOKEN"]; got != workToken {
		t.Errorf("started on %q, want %q: side, the router's primary, held back, work the first with a usable token", got, workToken)
	}
	if !slices.Equal(rt.docsOf, []string{""}) {
		t.Errorf("the router's document asked for of the pools %q, want once, of none", rt.docsOf)
	}
}

func TestRunStartsOnAnAccountOfThePoolTheRouterRoutes(t *testing.T) {
	before := pooledConfig()
	cfg := pooledConfig()
	cfg.Accounts[3].Primary = false
	cfg.Accounts = append(cfg.Accounts, config.Account{ID: "acme3", Label: "Acme 3", Pool: acmePool.ID, Primary: true})
	tests := []struct {
		name     string
		dir      string
		wantPool string
		want     string
	}{
		{name: "in the pool with a new primary", dir: acmeDir, wantPool: acmePool.ID, want: acme1Token},
		{name: "in another pool", dir: elsewhere, wantPool: defaultPool.ID, want: workToken},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t)
			h.launcher.Dir = tt.dir
			rt := knowing(before)
			var routes []string
			for _, a := range before.Accounts.InPool(tt.wantPool) {
				routes = append(routes, a.ID)
			}
			rt.routing(routes, nil)
			r := pooledRoute(cfg, rt, "")
			r.Document = rt.Status
			r.Token = tokenstest.Files{"work": workToken, "acme1": acme1Token, "acme2": acme2Token, "acme3": "test-token-acme3"}.Read

			if err := h.launcher.Run(t.Context(), r, nil); err != nil {
				t.Fatalf("Run() error = %v", err)
			}
			if got := h.environment(t)["CLAUDE_CODE_OAUTH_TOKEN"]; got != tt.want {
				t.Errorf("started on %q, want %q", got, tt.want)
			}
			if !slices.Equal(rt.docsOf, []string{tt.wantPool}) {
				t.Errorf("the router's document asked for of the pools %q, want once, of %q, the session's", rt.docsOf, tt.wantPool)
			}
		})
	}
}
