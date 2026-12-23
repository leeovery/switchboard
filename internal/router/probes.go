package router

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/leeovery/switchboard/internal/identity"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/readings"
)

const (
	staleAfter = 15 * time.Minute
	// Also how long an account without room waits after its usage was last
	// read.
	reprobeAfter = time.Minute
	// A window that can never be read, such as a model's week the plan lacks,
	// would otherwise warn at every probe.
	rewarnAfter = 30 * time.Minute
)

// No account is probed twice at once, so choices made together share a probe.
type probes struct {
	prober    Prober
	transport http.RoundTripper
	state     *state
	// kept is called if what the state file keeps of a token changes.
	organizations organizations
	kept          func()
	now           func() time.Time
	emit          func(Event)
	ctx           context.Context
	cancel        context.CancelFunc
	wg            sync.WaitGroup

	mu      sync.Mutex
	running map[string]*run
	stopped bool
}

func newProbes(prober Prober, transport http.RoundTripper, state *state, organizations organizations, kept func(), now func() time.Time, emit func(Event)) *probes {
	ctx, cancel := context.WithCancel(context.Background())
	return &probes{
		prober: prober, transport: transport, state: state, organizations: organizations, kept: kept, now: now, emit: emit,
		ctx: ctx, cancel: cancel, running: make(map[string]*run),
	}
}

type run struct {
	done chan struct{}
	// Set too if a prime joins a probe already under way, which then counts as
	// the prime.
	priming bool
}

type probing struct {
	account string
	done    <-chan struct{}
}

type report func(a account, w went)

// at is when it was sent, by the router's clock. If tokenGone, the account no
// longer holds the token it went out on, and nothing of it is kept. warn are
// the unread windows to warn of.
type went struct {
	probed    quota.Probe
	err       error
	at        time.Time
	took      time.Duration
	tokenGone bool
	warn      []string
}

func (p *probes) start(as accounts, due func(id string, now time.Time) bool) []probing {
	return p.launch(as, due, false)
}

func (p *probes) prime(as accounts, due func(id string, now time.Time) bool) []probing {
	return p.launch(as, due, true)
}

func (p *probes) launch(as accounts, due func(id string, now time.Time) bool, priming bool) []probing {
	now := p.now()
	p.mu.Lock()
	defer p.mu.Unlock()
	var underway []probing
	for _, a := range as {
		if !due(a.ID, now) {
			continue
		}
		r, running := p.running[a.ID]
		if !running {
			if p.stopped {
				continue
			}
			r = &run{done: make(chan struct{})}
			p.running[a.ID] = r
			p.wg.Go(func() {
				p.probe(a, r)
				p.finish(a.ID)
			})
		}
		r.priming = r.priming || priming
		underway = append(underway, probing{account: a.ID, done: r.done})
	}
	return underway
}

func (p *probes) finish(id string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	close(p.running[id].done)
	delete(p.running, id)
}

func (p *probes) told(r *run) report {
	p.mu.Lock()
	defer p.mu.Unlock()
	if r.priming {
		return p.logPrime
	}
	return logProbe
}

func (p *probes) sourceOf(r *run) readings.Source {
	p.mu.Lock()
	defer p.mu.Unlock()
	if r.priming {
		return readings.FromPrime
	}
	return readings.FromProbe
}

func (p *probes) await(ctx context.Context, as accounts, due func(id string, now time.Time) bool, limit time.Duration, why string) {
	if underway := p.start(as, due); len(underway) > 0 {
		p.wait(ctx, underway, limit, why)
	}
}

func (p *probes) wait(ctx context.Context, underway []probing, limit time.Duration, why string) {
	started := time.Now()
	switch settle(ctx, underway, limit) {
	case settled:
		logger.Debug("probed "+why, "accounts", accountsOf(underway), "duration", time.Since(started).Round(time.Millisecond))
	case timedOut:
		logger.Debug("stopped waiting for probes "+why, "accounts", accountsOf(underway), "after", limit)
	}
}

type ending int

const (
	settled ending = iota
	timedOut
	abandoned
)

// Probes still under way when it returns go on without it.
func settle(ctx context.Context, underway []probing, limit time.Duration) ending {
	timeout := time.NewTimer(limit)
	defer timeout.Stop()
	for _, u := range underway {
		select {
		case <-u.done:
		case <-timeout.C:
			return timedOut
		case <-ctx.Done():
			return abandoned
		}
	}
	return settled
}

