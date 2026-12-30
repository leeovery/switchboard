package pace

import (
	"maps"
	"math"
	"time"

	"github.com/leeovery/switchboard/internal/score"
)

// Pool is one pool's use and the verdict on it. A caller sharing one between
// goroutines holds a lock of its own for every method. Its times are the wall
// clock's: the monotonic clock leaves out a Mac's sleep.
type Pool struct {
	// In dollars, and in Pro weeks.
	spent, risen sums
	sessions     map[string]*session
	told         map[string]told
	judgement
}

// judgement is as of the last Judge.
type judgement struct {
	at       time.Time
	capacity Capacity
	// What a Pro week is worth in dollars, 0 while that isn't known.
	proWeek float64
	// In Pro weeks an hour, over the last hour and the last RecentMinutes.
	used, recent float64
	// leans is which way the pool has been past the gap since since, however briefly.
	leans Advice
	since time.Time
	// When the pool last used all it can take, which ends a spell of room.
	cameBack time.Time
	// Those used in the last two hours, the most use first. Made anew at each Judge
	// and never changed after, as a Reading holds it past the caller's lock.
	uses []SessionUse
}

type session struct {
	name    string
	namedAt time.Time
	// In dollars, by subagent, "" the main conversation.
	spent map[string]*sums
}

// room is when it was last told there's room, zero if it never was.
type told struct{ last, room time.Time }

// Request has ended. One with no Session counts for the pool alone.
type Request struct {
	At                      time.Time
	Session, Subagent, Name string
	Dollars                 float64
}

type Capacity struct {
	// The most the pool can take, in Pro weeks an hour: 0 if it can take nothing, or
	// that isn't known.
	Rate float64
	// The size of its largest account, in Pro weeks.
	Largest float64
}

type Advice string

const (
	AdviceNone Advice = ""
	AdviceEase Advice = "ease"
	AdviceRoom Advice = "room"
)

func NewPool() *Pool {
	return &Pool{sessions: make(map[string]*session), told: make(map[string]told)}
}

// Spent takes requests in any order.
func (p *Pool) Spent(r Request) {
	if !countable(r.Dollars) {
		return
	}
	at := minuteOf(r.At)
	p.spent.add(at, r.Dollars)
	if r.Session == "" {
		return
	}
	s, ok := p.sessions[r.Session]
	if !ok {
		s = &session{spent: make(map[string]*sums)}
		p.sessions[r.Session] = s
	}
	s.add(r, at)
}

func (s *session) add(r Request, at minute) {
	if r.Name != "" && !r.At.Before(s.namedAt) {
		s.name, s.namedAt = r.Name, r.At
	}
	by, ok := s.spent[r.Subagent]
	if !ok {
		by = new(sums)
		s.spent[r.Subagent] = by
	}
	by.add(at, r.Dollars)
}

// Rose takes the rises of any account's shared week, in Pro weeks and in any order.
func (p *Pool) Rose(by float64, at time.Time) {
	if countable(by) {
		p.risen.add(minuteOf(at), by)
	}
}

func countable(v float64) bool {
	return v > 0 && !math.IsInf(v, 1)
}

// NeedsFrom is how far back Judge reads what was spent, by the rises so far, for a
// pool whose history is still to be taken up.
func (p *Pool) NeedsFrom(largest float64, at time.Time) time.Time {
	now := minuteOf(at)
	from := now - sessionSpan
	rises := p.risen.between(now-poolSpan, now)
	if first, _ := marking(rises, largest); first >= 0 {
		from = min(from, rises[first].at+1)
	}
	return from.start()
}

// Spending is whether the pool used anything in the hour before at.
func (p *Pool) Spending(at time.Time) bool {
	now := minuteOf(at)
	return len(p.spent.between(now-hour, now)) > 0
}

// Judge is for each minute, the capacity known or not: it's also what forgets
// use too old to count.
func (p *Pool) Judge(c Capacity, at time.Time) {
	p.at, p.capacity = at, c
	p.forget()
	p.proWeek = p.worth()
	p.used = p.proWeeks(p.inHour(p.spent, 0))
	p.recent = p.proWeeks(p.recentHourly())
	if to := p.leaning(); to != p.leans {
		p.leans, p.since = to, at
	}
	if p.paced() && p.used >= c.Rate {
		p.cameBack = at
	}
	p.uses = p.sessionUses()
}

func (p *Pool) forget() {
	now := minuteOf(p.at)
	p.spent.forget(now - poolSpan)
	p.risen.forget(now - poolSpan)
	for id, s := range p.sessions {
		maps.DeleteFunc(s.spent, func(_ string, by *sums) bool {
			by.forget(now - sessionSpan)
			return len(*by) == 0
		})
		if len(s.spent) == 0 {
			delete(p.sessions, id)
		}
	}
	maps.DeleteFunc(p.told, func(_ string, t told) bool { return p.at.Sub(t.last) >= apart && !p.toldOfRoom(t) })
}

// The minute under way is left out of every sum, as it isn't over.
func (p *Pool) worth() float64 {
	now, largest := minuteOf(p.at), p.capacity.Largest
	rises := p.risen.between(now-poolSpan, now)
	first, risen := marking(rises, largest)
	if risen <= 0 || risen < worthLeast*largest-score.Tolerance {
		return 0
	}
	return p.spent.between(rises[first].at+1, rises[len(rises)-1].at+1).total() / risen
}

// marking is the rise the dollars start after, as it's of use before it, and how
// much the ones since come to. first is -1 if there are none.
func marking(rises sums, largest float64) (first int, risen float64) {
	for first = len(rises) - 1; first > 0 && risen < WorthOver*largest-score.Tolerance; first-- {
		risen += rises[first].of
	}
	return first, risen
}

// inHour is of the hour that ended ago before the last Judge.
func (p *Pool) inHour(spent sums, ago minute) float64 {
	to := minuteOf(p.at) - ago
	return spent.between(to-hour, to).total()
}

func (p *Pool) recentHourly() float64 {
	to := minuteOf(p.at)
	return p.spent.between(to-RecentMinutes, to).total() * float64(hour) / RecentMinutes
}

func (p *Pool) proWeeks(dollars float64) float64 {
	if p.proWeek <= 0 {
		return 0
	}
	return dollars / p.proWeek
}

func (p *Pool) paced() bool {
	return p.proWeek > 0 && p.capacity.Rate > 0
}

func (p *Pool) leaning() Advice {
	if !p.paced() {
		return AdviceNone
	}
	return Leans(p.used, p.recent, p.capacity.Rate)
}

// Leans judges one moment, where a session is told only of a lean that has stood.
func Leans(used, recent, can float64) Advice {
	switch {
	case over(used, can) && recent > can:
		return AdviceEase
	case used < can*(1-underGap):
		return AdviceRoom
	}
	return AdviceNone
}

// Slowing is whether the hour was too fast, but what's recent no longer is.
func Slowing(used, recent, can float64) bool {
	return over(used, can) && recent <= can
}

func over(used, can float64) bool {
	return used > can*(1+overGap)
}

func (p *Pool) advice() Advice {
	if p.at.Sub(p.since) < stands {
		return AdviceNone
	}
	return p.leans
}

// toldOfRoom is whether t was told in the spell of room under way.
func (p *Pool) toldOfRoom(t told) bool {
	return !t.room.IsZero() && t.room.After(p.cameBack)
}
