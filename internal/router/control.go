package router

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/redact"
	"github.com/leeovery/switchboard/internal/status"
)

// Less the NUL that ends the path: 103 bytes on macOS.
const maxSocketPath = len(syscall.RawSockaddrUnix{}.Path) - 1

func SocketPath(stateDir string) string {
	return filepath.Join(stateDir, "control.sock")
}

const maxControlBody = 64 << 10

// Health is what GET /health answers. OK is false while the router fails too
// many of the requests it routes.
type Health struct {
	OK     bool   `json:"ok"`
	Reason string `json:"reason,omitempty"`
	// It may differ from the config's. "" until the proxy listens.
	Listen    string    `json:"listen,omitempty"`
	Version   string    `json:"version"`
	PID       int       `json:"pid"`
	StartedAt time.Time `json:"started_at"`
	// False from a router that would send some of switchboard's own headers on
	// to the API, such as the directory a session starts in.
	StripsOwnHeaders bool `json:"strips_own_headers"`
	// False from a router from before pools.
	ReportsPools bool `json:"reports_pools"`
	// None in a config from before pools, or while the router has failed
	// closed.
	Pools  []RoutedPool  `json:"pools,omitempty"`
	Moving status.Moving `json:"moving,omitzero"`
	// Given here as well as in the status document, as a pool added since the
	// router started has no document until it restarts.
	Restart status.Restart `json:"restart,omitzero"`
}

func (h Health) Answered() bool {
	return h.PID != 0
}

func (h Health) Answer() status.RouterAnswer {
	return status.RouterAnswer{Health: status.Health{Healthy: h.OK, Reason: h.Reason}, Restart: h.Restart}
}

// Same compares when each started too, as a router that restarts in place keeps
// its process.
func (h Health) Same(o Health) bool {
	return h.PID == o.PID && h.StartedAt.Equal(o.StartedAt)
}

type History struct {
	Window   string           `json:"window"`
	Step     string           `json:"step"`
	Accounts []AccountHistory `json:"accounts"`
}

type AccountHistory struct {
	ID string `json:"id"`
	// Zero if the window can't be placed as running now, and then there are no
	// Points.
	Start  time.Time      `json:"start,omitzero"`
	Points []HistoryPoint `json:"points,omitempty"`
}

// HistoryPoint is a window's use as last read at or before At.
type HistoryPoint struct {
	At          time.Time `json:"at"`
	Utilization float64   `json:"utilization"`
}

// InPlace is false if the router exits for launchd to start it again.
type Restart struct {
	Health
	InPlace bool `json:"in_place"`
}

// By says who set or cleared a pin. "" is a switchboard from before it said.
type By string

const (
	ByCLI       By = "cli"
	ByDashboard By = "dashboard"
	// ByRouter is a pin the pools no longer allow, dropped by the router. No
	// request may claim it.
	ByRouter By = "router"
)

func (b By) check() error {
	switch b {
	case "", ByCLI, ByDashboard:
		return nil
	}
	return fmt.Errorf("by is %s or %s, not %q", ByCLI, ByDashboard, redact.Text(string(b)))
}

// Move also moves running sessions on other accounts, and Force also clears
// every session's own pin. Account is how a switchboard from before pins could
// name several gives its one.
type PinRequest struct {
	Accounts []string `json:"accounts"`
	Account  string   `json:"account,omitempty"`
	Move     bool     `json:"move"`
	Force    bool     `json:"force"`
	By       By       `json:"by,omitempty"`
}

func (p PinRequest) ids() []string {
	if p.Account == "" {
		return p.Accounts
	}
	return append(slices.Clone(p.Accounts), p.Account)
}

type sessionPinRequest struct {
	Account string `json:"account"`
	By      By     `json:"by,omitempty"`
}

// MaxAge is a duration such as "30m". Spaced leaves an account that a refused
// read holds back to its backoff.
type refreshRequest struct {
	MaxAge string `json:"max_age"`
	Spaced bool   `json:"spaced,omitempty"`
}

type refreshAsk struct {
	maxAge time.Duration
	spaced bool
}

const refreshWait = 10 * time.Second

type problem struct {
	Error     string      `json:"error"`
	Exporting string      `json:"exporting,omitempty"`
	Pools     []PoolNamed `json:"pools,omitempty"`
	Named     string      `json:"named,omitempty"`
}

