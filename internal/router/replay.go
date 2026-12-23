package router

import (
	"bytes"
	"cmp"
	"context"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/tokens"
)

const (
	throttleRetries = 2
	// maxThrottleWait caps what the upstream asks for.
	throttleWait    = 2 * time.Second
	maxThrottleWait = 10 * time.Second
	// Reading an answer to its end lets its connection carry the next request.
	// An answer kept for the client is dropped if it's longer than this.
	maxDiscard = 64 << 10
)

const (
	whyLimit     = status.WhyLimit
	whyRefused   = status.WhyRefused
	whyThrottled = "was throttled"
	whyNewToken  = status.WhyNewToken
	whyReset     = "was reset by hand"
	whyTokenless = status.WhyTokenless
	whyLeftPool  = status.WhyLeftPool
	whyNoRoom    = status.WhyNoRoom
)

const reasonBack = status.ReasonBack

// The request goes out again only before the client has any of an answer. The
// client gets the last attempt's answer, unless that was a refusal: then the
// first answer that reached a limit, if any did, as that's why no account was
// left.
type replay struct {
	p  *proxy
	ex *exchange
	// when is when that attempt went out, which orders what the state takes in.
	sent      tokens.Token
	when      moment
	throttled int
	// Once an account, as a token that changed between each attempt and its 401
	// would otherwise keep the request going round.
	newToken bool
	// The first answer that reached a limit, nil if none has.
	limit *heldAnswer
}

type heldAnswer struct {
	pick
	resp *http.Response
}

func (rp *replay) RoundTrip(out *http.Request) (*http.Response, error) {
	defer rp.ex.body.letGo()
	for {
		resp, err := rp.send(out)
		if err != nil {
			// Failing to reach the upstream isn't the account's fault, so
			// another would do no better.
			return nil, err
		}
		answer, again, err := rp.settle(out.Context(), resp)
		if !again {
			return answer, err
		}
	}
}

// The body and the token are read afresh for each attempt, as out's own body,
// the client's, is spent. Only an answer with success to a request that spends
// quota is a whole reading of the account.
func (rp *replay) send(out *http.Request) (*http.Response, error) {
	ex := rp.ex
	ex.attempts++
	attempt := out.Clone(out.Context())
	if out.Body != nil {
		body, err := ex.body.open()
		if err != nil {
			return nil, err
		}
		// The transport opens the body again itself to resend a request the upstream
		// never took up: an HTTP/2 stream refused or cut off by a closing connection,
		// or an HTTP/1.1 request whose kept connection died with nothing written.
		attempt.Body, attempt.GetBody = body, ex.body.open
	}
	// Marked before the token is read, so a token taken up in between counts as
	// newer, and a refusal of this one isn't held against the account.
	rp.when = rp.p.state.mark()
	rp.sent = ex.account.token()
	attempt.Header.Set("Authorization", "Bearer "+rp.sent.Reveal())
	rp.p.stream.publishOf(ex.event(StreamSent), ex.of())
	resp, err := rp.p.transport.RoundTrip(attempt)
	if err != nil {
		return nil, err
	}
	usage := rp.p.provider.Usage(resp.Header)
	admitted := ex.spends && succeeded(resp.StatusCode)
	if len(usage.Windows) > 0 {
		for _, lifted := range rp.p.state.recordAnswer(ex.account.ID, usage.Windows, rp.when, admitted) {
			rp.p.emit(lifted)
		}
		rp.p.state.learn(ex.req.Model, usage.Windows)
	}
	if usage.Extra.Given() {
		rp.p.state.recordExtra(ex.account.ID, usage.Extra, rp.when)
	}
	if admitted {
		for _, lifted := range rp.p.state.admitted(ex.account.ID, rp.when) {
			rp.p.emit(lifted)
		}
	}
	return resp, nil
}

// It reports whether the request goes out again. An answer the client won't
// have must be closed.
func (rp *replay) settle(ctx context.Context, resp *http.Response) (*http.Response, bool, error) {
	outcome := rp.p.provider.Classify(resp.StatusCode, resp.Header)
	switch outcome.Verdict {
	case quota.LimitReached:
		return rp.limitReached(ctx, resp, outcome)
	case quota.Throttled:
		return rp.throttle(ctx, resp, outcome.RetryAfter)
	case quota.Refused:
		return rp.tokenRefused(ctx, resp)
	case quota.Forbidden:
		return rp.refused(ctx, resp, quota.Forbidden, rp.forbid(resp.StatusCode))
	default:
		return resp, false, nil
	}
}

func (rp *replay) tell(kind string, status int) {
	e := rp.ex.event(kind)
	e.Status = status
	rp.p.stream.publish(e)
}

