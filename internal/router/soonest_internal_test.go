package router

import (
	"cmp"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/logs/logstest"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/readings"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/tokens/tokenstest"
)

// used is the window with the given key, used as given, resetting after left.
func used(key string, share float64, left time.Duration) quota.Window {
	return quota.Window{Key: key, Label: claude.WindowLabel(key), Utilization: share, ResetsAt: start.Add(left), Status: quota.StatusAllowed}
}

// spent is the window with the given key, used up, resetting after left.
func spent(key string, left time.Duration) quota.Window {
	w := used(key, 1, left)
	w.Status = quota.StatusRejected
	return w
}

// unresetting is w, when it resets not given.
func unresetting(w quota.Window) quota.Window {
	w.ResetsAt = time.Time{}
	return w
}

// apiClaims are the API's names for the windows in its representative claim.
var apiClaims = map[string]string{"5h": "five_hour", "7d": "seven_day", "7d_oi": "seven_day_overage_included"}

// limitHeader is the header of the 429 the API gives an account at its limit
// in windows: its claim is the window rejected that resets last.
func limitHeader(windows ...quota.Window) http.Header {
	h := http.Header{}
	h.Set("Anthropic-Ratelimit-Unified-Status", "rejected")
	h.Set("Anthropic-Ratelimit-Unified-Overage-Status", "rejected")
	h.Set("Anthropic-Ratelimit-Unified-Overage-Disabled-Reason", "org_level_disabled")
	h.Set("Request-Id", "req_test")
	var last quota.Window
	for _, w := range windows {
		prefix := "Anthropic-Ratelimit-Unified-" + w.Key + "-"
		h.Set(prefix+"Utilization", strconv.FormatFloat(w.Utilization, 'f', -1, 64))
		h.Set(prefix+"Status", string(w.Status))
		if !w.ResetsAt.IsZero() {
			h.Set(prefix+"Reset", strconv.FormatInt(w.ResetsAt.Unix(), 10))
		}
		if w.Status == quota.StatusRejected && !w.ResetsAt.Before(last.ResetsAt) {
			last = w
		}
	}
	h.Set("Anthropic-Ratelimit-Unified-Representative-Claim", apiClaims[last.Key])
	if !last.ResetsAt.IsZero() {
		h.Set("Anthropic-Ratelimit-Unified-Reset", strconv.FormatInt(last.ResetsAt.Unix(), 10))
		h.Set("Retry-After", strconv.Itoa(int(last.ResetsAt.Sub(start).Seconds())))
	}
	return h
}

// limitBody is the body the API gives with a limit.
const limitBody = `{"type":"error","error":{"type":"rate_limit_error","message":"This request would exceed your account's rate limit. Please try again later."}}`

// atLimit answers with the 429 the API gives an account at its limit in
// windows.
func atLimit(windows ...quota.Window) answer {
	return func(r *http.Request) *http.Response {
		return respond(r, http.StatusTooManyRequests, limitHeader(windows...), limitBody)
	}
}

// outRouter builds a router, its clock stopped at start, of work, personal and
// side, each with a token in tokens and the reserve given, in pools where
// they're given.
func outRouter(t *testing.T, tokens tokenstest.Files, pools config.Pools, reserves map[string]float64) *Router {
	t.Helper()
	return outRouterAt(t, at(start), tokens, pools, reserves)
}

// outRouterAt is outRouter on now's time.
func outRouterAt(t *testing.T, now func() time.Time, tokens tokenstest.Files, pools config.Pools, reserves map[string]float64) *Router {
	t.Helper()
	cfg := testConfig(now, &stubProber{}, tokens.Read)
	cfg.Accounts = slices.Clone(config.Accounts(testConfigured))
	if pools != nil {
		cfg.Accounts, cfg.Pools = pooledAccounts(), pools
	}
	for i := range cfg.Accounts {
		cfg.Accounts[i].Reserve = reserves[cfg.Accounts[i].ID]
	}
	return newTestRouterOf(t, cfg)
}

// readWindows has r read each account's windows as given, by its id, as a probe
// reads them: the Fable week on Fable alone.
func readWindows(r *Router, windows map[string][]quota.Window) {
	models := map[string][]string{"5h": {haiku, fable}, "7d": {haiku, fable}, "7d_oi": {fable}}
	for id, read := range windows {
		r.state.recordProbe(id, probed(models, read...), nil, r.state.mark(), readings.FromProbe)
	}
}

// answering has each account of r's upstream answer as given, by its id, and
// every other serve what it's sent.
func answering(r *Router, answers map[string]answer) *scriptedUpstream {
	upstream := &scriptedUpstream{answers: map[string][]answer{}}
	for id, token := range poolTokens {
		upstream.answers[token] = []answer{orServed(answers[id])}
	}
	r.proxy.transport = upstream
	return upstream
}

// limitTold is a limit as Claude Code reads it off a 429: what its message
// names, and when it says the limit resets, and waits till.
type limitTold struct {
	claim string
	reset time.Time
}

