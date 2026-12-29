package router

import (
	"cmp"
	"context"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/ledger"
)

// Noting a line never holds a request up: one noted before the ledger is open,
// or once its queue is full, is dropped.
type requestLedger struct {
	keep     time.Duration
	caps     ledger.Caps
	digester ledger.Digester
	now      func() time.Time
	// Nil until the ledger is opened.
	opened atomic.Pointer[ledger.Ledger]
}

// A nil digester makes no digests.
func newRequestLedger(settings config.Ledger, caps ledger.Caps, digester ledger.Digester, now func() time.Time) *requestLedger {
	return &requestLedger{keep: cmp.Or(settings.Keep, config.DefaultLedgerKeep), caps: caps, digester: digester, now: now}
}

func (l *requestLedger) open(dir string, history ledger.History, opts ...ledger.Option) {
	l.opened.Store(ledger.Open(dir, l.keep, l.now, history, l.caps, logger, append(opts, ledger.Digesting(l.digester))...))
}

// It never waits.
func (l *requestLedger) note(line *ledger.Line) {
	if opened := l.opened.Load(); opened != nil {
		opened.Note(line)
	}
}

// On ctx ending it writes what's still queued. The ledger must be open.
func (l *requestLedger) run(ctx context.Context) {
	l.opened.Load().Run(ctx)
}

// The ledger must be open.
func (l *requestLedger) importDay(ctx context.Context, day ledger.StagedDay) (ledger.ImportedDay, error) {
	return l.opened.Load().Import(ctx, day)
}

// The ledger must be open.
func (l *requestLedger) ended(ctx context.Context, from, now time.Time, take func(*ledger.Line)) {
	l.opened.Load().Ended(ctx, from, now, take)
}

// The ledger must be open.
func (l *requestLedger) roundNow(ctx context.Context) error {
	return l.opened.Load().RoundNow(ctx)
}

// It never waits, and does nothing until the ledger is open.
func (l *requestLedger) roundAgain() {
	if opened := l.opened.Load(); opened != nil {
		opened.RoundAgain()
	}
}

// The ledger must be open.
func (l *requestLedger) tendNow(ctx context.Context) error {
	return l.opened.Load().TendNow(ctx)
}

// The readings history calls it before each prune, so no reading goes before
// its day is summarised. keep is how long that prune keeps a day's readings.
func (l *requestLedger) summariseBeforePrune(now time.Time, keep time.Duration) {
	if opened := l.opened.Load(); opened != nil {
		opened.SummariseBeforePrune(now, keep)
	}
}

// The account, reason and from are those of the account that gave the client
// its answer. ex's counting must be done.
func (p *proxy) line(ex *exchange, h http.Header, f finish) *ledger.Line {
	answering := ex.answering()
	line := &ledger.Line{
		At:       ex.arrived,
		Request:  ex.id,
		Kind:     ex.kind(),
		Session:  ex.req.Session,
		Dir:      ex.req.Dir,
		Project:  ex.req.Project,
		Name:     ex.req.Name,
		Pool:     p.linePool(ex),
		Model:    ex.req.Model,
		Account:  answering.account,
		Reason:   answering.reason,
		From:     answering.from,
		Tried:    tried(ex.req.Tried),
		Status:   ex.status,
		Canceled: f.canceled,
		CutOff:   f.cutOff,
		Broken:   f.broken,
		Attempts: ex.attempts,
		TotalMS:  f.took.Milliseconds(),
		Agent:    h.Get("User-Agent"),
		Betas:    p.provider.Betas(h),
		Hints:    ex.hints,
		Shape:    ex.shape,
	}
	if ex.tap != nil {
		line.FirstMS, line.Reply = ex.tap.firstMS(ex.started), ex.tap.reply
	}
	return line
}

// A request resolved in no pool, before the router took the pools up, names the
// pool it's in now. The move to pools has already done the day's earlier lines,
// so it would never fix this one.
func (p *proxy) linePool(ex *exchange) string {
	if t := p.pools.current(); ex.pool == "" && len(t.pools) > 0 {
		return t.of(ex.req.Pool)
	}
	return ex.pool
}

func (ex *exchange) kind() string {
	switch {
	case !ex.spends:
		return ledger.KindCount
	case ex.req.Check:
		return ledger.KindCheck
	}
	return ledger.KindMessage
}

func tried(attempts []Attempt) []ledger.Tried {
	if len(attempts) == 0 {
		return nil
	}
	t := make([]ledger.Tried, len(attempts))
	for i, a := range attempts {
		t[i] = ledger.Tried{Account: a.Account, Why: a.Why}
	}
	return t
}