func writeRefusal(w http.ResponseWriter, err error) {
	refusal := problem{Error: err.Error()}
	if need, ok := errors.AsType[PoolNeeded](err); ok {
		refusal.Pools, refusal.Named = need.Pools, need.Named
	}
	writeProblemOf(w, http.StatusBadRequest, refusal)
}

// Control is the control API. ?pool= names the pool a request is about, else
// it's the one the verbs act on. A session is found in the pool it was last
// routed in, but one resumed in another pool runs in both, and each keeps its
// own pin.
func (r *Router) Control() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, r.healthNow())
	})
	mux.HandleFunc("POST /restart", func(w http.ResponseWriter, req *http.Request) {
		cleared, err := r.upkeep.restartable(req.Context())
		if err != nil {
			refusal := problem{Error: err.Error()}
			if under, ok := errors.AsType[ExportUnderWay](err); ok {
				refusal.Exporting = under.Dir
			}
			writeProblemOf(w, http.StatusConflict, refusal)
			return
		}
		writeJSON(w, Restart{Health: r.healthNow(), InPlace: r.replaceable()})
		// Sent before the restart begins, as the router can stop answering at
		// once.
		_ = http.NewResponseController(w).Flush()
		r.upkeep.restartNow(cleared)
	})
	mux.HandleFunc("GET /status", r.forPool(func(w http.ResponseWriter, _ *http.Request, rd poolRead) {
		writeJSON(w, r.statusOf(rd))
	}))
	mux.HandleFunc("GET /sessions", r.forPool(func(w http.ResponseWriter, _ *http.Request, rd poolRead) {
		writeJSON(w, r.running(rd))
	}))
	mux.HandleFunc("GET /sessions/{id}", func(w http.ResponseWriter, req *http.Request) {
		in, err := r.sessionPoolAsked(req)
		if err != nil {
			writeRefusal(w, err)
			return
		}
		r.answerSession(w, req.PathValue("id"), in, nil)
	})
	mux.HandleFunc("POST /sessions/{id}/pin", func(w http.ResponseWriter, req *http.Request) {
		var pin sessionPinRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, req.Body, maxControlBody)).Decode(&pin); err != nil {
			writeProblem(w, http.StatusBadRequest, `give the account to pin the session to as JSON, such as {"account": "b6s7"}`)
			return
		}
		named, err := r.sessionPoolNamed(req)
		if err != nil {
			writeRefusal(w, err)
			return
		}
		id := req.PathValue("id")
		pool, err := r.pinSession(id, named, pin.Account, pin.By)
		r.answerSession(w, id, onlyIn(pool), err)
	})
	mux.HandleFunc("DELETE /sessions/{id}/pin", func(w http.ResponseWriter, req *http.Request) {
		named, err := r.sessionPoolNamed(req)
		if err != nil {
			writeRefusal(w, err)
			return
		}
		id := req.PathValue("id")
		by, err := byAsked(req)
		var pool string
		if err == nil {
			pool, err = r.unpinSession(id, named, by)
		}
		r.answerSession(w, id, onlyIn(pool), err)
	})
	mux.HandleFunc("POST /pin", func(w http.ResponseWriter, req *http.Request) {
		var pin PinRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, req.Body, maxControlBody)).Decode(&pin); err != nil {
			writeProblem(w, http.StatusBadRequest, `give the accounts to pin as JSON, such as {"accounts": ["work"], "move": false, "force": false}`)
			return
		}
		rd, err := r.pinRead(req, pin.ids())
		if err == nil {
			err = r.pin(rd, pin)
		}
		if err != nil {
			writeRefusal(w, err)
			return
		}
		writeJSON(w, r.statusOf(rd))
	})
	mux.HandleFunc("DELETE /pin", r.forPool(func(w http.ResponseWriter, req *http.Request, rd poolRead) {
		force, err := forceAsked(req)
		if err != nil {
			writeProblem(w, http.StatusBadRequest, err.Error())
			return
		}
		by, err := byAsked(req)
		if err != nil {
			writeProblem(w, http.StatusBadRequest, err.Error())
			return
		}
		if err := r.unpin(rd, force, by); err != nil {
			writeRefusal(w, err)
			return
		}
		writeJSON(w, r.statusOf(rd))
	}))
	mux.HandleFunc("POST /refresh", r.forPool(func(w http.ResponseWriter, req *http.Request, rd poolRead) {
		ask, err := refreshAsked(w, req)
		if err != nil {
			writeProblem(w, http.StatusBadRequest, err.Error())
			return
		}
		r.refresh(req.Context(), ask, rd)
		writeJSON(w, r.statusOf(rd))
	}))
	mux.HandleFunc("GET /history", r.forPool(func(w http.ResponseWriter, req *http.Request, rd poolRead) {
		asked, err := historyAsked(req)
		if err != nil {
			writeProblem(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, r.windowHistory(asked, rd))
	}))
	mux.HandleFunc("GET /pace", r.forPool(func(w http.ResponseWriter, _ *http.Request, rd poolRead) {
		writeJSON(w, r.pacing.reading(rd))
	}))
	mux.HandleFunc("POST /pace/told", func(w http.ResponseWriter, req *http.Request) {
		// The request's context can't say that the hook has given up: net/http looks
		// for its connection closing only once this is called.
		told, tell := r.pacing.tell(req.URL.Query().Get("session"), untilIn(req.URL.Query()))
		if !tell {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		writeJSON(w, told)
	})
	mux.HandleFunc("GET /stream", r.forPool(r.serveStream))
	mux.HandleFunc("GET /import", r.serveImportRunning)
	mux.HandleFunc("POST /import", r.serveImport)
	return mux
}

func (r *Router) healthNow() Health {
	h := r.health.report()
	return Health{
		OK: h.Healthy, Reason: h.Reason, Listen: r.proxyAddr, Version: r.cfg.Version, PID: os.Getpid(), StartedAt: r.started,
		StripsOwnHeaders: true, ReportsPools: true, Pools: r.state.pools.current().reported(r.accounts), Moving: r.moving.report(),
		Restart: r.upkeep.restartDue(),
	}
}

func (r *Router) forPool(serve func(w http.ResponseWriter, req *http.Request, rd poolRead)) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		rd, err := r.poolAsked(req)
		if err != nil {
			writeRefusal(w, err)
			return
		}
		serve(w, req, rd)
	}
}

