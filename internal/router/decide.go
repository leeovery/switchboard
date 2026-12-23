package router

import (
	"time"

	"github.com/leeovery/switchboard/internal/score"
	"github.com/leeovery/switchboard/internal/status"
)

// Claude Code asks for an hour's prompt cache on a subscription. A session idle
// for longer has nothing cached to lose by moving.
const cacheLife = time.Hour

const (
	reasonPinned      = status.ReasonPinned
	reasonMovedByPin  = status.ReasonMovedByPin
	reasonSticky      = status.ReasonSticky
	reasonBound       = status.ReasonBound
	reasonPoolPin     = status.ReasonPoolPin
	reasonNew         = status.ReasonNew
	reasonUnsessioned = status.ReasonUnsessioned
	reasonNoRoom      = status.ReasonNoRoom
)

type situation struct {
	// Its Pin is the session's own pin, and its Pool the one the choice found
	// it in, whatever the request carried.
	req Request
	now time.Time
	// Zero for the pin the session was launched with. unpooled is the account
	// its own pin names outside the request's pool, so passed over.
	pinnedAt time.Time
	unpooled string
	current  assignment
	assigned bool
	// The pool's, not the session's own.
	pin      status.Pin
	accounts view
}

type decision struct {
	account string
	reason  string
	// The session's assignment stands, whether for its cache or its reasoning.
	sticky bool
	// Chosen as a new session's account is, so fresher usage could change it.
	afresh bool
	// "" unless passing over it changed the choice.
	passedOver string
	pressure   score.Pressure
	noRoom     bool
	reserved   bool
	closed     bool
	// What forced the session off its account, so all zero if it moves by
	// choice, such as by a pin. heldSince is when the refusals began, for
	// HeldByRead.
	held      Hold
	limit     int
	heldSince time.Time
	// Judged at the first request after the session's compaction. move then
	// says why the session stays, if it does.
	compacted bool
	move      score.Move
}

// The order: the session's own pin; the pool's pin, if it moves running
// sessions; the session's account, while its cache is warm or a move would lose
// its reasoning; the best account, as for a new session; and with no room
// anywhere, one to be refused on. A session kept on its account at its
// compaction is judged again, as a move then costs least. Only a pin spends an
// account's reserve.
func decide(s situation) decision {
	s.accounts = s.spending()
	d := s.choose()
	if s.compacted(d) {
		d = s.atCompaction(d)
	}
	if d.passedOver != "" {
		d.reason = status.PassingOver(d.reason, d.passedOver)
	}
	return d
}

func (s situation) spending() view {
	return s.accounts.spend(s.req.Pin).spend(s.pin.Accounts...)
}

// A pin gives way at a limit, so every account in the pool counts, pinned or
// not.
func (s situation) soonest() *Soonest {
	return s.spending().soonest()
}

func (s situation) atCompaction(d decision) decision {
	c, m := s.accounts.atCompaction(s.current.Account, s.pin.Accounts)
	if m.Verdict == score.Moves {
		d = chosen(c, status.Compacted(m.To, m.Left))
	}
	d.compacted, d.move = true, m
	return d
}

func (s situation) compacted(d decision) bool {
	return s.req.Compacted && d.sticky && s.req.Pin == ""
}

// Its own pin yielding forces a session off that account even if its cache is
// cold, as the pin would have kept it there.
func (s situation) choose() decision {
	pin := s.req.Pin
	switch {
	case pin == "":
		return s.unpinned()
	case s.yielded():
		return s.keep()
	case s.accounts.room(pin):
		return decision{account: pin, reason: reasonPinned}
	}
	d := s.unpinned()
	if !d.noRoom {
		d.reason = status.ReasonPinYields + pin + " " + s.unable(pin).why
	}
	if s.assigned && s.current.Account == pin {
		d = s.forcedOff(d)
	}
	return d
}

func (s situation) forcedOff(d decision) decision {
	if d.account != s.current.Account {
		held := s.unable(s.current.Account)
		d.held, d.limit, d.heldSince = held.by, held.limit, held.since
	}
	return d
}

func (s situation) unpinned() decision {
	if to, ok := s.moving(); ok {
		return decision{account: to.ID, reason: reasonMovedByPin, passedOver: to.PassedOver, pressure: to.Pressure}
	}
	if s.keepable() {
		return s.keep()
	}
	return s.afresh()
}

