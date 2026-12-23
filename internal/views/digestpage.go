package views

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/ledger"
)

// storedPage is a page's tally as stored in its session's state. Its turns,
// agents and upstream times are in its parts, and only counted here. In all
// these stored forms keys are short and zeros left out.
type storedPage struct {
	Turns     int                   `json:"tn,omitzero"`
	Agents    int                   `json:"ag,omitzero"`
	Times     int                   `json:"tm,omitzero"`
	InNone    bool                  `json:"nn,omitzero"`
	Begun     bool                  `json:"b,omitzero"`
	First     *storedInstant        `json:"f,omitempty"`
	Last      *storedInstant        `json:"l,omitempty"`
	Folds     []storedFold          `json:"fd,omitempty"`
	Resumed   *storedInstant        `json:"rs,omitempty"`
	ByMain    bool                  `json:"bm,omitzero"`
	Stretched [2]storedStretching   `json:"st,omitzero"`
	Goes      []storedGo            `json:"g,omitempty"`
	Accounts  []storedAccountSums   `json:"a,omitempty"`
	Kept      map[string]storedKept `json:"k,omitempty"`
	Totals    storedSums            `json:"tt,omitzero"`
	Flying    []storedFlight        `json:"fl,omitempty"`
	Points    storedPointing        `json:"pt,omitzero"`
}

type storedFold struct {
	From *storedInstant `json:"f,omitempty"`
	To   *storedInstant `json:"t,omitempty"`
}

type storedStretching struct {
	Stretches []storedStretch `json:"s,omitempty"`
	Open      bool            `json:"o,omitzero"`
}

type storedStretch struct {
	Account string         `json:"a,omitempty"`
	From    *storedInstant `json:"f,omitempty"`
}

type storedGo struct {
	Model   string `json:"m,omitempty"`
	Account string `json:"a,omitempty"`
}

type storedAccountSums struct {
	Account  string         `json:"ac,omitempty"`
	From     *storedInstant `json:"f,omitempty"`
	To       *storedInstant `json:"t,omitempty"`
	Requests int            `json:"r,omitzero"`
	Spent    ledger.Spent   `json:"sp,omitzero"`
}

type storedKept struct {
	Account string `json:"a,omitempty"`
	Came    string `json:"c,omitempty"`
	Kept    string `json:"k,omitempty"`
}

type storedSums struct {
	Requests int          `json:"r,omitzero"`
	Spent    ledger.Spent `json:"sp,omitzero"`
	Read     int          `json:"rd,omitzero"`
	Sent     int          `json:"s,omitzero"`
}

// storedPart is what a fold of a day added to the tally it was folded on. The
// times it sealed are a member of their own, so a fold resting on the page
// reads none of them.
type storedPart struct {
	Turns  []storedTurn      `json:"t,omitempty"`
	Agents map[string]string `json:"a,omitempty"`
}

type storedTurn struct {
	Index        int            `json:"i,omitzero"`
	Prompt       string         `json:"p,omitempty"`
	Started      *storedInstant `json:"s,omitempty"`
	Last         *storedEnd     `json:"l,omitempty"`
	LastMain     *storedEnd     `json:"lm,omitempty"`
	Requests     int            `json:"r,omitzero"`
	Tools        map[string]int `json:"tl,omitempty"`
	Read         int            `json:"rd,omitzero"`
	Written      int            `json:"w,omitzero"`
	Out          int            `json:"o,omitzero"`
	Spent        ledger.Spent   `json:"sp,omitzero"`
	Accounts     []string       `json:"a,omitempty"`
	MainAccounts []string       `json:"ma,omitempty"`
	Pending      bool           `json:"pn,omitzero"`
	MainPending  bool           `json:"mp,omitzero"`
}

type storedEnd struct {
	End   *storedInstant `json:"e,omitempty"`
	Lined bool           `json:"l,omitzero"`
	Stop  string         `json:"s,omitempty"`
}

// storedTimes are Unix nanoseconds, the first whole and each later one a delta.
// If any time is outside the years those hold, all are instants instead, so a
// part is put alike whether or not the tally holds the times before it.
type storedTimes struct {
	Nanos []int64         `json:"n,omitempty"`
	Far   []storedInstant `json:"f,omitempty"`
}