func (r *Router) pinRead(req *http.Request, ids []string) (poolRead, error) {
	t := r.state.pools.current()
	pool, err := t.poolOfAll(ids, r.accounts)
	if err != nil {
		return poolRead{}, err
	}
	if named := poolNamed(req); named != "" {
		asked, err := t.asked(named)
		if err != nil {
			return poolRead{}, err
		}
		if pool != "" && asked != pool {
			return poolRead{}, fmt.Errorf("the accounts to pin are in pool %s, not %s: pin them in their own pool", t.label(pool), t.label(asked))
		}
		pool = asked
	}
	return r.state.poolReadOf(t, pool), nil
}

func (r *Router) sessionPoolAsked(req *http.Request) (func(pool string) bool, error) {
	if poolNamed(req) == "" {
		return anyPool, nil
	}
	rd, err := r.poolAsked(req)
	if err != nil {
		return nil, err
	}
	return rd.routes, nil
}

func (r *Router) sessionPoolNamed(req *http.Request) (string, error) {
	if poolNamed(req) == "" {
		return "", nil
	}
	rd, err := r.poolAsked(req)
	return rd.pool, err
}

func anyPool(string) bool {
	return true
}

func onlyIn(pool string) func(pool string) bool {
	return func(p string) bool { return p == pool }
}

func refreshAsked(w http.ResponseWriter, req *http.Request) (refreshAsk, error) {
	var refresh refreshRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, req.Body, maxControlBody)).Decode(&refresh); err != nil {
		return refreshAsk{}, errors.New(`give how old usage can be as JSON, such as {"max_age": "30m"}`)
	}
	age, err := time.ParseDuration(refresh.MaxAge)
	switch {
	case refresh.MaxAge == "":
		return refreshAsk{}, errors.New(`give how old usage can be, such as {"max_age": "30m"}`)
	case err != nil:
		return refreshAsk{}, fmt.Errorf("max_age %q isn't a duration, such as 30m", refresh.MaxAge)
	case age < 0:
		return refreshAsk{}, fmt.Errorf("max_age %s is less than nothing", refresh.MaxAge)
	}
	return refreshAsk{maxAge: age, spaced: refresh.Spaced}, nil
}

