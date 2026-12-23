package router

import (
	"maps"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/events"
	"github.com/leeovery/switchboard/internal/score"
	"github.com/leeovery/switchboard/internal/status"
)

// windows are those the reserve holds back. event is the cap's event, 0 if none
// was told, as for an account first seen already at its cap.
type capped struct {
	windows []string
	event   int
}

type refusedUntil struct {
	request string
	until   time.Time
}

// What forced a move, kept until its event is told. family is the model family
// held back.
type awaiting struct {
	held   Hold
	limit  int
	family string
}

// News of a limit can come after news of the same limit reached again, or of
// its lift, so go by its identity, not by the order. An older limit whose event
// is gone or closed is dropped. A lifted limit's identity is never reused, so
// its late news stays lifted.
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

// A refusal of the same status and family, while one holds, joins its event.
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

// Its start is dated no earlier than the event files can still be changed, with
// the true start in Since. A read refused again while held is never told, so
// nothing joins it.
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

// A hold that began after now, when the accounts were looked at, began after
// this lift, so it stays.
func (r *recent) holdLifted(account string, now time.Time) {
	if h, ok := r.newestHold(account, now, func(at time.Time) bool { return !at.After(now) }); ok {
		h.Until = now
		h.mark()
	}
}

// The lift is remembered so late news of the limit can't hold it again, and
// forgotten once no event from then can change.
func (r *recent) limitLifted(e LimitLifted, now time.Time) {
	maps.DeleteFunc(r.lifts, func(_ int, at time.Time) bool { return !changesFrom(at, now) })
	r.lifts[e.Limit] = now
	if h, ok := r.limitEvent(e.Limit, now); ok {
		h.liftedAt(now)
	}
}

func (r *recent) lifted(e RefusalLifted, now time.Time) {
	holds := refusalHolding(e.Account, e.Family, now)
	for i := range r.kept {
		if h := &r.kept[i]; holds(h) {
			h.lift(e.Request, now)
		}
	}
}

// A refusal with no family is of the token, so one lift ends it for every
// request. Otherwise the event holds as long as the latest request left in it.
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

// Every early lift goes through here, so the account's next hold is dated from
// its own start, even if there was no room between.
func (h *happening) liftedAt(until time.Time) {
	if h.Until.After(until) {
		l := endedBy(h.AsLimit(), until)
		h.Until, h.Resets = l.Until, l.Resets
		h.mark()
	}
}

// An account seen for the first time already at its cap makes no event, as
// there's nothing to compare it with. A pin spends the reserve, so there's no
// cap under one. r.mu must be held.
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

// r.mu must be held.
func (r *recent) cap(a status.Account, windows []string, now time.Time) int {
	h := r.keep(happening{Kind: status.EventCap, Account: a.ID, Windows: slices.Clone(windows), Until: lastReset(a, windows), Reserve: a.Reserve}, now)
	r.countWaiting(h)
	return h.ID
}

// Zero if no reset is known.
func lastReset(a status.Account, keys []string) time.Time {
	var last time.Time
	for _, key := range keys {
		if w, ok := a.Window(key); ok {
			last = score.Later(last, w.ResetsAt)
		}
	}
	return last
}

func (h *happening) join(windows []string, until, now time.Time) {
	h.holdAs(status.Limit{Windows: withEach(h.Windows, windows...), Until: score.Later(h.Until, until)}, now)
}

func (h *happening) joinLimit(l status.Limit, now time.Time) {
	h.holdAs(reachedToo(h.AsLimit(), l, score.Later), now)
}

// A limit naming no window holds them all, so none joins it later.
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

// It reports false for a move by choice too, and if the event is yet to be told
// or is no longer kept. The token's refusal comes before the family's. r.mu
// must be held.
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

var heldBy = map[string]Hold{status.EventLimit: HeldByLimit, status.EventCap: HeldByReserve, status.EventRefused: HeldByRefusal, status.EventHeld: HeldByRead}

// h.Family is "" for a refusal of the token, or a hold: those hold back every
// family.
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

// r.mu must be held.
func (r *recent) countWaiting(h *happening) {
	for i := range r.kept {
		if move := &r.kept[i]; move.waitsFor(h) {
			count(h, move)
			move.mark()
		}
	}
}

// A look at the accounts after the move has told its cap by now, if it ever
// will, and a refusal or hold is told as it comes. A limit can still be told
// late. r.mu must be held.
func (r *recent) unawaited(heard int) {
	for i := range r.kept {
		if move := &r.kept[i]; move.ID <= heard && move.waits.held != 0 && move.waits.held != HeldByLimit {
			move.waits = awaiting{}
		}
	}
}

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

// r.mu must be held.
func (r *recent) limitEvent(limit int, now time.Time) (*happening, bool) {
	if limit == 0 {
		return nil, false
	}
	return r.find(func(h *happening) bool {
		return h.Kind == status.EventLimit && h.Limit == limit && h.changes(now)
	})
}

// r.mu must be held.
func (r *recent) capEvent(account string, now time.Time) (*happening, bool) {
	h, ok := r.byID(r.caps[account].event)
	return h, ok && h.changes(now)
}

// A hold that began before the refusals that forced e isn't the one: it may
// have been left open, by lifting while its account was out of quota. The move
// waits for the right one. HeldSince is zero if e doesn't say, which takes any.
// r.mu must be held.
func (r *recent) forcingHold(e Moved, now time.Time) (*happening, bool) {
	h, ok := r.newestHold(e.From, now, func(time.Time) bool { return true })
	return h, ok && !h.At.Before(e.HeldSince)
}

// Reports whether it still holds. Only the newest can, as each starts only once
// the last has lifted. r.mu must be held.
func (r *recent) newestHold(account string, now time.Time, begun func(at time.Time) bool) (*happening, bool) {
	h, ok := r.find(func(h *happening) bool {
		return h.Kind == status.EventHeld && h.Account == account && begun(h.At)
	})
	return h, ok && h.Until.IsZero() && h.changes(now)
}

// family is "" for refusals of the token.
func refusalHolding(account, family string, now time.Time) func(h *happening) bool {
	return func(h *happening) bool {
		return h.Kind == status.EventRefused && h.Account == account && h.Family == family && h.Until.After(now) && h.changes(now)
	}
}
