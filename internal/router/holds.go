package router

import (
	"maps"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/events"
	"github.com/leeovery/switchboard/internal/score"
	"github.com/leeovery/switchboard/internal/status"
)

// capped is how an account stood at its reserve as last looked at: the
// windows its reserve held back, none when it held back none, and the id of
// its cap's event while the cap holds, 0 where none was told, as for an
// account at its cap as it's first looked at.
type capped struct {
	windows []string
	event   int
}

// refusedUntil is a request the upstream refused on an account, whose
// refusal holds until until.
type refusedUntil struct {
	request string
	until   time.Time
}

// awaiting is what forced a move, while the event the move is to be counted
// in is yet to be told: a limit, by its identity, or the cap, the refusal or
// the hold of the account the move left, which held back the requests of
// family.
type awaiting struct {
	held   Hold
	limit  int
	family string
}

// reached keeps a limit an account reached at now, by the limit's identity,
// whatever order its news comes in, as the news of a limit can come after
// the news of it reached again, or of its lift: one whose event is kept, and
// can change, joins it; and one newer than every limit heard of the account
// is news of its own, which counts the moves it forced that came first. One
// heard of before, whose event is no longer kept, or can't change, is
// dropped. The news of a limit whose lift is heard of already is from before
// it, as a lifted limit's identity is never reached again: it's kept lifted
// then, its windows joining as of the lift, its until not widened past it.
func (r *recent) reached(e LimitReached, now time.Time) {
	lift, lifted := r.lifts[e.Limit]
	if h, ok := r.limitEvent(e.Limit, now); ok {
		if lifted {
			h.joinLimit(endedBy(e.asLimit(), h.Until), h.Until)
		} else {
			h.joinLimit(e.asLimit(), now)
		}
		return
	}
	if e.Limit <= r.limits[e.Account] {
		return
	}
	r.limits[e.Account] = e.Limit
	h := r.keep(happening{Kind: status.EventLimit, Account: e.Account, Windows: slices.Clone(e.Windows), Until: e.Until, Resets: maps.Clone(e.Resets), Limit: e.Limit}, now)
	if lifted {
		h.liftedAt(score.Later(lift, h.At))
	}
	r.countWaiting(h)
}

// refused keeps a refusal of an account at now: one renewed while the event
// of the account's refusal with its status and family holds, and can change,
// joins it, holding as long as the latest it's told of; any other is news of
// its own. Either way, it counts the moves it forced that came first.
func (r *recent) refused(e Refused, now time.Time) {
	refusal := refusedUntil{request: e.Request, until: e.Until}
	holds := refusalHolding(e.Account, e.Family, now)
	h, renewed := r.find(func(h *happening) bool { return holds(h) && h.Status == e.Status })
	if renewed {
		h.requests = append(h.requests, refusal)
		h.join(nil, e.Until, now)
	} else {
		h = r.keep(happening{Kind: status.EventRefused, Account: e.Account, Until: e.Until, Status: e.Status, Family: e.Family, requests: []refusedUntil{refusal}}, now)
	}
	r.countWaiting(h)
}

// readHeld keeps the hold the API's refusal of an account's read started, as
// news, as it's told at now, its cause in the words StaleCause's Said gives
// it, counting the moves it forced that came first. One that says when it
// began, as one told late does, is kept from then, as Since says, but no
// earlier than the files take an event back, its true start in Since; one
// that doesn't is kept from now. A read refused again while it holds is
// never told, so it's never joined: nor is its lift, which room again tells.
func (r *recent) readHeld(e ReadHeld, now time.Time) {
	cause, _ := status.RefusedRead(e.Refused).Said()
	held := happening{Kind: status.EventHeld, Account: e.Account, Reason: cause, Status: e.Status}
	at := now
	if !e.Since.IsZero() {
		held.Since = e.Since.UTC()
		at = score.Later(held.Since, now.AddDate(0, 0, 1-events.ChangesFor))
	}
	r.countWaiting(r.keep(held, at))
}

