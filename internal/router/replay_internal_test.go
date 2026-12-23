package router

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/logs/logstest"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/tokens/tokenstest"
)

func TestAThrottledRequestIsSentAgainOnItsAccountAfterAPause(t *testing.T) {
	tests := []struct {
		name string
		// Work's, in order.
		answers []answer
		// Never if zero.
		goneAfter time.Duration
		wantWait  time.Duration
		// Zero if the client has gone.
		wantStatus int
		wantSent   int
		wantLog    [][]string
	}{
		{
			name:       "after the wait the upstream asks for",
			answers:    []answer{throttled("3"), served},
			wantWait:   3 * time.Second,
			wantStatus: http.StatusOK,
			wantSent:   2,
			wantLog: [][]string{
				{"level=WARN", "msg=throttled", "account=work", "wait=3s"},
				{"level=INFO", "msg=replaying", "attempt=2", "from=work", "to=work", `why="was throttled"`},
				{"level=INFO", "msg=routed", "account=work", "status=200", "attempts=2"},
			},
		},
		{
			name:       "after two seconds when it asks for none",
			answers:    []answer{throttled(""), served},
			wantWait:   2 * time.Second,
			wantStatus: http.StatusOK,
			wantSent:   2,
			wantLog:    [][]string{{"level=WARN", "msg=throttled", "account=work", "wait=2s"}},
		},
		{
			name:       "after ten seconds at most",
			answers:    []answer{throttled("60"), served},
			wantWait:   10 * time.Second,
			wantStatus: http.StatusOK,
			wantSent:   2,
			wantLog:    [][]string{{"level=WARN", "msg=throttled", "account=work", "wait=10s"}},
		},
		{
			name:       "twice at most, after which the 429 is the client's",
			answers:    []answer{throttled("1"), throttled("1"), throttled("1"), served},
			wantWait:   2 * time.Second,
			wantStatus: http.StatusTooManyRequests,
			wantSent:   3,
			wantLog: [][]string{
				{"level=INFO", "msg=replaying", "attempt=3", "from=work", "to=work", `why="was throttled"`},
				{"level=WARN", `msg="still throttled; passing the answer on"`, "account=work", "attempts=3"},
				{"level=INFO", "msg=routed", "account=work", "status=429", "attempts=3"},
			},
		},
		{
			name:       "unless the client goes first",
			answers:    []answer{throttled("5"), served},
			goneAfter:  time.Second,
			wantWait:   time.Second,
			wantStatus: 0,
			wantSent:   1,
			wantLog:    [][]string{{"level=INFO", "msg=routed", "account=work", "status=0", "canceled=true"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				log := logstest.Capture(t)
				r := newTestRouter(t, at(start), &stubProber{})
				r.state.record("work", []quota.Window{session, laterWeek}, r.state.mark())
				r.state.record("side", []quota.Window{session, soonWeek}, r.state.mark())
				assign(r.sessions, key{session: "one", model: opus}, "", decision{account: "work", reason: reasonNew}, start)
				upstream := &scriptedUpstream{answers: map[string][]answer{workToken: tt.answers, sideToken: {served}}}
				r.proxy.transport = upstream

				began := time.Now()
				status := routeAlone(clientGoing(t, tt.goneAfter), r, "one")
				if waited := time.Since(began); waited != tt.wantWait {
					t.Errorf("the request took %v, want %v", waited, tt.wantWait)
				}
				if status != tt.wantStatus {
					t.Errorf("answered %d, want %d", status, tt.wantStatus)
				}
				counted := 1
				if tt.wantStatus == 0 {
					counted = 0
				}
				if got := r.health.report().Requests; got != counted {
					t.Errorf("the router's health counts %d requests, want %d: a request counts once it's answered", got, counted)
				}
				if got, want := upstream.sent(), slices.Repeat([]string{"work"}, tt.wantSent); !slices.Equal(got, want) {
					t.Errorf("the request went out on %q, want %q: throttling never moves it", got, want)
				}
				if got := r.sessions.lookup(key{session: "one", model: opus}).current; got.Account != "work" {
					t.Errorf("the session is on %s, want work, where it was", got.Account)
				}
				for _, want := range tt.wantLog {
					if !log.Has(want...) {
						t.Errorf("log reads\n%s\nwant a line with %q", log, want)
					}
				}
				if log.Has("msg=moved") {
					t.Errorf("log reads\n%s\nwant no move", log)
				}
			})
		})
	}
}