func historyAsked(req *http.Request) (historyAsk, error) {
	query := req.URL.Query()
	window, asked := query.Get("window"), query.Get("step")
	length, ok := quota.Length(window)
	switch {
	case window == "":
		return historyAsk{}, errors.New("give the window, such as window=5h")
	case !ok:
		return historyAsk{}, fmt.Errorf("window %q has no length to read: give one such as 5h or 7d", redact.Text(window))
	}
	step, err := time.ParseDuration(asked)
	switch {
	case asked == "":
		return historyAsk{}, errors.New("give the step between points, such as step=5m")
	case err != nil:
		return historyAsk{}, fmt.Errorf("step %q isn't a duration, such as 5m", redact.Text(asked))
	case step <= 0:
		return historyAsk{}, fmt.Errorf("step %s isn't more than 0", asked)
	case step < leastStep(length):
		return historyAsk{}, fmt.Errorf("step %s is too short for window %s: its whole length would take more than %d steps, so give %v or more",
			asked, redact.Text(window), maxPoints, leastStep(length))
	}
	return historyAsk{window: window, step: step, asked: asked}, nil
}

func (r *Router) refresh(ctx context.Context, ask refreshAsk, rd poolRead) {
	underway := r.probes.start(r.accounts.sendable().held(rd.holds), r.state.refreshing(ask))
	if len(underway) == 0 {
		return
	}
	started := time.Now()
	switch settle(ctx, underway, refreshWait) {
	case settled:
		logger.Debug("refreshed", "accounts", accountsOf(underway), "max_age", ask.maxAge, "duration", time.Since(started).Round(time.Millisecond))
	case timedOut:
		logger.Debug("stopped waiting for probes to refresh", "accounts", accountsOf(underway), "after", refreshWait)
	}
}

func forceAsked(req *http.Request) (bool, error) {
	value := req.URL.Query().Get("force")
	if value == "" {
		return false, nil
	}
	force, err := strconv.ParseBool(value)
	if err != nil {
		return false, fmt.Errorf("force is true or false, not %q", value)
	}
	return force, nil
}

func byAsked(req *http.Request) (By, error) {
	by := By(req.URL.Query().Get("by"))
	return by, by.check()
}

func (r *Router) answerSession(w http.ResponseWriter, id string, in func(pool string) bool, err error) {
	var session status.Session
	if err == nil {
		session, err = r.session(id, in)
	}
	switch {
	case errors.Is(err, ErrUnknownSession):
		writeProblem(w, http.StatusNotFound, err.Error())
	case err != nil:
		writeProblem(w, http.StatusBadRequest, err.Error())
	default:
		writeJSON(w, session)
	}
}

func (r *Router) session(id string, in func(pool string) bool) (status.Session, error) {
	l, ok := r.sessions.session(id, in)
	if !ok {
		return status.Session{}, unknownSession(id)
	}
	l.Account = r.accountStatus(l.Assignments[0].Account)
	return r.described(l, r.stream.doing(), r.glancing(r.cfg.Now())), nil
}

func (r *Router) running(rd poolRead) []status.Session {
	now := r.cfg.Now()
	listed := r.sessions.running(now, rd.routes)
	doing, g := r.stream.doing(), r.glancing(now)
	running := make([]status.Session, len(listed))
	for i, l := range listed {
		running[i] = r.described(l, doing, g)
	}
	return running
}

// Auto is worked out once the sessions have been read. Every request's choice
// takes their lock, so it must not be held while the accounts are viewed.
func (r *Router) described(l listed, doing map[key]string, g *glances) status.Session {
	s, in := l.Session, sessionIn{session: l.ID, pool: l.pool}
	for i, a := range s.Assignments {
		s.Assignments[i].Family = r.cfg.Provider.Family(a.Model)
		s.Assignments[i].InFlight = doing[key{session: in.session, pool: in.pool, model: a.Model}]
		s.Assignments[i].Auto = r.scheduler.autoOn(in, a.Model, g.now, func(pool string) view { return g.of(pool, a.Model) })
	}
	return s
}

// glances glances at each pool and model once for a whole listing, as each
// glance takes the lock every request's choice takes.
type glances struct {
	state *state
	now   time.Time
	views map[glanced]view
}

type glanced struct {
	pool, model string
}

func (r *Router) glancing(now time.Time) *glances {
	return &glances{state: r.state, now: now, views: make(map[glanced]view)}
}

// A view is never changed once made, so every session in the listing can share
// one.
func (g *glances) of(pool, model string) view {
	at := glanced{pool: pool, model: model}
	v, ok := g.views[at]
	if !ok {
		v = g.state.glance(pool, model, g.now)
		g.views[at] = v
	}
	return v
}