// holdLifted ends at now the account's newest hold begun by now, where it
// holds still, as newestHold has it, as room again a look at now tells its
// lift, so a move after it is never counted in it: a hold told since the
// look read the accounts is one after the lift, and holds on.
func (r *recent) holdLifted(account string, now time.Time) {
	if h, ok := r.newestHold(account, now, func(at time.Time) bool { return !at.After(now) }); ok {
		h.Until = now
		h.mark()
	}
}

// limitLifted ends early, at now, the event of the limit a lifting tells
// of, by its identity, while it's kept and can change, as liftedAt says; and
// remembers the lift, so no news of the limit reached heard after it holds
// the limit on, as reached says, forgetting each lift no event begun then
// could change by now.
func (r *recent) limitLifted(e LimitLifted, now time.Time) {
	maps.DeleteFunc(r.lifts, func(_ int, at time.Time) bool { return !changesFrom(at, now) })
	r.lifts[e.Limit] = now
	if h, ok := r.limitEvent(e.Limit, now); ok {
		h.liftedAt(now)
	}
}

// lifted ends early the refusals a lifting tells of, kept, in force at now
// and able to change, as lift says.
func (r *recent) lifted(e RefusalLifted, now time.Time) {
	holds := refusalHolding(e.Account, e.Family, now)
	for i := range r.kept {
		if h := &r.kept[i]; holds(h) {
			h.lift(e.Request, now)
		}
	}
}

// lift ends early, at now, the refusal of every request its event joined, for
// a refusal of the account's token; else the refusal of the request with the
// given id, if it joined it, the event then holding as long as the latest of
// the others it joined, if any holds longer, as liftedAt says.
func (h *happening) lift(request string, now time.Time) {
	if h.Family == "" {
		h.requests = nil
	}
	h.requests = slices.DeleteFunc(h.requests, func(q refusedUntil) bool { return q.request == request })
	until := now
	for _, q := range h.requests {
		until = score.Later(until, q.until)
	}
	h.liftedAt(until)
}

// liftedAt has the event of a hold, a limit's or a refusal's, lifted early,
// end at until: its until brought forward to then, where it held past it,
// marked to be filed again. It's the one rule a hold lifting early is told
// by, so the next hold of the account is dated from its own start, whether
// or not the account has room between.
func (h *happening) liftedAt(until time.Time) {
	if h.Until.After(until) {
		l := endedBy(h.AsLimit(), until)
		h.Until, h.Resets = l.Until, l.Resets
		h.mark()
	}
}

// capping keeps what the accounts' reserves, as they stand at now, call for
// since they were last looked at: a cap reached by an account whose reserve
// held back none of its windows before, as news, counting the moves it forced
// that came first; and a cap reached again while it holds, in other windows
// perhaps, joining its event. A cap holds while the account's reserve holds
// back a window of it, and the pool's pin doesn't name it, which spends its
// reserve. The first look at an account read calls for none, as there's
// nothing yet to compare it with. r.mu must be held.
func (r *recent) capping(accounts []status.Account, pin status.Pin, now time.Time) {
	for _, a := range accounts {
		was, seen := r.caps[a.ID]
		if len(a.Windows) == 0 {
			delete(r.caps, a.ID)
			continue
		}
		is := capped{windows: a.AtReserve}
		if pin.Has(a.ID) {
			is.windows = nil
		}
		switch {
		case len(is.windows) == 0:
		case len(was.windows) == 0 && seen:
			is.event = r.cap(a, is.windows, now)
		default:
			is.event = was.event
			if h, ok := r.capEvent(a.ID, now); ok {
				h.join(is.windows, lastReset(a, is.windows), now)
			}
		}
		r.caps[a.ID] = is
	}
}

// cap keeps the cap the account reached at now in windows, its reserve as it
// came, counting the moves it forced that came first, and returns its
// event's id. r.mu must be held.
func (r *recent) cap(a status.Account, windows []string, now time.Time) int {
	h := r.keep(happening{Kind: status.EventCap, Account: a.ID, Windows: slices.Clone(windows), Until: lastReset(a, windows), Reserve: a.Reserve}, now)
	r.countWaiting(h)
	return h.ID
}

// lastReset returns when the last of the account's windows with the given
// keys resets, zero when none's reset is known.
func lastReset(a status.Account, keys []string) time.Time {
	var last time.Time
	for _, key := range keys {
		if w, ok := a.Window(key); ok {
			last = score.Later(last, w.ResetsAt)
		}
	}
	return last
}