// A session that left its pin's account at a limit stays where it went: going
// back would cost a cache rebuild or its reasoning. A pin set since it was last
// routed is the user's say, so it's followed.
func (s situation) yielded() bool {
	return s.current.Pin == s.req.Pin && s.current.LastSeen.After(s.pinnedAt) &&
		s.current.Account != s.req.Pin && s.keepable()
}

// A session assigned since the pin was set isn't moved, so the pin moves each
// once.
func (s situation) moving() (score.Choice, bool) {
	if !s.assigned || !s.pin.Move || !s.current.AssignedAt.Before(s.pin.Since) || s.pin.Has(s.current.Account) {
		return score.Choice{}, false
	}
	return s.accounts.pinned(s.pin.Accounts)
}

func (s situation) keepable() bool {
	return s.assigned && !s.movesFree() && s.accounts.room(s.current.Account)
}

func (s situation) movesFree() bool {
	return !s.current.warm(s.now) && !s.losesReasoning()
}

// At a compaction, Claude Code's summary replaces the messages before the turns
// it keeps, so the thinking in those turns fails the API's prefix check, on any
// account. On Claude Sonnet 5.5 and Claude Haiku 5.5 it can still get through
// on its own account, so a move costs those a few turns' reasoning at most.
func (s situation) losesReasoning() bool {
	return s.req.Bound && !s.req.Compacted
}

func (s situation) keep() decision {
	reason := reasonSticky
	if !s.current.warm(s.now) {
		reason = reasonBound
	}
	return decision{account: s.current.Account, reason: reason, sticky: true}
}

func (s situation) afresh() decision {
	reason, preferred, forced := s.why()
	d := s.best(reason, preferred)
	if forced {
		return s.forcedOff(d)
	}
	return d
}

func (s situation) best(reason, preferred string) decision {
	c, ok := s.accounts.pick(preferred, s.pin.Accounts...)
	switch {
	case !ok:
		return s.noRoom()
	case c.Pinned:
		return chosen(c, reasonPoolPin)
	}
	return chosen(c, reason)
}

func chosen(c score.Choice, reason string) decision {
	return decision{account: c.ID, reason: reason, afresh: true, passedOver: c.PassedOver, pressure: c.Pressure}
}

// A session leaves an account that has left its pool however warm its cache. An
// idle one keeps to its own unless another is well ahead, so near-equal
// accounts don't trade places.
func (s situation) why() (reason, preferred string, forced bool) {
	switch {
	case s.req.Session == "":
		return reasonUnsessioned, "", false
	case !s.assigned:
		return reasonNew, "", false
	case s.accounts.left(s.current.Account):
		return status.ReasonMovedOff + s.current.Account + " " + whyLeftPool, "", true
	case s.movesFree():
		return status.Rescored(s.now.Sub(s.current.LastSeen)), s.current.Account, false
	default:
		return status.ReasonMovedOff + s.current.Account + " " + s.unable(s.current.Account).why, "", true
	}
}

type unableOn struct {
	why   string
	by    Hold
	limit int
	since time.Time
}

// The one place that says both why a move is made and which event counts it, so
// the two agree. A refused read comes before a limit or a reserve, as it holds
// the account back until a read comes back clean.
func (s situation) unable(id string) unableOn {
	if a, tried := s.req.attempt(id); tried {
		by, limit := s.accounts.tried(id, a.Why)
		return unableOn{why: a.Why, by: by, limit: limit}
	}
	if refused := s.accounts.heldByRead(id); refused.cause != 0 {
		return unableOn{why: status.WhyHeldBy(refused.cause), by: HeldByRead, since: refused.since}
	}
	why := status.WhyNoRoom
	if s.accounts.reserved(id) {
		why = status.WhyReserve
	}
	by, limit := s.accounts.holding(id)
	return unableOn{why: why, by: by, limit: limit}
}

// The request goes out only to be refused with the upstream's own reason, so
// never on an account held back by its reserve alone, which would serve it. One
// tried already goes nowhere: the upstream has said why.
func (s situation) noRoom() decision {
	d := decision{reason: reasonNoRoom, afresh: true, noRoom: true}
	if len(s.req.Tried) > 0 {
		return d
	}
	first := []string{s.req.Client}
	if s.assigned {
		first = []string{s.current.Account, s.req.Client}
	}
	if id, ok := s.accounts.fallback(first...); ok {
		d.account = id
		return d
	}
	switch {
	case s.accounts.reserving():
		d.reserved = true
	case s.accounts.has(s.req.Client):
		d.account = s.req.Client
	case !s.accounts.pooled(s.req.Client):
		d.closed = true
	}
	return d
}
