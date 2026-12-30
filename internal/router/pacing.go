package router

import (
	"context"
	"net/url"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/pace"
	"github.com/leeovery/switchboard/internal/score"
	"github.com/leeovery/switchboard/internal/status"
)

const judgeEvery = time.Minute

// pacing judges each pool's pace once a minute, and tells the sessions of it.
type pacing struct {
	paces    *paces
	state    *state
	sessions *sessions
	ledger   *requestLedger
	policy   score.Policy
	now      func() time.Time
	emit     func(Event)
	// Every request of an earlier router arrived before this.
	started time.Time
	// Never nil.
	telling atomic.Pointer[config.Pace]
}

func newPacing(state *state, sessions *sessions, requests *requestLedger, policy score.Policy, now func() time.Time, emit func(Event)) *pacing {
	p := &pacing{paces: state.paces, state: state, sessions: sessions, ledger: requests, policy: policy, now: now, emit: emit, started: now()}
	p.configure(config.Pace{})
	return p
}

// Every pool is judged whatever it says: it's only who is told.
func (p *pacing) configure(telling config.Pace) {
	p.telling.Store(&telling)
}

// The ledger must be open.
func (p *pacing) run(ctx context.Context) {
	p.takeUp(ctx)
	ticker := time.NewTicker(judgeEvery)
	defer ticker.Stop()
	for ctx.Err() == nil {
		p.judge()
		select {
		case <-ctx.Done():
		case <-ticker.C:
		}
	}
}

// What was spent before a restart is read back from the ledger, no further than
// the pools need. Their rises came with the readings history. This router's own
// requests are counted as they end, so their lines aren't, and a line has its
// time to the millisecond.
func (p *pacing) takeUp(ctx context.Context) {
	now, began := p.now(), time.Now()
	from, own := p.paces.needFrom(now), p.started.Truncate(time.Millisecond)
	requests := 0
	p.ledger.ended(ctx, from, now, func(l *ledger.Line) {
		if l.At.Before(own) && p.state.counted(l.Account, l.At) {
			p.ended(l)
			requests++
		}
	})
	logger.Info("took up what the pools had used", "requests", requests, "since", from, "duration", time.Since(began).Round(time.Millisecond))
}

// It never waits.
func (p *pacing) ended(l *ledger.Line) {
	pool, stands := p.state.pools.current().standing(l.Pool)
	if spent, ok := spentOn(l); ok && stands {
		p.paces.spent(pool, spent)
	}
}

// It reports false for a request that isn't work, or can't be priced.
func spentOn(l *ledger.Line) (pace.Request, bool) {
	if !l.Counted() {
		return pace.Request{}, false
	}
	w, priced := ledger.Pricing.Request(l, dayfile.DateOf(l.At))
	return pace.Request{
		At: l.EndedAt(), Session: bounded(l.Session), Subagent: bounded(l.AgentID), Name: bounded(l.Name), Dollars: float64(w.Cost) / float64(ledger.Dollar),
	}, priced
}

func (p *pacing) judge() {
	t := p.state.pools.current()
	for _, pool := range p.paces.all() {
		var most steady
		if p.paces.spending(pool, p.now()) {
			most = p.play(p.state.poolReadOf(t, pool))
		}
		p.paces.judge(pool, most, p.now())
	}
}

func (p *pacing) play(rd poolRead) steady {
	doc := playable(p.state, p.sessions, rd)
	rate, until, _ := doc.SteadyPace(p.policy)
	return steady{rate: rate, until: until, at: doc.GeneratedAt}
}

// A pool that has used nothing for an hour is played only when it's asked for,
// once a minute at most.
func (p *pacing) reading(rd poolRead) status.Pace {
	if last := p.paces.lastPlayed(rd.pool); p.now().Sub(last.at) > judgeEvery {
		p.paces.keepPlayed(rd.pool, p.play(rd))
	}
	paced := status.PaceOf(p.paces.reading(rd.pool))
	paced.PoolID, paced.PoolLabel = rd.named()
	if !p.telling.Load().Tells(rd.pool) {
		paced.Told = new(false)
	}
	return paced
}

const untilQuery = "until"

func untilSaid(at time.Time) string {
	return strconv.FormatInt(at.UnixMilli(), 10)
}

// Zero if none was given, or it can't be read.
func untilIn(query url.Values) time.Time {
	ms, err := strconv.ParseInt(query.Get(untilQuery), 10, 64)
	if err != nil {
		return time.Time{}
	}
	return time.UnixMilli(ms)
}

// It reports false if the session isn't to be told now. The hook asking gives up
// at until.
func (p *pacing) tell(session string, until time.Time) (status.PaceTold, bool) {
	routed, seen := p.sessions.poolOf(session)
	pool, stands := p.state.pools.current().standing(routed)
	if !seen || !stands || !p.telling.Load().Tells(pool) {
		return status.PaceTold{}, false
	}
	telling, tell := p.paces.ask(pool, bounded(session), until, p.now)
	if !tell {
		return status.PaceTold{}, false
	}
	told := status.PaceToldOf(telling)
	dir, project := p.sessions.placeIn(sessionIn{session: session, pool: routed})
	p.emit(Paced{Session: session, Dir: dir, Project: project, Pool: pool, Advice: told.Advice, Used: told.Used, ComeTo: told.ComeTo})
	return told, true
}