func (s *heldSession) folded(base *pageTally) (ledger.Folded, error) {
	st, err := s.stored()
	if err != nil {
		return ledger.Folded{}, err
	}
	state, err := st.put()
	if err != nil {
		return ledger.Folded{}, err
	}
	f := ledger.Folded{State: state}
	if st.Page == nil {
		return f, nil
	}
	part, times := s.page.partOver(base)
	if f.Part, err = json.Marshal(part); err == nil {
		f.Times, err = json.Marshal(times)
	}
	if err != nil {
		return ledger.Folded{}, fmt.Errorf("put the part of the page of a session of %s: %w", st.Date, err)
	}
	return f, nil
}

// put is nil if JSON can't carry the page, as with a share that isn't finite,
// and the page is then read whole.
func (p *pageTally) put() json.RawMessage {
	if p == nil {
		return nil
	}
	data, err := json.Marshal(p.carried())
	if err != nil {
		return nil
	}
	return data
}

// carried shares the points' maps with p, so marshal it at once.
func (p *pageTally) carried() storedPage {
	st := storedPage{
		Turns: len(p.turns), Agents: len(p.agents), Times: p.upstream.len(), InNone: p.inNone, Begun: p.begun,
		First: storedTime(p.first), Last: storedTime(p.last), Resumed: storedTime(p.resumed), ByMain: p.byMain, Totals: p.totals.stored(),
		Points: p.points.stored(),
	}
	for _, f := range p.folds {
		st.Folds = append(st.Folds, storedFold{From: storedTime(f.From), To: storedTime(f.To)})
	}
	for i, s := range p.stretched {
		st.Stretched[i] = s.stored()
	}
	for _, g := range p.goes {
		st.Goes = append(st.Goes, storedGo{Model: g.Model, Account: g.Account})
	}
	for _, a := range p.accounts {
		st.Accounts = append(st.Accounts, storedAccountSums{
			Account: a.account, From: storedTime(a.from), To: storedTime(a.to), Requests: a.requests, Spent: a.spent,
		})
	}
	st.Kept = make(map[string]storedKept, len(p.kept))
	for model, k := range p.kept {
		st.Kept[model] = storedKept{Account: k.account, Came: k.came, Kept: k.kept}
	}
	for _, f := range p.flying {
		st.Flying = append(st.Flying, f.stored())
	}
	return st
}

// A fold copies a turn before changing it (turnOwned), so base shares each
// unchanged turn by pointer. The result shares turns' tools and accounts with
// p, so marshal it at once.
func (p *pageTally) partOver(base *pageTally) (storedPart, storedTimes) {
	if base == nil {
		base = &pageTally{}
	}
	part := storedPart{Agents: make(map[string]string)}
	for i, t := range p.turns {
		if i < len(base.turns) && base.turns[i] == t {
			continue
		}
		part.Turns = append(part.Turns, t.stored(i))
	}
	for agent, prompt := range p.agents {
		if _, known := base.agents[agent]; !known {
			part.Agents[agent] = prompt
		}
	}
	return part, p.upstream.storedFrom(base.upstream.len())
}

func (st *storedSession) pageOf(parts []ledger.SessionPart, times bool) (*pageTally, error) {
	if st.Page == nil {
		return nil, fmt.Errorf("restore the page of a session of %s: none stored", st.Date)
	}
	var carried storedPage
	if err := json.Unmarshal(st.Page, &carried); err != nil {
		return nil, fmt.Errorf("read the page of a session of %s: %w", st.Date, err)
	}
	chain := make([]storedPart, len(parts))
	for i, part := range parts {
		if err := json.Unmarshal(part.Part, &chain[i]); err != nil {
			return nil, fmt.Errorf("read part %d of %d of the page of a session of %s: %w", i+1, len(parts), st.Date, err)
		}
	}
	p, err := carried.restored(chain)
	if err == nil && times {
		err = p.timedBy(parts)
	}
	if err != nil {
		return nil, fmt.Errorf("restore the page of a session of %s: %w", st.Date, err)
	}
	return p, nil
}

func (st *storedSession) restoredPaged(prices ledger.Table, day LedgerDay, parts []ledger.SessionPart, times bool) (*heldSession, error) {
	page, err := st.pageOf(parts, times)
	if err != nil {
		return nil, err
	}
	s, err := st.restored(prices, day)
	if err != nil {
		return nil, err
	}
	s.page = page
	return s, nil
}