func TestEachAccountARequestMovesToThrottlesItAfresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newTestRouter(t, at(start), &stubProber{})
		r.state.record("work", []quota.Window{session, laterWeek}, r.state.mark())
		r.state.record("side", []quota.Window{session, soonWeek}, r.state.mark())
		assign(r.sessions, key{session: "one", model: opus}, "", decision{account: "work", reason: reasonNew}, start)
		upstream := &scriptedUpstream{answers: map[string][]answer{
			workToken: {throttled("1"), throttled("1"), limitHit},
			sideToken: {throttled("1"), throttled("1"), served},
		}}
		r.proxy.transport = upstream

		began := time.Now()
		status := routeAlone(t.Context(), r, "one")
		if waited := time.Since(began); waited != 4*time.Second {
			t.Errorf("the request took %v, want 4s: two pauses on each account", waited)
		}
		if status != http.StatusOK {
			t.Errorf("answered %d, want side's 200", status)
		}
		if got, want := upstream.sent(), []string{"work", "work", "work", "side", "side", "side"}; !slices.Equal(got, want) {
			t.Errorf("the request went out on %q, want %q", got, want)
		}
	})
}

const sideRenewed = "test-token-side-renewed"

func TestARequestToGoOutAgainOnItsAccountGoesElsewhereOnceTheRouterCanNoLongerSendOnIt(t *testing.T) {
	// As a reset by hand leaves the session.
	reset := session
	reset.Utilization = 0.02
	tests := []struct {
		name string
		// first is side's answer. holds has side's token file hold a token, and
		// found has a probe find that token to be another subscription's.
		first      func(r *Router, holds func(token string), found func()) answer
		workBarred bool
		wantStatus int
		wantSent   []string
	}{
		{
			name: "after a throttle, the token found another's in the wait, on another that takes it",
			first: func(_ *Router, _ func(string), found func()) answer {
				return func(req *http.Request) *http.Response {
					time.AfterFunc(throttleWait/2, found)
					return throttled("")(req)
				}
			},
			wantStatus: http.StatusOK, wantSent: []string{"side", "work"},
		},
		{
			name: "after a throttle, the token found another's in the wait, answered unsent where none other takes it",
			first: func(_ *Router, _ func(string), found func()) answer {
				return func(req *http.Request) *http.Response {
					time.AfterFunc(throttleWait/2, found)
					return throttled("")(req)
				}
			},
			workBarred: true, wantStatus: http.StatusServiceUnavailable, wantSent: []string{"side"},
		},
		{
			name: "for a new token, found another's once taken up as the request was out",
			first: func(r *Router, holds func(string), found func()) answer {
				return refusedAs(func() { holds(sideRenewed) }, r.upkeep.tokens.look, found)
			},
			wantStatus: http.StatusOK, wantSent: []string{"side", "work"},
		},
		{
			name: "after a reset by hand, the token found another's meanwhile",
			first: func(r *Router, _ func(string), found func()) answer {
				return func(req *http.Request) *http.Response {
					r.state.record("side", []quota.Window{reset, soonWeek}, r.state.mark())
					found()
					return sessionRejected(req)
				}
			},
			wantStatus: http.StatusOK, wantSent: []string{"side", "work"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				log := logstest.Capture(t)
				files := &changingFiles{files: testTokens}
				r := newTestRouterReading(t, at(start), &stubProber{}, files.read)
				r.state.record("work", []quota.Window{session, laterWeek}, r.state.mark())
				r.state.record("side", []quota.Window{session, soonWeek}, r.state.mark())
				assign(r.sessions, key{session: "one", model: opus}, "", decision{account: "side", reason: reasonNew}, start)
				if tt.workBarred {
					r.state.forbid("work", r.state.family(opus), http.StatusForbidden, someRequest)
				}
				side, _ := r.accounts.byID("side")
				holds := func(token string) { files.set(tokenstest.Files{"work": workToken, "side": token}) }
				found := func() { side.secret.disown(hash(side.token().Reveal()), true) }
				upstream := &scriptedUpstream{answers: map[string][]answer{sideToken: {tt.first(r, holds, found), served}, sideRenewed: {served}, workToken: {served}}}
				r.proxy.transport = upstream

				rec := route(t.Context(), r, "one")
				if rec.Code != tt.wantStatus {
					t.Errorf("answered %d, want %d", rec.Code, tt.wantStatus)
				}
				if got := upstream.sent(); !slices.Equal(got, tt.wantSent) {
					t.Errorf("the request went out on %q, want %q: never again on side's token, found another subscription's", got, tt.wantSent)
				}
				want := []string{"level=INFO", "msg=replaying", "from=side", "to=work", `why="has no usable token"`}
				if tt.workBarred {
					want = []string{"level=WARN", `msg="no account can take the request; answering 503"`, "account=side"}
					if fix := "account side: " + prose.ForeignTokenFix("side"); !strings.Contains(rec.Body.String(), fix) {
						t.Errorf("answered %s, want it to say %q", rec.Body, fix)
					}
				}
				if !log.Has(want...) {
					t.Errorf("log reads\n%s\nwant a line with %q", log, want)
				}
			})
		})
	}
}

