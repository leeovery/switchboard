package status

import (
	"slices"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/score"
)

// RoutingKind is how an account stands with the router, as the Overview's
// ROUTING says it, and Accounts' Detail and Sessions' lines with it.
type RoutingKind int

// The kinds, one of which is said of an account: the first that holds, in the
// order routing and heldRouting judge them, which isn't the order here. A
// hold on some models' requests alone holds only where nothing holds the
// account back from every request, as its words say other models still come
// here.
const (
	// RoutingTokenless is an account without a usable token.
	RoutingTokenless RoutingKind = iota + 1
	// RoutingLimited is an account a limit holds back from every request.
	RoutingLimited
	// RoutingModelLimited is an account a limit holds back from some models'
	// requests alone.
	RoutingModelLimited
	// RoutingLapsed is an account whose subscription has ended: the API
	// refused its last read its organization's login, as RefusedRead finds
	// it.
	RoutingLapsed
	// RoutingRefused is an account whose token was refused: by the upstream,
	// as the router saw it, or by the API reading it, as RefusedRead finds it.
	RoutingRefused
	// RoutingModelRefused is an account one model's requests were refused on
	// alone.
	RoutingModelRefused
	// RoutingUnreadable is an account whose usage can't be read, nothing
	// read of it before.
	RoutingUnreadable
	// RoutingUnread is an account nothing has been read of yet.
	RoutingUnread
	// RoutingCapped is an account at its cap, which holds it back.
	RoutingCapped
	// RoutingCappedPinned is an account at its cap that the pool's pin
	// names, so new sessions still go to it.
	RoutingCappedPinned
	// RoutingModelCapped is an account at its cap in a model's own window
	// alone, as Fable's week, which holds back that model's requests alone.
	RoutingModelCapped
	// RoutingPressed is an account under pressure.
	RoutingPressed
	// RoutingIdle is an account whose 5-hour window has lapsed.
	RoutingIdle
	// RoutingNext is an account with room that new sessions go to.
	RoutingNext
	// RoutingOpen is an account with room.
	RoutingOpen
)

// Glyph is the glyph an account's words lead with, of its kind: ✕ without a
// usable token; ■ held back by a limit, a refusal or its subscription ended;
// ! unreadable; ○ not read yet, or idle; and ● otherwise.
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

// Routing is how an account stands with the router, as ROUTING says it: its
// kind, which its glyph and colour follow; its first words, as "at its cap";
// the clauses after them, each cut whole from the end where they don't fit,
// as "back 17:10" and "new sessions go elsewhere"; and its short form, as a
// phone has it, in parts, its first words first, as "at its cap" and
// "17:10".
type Routing struct {
	Kind    RoutingKind
	Says    string
	Clauses []string
	Short   []string
	// Back is when room returns to an account held back, where its clauses
	// say so, the first of them, as in "back 15:54": of one a limit or its
	// cap holds back from every request, when it's back, as its AccountNow's
	// Back has it; of one held back from some models' requests alone, when
	// they have room again. It's zero where they don't say, as where it isn't
	// known, or the pool's pin spends its cap.
	Back time.Time
}

// String is the words in full, a dot between each part, as in "at its cap ·
// back 17:10 · new sessions go elsewhere".
func (r Routing) String() string {
	return strings.Join(slices.Concat([]string{r.Says}, r.Clauses), " · ")
}

// What's said of an account at its cap, which holds it back, or the global
// pin spends, in full and short; of the account new sessions go to; and of
// an account held back from some models' requests alone, while another
// model's can still go there.
const (
	goElsewhere = "new sessions go elsewhere"
	stillPinned = "pinned, so new sessions still come here"
	pinnedShort = "pinned"
	comeHere    = "new sessions come here"
	stillComes  = "other models still come here"
)

// routing is how the account stands with the router at now: the first of the
// kinds that holds. A limit or a refusal is said even where its last read
// failed, as heldRouting says, and so is a read the API refused, even where
// it's the account's first; its usage unreadable only where nothing was
// read of it before, as otherwise its windows as last read say how it
// stands; its cap as cappedRouting says; under pressure at now, as
// underPressure judges it, when its pressure window runs out, as pressure
// says, At zero where it doesn't; idle at now, as idleAt judges it, when a
// prime starts it; and open, where new sessions go, as next says, of
// several accounts. Words from elsewhere show cleaned, and times as
// prose.Dated shows them.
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

// tokenlessRouting is how an account without a usable token stands: "no
// token · switchboard accounts token work"; or, where the token it holds is
// another subscription's, as its TokenForeign says, "its token is another
// subscription's · switchboard accounts token work · or add that subscription
// as an account of its own"; short, as prose.Tokenless says it.
func tokenlessRouting(a Account) Routing {
	give, short := prose.AccountsToken(a.ID), []string{prose.Tokenless(a.TokenForeign)}
	if a.TokenForeign {
		return Routing{Kind: RoutingTokenless, Says: prose.ForeignToken, Clauses: []string{give, prose.AddAsOwn}, Short: short}
	}
	return Routing{Kind: RoutingTokenless, Says: prose.Tokenless(false), Clauses: []string{give}, Short: short}
}

