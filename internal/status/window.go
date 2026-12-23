package status

import (
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/score"
)

type WindowKind int

// In the order they're tried: the first that holds is the one said.
const (
	WindowTokenless WindowKind = iota + 1
	// Nothing read of the account, or of this window.
	WindowUnread
	// A shared window the account doesn't have, as Ultra has no 5-hour. Only
	// AccountNow.Window gives it.
	WindowNone
	// Held by a limit, or by one on its account that lasts until its next
	// reset.
	WindowLimited
	// The token is refused or the last read failed. A token the router saw
	// refused is tried before WindowNotStarted, a failed read after it.
	WindowStale
	// Lapsed: it reads empty until a request starts it.
	WindowNotStarted
	// At its account's cap, or held by the cap on its account until its next
	// reset.
	WindowCapped
	WindowRunsOut
	WindowOpen
)

type StaleCause int

// Zero is a reading that isn't stale. The first that holds is the one said.
const (
	// The API answers an ended subscription by refusing its organization's
	// login.
	StaleLapsed StaleCause = iota + 1
	StaleRefused
	StaleFailed
)

// Said is "" for a read that failed otherwise.
func (c StaleCause) Said() (full, short string) {
	switch c {
	case StaleLapsed:
		return prose.SubscriptionLapsed, prose.SubscriptionLapsedShort
	case StaleRefused:
		return prose.TokenRefused, prose.TokenRefusedShort
	}
	return "", ""
}

// RefusedRead is zero if the API didn't refuse the read, as in a timeout, or
// this build doesn't know the refusal. Anything else holds back every request
// until a read comes back clean: the router and status both go by this.
func RefusedRead(refused quota.ReadRefusal) StaleCause {
	switch refused {
	case quota.SubscriptionEnded:
		return StaleLapsed
	case quota.TokenRefused:
		return StaleRefused
	}
	return 0
}

func (a Account) refusedRead() StaleCause {
	return RefusedRead(a.RefusedRead)
}

func (a Account) staleCause(now time.Time) StaleCause {
	switch read := a.refusedRead(); {
	case read == StaleLapsed:
		return StaleLapsed
	case a.tokenRefused(now), read == StaleRefused:
		return StaleRefused
	case a.Error != "":
		return StaleFailed
	}
	return 0
}

type windowStates struct {
	doc     Document
	account Account
	now     time.Time
	policy  score.Policy
	stood   standing
	// Given even if a pin spends the reserve.
	reached []string
	// Zero if the cap doesn't hold, or its end isn't known.
	capBack time.Time
	back    time.Time
	last    lastHold
	// refusing is set even if only one model family is refused.
	refusing, idle, pressed bool
	lacks                   []string
	stale                   StaleCause
}

func (d Document) windowStatesOf(a Account, now time.Time, policy score.Policy) windowStates {
	s := windowStates{
		doc: d, account: a, now: now, policy: policy, reached: a.reachedReserve(now),
		refusing: a.Refused.holds(now), idle: a.idleAt(now, policy), pressed: a.underPressure(now),
		lacks: a.lacking(policy), stale: a.staleCause(now),
	}
	s.stood = standing{lapsed: a.lapsedAt(now, policy), refused: a.tokenRefused(now), refusedRead: a.refusedRead()}
	s.stood.held, s.stood.limited = a.held(now, policy)
	s.stood.capped = d.reserveHolds(a) && slices.ContainsFunc(s.reached, policy.IsShared)
	if s.stood.capped {
		s.capBack, _ = score.LetGo(a.Windows, a.Reserve, policy.IsShared, now)
	}
	s.back, s.last = s.stood.back(s.capBack, a.Refused.Until)
	return s
}

// Only an account that was read, and reported another shared window, is known
// to lack one. A model's own is never lacking, as only that model's answers
// report it.
func (a Account) lacking(policy score.Policy) []string {
	if !a.TokenSet || a.FetchedAt.IsZero() || !slices.ContainsFunc(policy.Shared, a.reports) {
		return nil
	}
	var lacks []string
	for _, key := range policy.Shared {
		if !a.reports(key) && !a.failed(key) {
			lacks = append(lacks, key)
		}
	}
	return lacks
}

func (s windowStates) lacksWindow(key string) bool {
	return slices.Contains(s.lacks, key)
}

func (a Account) reports(key string) bool {
	return slices.ContainsFunc(a.Windows, func(w quota.Window) bool { return w.Key == key })
}

func (a Account) failed(key string) bool {
	return slices.ContainsFunc(a.Failures, func(f quota.Failure) bool { return f.Window == key })
}

func (s windowStates) capped(key string) bool {
	return s.doc.reserveHolds(s.account) && slices.Contains(s.reached, key)
}

func (s windowStates) unknown(reported bool) (WindowKind, bool) {
	switch {
	case !s.account.TokenSet:
		return WindowTokenless, true
	case !reported || s.account.FetchedAt.IsZero():
		return WindowUnread, true
	}
	return 0, false
}

func (s windowStates) kindOf(j judged) (WindowKind, time.Time) {
	return s.known(j, s.kind)
}

func (s windowStates) unheldOf(j judged) (WindowKind, time.Time) {
	return s.known(j, s.unheld)
}

func (s windowStates) known(j judged, read func(quota.Window, judged) (WindowKind, time.Time)) (WindowKind, time.Time) {
	if kind, ok := s.unknown(true); ok {
		return kind, time.Time{}
	}
	return read(j.window, j)
}

func (s windowStates) kind(w quota.Window, j judged) (WindowKind, time.Time) {
	if s.limitHolds(w.Key) {
		return WindowLimited, s.liftsAt(w.Key)
	}
	kind, at := s.unheld(w, j)
	if held, ok := s.heldWith(j, kind); ok {
		return held, s.back
	}
	return kind, at
}