func TestA429WithoutUsageHeadersIsTheClientsAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		log := logstest.Capture(t)
		r := newTestRouter(t, at(start), &stubProber{})
		r.state.record("work", []quota.Window{session, laterWeek}, r.state.mark())
		r.state.record("side", []quota.Window{session, soonWeek}, r.state.mark())
		assign(r.sessions, key{session: "one", model: opus}, "", decision{account: "work", reason: reasonNew}, start)
		upstream := scripted(refusedAlone, served)
		r.proxy.transport = upstream

		began := time.Now()
		rec := route(t.Context(), r, "one")
		if waited := time.Since(began); waited != 0 {
			t.Errorf("the request took %v, want no pause", waited)
		}
		if rec.Code != http.StatusTooManyRequests || rec.Header().Get("X-Should-Retry") != "true" || rec.Body.String() != refusedAloneBody {
			t.Errorf("answered %d, X-Should-Retry %q, %s, want work's 429 as it came", rec.Code, rec.Header().Get("X-Should-Retry"), rec.Body)
		}
		if got := upstream.sent(); !slices.Equal(got, []string{"work"}) {
			t.Errorf("the request went out on %q, want work alone: the 429 says nothing of work's quota", got)
		}
		if work, _ := r.Status().Account("work"); !work.Limit.Until.IsZero() || work.Refused.Status != 0 {
			t.Errorf("work's limit = %+v, refusal = %+v, want neither: the 429 says nothing against it", work.Limit, work.Refused)
		}
		if !log.Has("level=INFO", "msg=routed", "account=work", "status=429") {
			t.Errorf("log reads\n%s\nwant the request routed on work, answered 429", log)
		}
		for _, unwanted := range []string{"msg=throttled", "msg=replaying", "level=WARN", "attempts="} {
			if log.Has(unwanted) {
				t.Errorf("log reads\n%s\nwant no %q: the request went out once", log, unwanted)
			}
		}
	})
}

const rotatedToken = "test-token-work-rotated"