// A 401 to a token since replaced isn't a refusal, so nothing is barred, and
// the request goes out on the new token, once an account.
func (rp *replay) tokenRefused(ctx context.Context, resp *http.Response) (*http.Response, bool, error) {
	renewed := !rp.newToken && rp.renewed()
	if !renewed {
		if news, barred := rp.barToken(resp.StatusCode); barred {
			return rp.refused(ctx, resp, quota.Refused, news)
		}
	}
	if rp.newToken {
		return rp.elsewhere(ctx, whyNewToken, rp.refusalOf(resp))
	}
	rp.newToken = true
	discard(resp)
	return rp.again(ctx, whyNewToken)
}

// A probe or a change of pools may have ruled the account out since the request
// went out. Then it goes elsewhere.
func (rp *replay) again(ctx context.Context, why string) (*http.Response, bool, error) {
	ex, pools := rp.ex, rp.p.pools.current()
	switch {
	case !ex.account.hasToken():
		return rp.elsewhere(ctx, whyTokenless, errUnsendable)
	case !pools.serves(ex.req.Pool, ex.account.ID):
		return rp.elsewhere(ctx, whyOutside(pools), errUnsendable)
	}
	rp.replaying(rp.ex.account.ID, why)
	return nil, true, nil
}

// With only one pool there's no pool to have left, so the account reads as
// having no room.
func whyOutside(pools *poolTable) string {
	if pools.apart() {
		return whyLeftPool
	}
	return whyNoRoom
}

// It reports false if the account has changed token since the request went out,
// as it was the old one that was refused.
func (rp *replay) barToken(status int) (Refused, bool) {
	ex := rp.ex
	until, barred := rp.p.state.refuse(ex.account.ID, status, ex.id, rp.when)
	if !barred {
		return Refused{}, false
	}
	return Refused{Account: ex.account.ID, Status: status, Request: ex.id, Until: until}, true
}

// The upstream refused the request, not the token, so only its model family is
// barred.
func (rp *replay) forbid(status int) Refused {
	ex := rp.ex
	news := Refused{Account: ex.account.ID, Status: status, Request: ex.id, Family: rp.p.provider.Family(ex.req.Model)}
	news.Until = rp.p.state.forbid(news.Account, news.Family, status, ex.id)
	return news
}

// Reads the token file again, and reports whether the account now goes out on
// another token. A file with no usable token may be mid-write, so the account
// keeps the one it has.
func (rp *replay) renewed() bool {
	a := rp.ex.account
	token, err := rp.p.readToken(a.ID)
	changed := err == nil && token.Reveal() != rp.sent.Reveal()
	var taken takenNote
	if err == nil {
		taken = a.takenOf(token, rp.p.tokenTaken)
	}
	switch {
	case changed:
		replaced, untaken := a.secret.replace(token, taken, rp.p.now())
		a.logUntaken(untaken)
		if replaced {
			if lifted, ok := rp.p.state.tokenReplaced(a.ID); ok {
				rp.p.emit(lifted)
			}
			rp.p.tokensReplaced()
		}
	case err == nil:
		a.logUntaken(a.secret.noteHeld(taken))
	}
	attrs := []any{"id", rp.ex.id, "account", a.ID, "changed", changed}
	if err != nil {
		attrs = append(attrs, "error", err)
	}
	logger.Info("read the token file again", attrs...)
	return changed
}

// A limit in windows reset by hand since the request was sent is no limit, so
// the request goes out again on the account.
func (rp *replay) limitReached(ctx context.Context, resp *http.Response, limit quota.Outcome) (*http.Response, bool, error) {
	reached, ok := rp.p.state.reachLimit(rp.ex.account.ID, limit, rp.when)
	if !ok {
		logger.Info("limit from before a reset passed over", "id", rp.ex.id, "account", reached.Account, "windows", strings.Join(reached.Windows, ","))
		discard(resp)
		return rp.again(ctx, whyReset)
	}
	rp.tell(StreamLimited, resp.StatusCode)
	news := "limit reached"
	if reached.Again {
		news = "limit reached again"
	}
	logger.Warn(news, "id", rp.ex.id, "account", reached.Account, "windows", strings.Join(reached.Windows, ","), "until", reached.Until)
	rp.p.emit(reached)
	limited := rp.ex.picked()
	until := limit.LimitedUntil
	if reached.Until.Before(until) {
		// The answer's reset is that of a window reset by hand since.
		until = reached.Until
	}
	if !rp.moveOn(ctx, whyLimit, until) {
		return resp, false, nil
	}
	rp.holdBack(limited, resp)
	return nil, true, nil
}

// Only the first is kept, as it's why the request moved on.
func (rp *replay) holdBack(limited pick, resp *http.Response) {
	if rp.limit != nil {
		discard(resp)
		return
	}
	if held, ok := hold(resp); ok {
		rp.limit = &heldAnswer{pick: limited, resp: held}
	}
}

