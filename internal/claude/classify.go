package claude

import (
	"cmp"
	"fmt"
	"maps"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/quota"
)

const (
	// overallStatus is the header giving the API's verdict on a request across
	// every window, where each window's own status header gives that window's.
	overallStatus = "anthropic-ratelimit-unified-status"
	// overallReset is the header giving when the claim that decided the
	// overall verdict resets, in Unix seconds.
	overallReset = "anthropic-ratelimit-unified-reset"
	// overageReset is the header giving when the account's extra usage resets,
	// in Unix seconds.
	overageReset = "anthropic-ratelimit-unified-overage-reset"
	// representativeClaim is the header naming the window that decided the
	// overall verdict, as claims has them.
	representativeClaim = "anthropic-ratelimit-unified-representative-claim"
)

// claims are the API's names for the windows in its representative claim, by
// their keys, which Claude Code words its limit message by.
var claims = map[string]string{
	FiveHourWindow: "five_hour",
	WeekWindow:     "seven_day",
	"7d_oi":        "seven_day_overage_included",
	"7d_opus":      "seven_day_opus",
	"7d_sonnet":    "seven_day_sonnet",
}

// otherClaim stands for a window claims doesn't name, or none known. Claude
// Code words a claim it doesn't know as a usage limit, but takes a 429 that
// makes none for one to send again.
const otherClaim = "other"

// maxRetrySeconds is the longest Retry-After a duration can hold.
const maxRetrySeconds = math.MaxInt64 / int64(time.Second)

// Classify says what a response to a request says of the account it went out
// on. A 401 refuses the account's token, and a 403 forbids the account the
// request alone, as for a model or beta its plan lacks. A 429 that carries the
// usage headers is the account's limit reached when the overall status or any
// window's is rejected, carrying the windows rejected and until when as far as
// the headers say, and otherwise throttling, carrying the Retry-After it
// gives. A 429 without them, neither the overall status nor any window's,
// says nothing of the account's quota: it refuses the request itself, which
// would fare no better sent again. That, and anything else, a 529 or another
// 5xx among them, says nothing against the account: Claude Code retries those
// itself.
func (Provider) Classify(status int, h http.Header) quota.Outcome {
	switch {
	case status == http.StatusUnauthorized:
		return quota.Outcome{Verdict: quota.Refused}
	case status == http.StatusForbidden:
		return quota.Outcome{Verdict: quota.Forbidden}
	case status != http.StatusTooManyRequests || !carriesUsage(h):
		return quota.Outcome{Verdict: quota.Served}
	}
	if limit, reached := limitReached(h); reached {
		return limit
	}
	return quota.Outcome{Verdict: quota.Throttled, RetryAfter: retryAfter(h)}
}

// MarkLimited sets h's usage headers to say, as the API says it on a 429, that
// the request is rejected for want of quota, until until when that's known:
// the overall status rejected, and the overall reset. Claude Code reads a
// limit, and when it lifts, off them, and so does Classify.
func (Provider) MarkLimited(h http.Header, until time.Time) {
	h.Set(overallStatus, string(quota.StatusRejected))
	if !until.IsZero() {
		h.Set(overallReset, strconv.FormatInt(until.Unix(), 10))
	}
}

// RestateLimit has h, the headers of a 429 at its account's limit, give the
// limit l instead, until l's Until, now being the time: the overall status,
// reset and claim, the windows, which are l's in place of the account's own,
// and Retry-After, where h has it. Claude Code words its message, and says
// and waits for the reset, by the first three, and shows the windows' use.
// What h says of extra usage stands, but its reset, which Claude Code shows in
// place of the limit's where it's the sooner.
func (p Provider) RestateLimit(h http.Header, l quota.Limit, now time.Time) {
	dropWindows(h)
	for _, w := range l.Windows {
		setWindow(h, w)
	}
	p.MarkLimited(h, l.Until)
	h.Del(overageReset)
	h.Set(representativeClaim, cmp.Or(claims[l.Window], otherClaim))
	if h.Get("Retry-After") != "" {
		h.Set("Retry-After", strconv.FormatInt(int64((max(l.Until.Sub(now), 0)+time.Second-1)/time.Second), 10))
	}
}

// dropWindows takes off h every header of each window it reports, those
// usageHeader doesn't read among them, such as a threshold passed.
func dropWindows(h http.Header) {
	for key := range windowFields(h) {
		prefix := limitsPrefix + key + "-"
		maps.DeleteFunc(h, func(name string, _ []string) bool { return strings.HasPrefix(strings.ToLower(name), prefix) })
	}
}

// setWindow has h report w as the API does, leaving out a reset or a status
// that isn't known.
func setWindow(h http.Header, w quota.Window) {
	prefix := limitsPrefix + w.Key + "-"
	h.Set(prefix+"utilization", fmt.Sprint(w.Utilization))
	if !w.ResetsAt.IsZero() {
		h.Set(prefix+"reset", strconv.FormatInt(w.ResetsAt.Unix(), 10))
	}
	if w.Status != "" {
		h.Set(prefix+"status", string(w.Status))
	}
}

// carriesUsage reports whether the headers say anything of the account's
// quota: the overall status, or any window's fields.
func carriesUsage(h http.Header) bool {
	return h.Get(overallStatus) != "" || len(windowFields(h)) > 0
}

// limitReached reports whether the headers reject a request for want of
// quota: the overall status is rejected, or a window's is, whatever else the
// headers say of the window. Overage's status isn't a window's, and doesn't
// count: it reads rejected on every account without extra usage, throttled or
// not. It returns the limit with the keys of the windows rejected, in
// quota.Sort's order, each one's reset, and until when, as far as the headers
// say: the overall reset, the rejecting claim's; else the latest of the
// rejected windows' resets, as the account has room only once each has reset;
// else zero.
func limitReached(h http.Header) (quota.Outcome, bool) {
	limit := quota.Outcome{Verdict: quota.LimitReached}
	for key, f := range windowFields(h) {
		if quota.Status(f.status) != quota.StatusRejected {
			continue
		}
		limit.Rejected = append(limit.Rejected, key)
		reset := parseReset(f.reset)
		if reset.IsZero() {
			continue
		}
		if limit.Resets == nil {
			limit.Resets = make(map[string]time.Time)
		}
		limit.Resets[key] = reset
		if reset.After(limit.LimitedUntil) {
			limit.LimitedUntil = reset
		}
	}
	if overall := parseReset(h.Get(overallReset)); !overall.IsZero() {
		limit.LimitedUntil = overall
	}
	slices.SortFunc(limit.Rejected, quota.CompareKeys)
	return limit, len(limit.Rejected) > 0 || quota.Status(h.Get(overallStatus)) == quota.StatusRejected
}

// retryAfter reads the delay a Retry-After header gives in seconds, or zero
// when it gives none that can be read.
func retryAfter(h http.Header) time.Duration {
	seconds, err := strconv.ParseInt(strings.TrimSpace(h.Get("Retry-After")), 10, 64)
	if err != nil || seconds < 0 {
		return 0
	}
	return time.Duration(min(seconds, maxRetrySeconds)) * time.Second
}