func TestA401ToATokenItsAccountHasReplacedSinceGoesOutAgainOnTheAccountOnce(t *testing.T) {
	tests := []struct {
		name string
		// holds has work's token file hold a token, "" for one caught as it's
		// rewritten. lookAt has the router look at the files.
		script func(holds func(token string) func(), lookAt func()) map[string][]answer
		// wantMove is "" if the session doesn't leave work.
		wantTokens  []string
		wantRefused bool
		wantMove    string
	}{
		{
			name: "replaced as the request was out, its file caught as it's rewritten as it's read again",
			script: func(holds func(string) func(), lookAt func()) map[string][]answer {
				return map[string][]answer{
					workToken:    {refusedAs(holds(renewedToken), lookAt, holds(""))},
					renewedToken: {served},
				}
			},
			wantTokens: []string{workToken, renewedToken},
		},
		{
			name: "a new token its file held as it was read again, replaced in its turn as the request went out on it, which moves it on unbarred",
			script: func(holds func(string) func(), lookAt func()) map[string][]answer {
				return map[string][]answer{
					workToken:    {refusedAs(holds(renewedToken))},
					renewedToken: {refusedAs(holds(rotatedToken), lookAt)},
					rotatedToken: {served},
				}
			},
			wantTokens: []string{workToken, renewedToken, sideToken},
			wantMove:   "moved: work has a new token",
		},
		{
			name: "a new token the router took up as the request was out, replaced in its turn as it went out on that, which moves it on unbarred",
			script: func(holds func(string) func(), lookAt func()) map[string][]answer {
				return map[string][]answer{
					workToken:    {refusedAs(holds(renewedToken), lookAt, holds(""))},
					renewedToken: {refusedAs(holds(rotatedToken), lookAt)},
					rotatedToken: {served},
				}
			},
			wantTokens: []string{workToken, renewedToken, sideToken},
			wantMove:   "moved: work has a new token",
		},
		{
			name: "a new token its file held as it was read again, refused in its turn, which bars it",
			script: func(holds func(string) func(), _ func()) map[string][]answer {
				return map[string][]answer{
					workToken:    {refusedAs(holds(renewedToken))},
					renewedToken: {unauthorized},
				}
			},
			wantTokens:  []string{workToken, renewedToken, sideToken},
			wantRefused: true,
			wantMove:    "moved: work was refused",
		},
		{
			name: "its token lost and gained back unchanged as the request was out, which bars it",
			script: func(holds func(string) func(), lookAt func()) map[string][]answer {
				return map[string][]answer{
					workToken: {refusedAs(holds(""), lookAt, lookAt, holds(workToken), lookAt), unauthorized},
				}
			},
			wantTokens:  []string{workToken, sideToken},
			wantRefused: true,
			wantMove:    "moved: work was refused",
		},
		{
			name: "the token it goes out on now, which bars it",
			script: func(func(string) func(), func()) map[string][]answer {
				return map[string][]answer{workToken: {unauthorized}}
			},
			wantTokens:  []string{workToken, sideToken},
			wantRefused: true,
			wantMove:    "moved: work was refused",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				log := logstest.Capture(t)
				files := &changingFiles{files: testTokens}
				r := newTestRouterReading(t, at(start), &stubProber{}, files.read)
				r.state.record("work", []quota.Window{session, laterWeek}, r.state.mark())
				r.state.record("side", []quota.Window{session, soonWeek}, r.state.mark())
				assign(r.sessions, key{session: "one", model: opus}, "", decision{account: "work", reason: reasonNew}, start)
				holds := func(token string) func() {
					return func() { files.set(tokenstest.Files{"work": token, "side": sideToken}) }
				}
				answers := tt.script(holds, r.upkeep.tokens.look)
				answers[sideToken] = []answer{served}
				upstream := &scriptedUpstream{answers: answers}
				r.proxy.transport = upstream
				var events []Event
				r.proxy.emit = func(e Event) { events = append(events, e) }
				reader := joined(t, r)

				if rec := routeAsking(t.Context(), r, "one", opusAsked); rec.Code != http.StatusOK {
					t.Errorf("answered %d %s, want a 200", rec.Code, rec.Body)
				}
				if got := upstream.sentWith(); !slices.Equal(got, tt.wantTokens) {
					t.Errorf("the request went out with %q, want %q", got, tt.wantTokens)
				}
				work, _ := r.Status().Account("work")
				if barred := work.Refused.Status == http.StatusUnauthorized; barred != tt.wantRefused {
					t.Errorf("work's refusal = %+v, want its token barred: %v", work.Refused, tt.wantRefused)
				}
				if sent := slices.ContainsFunc(events, func(e Event) bool { _, ok := e.(Refused); return ok }); sent != tt.wantRefused {
					t.Errorf("events = %+v, want a refusal: %v", events, tt.wantRefused)
				}
				told := heard(reader)
				if refusal := slices.ContainsFunc(told, func(e StreamEvent) bool { return e.Kind == StreamRefused }); refusal != tt.wantRefused {
					t.Errorf("the stream told of a refusal: %v, want %v", refusal, tt.wantRefused)
				}
				var moves []string
				for _, e := range told {
					if e.Kind == StreamMoved {
						moves = append(moves, e.Reason)
					}
				}
				if want := slices.DeleteFunc([]string{tt.wantMove}, func(m string) bool { return m == "" }); !slices.Equal(moves, want) {
					t.Errorf("the stream told of moves %q, want %q", moves, want)
				}
				if logged := log.Has("level=WARN", `msg="upstream refused the account's token"`, "account=work"); logged != tt.wantRefused {
					t.Errorf("log reads\n%s\nwant the refusal of work's token logged: %v", log, tt.wantRefused)
				}
			})
		})
	}
}

