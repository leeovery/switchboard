// Package quota is the provider-neutral usage model: an account's windows,
// what a response says of it, and the tokens an answer counted.
package quota

import (
	"cmp"
	"errors"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

type Status string

const (
	StatusAllowed        Status = "allowed"
	StatusAllowedWarning Status = "allowed_warning"
	StatusRejected       Status = "rejected"
)

// Window is how much of one quota window an account has used.
type Window struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	// A fraction, which can exceed 1.
	Utilization float64 `json:"utilization"`
	// Zero when the provider didn't say.
	ResetsAt time.Time `json:"resets_at,omitzero"`
	Status   Status    `json:"status,omitempty"`
	// When a reset made by hand started the window again, dropping its use but
	// keeping ResetsAt. Zero when it runs a whole length.
	RestartedAt time.Time `json:"restarted_at,omitzero"`
	// Worked out by the status document, never the provider. Pace is where even use
	// would have put it, nil if not running or the reset is unknown. A zero
	// Allowance is that nothing can be spent.
	Pace      *float64  `json:"pace,omitempty"`
	Allowance Allowance `json:"allowance,omitzero"`
}

// Allowance is the Share of a window that can be spent each Per and still last
// to its reset. With Per "", as the reset is within one, it's Share in all.
type Allowance struct {
	Share float64 `json:"share"`
	// Per is PerHour or PerDay.
	Per string `json:"per,omitempty"`
}

const (
	PerHour = "hour"
	PerDay  = "day"
)

func (w Window) Span() (time.Time, time.Duration, bool) {
	length, ok := Length(w.Key)
	if !ok || w.ResetsAt.IsZero() {
		return time.Time{}, 0, false
	}
	start := w.ResetsAt.Add(-length)
	if w.RestartedAt.After(start) && w.RestartedAt.Before(w.ResetsAt) {
		start = w.RestartedAt
	}
	return start, w.ResetsAt.Sub(start), true
}

// ResetBy reports whether the window's reading is stale by t, its reset passed.
func (w Window) ResetBy(t time.Time) bool {
	return !w.ResetsAt.IsZero() && !w.ResetsAt.After(t)
}

// Failure is a window that should have been read, not one the account lacks.
type Failure struct {
	// Label names what should have reported the window, such as a model family.
	Label string `json:"label"`
	// Window is the key of the window that went unread.
	Window string `json:"window"`
	Error  string `json:"error"`
}

// Usage is one reading of an account's quota.
type Usage struct {
	// In Sort's order.
	Windows []Window `json:"windows,omitempty"`
	// Zero if the reading didn't give it.
	Extra    ExtraUsage `json:"extra_usage,omitzero"`
	Failures []Failure  `json:"failures,omitempty"`
}

// ExtraUsage serves requests past a limit, and bills them. It isn't a window.
// Each field is zero if not given or unreadable.
type ExtraUsage struct {
	// On while it isn't StatusRejected.
	Status Status `json:"status,omitempty"`
	// nil if not given: none used is 0.
	Utilization *float64  `json:"utilization,omitempty"`
	ResetsAt    time.Time `json:"resets_at,omitzero"`
}

func (e ExtraUsage) Given() bool {
	return e != ExtraUsage{}
}

type Probe struct {
	Usage
	// Keyed by window.
	Models map[string][]string `json:"models,omitempty"`
	// Admitted: a request of the probe succeeded, whatever limit was reached
	// before.
	Admitted bool `json:"admitted,omitempty"`
	// "" if no answer said.
	Organization string `json:"organization,omitempty"`
}

// ReadRefusal is why the API refused a probe's read, "" if it didn't. The
// status document and the state file hold these words: never reword them.
type ReadRefusal string

const (
	// The API refusing the organization's login, as it answers an ended
	// subscription.
	SubscriptionEnded ReadRefusal = "subscription_ended"
	TokenRefused      ReadRefusal = "token_refused"
)

func RefusalOf(err error) ReadRefusal {
	refused, ok := errors.AsType[interface {
		error
		RefusedRead() ReadRefusal
	}](err)
	if !ok {
		return ""
	}
	return refused.RefusedRead()
}

// APIStatusOf is the API's status for the failed read, from the error's
// APIStatus method, 0 if it has none.
func APIStatusOf(err error) int {
	answered, ok := errors.AsType[interface {
		error
		APIStatus() int
	}](err)
	if !ok {
		return 0
	}
	return answered.APIStatus()
}

type Verdict int

const (
	// Served says nothing against the account, whatever the status: the response is
	// the client's.
	Served Verdict = iota
	LimitReached
	// Quota to spare.
	Throttled
	Refused
	// The request is refused but the token stands, as for a model the plan lacks.
	Forbidden
)

type Outcome struct {
	Verdict Verdict
	// Zero when the response doesn't say.
	RetryAfter time.Duration
	// In Sort's order, and empty when only the overall verdict says so.
	Rejected []string
	// By key.
	Resets map[string]time.Time
	// Zero when the response doesn't say.
	LimitedUntil time.Time
}

// Limit is what keeps an account from taking a request.
type Limit struct {
	// When the last of it lifts.
	Until time.Time
	// The key of the window that lifts last, "" if unknown.
	Window string
	// The windows that count the request, those keeping it out rejected.
	Windows []Window
}

// Input excludes what was read from or written to the prompt cache.
type Tokens struct {
	Input      int `json:"input"`
	Output     int `json:"output"`
	CacheRead  int `json:"cache_read"`
	CacheWrite int `json:"cache_write"`
}

// Length reads how long a window lasts from its key, such as "5h" or "7d_oi". It
// parses by hand: a regexp took most of the time of judging past readings.
func Length(key string) (time.Duration, bool) {
	digits := strings.IndexFunc(key, func(r rune) bool { return r < '0' || r > '9' })
	if digits <= 0 || key[0] == '0' {
		return 0, false
	}
	var unit time.Duration
	switch key[digits] {
	case 'h':
		unit = time.Hour
	case 'd':
		unit = Day
	default:
		return 0, false
	}
	if rest := key[digits+1:]; rest != "" && rest[0] != '_' {
		return 0, false
	}
	n, err := strconv.ParseInt(key[:digits], 10, 64)
	if err != nil || n > int64(math.MaxInt64/unit) {
		return 0, false
	}
	return time.Duration(n) * unit, true
}

const Day = 24 * time.Hour

func MultiDay(key string) bool {
	length, ok := Length(key)
	return ok && length > Day
}

func WeekLong(key string) bool {
	length, ok := Length(key)
	return ok && length == 7*Day
}

// Sort orders windows shortest first, then by key, unreadable lengths last.
func Sort(windows []Window) {
	slices.SortFunc(windows, Compare)
}

func Compare(a, b Window) int {
	return CompareKeys(a.Key, b.Key)
}

func CompareKeys(a, b string) int {
	return cmp.Or(cmp.Compare(sortLength(a), sortLength(b)), cmp.Compare(a, b))
}

func sortLength(key string) time.Duration {
	if length, ok := Length(key); ok {
		return length
	}
	return math.MaxInt64
}

// MergeMax merges readings taken together, keeping the higher use of each window,
// as probing itself uses quota. Don't merge readings taken apart with it: a
// window may have reset between them.
func MergeMax(a, b []Window) []Window {
	byKey := make(map[string]Window, len(a)+len(b))
	for _, w := range slices.Concat(a, b) {
		if kept, ok := byKey[w.Key]; !ok || w.Utilization > kept.Utilization {
			byKey[w.Key] = w
		}
	}
	merged := slices.Collect(maps.Values(byKey))
	Sort(merged)
	return merged
}
