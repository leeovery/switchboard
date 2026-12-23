package router

import (
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/readings"
	"github.com/leeovery/switchboard/internal/score"
	"github.com/leeovery/switchboard/internal/status"
)

// Playback replays the readings history and the request ledger through the
// router's own state and sessions, so its document at a moment is the one the
// router would have built. The records hold no limit, refusal or pin, so it has
// none. Only cmd/forecasttool uses it, to score forecasts. It isn't safe for
// concurrent use.
type Playback struct {
	state    *state
	sessions *sessions
	taking   seeding
	// now is the time of the last document asked for, which the state reads as
	// its clock.
	now, pruned time.Time
	// Ends yet to come, soonest first.
	ends []requestEnd
}

// weighs is whether the hold curve takes its tokens in. forgets is whether its
// session is then forgotten.
type requestEnd struct {
	at              time.Time
	req             Request
	account         string
	tokens          quota.Tokens
	weighs, forgets bool
}

// NewPlayback counts every account as having a usable token, as nothing is
// sent.
func NewPlayback(configured config.Accounts, policy score.Policy) *Playback {
	p := &Playback{taking: newSeeding(nil, policy.Perishable)}
	held := make(accounts, len(configured))
	for i, a := range configured {
		held[i] = account{Account: a, secret: &secret{}}
	}
	clock := func() time.Time { return p.now }
	// A family only says which windows count a model's answer, and no answer is
	// taken in.
	p.state = newState(held, unpooled(), policy, nil, clock, func() {}, func() {})
	p.sessions = newSessions(clock, func() {}, func() {})
	return p
}

// Read must be given the readings in the order they were read.
func (p *Playback) Read(r readings.Reading) {
	s := p.state
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.takenUp(r)
	if !ok {
		return
	}
	held := u.windows[r.Key]
	s.takeUpReading(p.taking, u, r)
	u.windows[r.Key] = startedAgain(held, r.Window(), r.At)
	u.readAt[r.Key], u.updated = r.At, r.At
}

// Line must be given the lines in the order their requests arrived, after the
// readings from before each. An answer is weighed by how long its session had
// been on the account, so before the session is forgotten.
func (p *Playback) Line(l ledger.Line) {
	p.until(l.At)
	req := Request{ID: l.Request, Session: l.Session, Model: l.Model, Pool: l.Pool, Check: l.Kind == ledger.KindCheck, Tried: attemptsOf(l.Tried)}
	fresh := p.wentOut(req, l)
	tokens, answered := l.Tokens()
	e := requestEnd{
		at: l.At.Add(time.Duration(l.TotalMS) * time.Millisecond), req: req, account: l.Account, tokens: tokens,
		weighs:  answered && l.Kind != ledger.KindCount,
		forgets: forgottenOnceDone(fresh, l.Status) || takenBack(req, l.Account),
	}
	if !e.weighs && !e.forgets {
		return
	}
	later := slices.IndexFunc(p.ends, func(o requestEnd) bool { return o.at.After(e.at) })
	if later < 0 {
		later = len(p.ends)
	}
	p.ends = slices.Insert(p.ends, later, e)
}

// A request never goes out twice on an account, so if the one that answered was
// tried already, none was left. It reports whether the session was new.
func (p *Playback) wentOut(req Request, l ledger.Line) (fresh bool) {
	accounts := req.tried()
	if _, tried := req.attempt(l.Account); !tried {
		accounts = append(accounts, l.Account)
	}
	for i, id := range accounts {
		if !req.remembered(id) {
			continue
		}
		found := p.sessions.lookup(req.key())
		if i == 0 {
			fresh = !found.assigned
		}
		p.sessions.remember(req, found.current, decision{account: id, reason: l.Reason}, l.At)
	}
	return fresh
}

// The router takes a request's moves back once every account has refused it. If
// the account that answered was already tried, none was left.
func takenBack(req Request, account string) bool {
	_, leftNone := req.attempt(account)
	return leftNone && req.refusedEverywhere()
}

func attemptsOf(tried []ledger.Tried) []Attempt {
	attempts := make([]Attempt, len(tried))
	for i, t := range tried {
		attempts[i] = Attempt{Account: t.Account, Why: t.Why}
	}
	return attempts
}

// Document's at can't be earlier than anything taken in.
func (p *Playback) Document(at time.Time) status.Document {
	p.until(at)
	p.now = at
	return p.state.document().WorkedOut(p.state.policy)
}

func (p *Playback) until(at time.Time) {
	for len(p.ends) > 0 && !p.ends[0].at.After(at) {
		e := p.ends[0]
		p.ends = p.ends[1:]
		p.end(e)
	}
	if at.Sub(p.pruned) >= pruneEvery {
		p.sessions.prune(at)
		p.pruned = at
	}
}

func (p *Playback) end(e requestEnd) {
	if e.weighs {
		p.state.answered(e.tokens, p.sessions.onAccount(e.req.key(), e.account, e.at), e.at)
	}
	if e.forgets {
		p.sessions.forget(e.req)
	}
}