func TestARequestEveryAccountThatJudgedItRefusedIsTakenBackThoughItLeftOneForANewToken(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		files := &changingFiles{files: testTokens}
		r := newTestRouterReading(t, at(start), &stubProber{}, files.read)
		r.state.record("work", []quota.Window{session, laterWeek}, r.state.mark())
		r.state.record("side", []quota.Window{session, soonWeek}, r.state.mark())
		one := key{session: "one", model: opus}
		assign(r.sessions, one, "", decision{account: "work", reason: reasonNew}, start)
		holds := func(token string) func() {
			return func() { files.set(tokenstest.Files{"work": token, "side": sideToken}) }
		}
		r.proxy.transport = &scriptedUpstream{answers: map[string][]answer{
			workToken:    {refusedAs(holds(renewedToken))},
			renewedToken: {refusedAs(holds(rotatedToken), r.upkeep.tokens.look)},
			sideToken:    {forbidden},
		}}
		var events []Event
		r.proxy.emit = func(e Event) { events = append(events, e) }

		if rec := routeAsking(t.Context(), r, "one", opusAsked); rec.Code != http.StatusBadGateway {
			t.Errorf("answered %d %s, want side's refusal, as a 502", rec.Code, rec.Body)
		}
		if side, _ := r.Status().Account("side"); side.Refused != (status.Refusal{}) {
			t.Errorf("side's refusal = %+v, want none: every account that judged the request refused it", side.Refused)
		}
		if got := r.sessions.lookup(one).current.Account; got != "work" {
			t.Errorf("session one is on %s, want work, where it was before its request", got)
		}
		lifted := func(e Event) bool { l, ok := e.(RefusalLifted); return ok && l.Account == "side" && l.Family == "opus" }
		if !slices.ContainsFunc(events, lifted) {
			t.Errorf("events = %+v, want side's refusal of the request's family lifting", events)
		}
	})
}

