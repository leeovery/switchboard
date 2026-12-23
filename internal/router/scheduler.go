package router

import (
	"context"
	"time"

	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/score"
	"github.com/leeovery/switchboard/internal/status"
)

const (
	// Short, as a session's first request waits for it.
	probeWait      = 8 * time.Second
	recheckWait    = 5 * time.Second
	beforeChoosing = "before choosing"
)

// It keeps a session's requests of a model on one account, so their prompt
// cache stays warm, along with their reasoning if the model's thinking is bound
// to the account. decide has the whole order.
type scheduler struct {
	accounts      accounts
	state         *state
	sessions      *sessions
	probes        *probes
	due, dueAgain func(id string, now time.Time) bool
	now           func() time.Time
	emit          func(Event)
}

// It decides again after each look for probes, even if none was due. A reading
// can land between the decision and the look, which then finds nothing due. And
// a window can reset, or a limit lift, while the look waits, with no reading to
// show for it.
func (s *scheduler) Choose(ctx context.Context, req Request) Choice {
	d, on := s.decide(req)
	if d.afresh {
		s.probes.await(ctx, s.accounts.sendable().only(on.accounts.ids()), s.due, probeWait, beforeChoosing)
		d, on = s.decideAgain(req, d)
	}
	if d.noRoom {
		s.recheck(ctx, req)
		d, on = s.decideAgain(req, d)
	}
	if d.passedOver != "" {
		notePressure(req, d)
	}
	if d.compacted {
		noteCompaction(req, d)
	}
	if on.unpooled != "" {
		attrs := []any{"id", req.ID, "pin", on.unpooled, "session", status.ShortID(req.Session)}
		logger.Debug("pin ignored: account isn't in the request's pool", append(attrs, poolSaid(on.req.Pool)...)...)
	}
	c := Choice{Account: d.account, Reason: d.reason, Pool: on.req.Pool, NoRoom: d.noRoom, Reserved: d.reserved, Closed: d.closed}
	if d.noRoom {
		c.Soonest = on.soonest()
	}
	if req.remembered(d.account) {
		c.New, c.From = s.remember(on, d)
	}
	return c
}

func (s *scheduler) Answered(req Request, account, reason string) {
	if req.Check {
		return
	}
	a, ok := s.sessions.started(s.placed(req).key())
	if !ok {
		return
	}
	if a.Account != account {
		a.Account, a.Reason = account, reason
	}
	s.emit(SessionStarted{Session: req.Session, Model: req.Model, Account: a.Account, Reason: a.Reason, Pool: a.Pool, Dir: a.Dir, Project: a.Project})
}

func (s *scheduler) Forget(req Request) (string, bool) {
	left, back, ok := s.sessions.forget(s.placed(req))
	attrs := []any{"id", req.ID, "session", status.ShortID(req.Session), "model", req.Model}
	switch {
	case !ok:
	case back.Account == "":
		logger.Debug("forgot a new session whose request went unanswered", attrs...)
	case back.Account != left.Account:
		logger.Info("session back where it was before its request", append(attrs, "account", back.Account)...)
	default:
		logger.Debug("session's assignment put back as it stood before its request",
			append(attrs, "account", back.Account, "reason", back.Reason, "assigned", back.AssignedAt, "last_seen", back.LastSeen)...)
	}
	return back.Account, ok
}

func (s *scheduler) OnAccount(req Request, account string, now time.Time) time.Duration {
	return s.sessions.onAccount(s.placed(req).key(), account, now)
}

func (s *scheduler) placed(req Request) Request {
	req.Pool = s.state.pools.current().of(req.Pool)
	return req
}

// A session that's new to the request's pool is new there, whatever it has in
// another.
func (s *scheduler) decide(req Request) (decision, situation) {
	now := s.now()
	accounts := s.view(req, now)
	req.Pool = accounts.pool
	on := s.sessions.lookup(req.key()).situation(req, now, accounts)
	return decide(on), on
}

func (s *scheduler) decideAgain(req Request, was decision) (decision, situation) {
	d, on := s.decide(req)
	if changed := d.changes(was); len(changed) > 0 {
		logger.Debug("decision overturned", append([]any{"id", req.ID, "session", status.ShortID(req.Session), "model", req.Model}, changed...)...)
	}
	return d, on
}

