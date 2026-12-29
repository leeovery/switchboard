package router

import (
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/leeovery/switchboard/internal/pace"
	"github.com/leeovery/switchboard/internal/score"
)

// paces holds how fast each pool uses its accounts' shared week, and the
// verdict on it. It's safe for concurrent use. state calls it with its own lock
// held, so nothing here may call state.
type paces struct {
	mu    sync.Mutex
	pools map[string]*poolPace
}

type poolPace struct {
	*pace.Pool
	// The size of its largest account, in Pro weeks.
	largest float64
	played  steady
}

// steady is the most a pool could take when it was played, in Pro weeks an
// hour. until is when more next comes back.
type steady struct {
	rate      float64
	until, at time.Time
}

func (p *poolPace) capacity(most steady) pace.Capacity {
	return pace.Capacity{Rate: most.rate, Largest: p.largest}
}

// largest has every pool there is now, and heir takes what was kept from before
// pools. An account that changes pools takes nothing with it, as nothing is
// kept by account.
func (ps *paces) regroup(largest map[string]float64, heir string) {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	was := ps.pools
	ps.pools = make(map[string]*poolPace, len(largest))
	for pool, size := range largest {
		p, had := was[pool]
		if unpooled, before := was[""]; !had && before && pool == heir {
			p, had = unpooled, true
		}
		if !had {
			p = &poolPace{Pool: pace.NewPool()}
		}
		p.largest = size
		ps.pools[pool] = p
	}
}

// Nothing is done for a pool there isn't.
func (ps *paces) in(pool string, do func(p *poolPace)) {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	if p, ok := ps.pools[pool]; ok {
		do(p)
	}
}

func (ps *paces) all() []string {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	return slices.Sorted(maps.Keys(ps.pools))
}

func (ps *paces) spent(pool string, r pace.Request) {
	ps.in(pool, func(p *poolPace) { p.Spent(r) })
}

func (ps *paces) rose(pool string, by float64, at time.Time) {
	ps.in(pool, func(p *poolPace) { p.Rose(by, at) })
}

// The earliest any pool needs what was spent from.
func (ps *paces) needFrom(now time.Time) time.Time {
	from := now
	for _, pool := range ps.all() {
		ps.in(pool, func(p *poolPace) { from = score.Earlier(from, p.NeedsFrom(p.largest, now)) })
	}
	return from
}

func (ps *paces) spending(pool string, now time.Time) (spending bool) {
	ps.in(pool, func(p *poolPace) { spending = p.Spending(now) })
	return spending
}

func (ps *paces) judge(pool string, most steady, now time.Time) {
	ps.in(pool, func(p *poolPace) {
		p.played = most
		p.Judge(p.capacity(most), now)
	})
}

// It isn't judged, as the verdict stands on what the pool could take at each
// minute's look.
func (ps *paces) keepPlayed(pool string, most steady) {
	ps.in(pool, func(p *poolPace) { p.played = most })
}

func (ps *paces) lastPlayed(pool string) (most steady) {
	ps.in(pool, func(p *poolPace) { most = p.played })
	return most
}

// Its capacity is the last played, which can be since it was judged.
func (ps *paces) reading(pool string) (r pace.Reading, until time.Time) {
	ps.in(pool, func(p *poolPace) {
		r, until = p.Reading(), p.played.until
		r.Capacity = p.capacity(p.played)
	})
	return r, until
}

// Nothing is told from until on, as a true answer counts as told. The time is
// read with the lock held, so waiting for it counts.
func (ps *paces) ask(pool, session string, until time.Time, now func() time.Time) (t pace.Telling, tell bool) {
	ps.in(pool, func(p *poolPace) {
		if at := now(); at.Before(until) {
			t, tell = p.Ask(session, at)
		}
	})
	return t, tell
}