func TestARequestNoAccountJudgedTakesNothingBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		files := &changingFiles{files: tokenstest.Files{"work": workToken}}
		r := newTestRouterReading(t, at(start), &stubProber{}, files.read)
		r.state.record("work", []quota.Window{session, laterWeek}, r.state.mark())
		one := key{session: "one", model: opus}
		assign(r.sessions, one, "", decision{account: "side", reason: reasonNew}, start)
		holds := func(token string) func() {
			return func() { files.set(tokenstest.Files{"work": token}) }
		}
		// Side has no token, so only work can take the request, and work's
		// token changes twice as it's out.
		r.proxy.transport = &scriptedUpstream{answers: map[string][]answer{
			workToken:    {refusedAs(holds(renewedToken))},
			renewedToken: {refusedAs(holds(rotatedToken), r.upkeep.tokens.look)},
		}}
		reader := joined(t, r)

		if rec := routeAsking(t.Context(), r, "one", opusAsked); rec.Code != http.StatusBadGateway {
			t.Errorf("answered %d %s, want work's 401 as a refusal, a 502", rec.Code, rec.Body)
		}
		if got := r.sessions.lookup(one).current.Account; got != "work" {
			t.Errorf("session one is on %s, want work, where its request moved it: no account judged the request, so nothing is taken back", got)
		}
		if slices.ContainsFunc(heard(reader), func(e StreamEvent) bool { return e.Kind == StreamMoved && e.Reason == reasonBack }) {
			t.Error("the stream told of session one going back where it was, want it left where its request moved it")
		}
	})
}

// happen runs while the request is out.
func refusedAs(happen ...func()) answer {
	return func(r *http.Request) *http.Response {
		for _, h := range happen {
			h()
		}
		return unauthorized(r)
	}
}

func TestHoldKeepsAnAnswersBodyWholeOrNotAtAll(t *testing.T) {
	tests := []struct {
		name string
		size int
		want bool
	}{
		{name: "a body well within the cap", size: 90, want: true},
		{name: "a body at the cap", size: maxDiscard, want: true},
		{name: "a body over the cap", size: maxDiscard + 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sent := strings.Repeat("x", tt.size)
			body := &closing{Reader: strings.NewReader(sent)}
			resp := respond(httptest.NewRequest(http.MethodPost, "/v1/messages", nil), http.StatusTooManyRequests, http.Header{"Retry-After": {"30"}}, "")
			resp.Body = body

			held, ok := hold(resp)
			if !body.closed {
				t.Error("the answer's body is still open, want it closed")
			}
			if ok != tt.want {
				t.Fatalf("hold() kept the answer: %v, want %v", ok, tt.want)
			}
			if !ok {
				return
			}
			if got := read(t, held.Body); got != sent || held.ContentLength != int64(tt.size) {
				t.Errorf("the answer kept has a body of %d bytes, length %d, want the %d read", len(got), held.ContentLength, tt.size)
			}
			if held.StatusCode != http.StatusTooManyRequests || held.Header.Get("Retry-After") != "30" {
				t.Errorf("the answer kept is %d with header %v, want it as it came", held.StatusCode, held.Header)
			}
		})
	}
}

type closing struct {
	io.Reader
	closed bool
}

func (c *closing) Close() error {
	c.closed = true
	return nil
}

type answer func(r *http.Request) *http.Response

func served(r *http.Request) *http.Response {
	return respond(r, http.StatusOK, http.Header{}, `{"type":"message"}`)
}

func limitHit(r *http.Request) *http.Response {
	h := http.Header{"Anthropic-Ratelimit-Unified-Status": {"rejected"}}
	return respond(r, http.StatusTooManyRequests, h, `{"type":"error","error":{"type":"rate_limit_error","message":"You've hit your limit"}}`)
}

const refusedAloneBody = `{"type":"error","error":{"type":"rate_limit_error","message":"Error"}}`

// A 429 with no usage headers, as the API gives if it refuses the request
// itself, whatever the account's quota.
func refusedAlone(r *http.Request) *http.Response {
	return respond(r, http.StatusTooManyRequests, http.Header{"X-Should-Retry": {"true"}}, refusedAloneBody)
}