// checkTold checks that w is a 429 telling of the limit want, each part that
// gives a window or a time agreeing: the window claimed is rejected until
// then, and none rejected resets after.
func checkTold(t *testing.T, w *httptest.ResponseRecorder, want limitTold) {
	t.Helper()
	h := w.Header()
	if w.Code != http.StatusTooManyRequests || w.Body.String() != limitBody {
		t.Fatalf("answered %d %s, want a 429 with the upstream's own message", w.Code, w.Body)
	}
	seconds, _ := strconv.ParseInt(h.Get("Anthropic-Ratelimit-Unified-Reset"), 10, 64)
	if got := (limitTold{claim: h.Get("Anthropic-Ratelimit-Unified-Representative-Claim"), reset: time.Unix(seconds, 0).UTC()}); got != want {
		t.Errorf("the client is told of %+v, want %+v", got, want)
	}
	if got, want := h.Get("Retry-After"), strconv.Itoa(int(want.reset.Sub(start).Seconds())); got != want {
		t.Errorf("Retry-After = %q, want %q, till the reset", got, want)
	}
	if h.Get("Anthropic-Ratelimit-Unified-Status") != "rejected" || h.Get("Request-Id") != "req_test" ||
		h.Get("Anthropic-Ratelimit-Unified-Overage-Disabled-Reason") != "org_level_disabled" {
		t.Errorf("the answer's header is %v, want its status rejected, and the rest as the upstream gave it", h)
	}
	for _, window := range claude.ParseUsage(h).Windows {
		if claimed := apiClaims[window.Key] == want.claim; claimed && (window.Status != quota.StatusRejected || !window.ResetsAt.Equal(want.reset)) {
			t.Errorf("the window claimed reads %+v, want it rejected until %v", window, want.reset)
		}
		if window.Status == quota.StatusRejected && window.ResetsAt.After(want.reset) {
			t.Errorf("a window is rejected until %v, after the reset told, %v", window.ResetsAt, want.reset)
		}
	}
}

