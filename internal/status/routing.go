package status

import (
	"slices"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/score"
)

type RoutingKind int

// This isn't the order they're judged in, which routing and heldRouting hold. A
// hold on some models' requests is said only if nothing holds back every
// request.
const (
	RoutingTokenless RoutingKind = iota + 1
	RoutingLimited
	RoutingModelLimited
	RoutingLapsed
	// By the upstream, as the router saw, or by the API at the last read.
	RoutingRefused
	RoutingModelRefused
	// Nothing was ever read. An account read before goes by its last reading.
	RoutingUnreadable
	RoutingUnread
	RoutingCapped
	// A pin spends the cap, so new sessions still come here.
	RoutingCappedPinned
	RoutingModelCapped
	RoutingPressed
	RoutingIdle
	RoutingNext
	RoutingOpen
)

func (k RoutingKind) Glyph() string {
	switch k {
	case RoutingTokenless:
		return "✕"
	case RoutingLimited, RoutingModelLimited, RoutingLapsed, RoutingRefused, RoutingModelRefused:
		return "■"
	case RoutingUnreadable:
		return "!"
	case RoutingUnread, RoutingIdle:
		return "○"
	default:
		return "●"
	}
}

// Clauses are dropped whole, from the end, if they don't fit. Short is for a
// phone, its first words first.
type Routing struct {
	Kind    RoutingKind
	Says    string
	Clauses []string
	Short   []string
	// When room returns, zero if the first clause doesn't say so.
	Back time.Time
}

func (r Routing) String() string {
	return strings.Join(slices.Concat([]string{r.Says}, r.Clauses), " · ")
}

const (
	goElsewhere = "new sessions go elsewhere"
	stillPinned = "pinned, so new sessions still come here"
	pinnedShort = "pinned"
	comeHere    = "new sessions come here"
	stillComes  = "other models still come here"
)

func (s windowStates) routing(pressure RunOut) Routing {
	d, a, now := s.doc, s.account, s.now
	if !a.TokenSet {
		return tokenlessRouting(a)
	}
	if held, ok := s.heldRouting(); ok {
		return held
	}
	switch {
	case a.FetchedAt.IsZero() && a.Error != "":
		return Routing{Kind: RoutingUnreadable, Says: "can't read it", Clauses: []string{prose.Clean(a.Error)}, Short: []string{"can't read it"}}
	case a.FetchedAt.IsZero():
		return Routing{Kind: RoutingUnread, Says: "not read yet", Short: []string{"not read yet"}}
	}
	if capped, ok := s.cappedRouting(); ok {
		return capped
	}
	switch {
	case s.pressed:
		return pressedRouting(pressure, now)
	case s.idle:
		return Routing{Kind: RoutingIdle, Says: "idle", Clauses: []string{d.startsAt(a.ID, now)}, Short: []string{"idle"}}
	case len(d.Accounts) > 1 && d.next() == a.ID:
		return Routing{Kind: RoutingNext, Says: "open", Clauses: []string{comeHere}, Short: []string{"open", "next"}}
	}
	return Routing{Kind: RoutingOpen, Says: "open", Short: []string{"open"}}
}

func tokenlessRouting(a Account) Routing {
	give, short := prose.AccountsToken(a.ID), []string{prose.Tokenless(a.TokenForeign)}
	if a.TokenForeign {
		return Routing{Kind: RoutingTokenless, Says: prose.ForeignToken, Clauses: []string{give, prose.AddAsOwn}, Short: short}
	}
	return Routing{Kind: RoutingTokenless, Says: prose.Tokenless(false), Clauses: []string{give}, Short: short}
}

const renewToken = "its token needs renewing"

func (c StaleCause) Renewing() string {
	if c == StaleLapsed {
		return "its subscription needs renewing"
	}
	return renewToken
}

