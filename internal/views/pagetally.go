package views

import (
	"maps"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/status"
)

// pageTally is a session's page folded a request at a time, so sealed requests
// are folded once. It holds spend unpriced, so nothing in it depends on a price
// table. Telling it on goes through a copy, so a page built of it never changes
// it.
type pageTally struct {
	turns   []*turnTally
	prompts map[string]int
	agents  map[string]string
	// Set while a request in no turn is in flight.
	inNone bool

	begun       bool
	first, last time.Time
	folds       []Fold
	resumed     time.Time
	// Once set, stretches are its main thread's, stretched[1], else every
	// request's, stretched[0].
	byMain    bool
	stretched [2]stretching
	goes      []SessionModel

	accounts []accountSums
	kept     map[string]keptLines
	totals   sessionSums
	upstream upstreamTimes
	// sentSince are the upstream times not yet sealed into upstream. flying are the
	// requests a later line may still be one of.
	sentSince []time.Time
	flying    []flight
	// Shared by every copy told on, as nothing changes it in place.
	points *pointing

	// What a copy has made its own: everything else it shares and mustn't change.
	own     map[*turnTally]bool
	ownMaps bool
}

type stretching struct {
	stretches []Stretch
	open      bool
}

type accountSums struct {
	account  string
	from, to time.Time
	requests int
	spent    ledger.Spent
}

type sessionSums struct {
	requests   int
	spent      ledger.Spent
	read, sent int
}

func newPageTally() *pageTally {
	return &pageTally{prompts: make(map[string]int), agents: make(map[string]string), kept: make(map[string]keptLines), ownMaps: true}
}

// sent must be the session's next requests, in order.
func (p *pageTally) told(sent []sent) *pageTally {
	c := p.cloned()
	for i := range sent {
		c.add(&sent[i])
	}
	c.own, c.ownMaps = nil, false
	return c
}

// requests are sealed, so they must be the session's next lines, in order.
func (p *pageTally) took(requests []heldRequest) *pageTally {
	sent := make([]sent, len(requests))
	for i := range requests {
		sent[i] = lineSent(&requests[i])
	}
	c := p.told(sent)
	c.upstream, c.sentSince = c.upstream.with(c.sentSince), nil
	return c
}

// Clip makes an append copy rather than write into the shared array.
func (p *pageTally) cloned() *pageTally {
	c := *p
	c.turns = slices.Clone(p.turns)
	c.accounts, c.goes = slices.Clone(p.accounts), slices.Clone(p.goes)
	for i := range c.stretched {
		c.stretched[i].stretches = slices.Clone(p.stretched[i].stretches)
	}
	c.folds, c.sentSince, c.flying = slices.Clip(p.folds), slices.Clip(p.sentSince), slices.Clone(p.flying)
	c.own, c.ownMaps = make(map[*turnTally]bool), false
	return &c
}

func (p *pageTally) owningMaps() {
	if p.ownMaps {
		return
	}
	p.prompts, p.agents, p.kept = maps.Clone(p.prompts), maps.Clone(p.agents), maps.Clone(p.kept)
	p.ownMaps = true
}

func (p *pageTally) turnOwned(i int) *turnTally {
	if t := p.turns[i]; p.own[t] {
		return t
	}
	t := p.turns[i].cloned()
	p.turns[i], p.own[t] = t, true
	return t
}

// Turns, stretches and goes take every request, its line come or not. Accounts,
// totals and traces take lines alone.
func (p *pageTally) add(r *sent) {
	p.sent(r)
	p.turn(r)
	if r.line != nil {
		p.lined(r.line)
	}
}

func (p *pageTally) sent(r *sent) {
	starts := !p.begun || idled(p.last, r.at)
	if p.begun && starts {
		p.folds = append(p.folds, Fold{From: p.last, To: r.at})
		p.resumed = r.at.UTC()
	}
	if !p.begun {
		p.begun, p.first = true, r.at
	}
	p.byMain = p.byMain || r.class == ledger.ClassMain
	p.stretched[0].take(r, starts, false)
	p.stretched[1].take(r, starts, true)
	p.last = r.at
	if r.account == "" {
		return
	}
	i := slices.IndexFunc(p.goes, func(g SessionModel) bool { return g.Model == r.model })
	if i < 0 {
		i, p.goes = len(p.goes), append(p.goes, SessionModel{Model: r.model})
	}
	p.goes[i].Account = r.account
}

func (s *stretching) take(r *sent, starts, byMain bool) {
	if starts {
		var on string
		if n := len(s.stretches); n > 0 {
			on = s.stretches[n-1].Account
		}
		s.stretches, s.open = append(s.stretches, Stretch{Account: on, From: r.at}), true
	}
	if r.account == "" || byMain && r.class != ledger.ClassMain {
		return
	}
	last := &s.stretches[len(s.stretches)-1]
	switch {
	case s.open:
		last.Account, s.open = r.account, false
	case last.Account != r.account:
		s.stretches = append(s.stretches, Stretch{Account: r.account, From: r.at})
	}
}