func TestWithEveryAccountOutTheClientIsToldWhenTheFirstCanTakeTheRequest(t *testing.T) {
	// The request is on work's token, so it goes to work where none has room.
	// Where they have, work's week most needs using, then side's, then
	// personal's.
	room := map[string][]quota.Window{
		"work":     {used("5h", 0.5, 4*time.Hour), used("7d", 0.5, day)},
		"side":     {used("5h", 0.5, 4*time.Hour), used("7d", 0.5, 3*day)},
		"personal": {used("5h", 0.5, 4*time.Hour), used("7d", 0.5, 5*day)},
	}
	workOut := []quota.Window{used("5h", 0.5, 4*time.Hour), spent("7d", 5*day)}
	tests := []struct {
		name string
		// model is the one the request asks for, Opus where it's "".
		model string
		// tokenless is the account without a token, "" for none, and reserves
		// what's kept back on each.
		tokenless string
		reserves  map[string]float64
		// read is each account's windows as last read, refused those that
		// refused the request lately, and answers what each answers with.
		read     map[string][]quota.Window
		refused  []string
		answers  map[string]answer
		wantSent []string
		want     limitTold
	}{
		{
			name: "replayed across them all, the soonest neither the first tried nor the last",
			read: room,
			answers: map[string]answer{
				"work":     atLimit(workOut...),
				"side":     atLimit(spent("5h", 4*time.Hour), used("7d", 0.6, 3*day)),
				"personal": atLimit(used("5h", 0.5, 4*time.Hour), spent("7d", 4*day)),
			},
			wantSent: []string{"work", "side", "personal"},
			want:     limitTold{claim: "five_hour", reset: start.Add(4 * time.Hour)},
		},
		{
			name: "no room anywhere, the soonest never tried",
			read: map[string][]quota.Window{
				"work":     workOut,
				"side":     {used("5h", 0.5, 4*time.Hour), spent("7d", 3*day)},
				"personal": {used("5h", 0.5, 4*time.Hour), spent("7d", 10*time.Hour)},
			},
			answers:  map[string]answer{"work": atLimit(workOut...)},
			wantSent: []string{"work"},
			want:     limitTold{claim: "seven_day", reset: start.Add(10 * time.Hour)},
		},
		{
			name: "replayed where there was room, the soonest never tried",
			read: map[string][]quota.Window{
				"work":     room["work"],
				"side":     room["side"],
				"personal": {spent("5h", 2*time.Hour), used("7d", 0.5, 5*day)},
			},
			answers:  map[string]answer{"work": atLimit(workOut...), "side": atLimit(spent("7d", 3*day))},
			wantSent: []string{"work", "side"},
			want:     limitTold{claim: "five_hour", reset: start.Add(2 * time.Hour)},
		},
		{
			name: "one at its session's limit and its week's, back when its week is",
			read: map[string][]quota.Window{
				"work":     workOut,
				"side":     {spent("5h", time.Hour), spent("7d", 4*day)},
				"personal": {used("5h", 0.5, 4*time.Hour), spent("7d", 2*day)},
			},
			answers:  map[string]answer{"work": atLimit(workOut...)},
			wantSent: []string{"work"},
			want:     limitTold{claim: "seven_day", reset: start.Add(2 * day)},
		},
		{
			name:     "one held back by its reserve, back when it's let go",
			reserves: map[string]float64{"side": 0.1},
			read: map[string][]quota.Window{
				"work":     workOut,
				"side":     {used("5h", 0.5, 4*time.Hour), used("7d", 0.95, day)},
				"personal": {used("5h", 0.5, 4*time.Hour), spent("7d", 2*day)},
			},
			answers:  map[string]answer{"work": atLimit(workOut...)},
			wantSent: []string{"work"},
			want:     limitTold{claim: "seven_day", reset: start.Add(day)},
		},
		{
			name: "one that refused the request lately, not counted",
			read: map[string][]quota.Window{
				"work":     workOut,
				"side":     {spent("5h", time.Hour), used("7d", 0.5, 3*day)},
				"personal": {used("5h", 0.5, 4*time.Hour), spent("7d", 2*day)},
			},
			refused:  []string{"side"},
			answers:  map[string]answer{"work": atLimit(workOut...)},
			wantSent: []string{"work"},
			want:     limitTold{claim: "seven_day", reset: start.Add(2 * day)},
		},
		{
			name: "one that refuses the request itself, not counted: the limit held back for it tells of the soonest",
			read: room,
			answers: map[string]answer{
				"work":     atLimit(workOut...),
				"side":     atLimit(spent("7d", 3*day)),
				"personal": forbidden,
			},
			wantSent: []string{"work", "side", "personal"},
			want:     limitTold{claim: "seven_day", reset: start.Add(3 * day)},
		},
		{
			name:      "one without a token, not counted",
			tokenless: "personal",
			read: map[string][]quota.Window{
				"work":     workOut,
				"side":     {used("5h", 0.5, 4*time.Hour), spent("7d", 2*day)},
				"personal": {spent("5h", time.Hour), used("7d", 0.5, 3*day)},
			},
			answers:  map[string]answer{"work": atLimit(workOut...)},
			wantSent: []string{"work"},
			want:     limitTold{claim: "seven_day", reset: start.Add(2 * day)},
		},
		{
			name: "one whose reset isn't known, not counted",
			read: map[string][]quota.Window{
				"work":     workOut,
				"side":     {spent("5h", time.Hour), unresetting(spent("7d", 0))},
				"personal": {used("5h", 0.5, 4*time.Hour), spent("7d", 2*day)},
			},
			answers:  map[string]answer{"work": atLimit(workOut...)},
			wantSent: []string{"work"},
			want:     limitTold{claim: "seven_day", reset: start.Add(2 * day)},
		},
		{
			name:  "a Fable request, by the Fable weeks",
			model: fable,
			read: map[string][]quota.Window{
				"work":     {used("7d", 0.5, 2*day), spent("7d_oi", 5*day)},
				"side":     {spent("5h", time.Hour), used("7d", 0.5, 2*day), spent("7d_oi", 4*day)},
				"personal": {used("7d", 0.5, 2*day), spent("7d_oi", 3*day)},
			},
			answers:  map[string]answer{"work": atLimit(used("7d", 0.5, 2*day), spent("7d_oi", 5*day))},
			wantSent: []string{"work"},
			want:     limitTold{claim: "seven_day_overage_included", reset: start.Add(3 * day)},
		},
		{
			name: "an Opus request, whatever the Fable weeks read",
			read: map[string][]quota.Window{
				"work":     workOut,
				"side":     {spent("7d", 2*day), spent("7d_oi", 6*day)},
				"personal": {spent("7d", 3*day), spent("7d_oi", 3*day)},
			},
			answers:  map[string]answer{"work": atLimit(workOut...)},
			wantSent: []string{"work"},
			want:     limitTold{claim: "seven_day", reset: start.Add(2 * day)},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tokens := maps.Clone(poolTokens)
			delete(tokens, tt.tokenless)
			r := outRouter(t, tokens, nil, tt.reserves)
			readWindows(r, tt.read)
			forbidOpus(r, tt.refused...)
			upstream := answering(r, tt.answers)

			w := routeAsking(t.Context(), r, "one", `{"model":"`+cmp.Or(tt.model, opus)+`","max_tokens":1}`)

			if sent := upstream.sent(); !slices.Equal(sent, tt.wantSent) {
				t.Errorf("the request went out on %q, want %q", sent, tt.wantSent)
			}
			checkTold(t, w, tt.want)
		})
	}
}