// renewToken is what's said of an account whose token is refused, after why.
const renewToken = "its token needs renewing"

// Renewing is what's said of an account whose read was refused, as the cause
// says why, after why: "its subscription needs renewing" of an ended
// subscription, and "its token needs renewing" of a refused token.
func (c StaleCause) Renewing() string {
	if c == StaleLapsed {
		return "its subscription needs renewing"
	}
	return renewToken
}

// heldRouting is how the account stands, held back at now by a limit or the
// upstream's refusal, reporting false where neither holds it back: from every
// request, its read refused, as refusedReadRouting says, first, as nothing
// but a read that comes back clean lifts it, though a limit holds it too;
// then a limit, till it's back from every hold, as back has it; then its
// token refused; else, where its cap holds it back from every request, as
// cappedRouting says that; else from some models' alone, a limit, then their
// family refused.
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

// refusedReadRouting is how an account stands whose last read the API
// refused, as cause says why, its words as StaleCause's Said has them, with
// no time it's back, as it's back once a read comes back clean: "subscription
// lapsed · its subscription needs renewing", short "lapsed"; or "token
// refused · its token needs renewing", short "refused".
func refusedReadRouting(cause StaleCause) Routing {
	says, short := cause.Said()
	kind := RoutingRefused
	if cause == StaleLapsed {
		kind = RoutingLapsed
	}
	return Routing{Kind: kind, Says: says, Clauses: []string{cause.Renewing()}, Short: []string{short}}
}

// cappedRouting is how the account stands at its cap at now, as policy says
// which windows every model shares, reporting false while no window of it
// has reached its cap, as reachedReserve judges: at it in a window every model
// shares, which holds it back from every request, as in "at its cap · back
// 17:10 · new sessions go elsewhere", back as back has it, and saying new
// sessions go elsewhere only where they go to another account, as
// elsewhere says; else in a model's own, as Fable's week, which holds back
// that model's requests alone, as in "Fable wk at its cap · back Mon 21:00 ·
// other models still come here", of its own kind, pinned or not. The global
// pin naming it spends its cap, so new sessions still come here.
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

// pressedRouting is how an account stands under pressure at now: when its
// pressure window runs out, as out says, as in "out ~16:05", as
// prose.RunOut tells it, where it does before it resets.
func pressedRouting(out RunOut, now time.Time) Routing {
	r := Routing{Kind: RoutingPressed, Says: "under pressure", Short: []string{"under pressure"}}
	if !out.At.IsZero() {
		r.Clauses = []string{"out ~" + prose.RunOut(now, out.At)}
	}
	return r
}

// onlyIf is the clause given, where so, else none.
func onlyIf(so bool, clause string) []string {
	if !so {
		return nil
	}
	return []string{clause}
}

// backAt is the clause that says when an account held back at now has room
// again, at t, as Back says it, as in "back 15:54": none where that's
// unknown.
func backAt(now, t time.Time) []string {
	if back := Back(now, t); back != "" {
		return []string{back}
	}
	return nil
}

// shortBack is the short form of what holds an account back, says, and when
// it has room again, at t, as in "limit reached · 15:54": says alone where
// that's unknown.
func shortBack(says string, now, t time.Time) []string {
	if t.IsZero() {
		return []string{says}
	}
	return []string{says, prose.Dated(now, t)}
}

// Back says when an account held back at now has room again, at t, as Dated
// shows it, as in "back 15:54": "" where that's unknown.
func Back(now, t time.Time) string {
	return clauseAt("back ", now, t)
}

// Till says until when what holds an account back at now holds, at t, as
// Dated shows it, as in "till 23:58": "" where that's unknown.
func Till(now, t time.Time) string {
	return clauseAt("till ", now, t)
}

// HeldTill says until when a hold held, lifting at t, as Till does, but as
// DatedAfar shows t, as a hold can run past a week: "till 08:24", or "till
// 28 Sep 15:08"; "" where that's unknown.
func HeldTill(now, t time.Time) string {
	return clauseShown("till ", prose.DatedAfar, now, t)
}

// clauseAt is the words given then t as Dated shows it at now: "" where t is
// unknown.
func clauseAt(words string, now, t time.Time) string {
	return clauseShown(words, prose.Dated, now, t)
}

// clauseShown is the words given then t as shows shows it at now: "" where t
// is unknown.
func clauseShown(words string, shows func(now, t time.Time) string, now, t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return words + shows(now, t)
}

// startsAt says when the lapsed window of the account with the given id
// starts again, as ROUTING says it of an idle account: at its prime, where
// the router says when that is, as primeOf has it, as in "window starts at
// its prime, 16:20"; else with its next request.
func (d Document) startsAt(id string, now time.Time) string {
	next := d.primeOf(id)
	if next.IsZero() {
		return "window starts with its next request"
	}
	return "window starts at its prime, " + prose.Dated(now, next)
}

// sharedFirst orders the windows with keys x and y as held lists them: one
// every model shares, as policy says, before one that isn't.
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

// label is the label of the account's window with the given key, or the key
// where it has none.
func (a Account) label(key string) string {
	if w, ok := a.Window(key); ok {
		return w.Label
	}
	return key
}