// join has the event of a cap or a refusal take in what holds its account
// back, reached again at now while it holds, in more windows perhaps, and till
// later.
func (h *happening) join(windows []string, until, now time.Time) {
	h.holdAs(status.Limit{Windows: withEach(h.Windows, windows...), Until: score.Later(h.Until, until)}, now)
}

// joinLimit has the event of a limit take in the limit reached again at now
// while it holds, as l says, lifting off each window as the later of the two
// does.
func (h *happening) joinLimit(l status.Limit, now time.Time) {
	h.holdAs(reachedToo(h.AsLimit(), l, score.Later), now)
}

// holdAs has the event of what holds an account back hold as l says from now
// on, in the windows it does and more, perhaps, marking it where that changes
// it. Each window it didn't hold joins it at now, as its Joined keeps: a
// window it names held it already, as did every window where it names none,
// as a limit naming none holds them all.
func (h *happening) holdAs(l status.Limit, now time.Time) {
	if len(h.Windows) > 0 {
		for _, key := range l.Windows {
			if !slices.Contains(h.Windows, key) {
				h.Joined = withTime(h.Joined, key, now)
			}
		}
	}
	if len(l.Windows) != len(h.Windows) || !l.Until.Equal(h.Until) || !maps.EqualFunc(l.Resets, h.Resets, time.Time.Equal) {
		h.mark()
	}
	h.Windows, h.Until, h.Resets = l.Windows, l.Until, l.Resets
}

// moved keeps a session's move at now, counting it among the sessions what
// forced it moved, in the event of that, which the move then names: the
// limit, cap, refusal or hold that held its request back on the account it
// left. Where that event is yet to be told, the move waits for it, as
// waitFor says.
func (r *recent) moved(e Moved, now time.Time) {
	move := happening{Kind: status.EventMoved, Session: bounded(e.Session), Model: bounded(e.Model), Dir: e.Dir, Project: e.Project, From: e.From, To: e.To, Reason: e.Reason,
		Pool: e.Pool}
	if h, ok := r.forcing(e, now); ok {
		count(h, &move)
	} else {
		move.waits = r.waitFor(e)
	}
	r.keep(move, now)
}

// forcing returns the kept event of what forced a move, while it can change:
// the limit's, by its identity; the cap's of the account the move left, while
// it holds; the refusal's of that account, while it holds back the move's
// model family, its token's before the family's; or the newest hold's of
// that account, as no time ends one. It reports false for a move by choice,
// and where that event is yet to be told, or is no longer kept. r.mu must be
// held.
func (r *recent) forcing(e Moved, now time.Time) (*happening, bool) {
	switch e.Held {
	case HeldByLimit:
		return r.limitEvent(e.Limit, now)
	case HeldByReserve:
		return r.capEvent(e.From, now)
	case HeldByRefusal:
		if h, ok := r.find(refusalHolding(e.From, "", now)); ok {
			return h, true
		}
		return r.find(refusalHolding(e.From, r.state.family(e.Model), now))
	case HeldByRead:
		return r.forcingHold(e, now)
	}
	return nil, false
}

// waitFor returns what a move waits for, where the event of what forced it is
// yet to be told: a limit newer than every limit heard of the account it
// left, by its identity, which tells of it once it's heard of; the cap of
// that account, which a look at the accounts finds; its refusal, holding
// back the move's model family, which tells of it as it comes; or its hold,
// which tells of it as it starts. It returns zero for a move by choice, and
// for a limit heard of before, whose event is no longer kept.
func (r *recent) waitFor(e Moved) awaiting {
	switch e.Held {
	case HeldByLimit:
		if e.Limit > r.limits[e.From] {
			return awaiting{held: HeldByLimit, limit: e.Limit}
		}
	case HeldByReserve, HeldByRefusal, HeldByRead:
		return awaiting{held: e.Held, family: r.state.family(e.Model)}
	}
	return awaiting{}
}

// heldBy is what each kind of event that counts the moves it forced holds an
// account back by.
var heldBy = map[string]Hold{status.EventLimit: HeldByLimit, status.EventCap: HeldByReserve, status.EventRefused: HeldByRefusal, status.EventHeld: HeldByRead}