// The API answers for the window that refused the request, whatever else holds
// its account back, so an answer's reset can come before its account is back.
func TestAnAnswerWhoseAccountIsHeldPastItsResetTellsOfTheSoonestAccount(t *testing.T) {
	// Every request is on side's token, and goes out there, its session spent
	// for two hours, as its answer says. A tenth of side is its reserve.
	sideOut := spent("5h", 2*time.Hour)
	tests := []struct {
		name string
		// week is side's week as last read, and personal's its week, spent.
		// Work's is spent for five days.
		week, personal quota.Window
		want           limitTold
	}{
		{
			name: "held by its reserve past another's reset: the other's",
			week: used("7d", 0.95, 4*day), personal: spent("7d", 3*day),
			want: limitTold{claim: "seven_day", reset: start.Add(3 * day)},
		},
		{
			name: "held by its reserve, and back before any other: its own, once it's let go",
			week: used("7d", 0.95, 4*day), personal: spent("7d", 6*day),
			want: limitTold{claim: "seven_day", reset: start.Add(4 * day)},
		},
		{
			name: "at another limit past another's reset: the other's",
			week: spent("7d", 4*day), personal: spent("7d", 3*day),
			want: limitTold{claim: "seven_day", reset: start.Add(3 * day)},
		},
		{
			name: "at another limit, and back before any other: its own, once both are over",
			week: spent("7d", 4*day), personal: spent("7d", 6*day),
			want: limitTold{claim: "seven_day", reset: start.Add(4 * day)},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := outRouter(t, poolTokens, nil, map[string]float64{"side": 0.1})
			readWindows(r, map[string][]quota.Window{"work": {spent("7d", 5*day)}, "side": {sideOut, tt.week}, "personal": {tt.personal}})
			upstream := answering(r, map[string]answer{"side": atLimit(sideOut)})

			w := routeIn(t, r, sideToken, "one", "", nil)

			if sent := upstream.sent(); !slices.Equal(sent, []string{"side"}) {
				t.Fatalf("the request went out on %q, want side alone", sent)
			}
			checkTold(t, w, tt.want)
		})
	}
}

// Where it isn't known when the answer's own account can take the request, its
// answer's reset is the latest its client is told of: another account's sooner
// one takes its place, and a later one never does.
func TestAnAnswerWhoseAccountIsBackAtATimeUnknownIsNeverToldOfALaterReset(t *testing.T) {
	side := []quota.Window{used("5h", 0.5, 4*time.Hour), spent("7d", 6*day)}
	tests := []struct {
		name string
		// work is work's windows as last read, and answered those its answer
		// gives, refusing set where another request finds its token refused
		// meanwhile. Side's are as given, and personal refuses the request
		// where it's tried.
		work, answered, side []quota.Window
		refusing             bool
		wantSent             []string
		// want is what the client is told of, zero for the answer as it came.
		want limitTold
	}{
		{name: "its reset two seconds past", answered: []quota.Window{spent("5h", -2*time.Second)}, side: side, wantSent: []string{"work"}},
		{name: "its reset now", answered: []quota.Window{spent("5h", 0)}, side: side, wantSent: []string{"work"}},
		{name: "its reset two seconds on, which is known", answered: []quota.Window{spent("5h", 2*time.Second)}, side: side, wantSent: []string{"work"}},
		{
			name: "its week spent till a time unknown", side: side, wantSent: []string{"work"},
			work: []quota.Window{unresetting(spent("7d", 0))}, answered: []quota.Window{spent("5h", 3*time.Hour)},
		},
		{
			name: "its week spent till a time unknown, another account back sooner", side: []quota.Window{spent("7d", 2*time.Hour)}, wantSent: []string{"work"},
			work: []quota.Window{unresetting(spent("7d", 0))}, answered: []quota.Window{spent("5h", 3*time.Hour)},
			want: limitTold{claim: "seven_day", reset: start.Add(2 * time.Hour)},
		},
		{name: "its token refused meanwhile", answered: []quota.Window{spent("5h", 3*time.Hour)}, side: side, refusing: true, wantSent: []string{"work"}},
		{
			name:     "its answer held back while another was tried at its limit, whose reset is known",
			work:     []quota.Window{used("7d", 0.5, day)},
			answered: []quota.Window{spent("5h", 0)}, side: []quota.Window{used("7d", 0.5, 3*day)},
			wantSent: []string{"work", "side", "personal"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := outRouter(t, poolTokens, nil, nil)
			personal := []quota.Window{spent("7d", 6*day)}
			if len(tt.wantSent) > 1 {
				personal = []quota.Window{used("7d", 0.5, 5*day)}
			}
			work := append([]quota.Window{used("5h", 0.5, time.Hour)}, tt.work...)
			readWindows(r, map[string][]quota.Window{"work": work, "side": tt.side, "personal": personal})
			upstream := answering(r, map[string]answer{
				"work": func(req *http.Request) *http.Response {
					if tt.refusing {
						r.state.refuse("work", http.StatusUnauthorized, someRequest, r.state.mark())
					}
					return atLimit(tt.answered...)(req)
				},
				"side":     atLimit(spent("7d", 3*day)),
				"personal": forbidden,
			})

			w := route(t.Context(), r, "one")

			if sent := upstream.sent(); !slices.Equal(sent, tt.wantSent) {
				t.Fatalf("the request went out on %q, want %q", sent, tt.wantSent)
			}
			if tt.want != (limitTold{}) {
				checkTold(t, w, tt.want)
				return
			}
			if want := limitHeader(tt.answered...); w.Code != http.StatusTooManyRequests || !reflect.DeepEqual(w.Header(), want) {
				t.Errorf("answered %d with header\n%v\nwant the upstream's 429 as it came\n%v", w.Code, w.Header(), want)
			}
		})
	}
}