func (s windowStates) limitHolds(key string) bool {
	return s.stood.limited && s.stood.held.Holds(key)
}

func (s windowStates) withAccount(j judged, kind WindowKind) bool {
	_, held := s.heldWith(j, kind)
	return held && !s.limitHolds(j.window.Key)
}

// Only a window that would offer room takes on its account's hold. One that's
// stale, not started or at its own cap keeps its own words.
func (s windowStates) heldWith(j judged, kind WindowKind) (WindowKind, bool) {
	if kind != WindowRunsOut && kind != WindowOpen || !s.heldThrough(j.stands.ResetsAt) {
		return 0, false
	}
	if s.stood.quotaLast(s.capBack) == lastCap {
		return WindowCapped, true
	}
	return WindowLimited, true
}

// A hold that lifts before the window resets leaves the window its own words
// and allowance, as it can be used again.
func (s windowStates) heldThrough(next time.Time) bool {
	return s.stood.outOfQuota() && outlasts(s.back, next)
}

// A hold with no known end outlasts any window. A window with no known reset
// outlasts any hold that ends.
func outlasts(back, next time.Time) bool {
	if back.IsZero() {
		return true
	}
	return !next.IsZero() && !back.Before(next)
}

// The limit lifting isn't enough: a refused token's refusal must end too, and
// only a clean read ends a refused read.
func (s windowStates) liftsAt(key string) time.Time {
	lifts := s.stood.held.Lifts(key)
	switch {
	case s.stood.refusedRead != 0, lifts.IsZero():
		return time.Time{}
	case s.stood.refused:
		return score.Later(lifts, s.account.Refused.Until)
	}
	return lifts
}

func (s windowStates) unheld(w quota.Window, j judged) (WindowKind, time.Time) {
	a, stood := s.account, s.stood
	switch {
	case stood.refused:
		return WindowStale, a.FetchedAt
	case j.lapsed:
		return WindowNotStarted, time.Time{}
	case s.stale != 0:
		return WindowStale, a.FetchedAt
	case s.capped(w.Key):
		return WindowCapped, j.stands.ResetsAt
	case j.runsOut:
		return WindowRunsOut, j.out.At
	}
	return WindowOpen, j.stands.ResetsAt
}

// judged is worked out from the window as read, even if the token is refused or
// the read failed.
type judged struct {
	window    quota.Window
	stands    quota.Window
	lapsed    bool
	pace      *float64
	allowance quota.Allowance
	out       RunOut
	runsOut   bool
	room      float64
}

func (s windowStates) judge(w quota.Window) judged {
	j := s.measured(w)
	j.out, j.runsOut = s.doc.runOutOf(s.account, w, s.now, s.policy)
	j.room = s.poolRoom(j)
	return j
}

func (s windowStates) measured(w quota.Window) judged {
	j := judged{window: w, lapsed: !s.stood.running(w.Key)}
	j.stands = windowAsOf(w, j.lapsed, s.now)
	j.pace, j.allowance = s.doc.measure(s.account, s.stood, w.Key, j.stands, s.now)
	if s.heldThrough(j.stands.ResetsAt) {
		j.allowance = quota.Allowance{}
	}
	return j
}

// Judged at now, where AtReserve is as the router noted it: a window that has
// reset since isn't at the reserve.
func (a Account) reachedReserve(now time.Time) []string {
	return score.AtReserve(a.Windows, a.Reserve, now)
}

// Windows is empty for a limit that names none, which holds every window.
type Hold struct {
	Windows []string
	// Zero if it isn't known. The cap or a refused token can hold the account
	// back for longer.
	Until time.Time
	// A shared window is held, or the limit names none.
	Every bool
	// spent is when each window read spent resets, zero if that isn't known.
	limit Limit
	spent map[string]time.Time
}

func (h Hold) Holds(key string) bool {
	return len(h.Windows) == 0 || slices.Contains(h.Windows, key)
}

// Lifts is zero if that isn't known, or the hold doesn't hold the window.
func (h Hold) Lifts(key string) time.Time {
	reset, spent := h.spent[key]
	if spent && reset.IsZero() {
		return time.Time{}
	}
	limited, _ := h.limit.Lifts(is(key))
	return score.Later(limited, reset)
}

// held goes by the router's limit and by any window that reads spent, which is
// all probing can tell.
func (a Account) held(now time.Time, policy score.Policy) (Hold, bool) {
	h := Hold{limit: a.Limit.AsOf(now), spent: make(map[string]time.Time)}
	h.Windows = slices.Clone(h.limit.Windows)
	limited := h.limit.holds(now)
	unnamed := limited && len(h.limit.Windows) == 0
	for _, w := range a.Windows {
		if score.Project(w, now).Kind != score.Exhausted {
			continue
		}
		h.spent[w.Key] = w.ResetsAt
		if !unnamed && !slices.Contains(h.Windows, w.Key) {
			h.Windows = append(h.Windows, w.Key)
		}
	}
	if !limited && len(h.spent) == 0 {
		return Hold{}, false
	}
	slices.SortStableFunc(h.Windows, func(x, y string) int { return sharedFirst(policy, x, y) })
	h.Every = unnamed || slices.ContainsFunc(h.Windows, policy.IsShared)
	h.Until = h.back(policy)
	return h, true
}

// If every request is held back, only the shared windows count: a model's own
// may lift later.
func (h Hold) back(policy score.Policy) time.Time {
	counts := func(key string) bool { return !h.Every || policy.IsShared(key) }
	last, _ := h.limit.Lifts(counts)
	for key, reset := range h.spent {
		if !counts(key) {
			continue
		}
		if reset.IsZero() {
			return time.Time{}
		}
		last = score.Later(last, reset)
	}
	return last
}