func accountsOf(underway []probing) string {
	ids := make([]string, len(underway))
	for i, u := range underway {
		ids[i] = u.account
	}
	return strings.Join(ids, ",")
}

func (p *probes) stop() {
	p.mu.Lock()
	p.stopped = true
	p.mu.Unlock()
	p.cancel()
	p.wg.Wait()
}

func (p *probes) probe(a account, r *run) {
	// Marked before the token is read. A token taken up after that is marked
	// later than sent, so recordProbe judges this probe as one on the token
	// before.
	started, at, sent := time.Now(), p.now(), p.state.mark()
	token := a.token()
	probed, err := p.prober.Probe(p.ctx, token.Reveal(), p.transport)
	took := time.Since(started).Round(time.Millisecond)
	if p.ctx.Err() != nil {
		// Stopped partway, so its failure says nothing of the account.
		return
	}
	organization := probed.Organization
	held := p.organizations.hold(a.ID, organization)
	// A probe on another subscription's token has read nothing of this account.
	if held == identity.HeldForeign {
		probed, err = quota.Probe{}, errors.New(prose.ForeignTokenFix(a.ID))
	}
	taken := p.state.recordProbe(a.ID, probed, err, sent, p.sourceOf(r))
	for _, lifted := range taken.lifted {
		p.emit(lifted)
	}
	if taken.held != nil {
		p.emit(*taken.held)
	}
	if !taken.tokenGone {
		p.owning(a, hash(token.Reveal()), held, organization)
	}
	p.told(r)(a, went{probed: probed, err: err, at: at, took: took, tokenGone: taken.tokenGone, warn: taken.warn})
}

func (p *probes) owning(a account, sum string, held identity.Holding, organization string) {
	if held == identity.HeldNew {
		held = p.organizations.take(a.ID, organization)
	}
	if held == identity.Unheld {
		return
	}
	if !a.secret.disown(sum, held == identity.HeldForeign) {
		return
	}
	p.kept()
	if held == identity.HeldForeign {
		logger.Warn("token is another subscription's; nothing will go out on the account till it has its own", "account", a.ID)
		p.emit(ForeignToken{Account: a.ID})
		return
	}
	logger.Info("token is the account's own again", "account", a.ID)
}

// A failure on a token the account no longer holds says nothing of the account.
func logProbe(a account, w went) {
	switch {
	case w.err != nil && w.tokenGone:
		logger.Debug("probe on a token the account no longer holds failed; its failure isn't kept", "account", a.ID, "duration", w.took, "error", w.err)
	case w.err != nil:
		logger.Warn("probe failed", "account", a.ID, "duration", w.took, "error", w.err)
	default:
		logger.Debug("probed account", "account", a.ID, "duration", w.took, "windows", len(w.probed.Windows))
		logUnread(a, w)
	}
}

// A prime that found the window already running, as when a Claude app started
// it, isn't told as one.
func (p *probes) logPrime(a account, w went) {
	if w.err != nil {
		logger.Warn("prime failed", "account", a.ID, "duration", w.took, "error", w.err)
		return
	}
	attrs := []any{"account", a.ID, "duration", w.took}
	primed := Primed{Account: a.ID, Window: p.state.policy.Started}
	i := slices.IndexFunc(w.probed.Windows, func(read quota.Window) bool { return read.Key == primed.Window })
	if i >= 0 {
		primed.ResetsAt = w.probed.Windows[i].ResetsAt
		attrs = append(attrs, "resets", primed.ResetsAt)
	}
	switch {
	case p.state.primeFailed(a.ID):
		logger.Warn("prime didn't start the window", append(attrs, "window", primed.Window)...)
	case i < 0:
		logger.Info("no window to prime", append(attrs, "window", primed.Window)...)
	default:
		logger.Info("primed", attrs...)
		if primed.startedBy(w.at) {
			p.emit(primed)
		}
	}
	logUnread(a, w)
}

// The upstream takes a window's start back to the ten-minute mark it falls in.
const markedBack = 10 * time.Minute

func (p Primed) startedBy(sent time.Time) bool {
	length, ok := quota.Length(p.Window)
	return ok && !p.ResetsAt.IsZero() && !p.ResetsAt.Before(sent.Add(length-markedBack))
}

func logUnread(a account, w went) {
	for _, f := range w.probed.Failures {
		note := logger.Debug
		if slices.Contains(w.warn, f.Window) {
			note = logger.Warn
		}
		note("window unread", "account", a.ID, "window", f.Window, "error", f.Error)
	}
}