func TestALimitAnswerThatSaysTheSoonestOrNoResetGoesAsItCame(t *testing.T) {
	own := []quota.Window{used("5h", 0.5, 4*time.Hour), spent("7d", 2*day)}
	tests := []struct {
		name string
		// work and side are their windows as last read, and answered those the
		// one the request goes out on, work unless on says, answers with.
		work, side []quota.Window
		on         string
		answered   []quota.Window
	}{
		{name: "another back later", work: own, side: []quota.Window{spent("7d", 3*day)}, answered: own},
		{
			name: "another back at the same time", on: "side", answered: own,
			work: []quota.Window{spent("5h", 2*day), used("7d", 0.5, 3*day)}, side: []quota.Window{used("7d", 0.5, 2*day)},
		},
		{name: "another back at a time unknown", work: own, side: []quota.Window{unresetting(spent("7d", 0))}, answered: own},
		{name: "another never read", work: own, answered: own},
		{name: "its own reset not given, so another may be back later", work: own, side: []quota.Window{spent("7d", day)}, answered: []quota.Window{unresetting(spent("7d", 0))}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := outRouter(t, testTokens, nil, nil)
			readWindows(r, map[string][]quota.Window{"work": tt.work, "side": tt.side})
			on := cmp.Or(tt.on, "work")
			upstream := answering(r, map[string]answer{on: atLimit(tt.answered...)})

			w := route(t.Context(), r, "one")

			if sent := upstream.sent(); !slices.Equal(sent, []string{on}) {
				t.Fatalf("the request went out on %q, want %s alone", sent, on)
			}
			if want := limitHeader(tt.answered...); w.Code != http.StatusTooManyRequests || !reflect.DeepEqual(w.Header(), want) || w.Body.String() != limitBody {
				t.Errorf("answered %d %s with header\n%v\nwant the upstream's 429 as it came\n%v", w.Code, w.Body, w.Header(), want)
			}
		})
	}
}

func TestAnAnswerThatIsNoLimitGoesAsItCameWhateverIsKnownOfOthers(t *testing.T) {
	tests := []struct {
		name   string
		answer answer
	}{
		{name: "throttled, sent again in vain", answer: throttled("3")},
		{name: "a 429 refusing the request alone", answer: refusedAlone},
		{name: "a 500", answer: serverError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := outRouter(t, testTokens, nil, nil)
				readWindows(r, map[string][]quota.Window{"work": {used("7d", 0.5, 2*day)}, "side": {spent("5h", time.Hour), used("7d", 0.5, 2*day)}})
				answering(r, map[string]answer{"work": tt.answer})
				want := tt.answer(nil)

				w := route(t.Context(), r, "one")

				if w.Code != want.StatusCode || !reflect.DeepEqual(w.Header(), want.Header) || w.Body.String() != read(t, want.Body) {
					t.Errorf("answered %d %s with header %v, want the upstream's %d as it came, with %v", w.Code, w.Body, w.Header(), want.StatusCode, want.Header)
				}
			})
		})
	}
}

func TestAPoolsClientIsToldOfItsOwnAccountsAlone(t *testing.T) {
	// Default has work and side, and Acme personal, which is back first.
	out := map[string][]quota.Window{
		"work":     {spent("7d", 4*day)},
		"side":     {spent("7d", 2*day)},
		"personal": {spent("7d", day)},
	}
	for pool, want := range map[string]limitTold{
		defaultPool: {claim: "seven_day", reset: start.Add(2 * day)},
		acmePool:    {claim: "seven_day", reset: start.Add(day)},
	} {
		t.Run(pool, func(t *testing.T) {
			r := outRouter(t, poolTokens, testPools, nil)
			readWindows(r, out)
			answering(r, map[string]answer{"work": atLimit(out["work"]...), "side": atLimit(out["side"]...), "personal": atLimit(out["personal"]...)})

			checkTold(t, routeIn(t, r, tokenIn(pool), "one", pool, nil), want)
		})
	}
}

