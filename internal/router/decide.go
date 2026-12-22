package router

import (
	"time"

	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/score"
	"github.com/leeovery/switchboard/internal/status"
)

// cacheLife is how long a session's prompt cache lasts unused: Claude Code
// asks for an hour on a subscription. A session idle for longer has nothing
// cached to lose by moving.
const cacheLife = time.Hour

// Why a request goes out on the account it does, as the log shows it, those
// the dashboard reads among them, which status names.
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

// situation is what's known when a request's account is chosen.
type situation struct {
	// req is pinned as its session's own pin has it, in the pool the view of
	// the accounts has it in.
	req Request
	now time.Time
	// pinnedAt is when the session was given its own pin while it ran, zero
	// for the one it was launched with; unpooled is the account its own pin
	// names where that's outside the request's pool, which is no pin for it,
	// "" otherwise.
	pinnedAt time.Time
	unpooled string
	// current is the session's assignment for the request's model, when
	// assigned is set.
	current  assignment
	assigned bool
	// pin is the pin of the request's pool, zero when there's none.
	pin status.Pin
	// accounts are what's known of the accounts, among which those the
	// request has been tried on have no room.
	accounts view
}

// decision is the account a request goes out on, and why.
type decision struct {
	account string
	reason  string
	// sticky is set when the session's assignment stands as it was.
	sticky bool
	// afresh is set when the account was chosen afresh, as a new session's
	// is, so fresher usage could change it.
	afresh bool
	// passedOver is the account under pressure the choice passed over, when
	// passing over those under pressure changed it: "" when it didn't. pressure
	// is how it stood, as the choice judged it, at the room the choice gave it.
	passedOver string
	pressure   score.Pressure
	// noRoom is set when no account has room for the request, so account is
	// only where it falls back to, or none: when reserved is set, the request
	// has been tried already, or no account the request can go out on will
	// take it.
	noRoom bool
	// reserved is set when the request goes out on no account, as every one
	// it could fall back to is held back by its reserve alone, which the
	// router never spends; back is when the first of them is let go, zero
	// when that isn't known.
	reserved bool
	back     time.Time
	// closed is set when the request goes out on no account, as none in its
	// pool will take it, and its client's account isn't in the pool.
	closed bool
	// held is what holds the request back on the session's account, where
	// the choice has to move the session off it, as it can't take the
	// request, and limit the identity of the limit, where that's what does,
	// as view's holding says: what forces the move. A move by choice, as by
	// pin, after the session's idle hour or at its compaction, carries none.
	// heldSince is when the refusals of the account's read that hold it
	// began, where its hold is what does, as the move's HeldSince carries it.
	held      Hold
	limit     int
	heldSince time.Time
	// compacted is set when the decision was judged at the first request
	// after the session's compaction, as compacted says, and move is how
	// moving the session was judged then: to move it, which the decision
	// does, or else why it stays.
	compacted bool
	move      score.Move
}

// decide chooses the account a request goes out on, in this order, room
// ending at an account's reserve but where a pin spends it:
//
//  1. The session's own pin, while its account has room: the one it was
//     given while it ran, else the one it was launched with. A session that
//     yielded its pin at a limit stays where it went while step 3 would keep
//     it there, until it's given a pin again.
//  2. The best of the pool's pin's accounts, for a session on another
//     account, assigned before a pin that moves running sessions: once each,
//     while one of them has room.
//  3. The session's account, while it has room and its cache there is warm,
//     or a move would lose its reasoning, as losesReasoning says.
//  4. Afresh: the best of the pool's pin's accounts while one has room, else
//     the account whose quota most needs using, of every account; either
//     way, a session that has idled keeps to its own account unless another
//     is well ahead, and those under pressure are passed over while another
//     isn't.
//  5. When no account has room, the session's account, else the client's,
//     else any, passing over those that refused the request lately and those
//     held back by their reserve alone; with none left but the latter, none.
//     A request tried already goes out on none.
//
// Every account it chooses among is in the request's pool, as the view of
// them holds no other: the client's account is fallen back to only where
// it's in the pool, a pin naming no account in it is no pin for it, and a
// session on an account that has left it moves off it, its cache's warmth
// disregarded, as why says.
//
// Where step 3 keeps the session at the first request after its compaction,
// as compacted says, it moves instead where step 4 would send a new session,
// should atCompaction judge it to. A choice that passing over those under
// pressure changed says so, naming the account passed over, after why it was
// made; and one that has to move the session off its account, as it can't
// take the request, says what held the request back there, as forcedOff
// does.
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