func forbidden(r *http.Request) *http.Response {
	return respond(r, http.StatusForbidden, http.Header{}, `{"type":"error","error":{"type":"permission_error","message":"This model isn't on your plan"}}`)
}

func serverError(r *http.Request) *http.Response {
	return respond(r, http.StatusInternalServerError, http.Header{}, `{"type":"error","error":{"type":"api_error","message":"Internal server error"}}`)
}

func unreachable(*http.Request) *http.Response {
	return nil
}

// No wait is asked for if retryAfter is "".
func throttled(retryAfter string) answer {
	return func(r *http.Request) *http.Response {
		h := http.Header{"Anthropic-Ratelimit-Unified-Status": {"allowed"}}
		if retryAfter != "" {
			h.Set("Retry-After", retryAfter)
		}
		return respond(r, http.StatusTooManyRequests, h, `{"type":"error","error":{"type":"rate_limit_error","message":"slow down"}}`)
	}
}

func respond(r *http.Request, status int, h http.Header, body string) *http.Response {
	return &http.Response{
		Status:        http.StatusText(status),
		StatusCode:    status,
		Proto:         "HTTP/1.1",
		ProtoMajor:    1,
		ProtoMinor:    1,
		Header:        h,
		Body:          io.NopCloser(strings.NewReader(body)),
		ContentLength: int64(len(body)),
		Request:       r,
	}
}

// For tests whose clock is synctest's, which can't reach a network. Each
// account's last answer repeats. An answer that waits holds up no other.
type scriptedUpstream struct {
	mu       sync.Mutex
	answers  map[string][]answer
	accounts []string
	tokens   []string
}

func scripted(work, side answer) *scriptedUpstream {
	return &scriptedUpstream{answers: map[string][]answer{workToken: {work}, sideToken: {side}}}
}

func (u *scriptedUpstream) RoundTrip(r *http.Request) (*http.Response, error) {
	_ = r.Body.Close()
	if resp := u.next(r)(r); resp != nil {
		return resp, nil
	}
	return nil, errors.New("dial tcp: connection refused")
}

func (u *scriptedUpstream) next(r *http.Request) answer {
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	u.mu.Lock()
	defer u.mu.Unlock()
	u.accounts = append(u.accounts, map[string]string{workToken: "work", personalToken: "personal", sideToken: "side", extraToken: "extra"}[token])
	u.tokens = append(u.tokens, token)
	answers := u.answers[token]
	if len(answers) > 1 {
		u.answers[token] = answers[1:]
	}
	return answers[0]
}

func (u *scriptedUpstream) sent() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return slices.Clone(u.accounts)
}

func (u *scriptedUpstream) sentWith() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return slices.Clone(u.tokens)
}

// Zero if it answered nothing.
func routeAlone(ctx context.Context, r *Router, session string) int {
	rec := route(ctx, r, session)
	if rec.Body.Len() == 0 {
		return 0
	}
	return rec.Code
}

// The client stays if d is zero.
func clientGoing(t *testing.T, d time.Duration) context.Context {
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	if d > 0 {
		time.AfterFunc(d, cancel)
	}
	return ctx
}

// Never if d is zero.
func cutOffAfter(t *testing.T, ctx context.Context, d time.Duration) context.Context {
	ctx, cut := context.WithCancelCause(ctx)
	t.Cleanup(func() { cut(nil) })
	if d > 0 {
		time.AfterFunc(d, func() { cut(errCutOff) })
	}
	return ctx
}

func route(ctx context.Context, r *Router, session string) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/v1/messages", strings.NewReader(`{"model":"`+opus+`","max_tokens":1}`))
	req.Header.Set("Authorization", "Bearer "+workToken)
	req.Header.Set(claude.SessionHeader, session)
	rec := httptest.NewRecorder()
	r.Proxy().ServeHTTP(rec, req)
	return rec
}