// A pin gives way at its account's limit, so a pinned session is told of
// every account in its pool, and the reserve of an account pinned is spent.
func TestAPinnedSessionIsToldOfTheSoonestInItsPool(t *testing.T) {
	workOut := []quota.Window{used("5h", 0.5, 4*time.Hour), spent("7d", 5*day)}
	tests := []struct {
		name string
		// own is the account the session is launched pinned to, and pinned
		// those the pool's pin names, none for "" and nil.
		own    string
		pinned []string
		// side is side's windows, a tenth of each its reserve. Personal's week
		// is spent for three days.
		side []quota.Window
		want limitTold
	}{
		{
			name: "pinned to an account back later than another", own: "work",
			side: []quota.Window{spent("7d", 2*day)},
			want: limitTold{claim: "seven_day", reset: start.Add(2 * day)},
		},
		{
			name: "its pool's pin naming accounts back later than another", pinned: []string{"work", "personal"},
			side: []quota.Window{spent("7d", 2*day)},
			want: limitTold{claim: "seven_day", reset: start.Add(2 * day)},
		},
		{
			name: "pinned to an account at its reserve in its week, back once its session is", own: "side",
			side: []quota.Window{spent("5h", 2*time.Hour), used("7d", 0.95, 4*day)},
			want: limitTold{claim: "five_hour", reset: start.Add(2 * time.Hour)},
		},
		{
			name: "its pool's pin naming that account", pinned: []string{"side"},
			side: []quota.Window{spent("5h", 2*time.Hour), used("7d", 0.95, 4*day)},
			want: limitTold{claim: "five_hour", reset: start.Add(2 * time.Hour)},
		},
		{
			name: "not pinned, that account back once its week is",
			side: []quota.Window{spent("5h", 2*time.Hour), used("7d", 0.95, 4*day)},
			want: limitTold{claim: "seven_day", reset: start.Add(3 * day)},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := outRouter(t, poolTokens, nil, map[string]float64{"side": 0.1})
			readWindows(r, map[string][]quota.Window{"work": workOut, "side": tt.side, "personal": {spent("7d", 3*day)}})
			if tt.pinned != nil {
				pinnedIn(t, r, "", status.Pin{Accounts: tt.pinned, Since: start})
			}
			upstream := answering(r, map[string]answer{"work": atLimit(workOut...)})

			w := routeIn(t, r, workToken, "one", "", map[string]string{PinHeader: tt.own})

			if sent := upstream.sent(); !slices.Equal(sent, []string{"work"}) {
				t.Errorf("the request went out on %q, want work, the client's", sent)
			}
			checkTold(t, w, tt.want)
		})
	}
}

func TestARequestWithNoRoomStillFindsALimitLiftedByHand(t *testing.T) {
	workOut := []quota.Window{spent("7d", 5*day)}
	r := outRouter(t, testTokens, nil, nil)
	readWindows(r, map[string][]quota.Window{"work": workOut, "side": {spent("7d", 2*day)}})
	upstream := answering(r, map[string]answer{"work": atLimit(workOut...)})
	checkTold(t, route(t.Context(), r, "one"), limitTold{claim: "seven_day", reset: start.Add(2 * day)})

	// Work's limit is reset by hand, which its answers alone show.
	answering(r, nil)
	r.proxy.transport = upstream
	upstream.answers[workToken] = []answer{served}

	w := route(t.Context(), r, "one")

	if w.Code != http.StatusOK || len(w.Header()) > 0 {
		t.Errorf("answered %d with header %v, want work's answer as it came", w.Code, w.Header())
	}
	if sent := upstream.sent(); !slices.Equal(sent, []string{"work", "work"}) {
		t.Errorf("the requests went out on %q, want work each time, though it had no room as last read", sent)
	}
}

func TestALimitLiftedSinceTheRequestMetItHasTheClientToldToComeBackAtOnce(t *testing.T) {
	r := outRouterAt(t, at(start.Add(300*time.Millisecond)), testTokens, nil, nil)
	readWindows(r, map[string][]quota.Window{"work": {used("7d", 0.5, day)}, "side": {used("7d", 0.5, 3*day)}})
	// Work, tried first, is reset by hand, as a probe of it reads, before
	// side, tried last, answers.
	answering(r, map[string]answer{
		"work": atLimit(spent("7d", day)),
		"side": func(req *http.Request) *http.Response {
			readWindows(r, map[string][]quota.Window{"work": {used("7d", 0.01, 7*day)}})
			return atLimit(spent("7d", 3*day))(req)
		},
	})

	w := route(t.Context(), r, "one")

	checkTold(t, w, limitTold{claim: "other", reset: start.Add(time.Second)})
}

func TestAnAnswerNamingAWindowResetByHandSinceTellsOfTheOthersItNames(t *testing.T) {
	r := outRouter(t, testTokens, nil, nil)
	readWindows(r, map[string][]quota.Window{"work": {used("5h", 0.5, time.Hour), used("7d", 0.5, 3*day)}, "side": {spent("7d", 6*day)}})
	// Work's week is reset by hand, as a probe reads it, before the request
	// sent there is answered: its session alone holds it.
	answering(r, map[string]answer{"work": func(req *http.Request) *http.Response {
		readWindows(r, map[string][]quota.Window{"work": {used("7d", 0.01, 3*day)}})
		return atLimit(spent("5h", time.Hour), spent("7d", 3*day))(req)
	}})

	w := route(t.Context(), r, "one")

	checkTold(t, w, limitTold{claim: "five_hour", reset: start.Add(time.Hour)})
}