// spending is the view of the accounts with the reserves of those the
// session's own pin and the pool's name spent.
func (s situation) spending() view {
	return s.accounts.spend(s.req.Pin).spend(s.pin.Accounts...)
}

// soonest is the limit of the account that can take the request soonest, as
// the view's soonest has it, of the accounts as decide chooses among them: a
// pin gives way at a limit, so every one in the pool counts, pinned or not.
func (s situation) soonest() *quota.Limit {
	return s.spending().soonest()
}

// atCompaction judges moving the session from where d keeps it, at the first
// request after its compaction, to the account step 4 would send a new
// session to, as the view's atCompaction does: where it moves, the decision
// is that choice, made afresh, its reason the compaction's whether or not
// the pool's pin made the choice; else d. Either way it carries how the move
// was judged.
func (s situation) atCompaction(d decision) decision {
	c, m := s.accounts.atCompaction(s.current.Account, s.pin.Accounts)
	if m.Verdict == score.Moves {
		d = chosen(c, status.Compacted(m.To, m.Left))
	}
	d.compacted, d.move = true, m
	return d
}

// compacted reports whether d keeps the session on its account at the first
// request of its main conversation after its compaction, its own pin not
// holding it there: the moment a busy session's move is judged, whether or
// not its model's thinking is bound, as losesReasoning says.
func (s situation) compacted(d decision) bool {
	return s.req.Compacted && d.sticky && s.req.Pin == ""
}

// choose chooses as decide does, but for saying which account a choice passed
// over for pressure. A session whose own pin yields from the account it's on
// has to leave it, however its cache stands, as its pin would keep it there.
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

// forcedOff returns d, a choice that has to leave the session's account, as
// it can't take the request, with what held the request back there, as
// unable has it, where d moves the session off it.
func (s situation) forcedOff(d decision) decision {
	if d.account != s.current.Account {
		held := s.unable(s.current.Account)
		d.held, d.limit, d.heldSince = held.by, held.limit, held.since
	}
	return d
}

// unpinned chooses as decide does from step 2 on.
func (s situation) unpinned() decision {
	if to, ok := s.moving(); ok {
		return decision{account: to.ID, reason: reasonMovedByPin, passedOver: to.PassedOver, pressure: to.Pressure}
	}
	if s.keepable() {
		return s.keep()
	}
	return s.afresh()
}

// yielded reports whether the session left the account its own pin names,
// having found it without room, and can stay where it went: bringing it back
// would cost a cache rebuild for nothing, or its reasoning. A pin given since
// the session was last routed is the user's say, which it heeds.
func (s situation) yielded() bool {
	return s.current.Pin == s.req.Pin && s.current.LastSeen.After(s.pinnedAt) &&
		s.current.Account != s.req.Pin && s.keepable()
}

// moving returns the account the pool's pin moves the session to, the best of
// its accounts, as the view's pinned says: it moves running sessions, it was
// set after the session was assigned, and the session's account isn't one of
// them. It reports false when the pin doesn't move the session, or none of
// its accounts has room.
func (s situation) moving() (score.Choice, bool) {
	if !s.assigned || !s.pin.Move || !s.current.AssignedAt.Before(s.pin.Since) || s.pin.Has(s.current.Account) {
		return score.Choice{}, false
	}
	return s.accounts.pinned(s.pin.Accounts)
}

// keepable reports whether the session can stay on its account: there's room,
// and a move would cost the session something.
func (s situation) keepable() bool {
	return s.assigned && !s.movesFree() && s.accounts.room(s.current.Account)
}