// A refused read comes first, as a limit lifting doesn't end it. A cap on every
// request comes before a limit or a refusal of some models'.
func (s windowStates) heldRouting() (Routing, bool) {
	a, now, held, limited := s.account, s.now, s.stood.held, s.stood.limited
	switch {
	case s.stood.refusedRead != 0:
		return refusedReadRouting(s.stood.refusedRead), true
	case limited && held.Every:
		return Routing{Kind: RoutingLimited, Says: "limit reached", Clauses: backAt(now, s.back), Short: shortBack("limit reached", now, s.back), Back: s.back}, true
	case s.stood.refused:
		answer := a.Refused.Answer()
		return Routing{Kind: RoutingRefused, Says: answer, Clauses: []string{renewToken}, Short: []string{answer}}, true
	case !limited && !s.refusing:
		return Routing{}, false
	case s.stood.capped:
		return s.cappedRouting()
	case limited:
		says := Short(a.label(held.Windows[0])) + " limit"
		return Routing{Kind: RoutingModelLimited, Says: says, Clauses: append(backAt(now, held.Until), stillComes), Short: []string{says}, Back: held.Until}, true
	}
	short := RefusalAnswer(a.Refused.Status, "")
	return Routing{Kind: RoutingModelRefused, Says: a.Refused.Answer(), Clauses: []string{stillComes}, Short: []string{short}}, true
}

func refusedReadRouting(cause StaleCause) Routing {
	says, short := cause.Said()
	kind := RoutingRefused
	if cause == StaleLapsed {
		kind = RoutingLapsed
	}
	return Routing{Kind: kind, Says: says, Clauses: []string{cause.Renewing()}, Short: []string{short}}
}

func (s windowStates) cappedRouting() (Routing, bool) {
	a, now, policy := s.account, s.now, s.policy
	keys := slices.SortedStableFunc(slices.Values(s.reached), func(x, y string) int { return sharedFirst(policy, x, y) })
	if len(keys) == 0 {
		return Routing{}, false
	}
	shared := policy.IsShared(keys[0])
	kind, says, then := RoutingCapped, AtCap, onlyIf(s.doc.elsewhere(a.ID), goElsewhere)
	if !shared {
		kind, says, then = RoutingModelCapped, Short(a.label(keys[0]))+" "+AtCap, []string{stillComes}
	}
	if s.doc.Pin.Has(a.ID) {
		if shared {
			kind = RoutingCappedPinned
		}
		return Routing{Kind: kind, Says: says, Clauses: []string{stillPinned}, Short: []string{says, pinnedShort}}, true
	}
	back := s.back
	if !shared {
		back, _ = score.LetGo(a.Windows, a.Reserve, func(key string) bool { return !policy.IsShared(key) }, now)
	}
	return Routing{Kind: kind, Says: says, Clauses: append(backAt(now, back), then...), Short: shortBack(says, now, back), Back: back}, true
}

func pressedRouting(out RunOut, now time.Time) Routing {
	r := Routing{Kind: RoutingPressed, Says: "under pressure", Short: []string{"under pressure"}}
	if !out.At.IsZero() {
		r.Clauses = []string{"out ~" + prose.RunOut(now, out.At)}
	}
	return r
}

func onlyIf(so bool, clause string) []string {
	if !so {
		return nil
	}
	return []string{clause}
}

func backAt(now, t time.Time) []string {
	if back := Back(now, t); back != "" {
		return []string{back}
	}
	return nil
}

func shortBack(says string, now, t time.Time) []string {
	if t.IsZero() {
		return []string{says}
	}
	return []string{says, prose.Dated(now, t)}
}

func Back(now, t time.Time) string {
	return clauseAt("back ", now, t)
}

func Till(now, t time.Time) string {
	return clauseAt("till ", now, t)
}

// DatedAfar, as a hold can run past a week.
func HeldTill(now, t time.Time) string {
	return clauseShown("till ", prose.DatedAfar, now, t)
}

func clauseAt(words string, now, t time.Time) string {
	return clauseShown(words, prose.Dated, now, t)
}

func clauseShown(words string, shows func(now, t time.Time) string, now, t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return words + shows(now, t)
}

func (d Document) startsAt(id string, now time.Time) string {
	next := d.primeOf(id)
	if next.IsZero() {
		return "window starts with its next request"
	}
	return "window starts at its prime, " + prose.Dated(now, next)
}

func sharedFirst(policy score.Policy, x, y string) int {
	switch shared := policy.IsShared(x); {
	case shared == policy.IsShared(y):
		return 0
	case shared:
		return -1
	default:
		return 1
	}
}

func (a Account) label(key string) string {
	if w, ok := a.Window(key); ok {
		return w.Label
	}
	return key
}