func TestWhatTheRouterRecordsIsTheUpstreamsAnswerNotTheOneTold(t *testing.T) {
	log := logstest.Capture(t)
	workOut := []quota.Window{used("5h", 0.5, 4*time.Hour), spent("7d", 5*day)}
	r := outRouter(t, testTokens, nil, nil)
	readWindows(r, map[string][]quota.Window{"work": {used("7d", 0.5, 5*day)}, "side": {spent("5h", 2*time.Hour), used("7d", 0.6, 3*day)}})
	answering(r, map[string]answer{"work": atLimit(workOut...)})
	var events []Event
	r.proxy.emit = func(e Event) { events = append(events, e) }
	lines := keepingLedger(t, r)

	checkTold(t, route(t.Context(), r, "one"), limitTold{claim: "five_hour", reset: start.Add(2 * time.Hour)})

	doc := r.Status()
	work, _ := doc.Account("work")
	if got := r.state.usage["work"].latest(); !reflect.DeepEqual(got, workOut) {
		t.Errorf("work reads %+v, want %+v, as the upstream gave it", got, workOut)
	}
	if want := (status.Limit{ID: 1, Windows: []string{"7d"}, Until: start.Add(5 * day)}); !reflect.DeepEqual(work.Limit, want) {
		t.Errorf("work's limit = %+v, want %+v", work.Limit, want)
	}
	if want := []Event{LimitReached{Account: "work", Windows: []string{"7d"}, Until: start.Add(5 * day), Limit: 1}}; !reflect.DeepEqual(events, want) {
		t.Errorf("events = %+v, want %+v", events, want)
	}
	want := make(map[string]string)
	for name, values := range limitHeader(workOut...) {
		if limit, ok := strings.CutPrefix(strings.ToLower(name), "anthropic-ratelimit-unified-"); ok {
			want[limit] = values[0]
		}
	}
	if got := lines(); len(got) != 1 || got[0].Account != "work" || !reflect.DeepEqual(got[0].Limits, want) {
		t.Errorf("the ledger holds %+v, want one line, of work, its limits %v", got, want)
	}
	if !log.Has("level=INFO", `msg="telling of the soonest reset in the pool"`, "account=work") {
		t.Errorf("log reads\n%s\nwant it to say the client was told of the soonest reset", log)
	}
}