func (rp *replay) throttle(ctx context.Context, resp *http.Response, retryAfter time.Duration) (*http.Response, bool, error) {
	id := rp.ex.account.ID
	if rp.throttled >= throttleRetries {
		logger.Warn("still throttled; passing the answer on", "id", rp.ex.id, "account", id, "attempts", rp.ex.attempts)
		return resp, false, nil
	}
	rp.tell(StreamThrottled, resp.StatusCode)
	rp.throttled++
	wait := min(cmp.Or(retryAfter, throttleWait), maxThrottleWait)
	logger.Warn("throttled", "id", rp.ex.id, "account", id, "wait", wait)
	discard(resp)
	if err := sleep(ctx, wait); err != nil {
		return nil, false, err
	}
	return rp.again(ctx, whyThrottled)
}

// It closes resp.
func (rp *replay) refused(ctx context.Context, resp *http.Response, verdict quota.Verdict, news Refused) (*http.Response, bool, error) {
	rp.tell(StreamRefused, resp.StatusCode)
	answer := rp.refusalOf(resp)
	logRefused(verdict, news, answer.reason)
	rp.p.emit(news)
	return rp.elsewhere(ctx, whyRefused, answer)
}

// It closes resp.
func (rp *replay) refusalOf(resp *http.Response) refusedError {
	reason := prose.Truncate(rp.p.provider.ErrorMessage(resp.Body, rp.sent.Reveal()), refusalShown)
	discard(resp)
	return refusedError{status: resp.StatusCode, reason: reason}
}

// With no account left, the client gets the first answer that reached a limit,
// else answer.
func (rp *replay) elsewhere(ctx context.Context, why string, answer error) (*http.Response, bool, error) {
	switch {
	case rp.moveOn(ctx, why, time.Time{}):
		return nil, true, nil
	case rp.limit != nil:
		logger.Info("answering with the limit reached before", "id", rp.ex.id, "account", rp.limit.account)
		rp.ex.answered = rp.limit.pick
		return rp.limit.resp, false, nil
	}
	rp.takeBack()
	return nil, false, answer
}

// If every account that judged the request refused it, the fault is the
// request's: its session goes back and the bars on its model family lift. A
// refused token stays barred, as does a bar another request placed. If another
// request of the session has been routed since, the session stays.
func (rp *replay) takeBack() {
	if !rp.ex.req.refusedEverywhere() {
		return
	}
	if back := rp.p.forget(rp.ex); back != "" && back != rp.ex.account.ID {
		rp.p.tellMoved(rp.ex, rp.ex.account.ID, back, reasonBack)
	}
	lifted := rp.p.state.takeBack(rp.ex.id)
	for _, e := range lifted {
		rp.p.emit(e)
	}
	if len(lifted) > 0 {
		logger.Info("refused on every account it went out on; its refusals of the request hold none back", "id", rp.ex.id, "attempts", rp.ex.attempts)
	}
}

// An account left for a new token, for having no token or for being outside the
// pool judged nothing. whyNoRoom is only ever tried for the last of these.
func (r Request) refusedEverywhere() bool {
	judged := slices.DeleteFunc(slices.Clone(r.Tried), func(a Attempt) bool {
		return a.Why == whyNewToken || a.Why == whyTokenless || a.Why == whyLeftPool || a.Why == whyNoRoom
	})
	return len(judged) > 0 && !slices.ContainsFunc(judged, func(a Attempt) bool { return a.Why != whyRefused })
}

func logRefused(verdict quota.Verdict, news Refused, reason string) {
	if verdict == quota.Refused {
		logger.Warn("upstream refused the account's token", "id", news.Request, "account", news.Account, "status", news.Status, "error", reason)
		return
	}
	logger.Warn("upstream refused the request on the account", "id", news.Request, "account", news.Account, "status", news.Status, "family", news.Family, "error", reason)
}

func (rp *replay) moveOn(ctx context.Context, why string, until time.Time) bool {
	ex := rp.ex
	from := ex.account.ID
	ex.req.Tried = append(ex.req.Tried, Attempt{Account: from, Why: why, Until: until})
	to, choice, ok := rp.p.next(ctx, ex.req)
	if !ok {
		ex.soonest = choice.Soonest
		logger.Warn("no account left to try", "id", ex.id, "attempts", ex.attempts)
		return false
	}
	ex.account, ex.reason, ex.pool = to, choice.Reason, choice.Pool
	rp.throttled, rp.newToken = 0, false
	rp.replaying(from, why)
	rp.p.moved(ex, choice.From)
	return true
}

func (rp *replay) replaying(from, why string) {
	logger.Info("replaying", "id", rp.ex.id, "attempt", rp.ex.attempts+1, "from", from, "to", rp.ex.account.ID, "why", why)
}

func discard(resp *http.Response) {
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxDiscard))
	_ = resp.Body.Close()
}

// It closes the answer, and reports false if the body is longer than
// maxDiscard.
func hold(resp *http.Response) (*http.Response, bool) {
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxDiscard+1))
	_ = resp.Body.Close()
	if err != nil || len(body) > maxDiscard {
		return nil, false
	}
	held := *resp
	held.Body, held.ContentLength = io.NopCloser(bytes.NewReader(body)), int64(len(body))
	return &held, true
}

func sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
