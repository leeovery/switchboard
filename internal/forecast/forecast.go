package forecast

import (
	"cmp"
	"math"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/score"
)

const (
	playStep   = 10 * time.Minute
	playSpan   = 7 * quota.Day
	demandFade = 3 * time.Hour
)

type Account struct {
	ID string
	// Week is as it stands at the pool's Now: one reset since it was read already
	// stands at 0, with its next reset.
	Week    quota.Window
	Reserve float64
	// Floor is the use its room ends at: 1 − Reserve if the reserve holds it back,
	// else 1.
	Floor float64
	// In Pro weeks: 1 if not a positive number.
	Size float64
	// A share of the week an hour.
	Fast float64
	// Takes is false if its token is unusable or refused for good. Its use then
	// goes where a new session would, as the router sends its requests elsewhere.
	Takes bool
	// Zero, or a time not after Now, is from the start. An account barred at Now
	// holds none of its use even once lifted, as its sessions moved off it.
	TakesFrom time.Time
}

func (a Account) takesAt(t time.Time) bool {
	return a.Takes && !a.TakesFrom.After(t)
}

type Pool struct {
	Now      time.Time
	Policy   score.Policy
	Accounts []Account
	Pinned   []string
	// In Pro weeks an hour.
	Day float64
	// nil is the default hold curve.
	Held func(after time.Duration) float64
}

type Out struct {
	// Zero if it doesn't run out before its reset.
	RunsOut time.Time
	// Floor if it runs out.
	AtReset float64
}

// Forecast returns where each account's current week is heading, by ID, leaving
// out any whose reset isn't known.
// The pool's use runs at the day's rate, plus how far its fast rate stands from
// it at Now, fading with a time constant of 3 hours. An account keeps the share
// Held gives of its own fast rate on it while it takes requests, as it did at
// Now, has room, and its week hasn't reset. Those holds are scaled down if they
// add up to more than the pool's use. The rest goes where the router would put
// a new session.
func Forecast(p Pool) map[string]Out {
	run := newPlay(p)
	run.playTo(p.Now.Add(playSpan))
	return run.outs()
}

type play struct {
	Pool
	// In Pro weeks an hour.
	fast   float64
	weeks  []quota.Window
	tracks []track
	// candidates is reused for each choice. takers holds each one's index in
	// Accounts, as one ID can name more than one.
	candidates []score.Candidate
	takers     []int
	applies    func(key string) bool
	at, next   time.Time
	// Zero if no account ran out in the last step.
	emptied time.Time
	// Zero while the pool hasn't run out.
	ranOut time.Time
}

type track struct {
	// false once its week resets, or if it can't take requests at Now.
	holds bool
	// open until its Out is settled.
	open bool
	out  Out
	// from is its use as the last step started, and offered the share of its week
	// offered it in that step.
	from, offered float64
}

func newPlay(pool Pool) *play {
	if pool.Held == nil {
		pool.Held = Curve(nil)
	}
	pool.Accounts = slices.Clone(pool.Accounts)
	week := pool.Policy.Perishable
	p := &play{
		Pool:       pool,
		weeks:      make([]quota.Window, len(pool.Accounts)),
		tracks:     make([]track, len(pool.Accounts)),
		candidates: make([]score.Candidate, 0, len(pool.Accounts)),
		takers:     make([]int, 0, len(pool.Accounts)),
		applies:    func(key string) bool { return key == week },
		at:         pool.Now,
		next:       pool.Now,
	}
	for i := range pool.Accounts {
		a := &pool.Accounts[i]
		if !countable(a.Size) {
			a.Size = 1
		}
		p.fast += a.Size * a.Fast
		p.weeks[i] = a.Week
		p.tracks[i] = track{holds: a.takesAt(pool.Now), open: !a.Week.ResetsAt.IsZero(), from: a.Week.Utilization}
	}
	return p
}

func (p *play) playTo(until time.Time) {
	for ; p.next.Before(until); p.next = p.next.Add(playStep) {
		p.step(p.next)
	}
	p.reset(p.next)
}

func (p *play) step(t time.Time) {
	p.reset(t)
	p.at, p.emptied = t, time.Time{}
	for i := range p.tracks {
		p.tracks[i].from, p.tracks[i].offered = p.weeks[i].Utilization, 0
	}
	mid := t.Add(playStep / 2).Sub(p.Now)
	p.place(t, p.hold(t, mid, p.demand(mid)))
}

