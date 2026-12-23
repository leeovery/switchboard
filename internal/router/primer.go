package router

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/prime"
	"github.com/leeovery/switchboard/internal/status"
)

const (
	// A timer's clock stops while a Mac sleeps, so one set for hours ahead
	// would fire hours late. With this, a prime due during the sleep goes out
	// within a minute of waking.
	primeLookEvery = time.Minute
	primeWait      = 10 * time.Second
	// Otherwise a prime that fails, as on a refused token, or that doesn't
	// start the window would be sent at every look all day.
	reprimeAfter = 5 * time.Minute
)

// A prime missed while the Mac slept or the router was away goes out as soon as
// it can, unless the day has ended. An account whose answers don't report the
// window has nothing to prime, and no slot.
type primer struct {
	day      config.Day
	accounts accounts
	state    *state
	probes   *probes
	now      func() time.Time

	mu   sync.Mutex
	plan plan
}

type plan []poolPlan

type poolPlan struct {
	pool     string
	schedule prime.Schedule
	accounts accounts
}

func (pl plan) accounts() accounts {
	var all accounts
	for _, pp := range pl {
		all = append(all, pp.accounts...)
	}
	return all
}

func (pl plan) ids() []string {
	return pl.accounts().configured().IDs()
}

func (pl plan) same(o plan) bool {
	return slices.EqualFunc(pl, o, func(a, b poolPlan) bool {
		return a.pool == b.pool && slices.Equal(a.accounts.configured().IDs(), b.accounts.configured().IDs())
	})
}

func (pl plan) scheduleOf(id string) prime.Schedule {
	for _, pp := range pl {
		if slices.ContainsFunc(pp.accounts, func(a account) bool { return a.ID == id }) {
			return pp.schedule
		}
	}
	return prime.Schedule{}
}

// It returns nil if priming is off.
func newPrimer(priming config.Prime, as accounts, state *state, probes *probes, now func() time.Time) *primer {
	if !priming.On() {
		return nil
	}
	p := &primer{day: priming.Day, accounts: as, state: state, probes: probes, now: now}
	p.plan = p.next()
	return p
}

func (p *primer) replan() {
	p.mu.Lock()
	defer p.mu.Unlock()
	next := p.next()
	changed := !next.same(p.plan)
	p.plan = next
	if changed {
		logger.Info("priming schedule worked out again", "accounts", strings.Join(next.ids(), ","))
	}
}

func (p *primer) next() plan {
	primed := slices.DeleteFunc(p.accounts.sendable(), func(a account) bool { return !p.state.primable(a.ID) })
	t := p.state.pools.current()
	var next plan
	for _, pool := range t.each() {
		in := t.routed(pool, primed)
		if schedule, ok := prime.New(p.day, in.configured().IDs(), p.state.policy); ok {
			next = append(next, poolPlan{pool: pool, schedule: schedule, accounts: in})
		}
	}
	return next
}

func (p *primer) current() plan {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.plan
}

// The state tells of its changes with its lock held, so the primer looks for
// them each time round rather than hear of them.
func (p *primer) run(ctx context.Context) {
	for {
		p.replan()
		if underway := p.probes.prime(p.current().accounts(), p.due); len(underway) > 0 {
			settle(ctx, underway, primeWait)
		}
		select {
		case <-time.After(p.wait(p.now())):
		case <-ctx.Done():
			return
		}
	}
}

func (p *primer) due(id string, now time.Time) bool {
	at, ok := p.state.nextPrime(id, p.current().scheduleOf(id), now)
	return ok && !at.After(now)
}

func (p *primer) clears(id string, now time.Time) bool {
	return p.current().scheduleOf(id).Clear(id, now)
}

func (p *primer) wait(now time.Time) time.Duration {
	wait := primeLookEvery
	for _, pp := range p.current() {
		for _, a := range pp.accounts {
			if at, ok := p.state.nextLook(a.ID, pp.schedule, now); ok {
				wait = min(wait, max(at.Sub(now), 0))
			}
		}
	}
	return wait
}

func (p *primer) report(now time.Time, shows func(pool string) bool) status.Prime {
	var doc status.Prime
	for _, pp := range p.current() {
		if !shows(pp.pool) {
			continue
		}
		each := status.Priming(pp.schedule)
		for i, slot := range each.Slots {
			if at, ok := p.state.nextPrime(slot.Account, pp.schedule, now); ok {
				each.Slots[i].Next = at.UTC()
			}
		}
		doc.Day, doc.Window, doc.Slots = each.Day, each.Window, append(doc.Slots, each.Slots...)
	}
	return doc
}