func (p *pageTally) turn(r *sent) {
	// A subagent's request counts in the turn of the prompt its first one named.
	prompt := r.prompt
	if r.agentID != "" {
		first, ok := p.agents[r.agentID]
		if !ok {
			p.owningMaps()
			first, p.agents[r.agentID] = r.prompt, r.prompt
		}
		prompt = first
	}
	if prompt == "" {
		p.inNone = p.inNone || r.pending && r.end.IsZero()
		return
	}
	i, ok := p.prompts[prompt]
	if !ok {
		p.owningMaps()
		i, p.prompts[prompt] = len(p.turns), len(p.turns)
		t := &turnTally{prompt: prompt, started: r.at, tools: make(map[string]int), accounts: []string{}, mainAccounts: []string{}}
		p.turns, p.own[t] = append(p.turns, t), true
	}
	p.turnOwned(i).add(r)
}

// A line with no account is one switchboard answered itself.
func (p *pageTally) lined(r *heldRequest) {
	if account := r.account.Value(); account != "" {
		at := r.arrived()
		i := slices.IndexFunc(p.accounts, func(a accountSums) bool { return a.account == account })
		if i < 0 {
			i, p.accounts = len(p.accounts), append(p.accounts, accountSums{account: account, from: at})
		}
		a := &p.accounts[i]
		a.to, a.requests = at, a.requests+1
		r.spentInto(&a.spent)
		p.keep(r.model.Value(), account, r.reason.Value())
	}
	tokens, _ := r.spend.Tokens()
	p.totals.requests++
	r.spentInto(&p.totals.spent)
	p.totals.read += tokens.CacheRead
	p.totals.sent += tokens.Input + tokens.CacheRead + tokens.CacheWrite
	if r.upstream {
		p.wentUp(r)
	}
}

func (p *pageTally) keep(model, account, reason string) {
	was, known := p.kept[model]
	k := keptLines{account: account, came: was.came}
	if status.Kept(reason) {
		k.kept = reason
	} else {
		k.came = reason
	}
	if !known || was != k {
		p.owningMaps()
		p.kept[model] = k
	}
}

// Requests of one id in flight together count once. One ended before r arrived
// is dropped, as no later line can arrive while it was in flight.
func (p *pageTally) wentUp(r *heldRequest) {
	at := r.arrived()
	p.flying = slices.DeleteFunc(p.flying, func(f flight) bool { return !inFlight(at, f.arrived(), f.ended()) })
	if slices.ContainsFunc(p.flying, func(f flight) bool { return f.request == r.request }) {
		return
	}
	p.flying = append(p.flying, r.flight)
	p.sentSince = append(p.sentSince, at)
}

// upstreamTimes holds times as 8-byte nanoseconds while all fall in 1678 to
// 2262, else as instants in far. The first unheld are counted but not held: a
// fold resting on a restored page needs only their number.
type upstreamTimes struct {
	nanos  []int64
	far    []instant
	unheld int
}

func (u upstreamTimes) with(times []time.Time) upstreamTimes {
	if len(times) == 0 {
		return u
	}
	grown := upstreamTimes{nanos: slices.Clip(u.nanos), far: slices.Clip(u.far), unheld: u.unheld}
	for _, t := range times {
		n, fits := nanosOf(t)
		switch {
		case grown.far == nil && fits:
			grown.nanos = append(grown.nanos, n)
			continue
		case grown.far == nil:
			grown.far = make([]instant, len(grown.nanos), len(grown.nanos)+len(times))
			for i, n := range grown.nanos {
				grown.far[i] = instantOf(time.Unix(0, n))
			}
			grown.nanos = nil
		}
		grown.far = append(grown.far, instantOf(t))
	}
	return grown
}

func nanosOf(t time.Time) (int64, bool) {
	n := t.UnixNano()
	return n, time.Unix(0, n).Equal(t)
}

func (u upstreamTimes) len() int {
	if u.far != nil {
		return u.unheld + len(u.far)
	}
	return u.unheld + len(u.nanos)
}

// i counts the unheld, none of which it can give.
func (u upstreamTimes) at(i int) time.Time {
	i -= u.unheld
	if u.far != nil {
		return u.far[i].time()
	}
	return time.Unix(0, u.nanos[i]).UTC()
}

func (p *pageTally) pointedAt(horizon instant, day LedgerDay) *pageTally {
	c := *p
	c.points = p.points.sealedAt(horizon, day)
	return &c
}

func (p *pageTally) pointed(points *pointing) *pageTally {
	c := *p
	c.points = points
	return &c
}

func (p *pageTally) stretches() []Stretch {
	s := p.stretched[0]
	if p.byMain {
		s = p.stretched[1]
	}
	return slices.DeleteFunc(slices.Clone(s.stretches), func(s Stretch) bool { return s.Account == "" })
}

func (p *pageTally) accountsSaid(priced pricing) []SessionAccount {
	accounts := make([]SessionAccount, len(p.accounts))
	for i, a := range p.accounts {
		accounts[i] = SessionAccount{
			Account: a.account, From: a.from, To: a.to, Requests: a.requests, Worth: priced.worth(a.spent), Points: p.points.of(a.account),
		}
	}
	return accounts
}

func (p *pageTally) totalsOf(turns int, priced pricing) SessionTotals {
	t := p.totals
	totals := SessionTotals{Turns: turns, Requests: t.requests, Worth: priced.worth(t.spent)}
	if t.sent > 0 {
		totals.FromCache = float64(t.read) / float64(t.sent)
	}
	return totals
}

func (p *pageTally) member(agentID, prompt, turn string) bool {
	if first, ok := p.agents[agentID]; agentID != "" && ok {
		prompt = first
	}
	return prompt != "" && prompt == turn
}