// restored leaves the times unheld, for timedBy to give. Parts go oldest first,
// as a newer one's turns replace an older's. Counts that don't match tell a
// chain short of a part. The turn count is checked before making room, as a bad
// one may be past any room there is.
func (st *storedPage) restored(parts []storedPart) (*pageTally, error) {
	if held := turnsHeld(parts); st.Turns < 0 || st.Turns > held {
		return nil, fmt.Errorf("%d turns, of parts holding %d", st.Turns, held)
	}
	if st.Times < 0 {
		return nil, fmt.Errorf("%d times", st.Times)
	}
	points, err := st.Points.restored()
	if err != nil {
		return nil, err
	}
	p := st.tally()
	p.points = points
	p.upstream.unheld = st.Times
	if st.Turns > 0 {
		p.turns = make([]*turnTally, st.Turns)
	}
	for i := range parts {
		if err := p.overlaid(&parts[i]); err != nil {
			return nil, fmt.Errorf("part %d of %d: %w", i+1, len(parts), err)
		}
	}
	if err := p.prompted(); err != nil {
		return nil, err
	}
	if agents := len(p.agents); agents != st.Agents {
		return nil, fmt.Errorf("%d agents, of parts giving %d", st.Agents, agents)
	}
	return p, nil
}

// The times are taken in all at once, so they're held as one fold of them would
// hold them, and copied once.
func (p *pageTally) timedBy(parts []ledger.SessionPart) error {
	var sent []time.Time
	for i, part := range parts {
		if part.Times == nil {
			continue
		}
		var st storedTimes
		if err := json.Unmarshal(part.Times, &st); err != nil {
			return fmt.Errorf("the times of part %d of %d: %w", i+1, len(parts), err)
		}
		given, err := st.times()
		if err != nil {
			return fmt.Errorf("the times of part %d of %d: %w", i+1, len(parts), err)
		}
		sent = append(sent, given...)
	}
	if counted := p.upstream.len(); len(sent) != counted {
		return fmt.Errorf("%d times, of parts giving %d", counted, len(sent))
	}
	p.upstream = upstreamTimes{}.with(sent)
	return nil
}

func turnsHeld(parts []storedPart) int {
	held := 0
	for i := range parts {
		held += len(parts[i].Turns)
	}
	return held
}

func (st *storedPage) tally() *pageTally {
	p := &pageTally{
		agents: make(map[string]string), kept: make(map[string]keptLines, len(st.Kept)), inNone: st.InNone, begun: st.Begun,
		first: restoredTime(st.First), last: restoredTime(st.Last), resumed: restoredTime(st.Resumed), byMain: st.ByMain, totals: st.Totals.sums(),
	}
	for _, f := range st.Folds {
		p.folds = append(p.folds, Fold{From: restoredTime(f.From), To: restoredTime(f.To)})
	}
	for i := range st.Stretched {
		p.stretched[i] = st.Stretched[i].stretching()
	}
	for _, g := range st.Goes {
		p.goes = append(p.goes, SessionModel{Model: g.Model, Account: g.Account})
	}
	for _, a := range st.Accounts {
		p.accounts = append(p.accounts, accountSums{
			account: a.Account, from: restoredTime(a.From), to: restoredTime(a.To), requests: a.Requests, spent: a.Spent,
		})
	}
	for model, k := range st.Kept {
		p.kept[model] = keptLines{account: k.Account, came: k.Came, kept: k.Kept}
	}
	for _, f := range st.Flying {
		p.flying = append(p.flying, f.flight())
	}
	return p
}

func (p *pageTally) overlaid(part *storedPart) error {
	for i := range part.Turns {
		t := &part.Turns[i]
		if t.Index < 0 || t.Index >= len(p.turns) {
			return fmt.Errorf("turn %d of %d turns", t.Index, len(p.turns))
		}
		p.turns[t.Index] = t.restored()
	}
	maps.Copy(p.agents, part.Agents)
	return nil
}

func (p *pageTally) prompted() error {
	p.prompts = make(map[string]int, len(p.turns))
	for i, t := range p.turns {
		if t == nil {
			return fmt.Errorf("turn %d of %d in no part", i, len(p.turns))
		}
		if j, served := p.prompts[t.prompt]; served {
			return fmt.Errorf("turns %d and %d serve one prompt", j, i)
		}
		p.prompts[t.prompt] = i
	}
	return nil
}