func (p *play) demand(after time.Duration) float64 {
	rate := p.Day + (p.fast-p.Day)*decay(after, demandFade)
	return max(rate, 0) * playStep.Hours()
}

func (p *play) hold(t time.Time, after time.Duration, demand float64) float64 {
	share := p.Held(after) * playStep.Hours()
	var held float64
	for i, a := range p.Accounts {
		if p.holding(i, t) {
			held += a.Size * a.Fast * share
		}
	}
	scale, rest := 1.0, demand-held
	if held > demand {
		scale, rest = demand/held, 0
	}
	for i, a := range p.Accounts {
		if p.holding(i, t) {
			rest += p.fill(i, a.Size*a.Fast*share*scale, t)
		}
	}
	return rest
}

func (p *play) holding(i int, t time.Time) bool {
	return p.Accounts[i].takesAt(t) && p.tracks[i].holds && p.room(i, t) > score.Tolerance
}

func (p *play) place(t time.Time, rest float64) {
	for rest > 0 {
		p.gather(t)
		c, ok := p.Policy.Choose(p.candidates, p.Pinned, p.applies, "", t)
		if !ok {
			// The step judges room as it starts, so an account back within it takes
			// the use left.
			if rest >= score.Tolerance && p.ranOut.IsZero() && !p.comesBackWithin(t) {
				p.ranOut = cmp.Or(p.emptied, t)
			}
			return
		}
		chosen := slices.IndexFunc(p.candidates, func(candidate score.Candidate) bool { return candidate.ID == c.ID })
		rest = p.fill(p.takers[chosen], rest, t)
	}
}

func (p *play) comesBackWithin(t time.Time) bool {
	end := t.Add(playStep)
	within := func(at time.Time) bool { return at.After(t) && !at.After(end) }
	for i, a := range p.Accounts {
		if a.takesAt(t) && within(p.weeks[i].ResetsAt) || a.Takes && within(a.TakesFrom) {
			return true
		}
	}
	return false
}

func (p *play) gather(t time.Time) {
	p.candidates, p.takers = p.candidates[:0], p.takers[:0]
	for i, a := range p.Accounts {
		// A week with no known reset has no score: Choose, as the router does,
		// takes it only for a pin.
		if a.takesAt(t) && p.room(i, t) > score.Tolerance {
			p.candidates = append(p.candidates, score.Candidate{ID: a.ID, Windows: p.weeks[i : i+1 : i+1], Reserve: a.Reserve})
			p.takers = append(p.takers, i)
		}
	}
}

func (p *play) room(i int, t time.Time) float64 {
	return score.Room(p.weeks[i], p.Accounts[i].Floor, t)
}

func (p *play) fill(i int, amount float64, t time.Time) float64 {
	a, w, tr := &p.Accounts[i], &p.weeks[i], &p.tracks[i]
	share, room := amount/a.Size, p.room(i, t)
	tr.offered += share
	if share < room-score.Tolerance {
		w.Utilization += share
		return 0
	}
	w.Utilization += room
	// The offered share is spread evenly across the step.
	ran := t.Add(time.Duration(math.Round(min((a.Floor-tr.from)/tr.offered, 1) * float64(playStep))))
	if ran.After(p.emptied) {
		p.emptied = ran
	}
	if tr.open && ran.Before(w.ResetsAt) {
		tr.out, tr.open = Out{RunsOut: ran, AtReset: a.Floor}, false
	}
	return max(share-room, 0) * a.Size
}

func (p *play) reset(t time.Time) {
	for i := range p.weeks {
		w, tr := &p.weeks[i], &p.tracks[i]
		if !w.ResetBy(t) {
			continue
		}
		if tr.open {
			tr.out, tr.open = Out{AtReset: p.useAt(i, w.ResetsAt)}, false
		}
		*w = score.Current(*w, t)
		tr.holds = false
	}
}

func (p *play) useAt(i int, t time.Time) float64 {
	tr := p.tracks[i]
	into := min(max(t.Sub(p.at), 0), playStep)
	return min(tr.from+tr.offered*float64(into)/float64(playStep), p.weeks[i].Utilization)
}

func (p *play) outs() map[string]Out {
	outs := make(map[string]Out, len(p.Accounts))
	for i, a := range p.Accounts {
		switch {
		case a.Week.ResetsAt.IsZero():
		case p.tracks[i].open:
			outs[a.ID] = Out{AtReset: p.weeks[i].Utilization}
		default:
			outs[a.ID] = p.tracks[i].out
		}
	}
	return outs
}