func (r *Router) pin(rd poolRead, p PinRequest) error {
	if err := p.By.check(); err != nil {
		return err
	}
	ids, err := r.pinnableAll(p.ids(), rd.pool)
	if err != nil {
		return err
	}
	return r.pinTo(rd, status.Pin{Accounts: ids, Since: r.cfg.Now().UTC(), Move: p.Move}, p.Force, p.By)
}

// Judged and set in one step under pinning. Otherwise a change of the pools
// could drop the pin before it's told as set.
func (r *Router) pinTo(rd poolRead, pin status.Pin, force bool, by By) error {
	r.pinning.Lock()
	defer r.pinning.Unlock()
	t := r.state.pools.current()
	if err := t.pinStands(rd.pool, pin.Accounts, r.accounts); err != nil {
		return err
	}
	rd = r.state.poolReadOf(t, rd.pool)
	cleared := r.sessions.setPin(rd, pin, force)
	r.fitPins(t)
	attrs := append(poolSaid(rd.pool), "accounts", strings.Join(pin.Accounts, ","), "move", pin.Move)
	if force {
		attrs = append(attrs, "force", true, "sessions_unpinned", cleared)
	}
	logger.Info("pinned", attrs...)
	r.emit(Pinned{Accounts: pin.Accounts, Account: pin.Accounts[0], Move: pin.Move, Force: force, By: by, Pool: rd.pool})
	return nil
}

// It fails while the pools are closed, as no pool's pin can then be told from
// another's.
func (r *Router) unpin(rd poolRead, force bool, by By) error {
	r.pinning.Lock()
	defer r.pinning.Unlock()
	t := r.state.pools.current()
	if err := t.shut(); err != nil {
		return err
	}
	rd = r.state.poolReadOf(t, rd.pool)
	was, cleared := r.sessions.unpin(rd, force)
	r.fitPins(t)
	attrs := append(poolSaid(rd.pool), "accounts", strings.Join(was.Accounts, ","))
	switch {
	case force:
		logger.Info("unpinned", append(attrs, "force", true, "sessions_unpinned", cleared)...)
	case !was.IsZero():
		logger.Info("unpinned", attrs...)
	}
	if !was.IsZero() || cleared > 0 {
		r.emit(Unpinned{Accounts: was.Accounts, Force: force, By: by, Pool: rd.pool})
	}
	return nil
}

// What was kept from before pools goes to the first pool. The pins are fitted
// under pinning, so none follows its accounts into another pool.
func (r *Router) repool() {
	r.sessions.pooled(r.state.pools.current().of(""))
	if r.primer != nil {
		r.primer.replan()
	}
	r.pinning.Lock()
	defer r.pinning.Unlock()
	r.fitPins(r.state.pools.current())
}

// r.pinning must be held, and t read while it is, or a pin set against pools
// since replaced could go unfitted.
func (r *Router) fitPins(t *poolTable) {
	ps, gone := r.sessions.fit(t)
	r.state.repin(ps)
	for _, g := range gone {
		r.emit(g.unpinned())
	}
}

func (r *Router) pinSession(id, named, account string, by By) (string, error) {
	if err := by.check(); err != nil {
		return "", err
	}
	in, err := r.sessionPool(id, named, account)
	if err != nil {
		return "", err
	}
	t := r.state.pools.current()
	if err := r.pinnable(account, t.of(in)); err != nil {
		return "", err
	}
	a, _ := r.accounts.byID(account)
	if err := t.sessionMay(in, a); err != nil {
		return "", err
	}
	at := sessionIn{session: id, pool: in}
	if _, seen := r.sessions.pinSession(at, account); !seen {
		return "", unknownSession(id)
	}
	logger.Info("pinned session", append(poolSaid(t.of(in)), "session", status.ShortID(id), "account", account)...)
	dir, project := r.sessions.placeIn(at)
	r.emit(Pinned{Account: account, Session: id, Dir: dir, Project: project, By: by, Pool: t.of(in)})
	return in, nil
}

