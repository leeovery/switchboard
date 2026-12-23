package router

import (
	"cmp"
	"context"
	"log/slog"
	"net/http"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/status"
)

// Claude Code retries a 408, 409, 429 or 5xx, and takes a 401 or 403 for its
// login failing, so the status must be none of those.
var leftPool = struct {
	status int
	kind   string
}{http.StatusBadRequest, "invalid_request_error"}

// The token Claude Code started on can't change while it runs.
const resumeToCarryOn = " — exit and resume it to carry on in the pool its directory is in now"

// The pool's own accounts could serve the request, but what Claude Code sends
// outside the router goes out on the account the session started on.
func (p *proxy) strayed(w http.ResponseWriter, ex *exchange, s sender) bool {
	pools := p.pools.current()
	pool, left := p.strays(pools, ex.req.Pool, s)
	if !left {
		return false
	}
	ex.pool, ex.status, ex.reason = pool, leftPool.status, status.ReasonTokenLeftPool
	p.refuseStrayed(w, pools, pool, s, ex.req.Session, "id", ex.id)
	return true
}

// Passed through, the request would go out on another pool's subscription.
func (p *proxy) strayedThrough(w http.ResponseWriter, r *http.Request) bool {
	named := namedPool(r.Header)
	if named == "" {
		return false
	}
	pools := p.pools.current()
	if !pools.pooled() {
		return false
	}
	s, ok := p.accounts.sender(bearer(r.Header), p.now())
	if !ok {
		return false
	}
	pool, left := p.strays(pools, named, s)
	if !left {
		return false
	}
	p.refuseStrayed(w, pools, pool, s, p.provider.Session(r.Header), "method", r.Method, "path", r.URL.Path)
	return true
}

// A session's token leaves its pool only as the pools change. If its account
// has left the config and nothing says which pool it was in, it hasn't strayed.
func (p *proxy) strays(pools *poolTable, named string, s sender) (pool string, left bool) {
	pool = pools.of(named)
	switch {
	case !pools.pooled():
		return pool, false
	case !pools.configured(pool):
		return pool, true
	}
	removed := s.removed
	if removed == "" && !pools.placed(s.ID) {
		removed = s.ID
	}
	if removed == "" {
		return pool, !pools.holds(pool, s.ID)
	}
	was := pools.poolIn(removed)
	return pool, was != "" && !config.SamePool(was, pool)
}

func (p *proxy) refuseStrayed(w http.ResponseWriter, pools *poolTable, pool string, s sender, session string, attrs ...any) {
	why := "session's account has left its pool; refusing the request"
	if !pools.configured(pool) {
		why = "session's pool isn't configured; refusing the request"
	}
	account := cmp.Or(s.removed, s.ID)
	level := slog.LevelDebug
	if p.left.first(account, session) {
		level = slog.LevelWarn
	}
	attrs = append(attrs, "session", status.ShortID(session), "account", account)
	logger.Log(context.Background(), level, why, append(attrs, poolSaid(pool)...)...)
	writeError(w, leftPool.status, leftPool.kind, strayedWords(pools, pool))
}

func strayedWords(pools *poolTable, pool string) string {
	label := pools.shown(pool)
	switch {
	case !pools.configured(pool):
		return "switchboard: this session's pool isn't configured" + resumeToCarryOn
	case label != "":
		return "switchboard: this session's account has left pool " + label + resumeToCarryOn
	}
	return "switchboard: this session's account has left its pool" + resumeToCarryOn
}