// waitsFor reports whether the move waits for h, newly told or joined, to be
// counted in: the limit's with the identity it waits for; or the cap's, the
// refusal's or the hold's of the account it left, as it waits for, the
// refusal holding back its model family, every family for the token's, as a
// hold does.
func (move *happening) waitsFor(h *happening) bool {
	switch w := move.waits; {
	case w.held == 0 || w.held != heldBy[h.Kind]:
		return false
	case w.held == HeldByLimit:
		return w.limit == h.Limit
	default:
		return move.From == h.Account && (h.Family == "" || h.Family == w.family)
	}
}

// countWaiting counts in h, the event of what forced them, newly told or
// joined, the moves kept waiting for it. r.mu must be held.
func (r *recent) countWaiting(h *happening) {
	for i := range r.kept {
		if move := &r.kept[i]; move.waitsFor(h) {
			count(h, move)
			move.mark()
		}
	}
}

// unawaited has the moves heard up to the id heard that still wait for a
// cap, a refusal or a hold wait no more: a look reading the accounts after
// them told of the cap that forced them, if it could be told of, and a
// refusal or a hold is told of as it comes. r.mu must be held.
func (r *recent) unawaited(heard int) {
	for i := range r.kept {
		if move := &r.kept[i]; move.ID <= heard && move.waits.held != 0 && move.waits.held != HeldByLimit {
			move.waits = awaiting{}
		}
	}
}

// count counts a move in h, the event of what forced it, which the move
// then names, a limit's as its limit too.
func count(h, move *happening) {
	if h.moves.add(move.Session, move.To) {
		h.Count, h.To = h.moves.moved()
		h.mark()
	}
	move.ForcedBy, move.waits = h.ID, awaiting{}
	if h.Kind == status.EventLimit {
		move.Limit = h.ID
	}
}

// limitEvent returns the kept event of the limit with the given identity,
// while it can change at now, reporting false when there's none. r.mu must
// be held.
func (r *recent) limitEvent(limit int, now time.Time) (*happening, bool) {
	if limit == 0 {
		return nil, false
	}
	return r.find(func(h *happening) bool {
		return h.Kind == status.EventLimit && h.Limit == limit && h.changes(now)
	})
}

// capEvent returns the kept event of the account's cap, while it holds, and
// can change at now, reporting false when there's none. r.mu must be held.
func (r *recent) capEvent(account string, now time.Time) (*happening, bool) {
	h, ok := r.byID(r.caps[account].event)
	return h, ok && h.changes(now)
}

// forcingHold returns the event of the hold that forced the move e, as
// forcing does: the newest hold of the account it left, where it holds still,
// as newestHold has it, and began at or after the refusals the move was
// forced by, as its HeldSince says, whatever the move's own time; any open
// one, where the move doesn't say. An older hold left open, as one that
// lifted while its account was out of quota, never counts a move of the
// hold after it, which waits for that hold to be told. r.mu must be held.
func (r *recent) forcingHold(e Moved, now time.Time) (*happening, bool) {
	h, ok := r.newestHold(e.From, now, func(time.Time) bool { return true })
	return h, ok && !h.At.Before(e.HeldSince)
}

// newestHold returns the event of the account's newest hold kept that began
// as begun says, reporting whether it holds still: it hasn't lifted, and
// can change at now. Only the newest can hold, as a hold starts afresh only
// once the one before it has lifted. r.mu must be held.
func (r *recent) newestHold(account string, now time.Time, begun func(at time.Time) bool) (*happening, bool) {
	h, ok := r.find(func(h *happening) bool {
		return h.Kind == status.EventHeld && h.Account == account && begun(h.At)
	})
	return h, ok && h.Until.IsZero() && h.changes(now)
}

// refusalHolding returns what picks out the events of the account's refusals
// that hold back the requests of family at now, every request when that's
// "", and can change.
func refusalHolding(account, family string, now time.Time) func(h *happening) bool {
	return func(h *happening) bool {
		return h.Kind == status.EventRefused && h.Account == account && h.Family == family && h.Until.After(now) && h.changes(now)
	}
}
