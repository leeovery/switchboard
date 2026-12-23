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
	// The verdict across every window; each window has a status header of its own.
	overallStatus = "anthropic-ratelimit-unified-status"
	// Unix seconds. When the claim that decided the overall verdict resets.
	overallReset = "anthropic-ratelimit-unified-reset"
	// Unix seconds.
	overageReset        = "anthropic-ratelimit-unified-overage-reset"
	representativeClaim = "anthropic-ratelimit-unified-representative-claim"
)

// The API's names in the representative claim. Claude Code words its limit
// message by them.
var claims = map[string]string{
	FiveHourWindow: "five_hour",
	WeekWindow:     "seven_day",
	"7d_oi":        "seven_day_overage_included",
	"7d_opus":      "seven_day_opus",
	"7d_sonnet":    "seven_day_sonnet",
}

// Claude Code words a claim it doesn't know as a usage limit, but takes a 429
// with no claim for one to send again.
const otherClaim = "other"

const maxRetrySeconds = math.MaxInt64 / int64(time.Second)

// A 401 refuses the token; a 403 the request alone, as for a model or beta the
// plan lacks. A 429 without the usage headers says nothing of the quota: it
// refuses the request itself, which would fare no better sent again. That, a
// 529 or another 5xx say nothing against the account: Claude Code retries them.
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

// No claim is set, so Claude Code retries a few times, then shows the answer's
// message.
func (Provider) MarkLimited(h http.Header) {
	h.Set(overallStatus, string(quota.StatusRejected))
}

// Claude Code words its message, and says and waits for the reset, by the
// overall status, reset and claim. It shows the overage reset instead if that's
// sooner, so it's removed.
func (p Provider) RestateLimit(h http.Header, l quota.Limit, now time.Time) {
	dropWindows(h)
	for _, w := range l.Windows {
		setWindow(h, w)
	}
	p.MarkLimited(h)
	h.Set(overallReset, strconv.FormatInt(l.Until.Unix(), 10))
	h.Del(overageReset)
	h.Set(representativeClaim, cmp.Or(claims[l.Window], otherClaim))
	if h.Get("Retry-After") != "" {
		h.Set("Retry-After", strconv.FormatInt(int64((max(l.Until.Sub(now), 0)+time.Second-1)/time.Second), 10))
	}
}

func dropWindows(h http.Header) {
	for key := range windowFields(h) {
		prefix := limitsPrefix + key + "-"
		maps.DeleteFunc(h, func(name string, _ []string) bool { return strings.HasPrefix(strings.ToLower(name), prefix) })
	}
}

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

func carriesUsage(h http.Header) bool {
	return h.Get(overallStatus) != "" || len(windowFields(h)) > 0
}

// Overage's status doesn't count: it reads rejected on every account without
// extra usage, throttled or not. The reset is the overall one, else the latest
// of the rejected windows', as there's room only once each has reset.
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

func retryAfter(h http.Header) time.Duration {
	seconds, err := strconv.ParseInt(strings.TrimSpace(h.Get("Retry-After")), 10, 64)
	if err != nil || seconds < 0 {
		return 0
	}
	return time.Duration(min(seconds, maxRetrySeconds)) * time.Second
}