// movesFree reports whether the session can move at no cost: its cache has
// gone cold, and a move loses none of its reasoning.
func (s situation) movesFree() bool {
	return !s.current.warm(s.now) && !s.losesReasoning()
}

// losesReasoning reports whether a move would lose the session's reasoning:
// its model's thinking is bound to its account, but at the first request
// after its compaction, when little or none is left. Claude Code's summary
// has replaced the messages that came before the turns it keeps, so the
// thinking in those turns fails the API's prefix check: a 400 error on some
// models, on any account, and on Claude Sonnet 5.5 and Claude Haiku 5.5 one at
// times, where the thinking otherwise still reaches the model on its own
// account. A move then costs those two a few turns' reasoning at most.
func (s situation) losesReasoning() bool {
	return s.req.Bound && !s.req.Compacted
}

// keep keeps the session on its account: sticky while its cache there is
// warm, and bound once it's cold, kept only for the reasoning a move would
// lose.
func (s situation) keep() decision {
	reason := reasonSticky
	if !s.current.warm(s.now) {
		reason = reasonBound
	}
	return decision{account: s.current.Account, reason: reason, sticky: true}
}

// afresh chooses the account of a new session, of one that can move at no
// cost, or of one whose account has no room, which has to leave it: among the
// pool's pin's accounts while one has room, else among every account.
func (s situation) afresh() decision {
	reason, preferred, forced := s.why()
	d := s.best(reason, preferred)
	if forced {
		return s.forcedOff(d)
	}
	return d
}

// best chooses the account a request chosen afresh goes to, for reason, or as
// the pool's pin's where it's one of those, keeping to preferred unless
// another is well ahead, as afresh says.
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

// chosen is the decision to send the request to the account chosen afresh,
// for reason, and the account under pressure the choice passed over, if any,
// and how it stood.
func chosen(c score.Choice, reason string) decision {
	return decision{account: c.ID, reason: reason, afresh: true, passedOver: c.PassedOver, pressure: c.Pressure}
}

// why says why the account is being chosen afresh, which account the choice
// prefers, and whether the session has to leave its own: one whose account
// has left the request's pool, as the view's left says, leaves it, however
// its cache stands; a session that has idled keeps to its own when another is
// only a little ahead, so near-equal accounts don't trade places, and moves
// by choice; one that hasn't is chosen afresh as its account can't take the
// request.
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

// unableOn is why an account can't take a request, and what holds the
// request back there, as the move it forces is counted: the hold, the
// identity of the limit, where that's what does, and when the refusals of
// its read began, where its hold of a read refused does.
type unableOn struct {
	why   string
	by    Hold
	limit int
	since time.Time
}

// unable says why the account with the given id can't take the request, and
// what holds it back, one owner of both, so a move's reason and the event it
// counts in agree: what went wrong when the request went out on it, held as
// that says, as the view's tried has it; else that its last read was
// refused, and why, which holds it back till a read comes back clean,
// whatever else does; else that it has reached its reserve, when that alone
// holds it back; else that it has no room, held as the view has it.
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

// noRoom is where a request goes when no account has room for it, for the
// upstream to refuse it there, saying why: the session's account, else the
// client's, else any other the view falls back to, each in the request's
// pool. With every one refused, it's the client's, where the request can go
// out on that; with none it can, it's none, and the proxy answers for it,
// sending nothing, the session left where it was: as the router can't send
// on the client's account, or, closed, as it's outside the pool. With none
// left but those held back by their reserve alone, it's none, and
// switchboard answers for the upstream: the router never spends a reserve. A
// request tried already goes nowhere else: the upstream has said why on the
// accounts it was tried on.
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
	if s.accounts.reserving() {
		d.reserved = true
		if l := s.accounts.soonest(); l != nil {
			d.back = l.Until
		}
		return d
	}
	switch {
	case s.accounts.has(s.req.Client):
		d.account = s.req.Client
	case !s.accounts.pooled(s.req.Client):
		d.closed = true
	}
	return d
}