func (d decision) changes(was decision) []any {
	var attrs []any
	note := func(key string, differs bool, now, before any) {
		if differs {
			attrs = append(attrs, key, now, key+"_before", before)
		}
	}
	note("account", d.account != was.account, d.account, was.account)
	note("reason", d.reason != was.reason, d.reason, was.reason)
	note("no_room", d.noRoom != was.noRoom, d.noRoom, was.noRoom)
	note("reserved", d.reserved != was.reserved, d.reserved, was.reserved)
	note("closed", d.closed != was.closed, d.closed, was.closed)
	note("held", d.held != was.held, d.held, was.held)
	note("limit", d.limit != was.limit, d.limit, was.limit)
	note("passed_over", d.passedOver != was.passedOver, d.passedOver, was.passedOver)
	return attrs
}

// It passes over the session's own pin, probes nothing and logs nothing. It
// returns "" if it can't say: the session has no assignment for the model
// there, or no account has room.
func (s *scheduler) auto(in sessionIn, model string, now time.Time) string {
	return s.autoOn(in, model, now, func(pool string) view { return s.state.glance(pool, model, now) })
}

func (s *scheduler) autoOn(in sessionIn, model string, now time.Time, glance func(pool string) view) string {
	req := Request{Session: in.session, Pool: in.pool, Model: model, Bound: s.sessions.bound(model)}
	found := s.sessions.lookup(req.key())
	if !found.assigned {
		return ""
	}
	found.given = false
	d := decide(found.situation(req, now, glance(req.Pool)))
	if d.noRoom {
		return ""
	}
	return d.account
}

func (s *scheduler) view(req Request, now time.Time) view {
	return s.state.view(req.Pool, req.Model, now).without(req.Tried)
}

func notePressure(req Request, d decision) {
	logger.Info("passed over under pressure", "id", req.ID, "account", d.passedOver, "rate", prose.Percent(d.pressure.Rate)+" an hour",
		"runs_out", d.pressure.RunsOut, "chosen", d.account)
}

var staying = map[score.Verdict]string{
	score.StaysUnknown:     "unknown",
	score.StaysSame:        "same account",
	score.StaysResetsLater: "resets later",
	score.StaysNotAtRisk:   "not at risk",
}

// A move isn't logged here, as the request's routed line and the move's own say
// it.
func noteCompaction(req Request, d decision) {
	m := d.move
	if m.Verdict == score.Moves {
		return
	}
	attrs := []any{"id", req.ID, "session", status.ShortID(req.Session), "model", req.Model,
		"account", d.account, "why", staying[m.Verdict], "chosen", m.To}
	if m.Verdict == score.StaysNotAtRisk {
		attrs = append(attrs, "left", prose.Tenths(m.Left*100)+"%")
	}
	logger.Debug("stays after compaction", attrs...)
}

// A window may have reset with no traffic to show it.
func (s *scheduler) recheck(ctx context.Context, req Request) {
	full := s.view(req, s.now()).full()
	underway := s.probes.start(s.accounts.sendable().only(full), s.dueAgain)
	if len(underway) == 0 {
		return
	}
	logger.Warn("no account has room; probing again", "accounts", accountsOf(underway))
	s.probes.wait(ctx, underway, recheckWait, beforeChoosing)
}

func (s *scheduler) remember(on situation, d decision) (first bool, from string) {
	req, now := on.req, s.now()
	found, noted := s.sessions.remember(req, on.current, d, now)
	switch {
	case !noted:
		logger.Info("session moved meanwhile; its newer assignment stands", "session", status.ShortID(req.Session), "model", req.Model,
			"account", found.Account, "chosen", d.account)
	case found.Account != "" && found.Account != d.account:
		attrs := append([]any{"session", status.ShortID(req.Session), "model", req.Model,
			"from", found.Account, "to", d.account}, poolSaid(on.accounts.pool)...)
		logger.Info("moved", append(attrs, "reason", d.reason)...)
		s.emit(Moved{
			Session: req.Session, Model: req.Model, From: found.Account, To: d.account, Reason: d.reason, Held: d.held, Limit: d.limit, HeldSince: d.heldSince,
			Pool: on.accounts.pool, Dir: found.dirAfter(req), Project: found.projectAfter(req),
		})
		from = found.Account
	}
	return noted && !on.assigned, from
}