func (r *Router) unpinSession(id, named string, by By) (string, error) {
	in, err := r.sessionPool(id, named, "")
	if err != nil {
		return "", err
	}
	at := sessionIn{session: id, pool: in}
	was, seen := r.sessions.pinSession(at, "")
	if !seen {
		return "", unknownSession(id)
	}
	pool := r.state.pools.current().of(in)
	logger.Info("unpinned session", append(poolSaid(pool), "session", status.ShortID(id))...)
	if was != "" {
		dir, project := r.sessions.placeIn(at)
		r.emit(Unpinned{Account: was, Session: id, Dir: dir, Project: project, By: by, Pool: pool})
	}
	return in, nil
}

// A session resumed in another pool runs in both. A pin acts in its account's
// pool if the session runs there, and leaves the other pool's pin alone.
func (r *Router) sessionPool(id, named, account string) (string, error) {
	last, seen := r.sessions.poolOf(id)
	switch {
	case !seen, named != "" && !r.sessions.routedIn(sessionIn{session: id, pool: named}):
		return "", unknownSession(id)
	case named != "":
		return named, nil
	}
	if pool, ok := r.state.pools.current().in(account); ok && r.sessions.runsIn(sessionIn{session: id, pool: pool}, r.cfg.Now()) {
		return pool, nil
	}
	return last, nil
}

func (r *Router) pinnableAll(ids []string, pool string) ([]string, error) {
	if len(ids) == 0 {
		return nil, errors.New(`give the accounts to pin, such as {"accounts": ["work"]}`)
	}
	for _, id := range ids {
		if err := r.pinnable(id, pool); err != nil {
			return nil, err
		}
	}
	return r.accounts.only(ids).configured().IDs(), nil
}

func (r *Router) pinnable(id, pool string) error {
	a, ok := r.accounts.byID(id)
	switch {
	case id == "":
		return errors.New(`give the account to pin, such as {"account": "b6s7"}`)
	case !ok:
		return UnknownAccount(id, r.pinnableIn(pool))
	case !a.hasToken():
		return fmt.Errorf("account %s has no usable token, so nothing can go out on it: %s", id, a.problem())
	}
	return nil
}

// "" is a config from before pools, or a pin of no known pool, and gives every
// account.
func (r *Router) pinnableIn(pool string) config.Accounts {
	sendable := r.accounts.sendable()
	if pool == "" {
		return sendable.configured()
	}
	t := r.state.pools.current()
	return sendable.held(func(id string) bool { return t.holds(pool, id) }).configured()
}

func UnknownAccount(id string, pinnable config.Accounts) error {
	if len(pinnable) == 0 {
		return fmt.Errorf("there's no account %q, and no account has a usable token to pin", redact.Text(id))
	}
	named := make([]string, len(pinnable))
	for i, a := range pinnable {
		named[i] = accountSaid(a)
	}
	return fmt.Errorf("there's no account %q: pin %s", redact.Text(id), prose.ListOr(named))
}

// Encoded whole first, so a failure is never an empty 200.
func writeJSON(w http.ResponseWriter, v any) {
	var body bytes.Buffer
	if err := json.NewEncoder(&body).Encode(v); err != nil {
		logger.Error("can't give the answer as JSON", "error", err)
		writeProblem(w, http.StatusInternalServerError, "the router can't give its answer as JSON: its log says why")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(body.Bytes())
}

func writeProblem(w http.ResponseWriter, status int, message string) {
	writeProblemOf(w, status, problem{Error: message})
}

func writeProblemOf(w http.ResponseWriter, status int, p problem) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(p)
}

// Listening would report a path that's too long only as an invalid argument.
func checkSocketPath(path string) error {
	if len(path) > maxSocketPath {
		return fmt.Errorf("the control socket's path, %s, is %d bytes, and a unix socket's can be %d at most: set XDG_STATE_HOME to a shorter directory",
			path, len(path), maxSocketPath)
	}
	return nil
}

// File permissions are all that guards the socket. Its directory is made
// private before the socket exists, so there's no moment when anyone else can
// reach it.
func listenControl(path string) (net.Listener, error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create the state directory: %w", err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return nil, fmt.Errorf("make the state directory private: %w", err)
	}
	if err := removeStale(path); err != nil {
		return nil, err
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, fmt.Errorf("listen on the control socket: %w", err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		_ = ln.Close()
		return nil, fmt.Errorf("make the control socket private: %w", err)
	}
	return ln, nil
}

func removeStale(path string) error {
	err := os.Remove(path)
	switch {
	case err == nil:
		logger.Info("removed a stale control socket", "path", path)
	case !errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("remove the stale control socket: %w", err)
	}
	return nil
}