func TestTheSoonestLimitIsWhatHoldsTheRequestBackThere(t *testing.T) {
	// Each is what's known of work, for an Opus request it has been tried on.
	tests := []struct {
		name string
		read []quota.Window
		// limits are those work reached, each in the windows given, off each
		// of which it lifts as resets says, and told the reset the request's
		// own answer gave, zero for none. It's judged after since.
		limits []LimitReached
		resets map[string]time.Time
		told   time.Time
		after  time.Duration
		want   *quota.Limit
	}{
		{
			name:   "a limit that outlasts its windows' resets, in the window it names",
			read:   []quota.Window{spent("5h", time.Hour), used("7d", 0.5, 3*day)},
			limits: []LimitReached{{Windows: []string{"5h"}, Until: start.Add(2 * time.Hour)}},
			want:   &quota.Limit{Until: start.Add(2 * time.Hour), Window: "5h", Windows: []quota.Window{spent("5h", 2*time.Hour), used("7d", 0.5, 3*day)}},
		},
		{
			name:   "a limit its windows don't show, in the longest it names that counts the request",
			read:   []quota.Window{used("5h", 0.9, time.Hour), used("7d", 0.9, 3*day), used("7d_oi", 0.9, 3*day)},
			limits: []LimitReached{{Windows: []string{"5h", "7d", "7d_oi"}, Until: start.Add(3 * day)}},
			want:   &quota.Limit{Until: start.Add(3 * day), Window: "7d", Windows: []quota.Window{used("5h", 0.9, time.Hour), {Key: "7d", Label: "Week", Utilization: 0.9, ResetsAt: start.Add(3 * day), Status: quota.StatusRejected}}},
		},
		{
			name:   "a limit that names no window",
			read:   []quota.Window{used("7d", 0.9, 3*day)},
			limits: []LimitReached{{Until: start.Add(time.Hour)}},
			want:   &quota.Limit{Until: start.Add(time.Hour), Windows: []quota.Window{used("7d", 0.9, 3*day)}},
		},
		{
			name:   "a window spent past the limit's end",
			read:   []quota.Window{spent("5h", time.Hour), spent("7d", 3*day)},
			limits: []LimitReached{{Windows: []string{"5h", "7d"}, Until: start.Add(time.Hour)}},
			want:   &quota.Limit{Until: start.Add(3 * day), Window: "7d", Windows: []quota.Window{spent("5h", time.Hour), spent("7d", 3*day)}},
		},
		{
			name: "a window at its limit, though it doesn't read rejected, beside the last to reset",
			read: []quota.Window{used("5h", 1, time.Hour), spent("7d", 3*day)},
			want: &quota.Limit{Until: start.Add(3 * day), Window: "7d", Windows: []quota.Window{spent("5h", time.Hour), spent("7d", 3*day)}},
		},
		{
			name:   "none known, of a limit the upstream gave no end",
			read:   []quota.Window{used("7d", 0.9, 3*day)},
			limits: []LimitReached{{Windows: []string{"7d"}}},
		},
		{
			name:   "a window that's spent, of a limit the upstream gave no end",
			read:   []quota.Window{spent("7d", 3*day)},
			limits: []LimitReached{{Windows: []string{"7d"}}},
			want:   &quota.Limit{Until: start.Add(3 * day), Window: "7d", Windows: []quota.Window{spent("7d", 3*day)}},
		},
		{
			name:   "none known, of a limit in a window that doesn't count the request",
			read:   []quota.Window{used("7d", 0.9, 3*day), used("7d_oi", 0.9, 3*day)},
			limits: []LimitReached{{Windows: []string{"7d_oi"}, Until: start.Add(3 * day)}},
		},
		{
			name:   "the reset its own answer gave, of a limit in a window not known to count the request",
			read:   []quota.Window{used("7d", 0.9, 3*day), used("7d_oi", 0.9, 3*day)},
			limits: []LimitReached{{Windows: []string{"7d_oi"}, Until: start.Add(3 * day)}},
			told:   start.Add(3 * day),
			want:   &quota.Limit{Until: start.Add(3 * day), Windows: []quota.Window{used("7d", 0.9, 3*day)}},
		},
		{
			name:   "the reset its own answer gave, past what else is known to hold it",
			read:   []quota.Window{spent("5h", time.Hour), used("7d", 0.9, 3*day)},
			limits: []LimitReached{{Windows: []string{"5h"}, Until: start.Add(time.Hour)}},
			told:   start.Add(2 * time.Hour),
			want:   &quota.Limit{Until: start.Add(2 * time.Hour), Window: "5h", Windows: []quota.Window{spent("5h", 2*time.Hour), used("7d", 0.9, 3*day)}},
		},
		{
			name: "what holds it since its limit lifted, whatever its own answer gave",
			read: []quota.Window{spent("5h", time.Hour), used("7d", 0.01, 7*day)},
			told: start.Add(3 * day),
			want: &quota.Limit{Until: start.Add(time.Hour), Window: "5h", Windows: []quota.Window{spent("5h", time.Hour), used("7d", 0.01, 7*day)}},
		},
		{
			name:   "none known, of a limit in a window whose reset is a moment past, beside one that doesn't count the request",
			read:   []quota.Window{used("5h", 0.9, time.Hour), used("7d_oi", 0.9, 3*day)},
			limits: []LimitReached{{Windows: []string{"5h", "7d_oi"}, Until: start.Add(3 * day)}},
			resets: map[string]time.Time{"5h": start.Add(-time.Second), "7d_oi": start.Add(3 * day)},
		},
		{
			name:   "none left, its limit holding on in a window that doesn't count the request",
			read:   []quota.Window{spent("5h", time.Hour), used("7d", 0.9, 3*day), used("7d_oi", 0.9, 3*day)},
			limits: []LimitReached{{Windows: []string{"5h", "7d_oi"}, Until: start.Add(3 * day)}},
			resets: map[string]time.Time{"5h": start.Add(time.Hour), "7d_oi": start.Add(3 * day)},
			told:   start.Add(3 * day), after: time.Hour,
			want: &quota.Limit{Until: start.Add(time.Hour + time.Second), Windows: []quota.Window{{Key: "5h", Label: "Session"}, used("7d", 0.9, 3*day)}},
		},
		{
			name:   "a window spent since, whatever its own answer gave, its limit holding on in one that doesn't count the request",
			read:   []quota.Window{spent("5h", time.Hour), spent("7d", 2*day), used("7d_oi", 0.9, 3*day)},
			limits: []LimitReached{{Windows: []string{"5h", "7d_oi"}, Until: start.Add(3 * day)}},
			resets: map[string]time.Time{"5h": start.Add(time.Hour), "7d_oi": start.Add(3 * day)},
			told:   start.Add(3 * day), after: time.Hour,
			want: &quota.Limit{Until: start.Add(2 * day), Window: "7d", Windows: []quota.Window{{Key: "5h", Label: "Session"}, spent("7d", 2*day)}},
		},
		{
			name: "none left, its window reset since it was read: from the next second",
			read: []quota.Window{spent("7d", -time.Minute)},
			told: start.Add(3 * day),
			want: &quota.Limit{Until: start.Add(time.Second)},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newTestRouter(t, at(start), &stubProber{})
			readWindows(r, map[string][]quota.Window{"work": tt.read})
			for _, l := range tt.limits {
				reached := quota.Outcome{Verdict: quota.LimitReached, Rejected: l.Windows, LimitedUntil: l.Until, Resets: tt.resets}
				r.state.reachLimit("work", reached, r.state.mark())
			}

			got := r.state.view("", opus, start.Add(tt.after)).without([]Attempt{{Account: "work", Why: whyLimit, Until: tt.told}}).soonest()

			if tt.want == nil {
				if got != nil {
					t.Errorf("soonest() = %+v, want none known", got)
				}
				return
			}
			if want := (&Soonest{Limit: *tt.want, Of: []string{"work"}}); !reflect.DeepEqual(got, want) {
				t.Errorf("soonest() = %+v, want %+v", got, want)
			}
		})
	}
}

func TestAnAccountTheRequestLeftOtherwiseThanAtItsLimitIsntSoonest(t *testing.T) {
	r := newTestRouter(t, at(start), &stubProber{})
	readWindows(r, map[string][]quota.Window{"work": {used("7d", 0.5, 3*day)}})

	for _, why := range []string{whyNewToken, whyTokenless, whyRefused} {
		if got := r.state.view("", opus, start).without([]Attempt{{Account: "work", Why: why}}).soonest(); got != nil {
			t.Errorf("soonest() of an account that %s = %+v, want none known", why, got)
		}
	}
}