func (s stretching) stored() storedStretching {
	st := storedStretching{Open: s.open}
	for _, r := range s.stretches {
		st.Stretches = append(st.Stretches, storedStretch{Account: r.Account, From: storedTime(r.From)})
	}
	return st
}

func (st *storedStretching) stretching() stretching {
	s := stretching{open: st.Open}
	for _, r := range st.Stretches {
		s.stretches = append(s.stretches, Stretch{Account: r.Account, From: restoredTime(r.From)})
	}
	return s
}

func (s sessionSums) stored() storedSums {
	return storedSums{Requests: s.requests, Spent: s.spent, Read: s.read, Sent: s.sent}
}

func (st storedSums) sums() sessionSums {
	return sessionSums{requests: st.Requests, spent: st.Spent, read: st.Read, sent: st.Sent}
}

func (t *turnTally) stored(index int) storedTurn {
	return storedTurn{
		Index: index, Prompt: t.prompt, Started: storedTime(t.started), Last: t.last.stored(), LastMain: t.lastMain.stored(), Requests: t.requests,
		Tools: t.tools, Read: t.read, Written: t.written, Out: t.out, Spent: t.spent, Accounts: t.accounts, MainAccounts: t.mainAccounts,
		Pending: t.pending, MainPending: t.mainPending,
	}
}

func (st *storedTurn) restored() *turnTally {
	t := &turnTally{
		prompt: st.Prompt, started: restoredTime(st.Started), last: st.Last.turnEnd(), lastMain: st.LastMain.turnEnd(), requests: st.Requests,
		tools: make(map[string]int, len(st.Tools)), read: st.Read, written: st.Written, out: st.Out, spent: st.Spent,
		accounts: append([]string{}, st.Accounts...), mainAccounts: append([]string{}, st.MainAccounts...), pending: st.Pending, mainPending: st.MainPending,
	}
	maps.Copy(t.tools, st.Tools)
	return t
}

func (e turnEnd) stored() *storedEnd {
	if !e.set {
		return nil
	}
	return &storedEnd{End: storedTime(e.end), Lined: e.lined, Stop: e.stop}
}

func (st *storedEnd) turnEnd() turnEnd {
	if st == nil {
		return turnEnd{}
	}
	return turnEnd{end: restoredTime(st.End), lined: st.Lined, stop: st.Stop, set: true}
}

// The zero time is nil. The epoch is an instant of no seconds, so the two
// stay apart.
func storedTime(t time.Time) *storedInstant {
	if t.IsZero() {
		return nil
	}
	st := instantOf(t).stored()
	return &st
}

func restoredTime(st *storedInstant) time.Time {
	if st == nil {
		return time.Time{}
	}
	return st.instant().time()
}

func (u upstreamTimes) storedFrom(i int) storedTimes {
	i -= u.unheld
	if u.far == nil {
		return storedTimes{Nanos: deltas(slices.Clone(u.nanos[i:]))}
	}
	nanos := make([]int64, len(u.far)-i)
	for k, t := range u.far[i:] {
		var fits bool
		if nanos[k], fits = nanosOf(t.time()); !fits {
			return storedTimes{Far: storedInstants(u.far[i:])}
		}
	}
	return storedTimes{Nanos: deltas(nanos)}
}

func deltas(nanos []int64) []int64 {
	if len(nanos) == 0 {
		return nil
	}
	for k := len(nanos) - 1; k > 0; k-- {
		nanos[k] -= nanos[k-1]
	}
	return nanos
}

func storedInstants(instants []instant) []storedInstant {
	stored := make([]storedInstant, len(instants))
	for k, t := range instants {
		stored[k] = t.stored()
	}
	return stored
}

func (st *storedTimes) times() ([]time.Time, error) {
	if len(st.Nanos) > 0 && len(st.Far) > 0 {
		return nil, fmt.Errorf("times as %d nanoseconds and %d instants at once", len(st.Nanos), len(st.Far))
	}
	times := make([]time.Time, 0, len(st.Nanos)+len(st.Far))
	for _, t := range st.Far {
		times = append(times, t.instant().time())
	}
	var n int64
	for _, d := range st.Nanos {
		n += d
		times = append(times, time.Unix(0, n).UTC())
	}
	return times, nil
}
