package router

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/redact"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/tokens"
)

// The headers run sends through ANTHROPIC_CUSTOM_HEADERS. None goes upstream:
// the router strips every header with this prefix, so one from a newer run
// never reaches the API.
const (
	ownPrefix = "X-Switchboard-"
	// By account id.
	PinHeader = ownPrefix + "Account"
	// Encoded by EncodeDir, as are the project and the name.
	DirHeader     = ownPrefix + "Dir"
	ProjectHeader = ownPrefix + "Project"
	// By pool id.
	PoolHeader = ownPrefix + "Pool"
	NameHeader = ownPrefix + "Name"
)

const (
	maxBody = 64 << 20
	// In characters.
	refusalShown = 200
	// The most accounts, and sessions of each, that warned holds.
	toldAtMost = 1000
)

type proxy struct {
	upstream   *url.URL
	transport  http.RoundTripper
	accounts   accounts
	readToken  func(id string) (tokens.Token, error)
	tokenTaken TakenFunc
	// Maps an id from before switchboard made ids to the present one.
	formerly       func(id string) (string, bool)
	tokensReplaced func()
	state          *state
	pools          *membership
	provider       Provider
	chooser        Chooser
	health         *health
	emit           func(Event)
	stream         *stream
	ledger         *requestLedger
	routing        *inFlight
	now            func() time.Time
	// What the reverse proxy reports itself, such as an upstream failing
	// mid-stream.
	errorLog *log.Logger
	// Pins ignored because the account isn't in the request's pool go in
	// outside, as a pin honoured in the account's own pool says nothing of
	// them. left is the sessions refused as their token's account isn't in
	// their pool.
	ignored, outside, left warned
	unfamiliar             sync.Map
}

type exchange struct {
	// All zero for a request passed through.
	req     Request
	account account
	reason  string
	shape   ledger.Shape
	hints   ledger.Hints
	// Set only if the client got an earlier account's answer: the first whose
	// limit was reached, if every account after refused the request.
	answered pick
	soonest  *Soonest
	// The account the session was first moved off by this request, "" if none
	// was or the moves were taken back.
	from string
	// The pool the last choice found the request in.
	pool    string
	id      string
	started time.Time
	// By the router's clock, while started is by the real one.
	arrived  time.Time
	attempts int
	status   int
	// The router answered with a failure of its own.
	failed     bool
	newSession bool
	spends     bool
	// Nil until the client has an answer.
	tap *tap
}

func (ex *exchange) routed() bool {
	return ex.account.ID != ""
}

type pick struct {
	account, reason, from string
}

func (ex *exchange) picked() pick {
	return pick{account: ex.account.ID, reason: ex.reason, from: ex.from}
}

func (ex *exchange) answering() pick {
	if ex.answered.account != "" {
		return ex.answered
	}
	return ex.picked()
}

func (ex *exchange) succeeded() bool {
	return succeeded(ex.status)
}

func succeeded(status int) bool {
	return status >= 200 && status < 300
}

func (p *proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if client, ok := p.routable(r); ok {
		p.route(w, r, client)
		return
	}
	if p.strayedThrough(w, r) {
		return
	}
	p.passThrough(w, r)
}

// Only a request that carries one of the accounts' tokens may go out on
// another's, so a process without a token can't borrow one.
func (p *proxy) routable(r *http.Request) (sender, bool) {
	if !p.provider.Routable(r.URL.Path) {
		return sender{}, false
	}
	return p.accounts.sender(bearer(r.Header), p.now())
}

// A request that upgrades its connection isn't counted as routing, as it can
// stay open as long as its session.
func (p *proxy) route(w http.ResponseWriter, r *http.Request, client sender) {
	if !upgrades(r) {
		p.routing.begin()
		defer p.routing.end()
	}
	ex := &exchange{id: newID(), started: time.Now(), arrived: p.now(), spends: p.provider.Spends(r.URL.Path), hints: p.provider.Hints(r.Header).Cut()}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		p.unread(w, r, ex, err)
		return
	}
	ex.req, ex.shape = p.request(r, body, ex, client.account)
	defer p.done(r, ex)
	p.noteUnfamiliar(ex.req.Model)
	if p.strayed(w, ex, client) {
		return
	}
	ex.req.Pin = p.pin(r, ex, ex.req.Session, ex.req.Pool)
	choice := p.rechosen(r.Context(), ex.req, p.chooser.Choose(r.Context(), ex.req))
	ex.newSession, ex.pool = choice.New, choice.Pool
	switch {
	case choice.Reserved:
		p.reserved(w, ex, choice)
		return
	case choice.Closed:
		p.closed(w, ex, choice)
		return
	}
	a, ok := p.sendable(choice.Account)
	if !ok {
		p.unchosen(w, ex, choice, client.account)
		return
	}
	ex.account, ex.reason = a, choice.Reason
	p.moved(ex, choice.From)
	p.forward(w, withBody(r, body), ex)
}

// It leaves out the pin, which is read only once the request is to be routed. A
// subagent's compaction doesn't count: the session's main conversation keeps
// its cache, which a move would throw away.
func (p *proxy) request(r *http.Request, body []byte, ex *exchange, client account) (Request, ledger.Shape) {
	model, check, shape := p.provider.Asks(body)
	return Request{
		ID:        ex.id,
		Session:   p.provider.Session(r.Header),
		Dir:       dirOf(r.Header),
		Project:   projectOf(r.Header),
		Name:      nameOf(r.Header),
		Pool:      namedPool(r.Header),
		Model:     model,
		Check:     check,
		Bound:     p.provider.ThinkingBound(model),
		Compacted: ex.hints.Class == ledger.ClassMain && ex.hints.Compacted != "",
		Client:    client.ID,
	}, shape
}

func (p *proxy) noteUnfamiliar(model string) {
	if p.provider.ThinkingKnown(model) {
		return
	}
	model = bounded(model)
	if _, told := p.unfamiliar.LoadOrStore(model, true); !told {
		logger.Info("model not known; its thinking is taken as tied to the account that made it", "model", model)
	}
}

// The name may be of a pool the config doesn't have, and it's logged, so it's
// cut short and anything like a token is hidden.
func namedPool(h http.Header) string {
	return bounded(redact.Text(strings.TrimSpace(h.Get(PoolHeader))))
}

func (p *proxy) passThrough(w http.ResponseWriter, r *http.Request) {
	ex := &exchange{started: time.Now()}
	defer func() {
		logger.Debug("passed through", "method", r.Method, "path", r.URL.Path, "status", ex.status)
	}()
	p.forward(w, r, ex)
}

// A session started before switchboard made ids pins by the old one.
func (p *proxy) pin(r *http.Request, ex *exchange, session, pool string) string {
	id := p.accounts.idNow(p.formerly, r.Header.Get(PinHeader))
	if id == "" {
		return ""
	}
	a, ok := p.accounts.byID(id)
	why, told := "", &p.ignored
	switch {
	case !ok:
		why = "pin ignored: no such account"
	case !a.hasToken():
		why = "pin ignored: account has no usable token"
	case !p.pools.current().serves(pool, id):
		why, told = "pin ignored: account isn't in the request's pool", &p.outside
	default:
		p.ignored.honoured(id)
		p.outside.honouredFor(id, session)
		return id
	}
	level := slog.LevelDebug
	if told.first(id, session) {
		level = slog.LevelWarn
	}
	logger.Log(context.Background(), level, why, "id", ex.id, "pin", id, "session", status.ShortID(session))
	return ""
}

// The sessions already warned of something, by account, so the log warns once,
// not at every request. When full it starts again, so some are warned of twice.
// It's safe for concurrent use.
type warned struct {
	mu   sync.Mutex
	told map[string]map[string]bool
}

func (p *warned) first(account, session string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.told[account][session] {
		return false
	}
	if p.told == nil || len(p.told) >= toldAtMost {
		p.told = make(map[string]map[string]bool)
	}
	if p.told[account] == nil || len(p.told[account]) >= toldAtMost {
		p.told[account] = make(map[string]bool)
	}
	p.told[account][session] = true
	return true
}

func (p *warned) honoured(account string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.told, account)
}

// Only this session's, as a session in another pool still has its pin ignored.
func (p *warned) honouredFor(account, session string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.told[account], session)
}

// A probe can find an account's token to be another subscription's, or its file
// gone, after the choice was made. The choice is taken back and made again, at
// most once an account.
func (p *proxy) rechosen(ctx context.Context, req Request, choice Choice) Choice {
	for range len(p.accounts) {
		if a, ok := p.accounts.byID(choice.Account); !ok || a.hasToken() {
			return choice
		}
		p.chooser.Forget(req)
		choice = p.chooser.Choose(ctx, req)
	}
	return choice
}

func (p *proxy) sendable(id string) (account, bool) {
	a, ok := p.accounts.byID(id)
	return a, ok && a.hasToken()
}

// The request never goes out on its client's own token instead, as that may be
// another pool's.
func (p *proxy) unchosen(w http.ResponseWriter, ex *exchange, choice Choice, client account) {
	ex.reason = choice.Reason
	chosen, ok := p.accounts.byID(choice.Account)
	if !ok {
		p.unsendable(w, ex, client)
		return
	}
	logger.Error("chooser picked an account it can't send on; refusing the request", "id", ex.id, "picked", choice.Account)
	p.unsendable(w, ex, chosen)
}

// a is named as the reason. The client is told not to retry, as nothing changes
// until the account has a token of its own.
func (p *proxy) unsendable(w http.ResponseWriter, ex *exchange, a account) {
	ex.status = http.StatusServiceUnavailable
	logger.Warn("no account can take the request; answering 503", "id", ex.id, "account", a.ID)
	message := "switchboard: no account can take the request"
	if problem := a.problem(); problem != "" {
		message += "; account " + a.ID + ": " + problem
	}
	w.Header().Set("X-Should-Retry", "false")
	writeError(w, ex.status, "api_error", message)
}

// Shaped as the upstream's own answer at a limit. With no limit marked, Claude
// Code shows the message.
func (p *proxy) reserved(w http.ResponseWriter, ex *exchange, choice Choice) {
	ex.reason, ex.status = choice.Reason, http.StatusTooManyRequests
	attrs := []any{"id", ex.id}
	if l := choice.Soonest; l != nil {
		attrs = append(attrs, "until", l.Until)
		p.provider.RestateLimit(w.Header(), l.Limit, p.now())
	} else {
		p.provider.MarkLimited(w.Header())
	}
	logger.Warn("no account has room outside its reserve; answering 429", attrs...)
	writeError(w, ex.status, "rate_limit_error",
		"switchboard: no account has room outside its reserve, which switchboard leaves unused but on the accounts pinned (switchboard pin <id>...)")
}

// No limit's reset is given, as none would put this right, so Claude Code shows
// the message. strayed has already refused a client whose account is outside
// the pool, so this is one whose account left the pool since, or whose token is
// of an account no longer configured.
func (p *proxy) closed(w http.ResponseWriter, ex *exchange, choice Choice) {
	ex.reason, ex.status = choice.Reason, http.StatusTooManyRequests
	pools := p.pools.current()
	why := p.whyClosed(pools, ex.pool)
	attrs := append([]any{"id", ex.id}, poolSaid(ex.pool)...)
	logger.Warn("no account in the request's pool can take it; answering 429", append(attrs, "why", why)...)
	p.provider.MarkLimited(w.Header())
	message := "switchboard: no account can take the request"
	if pool := pools.shown(ex.pool); pool != "" {
		message = "switchboard: no account in pool " + pool + " can take the request"
	}
	writeError(w, ex.status, "rate_limit_error", message+"; "+why)
}

// Accounts the config added since the router started come last, as it doesn't
// route them until it restarts.
func (p *proxy) whyClosed(pools *poolTable, pool string) string {
	if pools.closed != "" {
		return pools.closed
	}
	members := pools.members(pool)
	if len(members) == 0 {
		return "the pool has no accounts"
	}
	whys := make([]string, 0, len(members))
	for _, a := range p.accounts {
		if pools.holds(pool, a.ID) {
			whys = append(whys, "account "+a.ID+": "+cmp.Or(a.problem(), p.state.readRefusedSaid(a.ID), "the upstream refused it lately"))
		}
	}
	for _, id := range members {
		if !p.accounts.includes(id) {
			whys = append(whys, "account "+id+": taken up when the router restarts")
		}
	}
	return strings.Join(whys, "; ")
}

func (p *proxy) next(ctx context.Context, req Request) (account, Choice, bool) {
	choice := p.rechosen(ctx, req, p.chooser.Choose(ctx, req))
	a, ok := p.accounts.byID(choice.Account)
	if _, tried := req.attempt(a.ID); choice.NoRoom || !ok || !a.hasToken() || tried {
		return account{}, choice, false
	}
	return a, choice, true
}

func (p *proxy) moved(ex *exchange, from string) {
	if from != "" {
		ex.from = cmp.Or(ex.from, from)
		p.tellMoved(ex, from, ex.account.ID, ex.reason)
	}
}

func (p *proxy) tellMoved(ex *exchange, from, to, reason string) {
	e := ex.event(StreamMoved)
	e.Account, e.From, e.To, e.Reason = to, from, to, reason
	p.stream.publish(e)
}

// A routed request asks only for encodings the router can count an answer in.
func (p *proxy) forward(w http.ResponseWriter, r *http.Request, ex *exchange) {
	transport := p.transport
	rewrite := p.rewrite
	if ex.routed() {
		transport = &replay{p: p, ex: ex}
		rewrite = func(pr *httputil.ProxyRequest) {
			p.rewrite(pr)
			countable(pr.Out.Header)
		}
	}
	rp := &httputil.ReverseProxy{
		Rewrite:       rewrite,
		Transport:     transport,
		FlushInterval: -1,
		ErrorLog:      p.errorLog,
		ModifyResponse: func(resp *http.Response) error {
			ex.status = resp.StatusCode
			if ex.routed() {
				p.answered(ex)
				p.count(ex, resp)
				p.tellSoonest(ex, resp)
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) { p.fail(w, r, ex, err) },
	}
	rp.ServeHTTP(w, r)
}

func (p *proxy) rewrite(pr *httputil.ProxyRequest) {
	// Rewrite drops query parameters it can't parse, but the upstream must get
	// the query as the client sent it.
	pr.Out.URL.RawQuery = pr.In.URL.RawQuery
	pr.SetURL(p.upstream)
	stripOwn(pr.Out.Header)
}

func stripOwn(h http.Header) {
	for name := range h {
		if len(name) >= len(ownPrefix) && strings.EqualFold(name[:len(ownPrefix)], ownPrefix) {
			delete(h, name)
		}
	}
}

// If none it can read is offered, it asks for identity. A request that offers
// none stays so, and the transport adds none.
func countable(h http.Header) {
	offered := h.Values("Accept-Encoding")
	if len(offered) == 0 {
		return
	}
	var kept []string
	for _, value := range offered {
		for coding := range strings.SplitSeq(value, ",") {
			name, _, _ := strings.Cut(coding, ";")
			switch strings.ToLower(strings.TrimSpace(name)) {
			case "gzip", "x-gzip", "deflate", "identity":
				kept = append(kept, strings.TrimSpace(coding))
			}
		}
	}
	h.Set("Accept-Encoding", cmp.Or(strings.Join(kept, ", "), "identity"))
}

func (p *proxy) answered(ex *exchange) {
	if ex.succeeded() {
		p.chooser.Answered(ex.req, ex.account.ID, ex.reason)
	}
}

// It changes a copy of the header, as the counting reads the original
// alongside.
func (p *proxy) tellSoonest(ex *exchange, resp *http.Response) {
	if ex.soonest == nil {
		return
	}
	account, own := ex.answering().account, p.provider.Classify(resp.StatusCode, resp.Header).LimitedUntil
	if own.IsZero() || !ex.soonest.replaces(account, own) {
		return
	}
	logger.Info("telling of the soonest reset in the pool", "id", ex.id, "account", account, "reset", own, "soonest", ex.soonest.Until)
	resp.Header = resp.Header.Clone()
	p.provider.RestateLimit(resp.Header, ex.soonest.Limit, p.now())
}

// Claude Code takes a 401 or 403 as its own login failing, and drops the login
// on a 403. The token refused may be another account's, so neither is passed
// on.
type refusedError struct {
	status int
	// Cut short, with anything like a token hidden. "" if the upstream gave
	// none.
	reason string
}

func (e refusedError) Error() string {
	return fmt.Sprintf("upstream answered HTTP %d", e.status)
}

func (e refusedError) message(account string) string {
	message := fmt.Sprintf("switchboard: the upstream refused account %s (HTTP %d)", account, e.status)
	if e.reason != "" {
		message += ": " + e.reason
	}
	return message
}

// The account the request was to go out on again can't be sent on any longer,
// and no other takes it.
var errUnsendable = errors.New("no account can take the request")

func (p *proxy) fail(w http.ResponseWriter, r *http.Request, ex *exchange, err error) {
	if r.Context().Err() != nil {
		return
	}
	if errors.Is(err, errUnsendable) {
		p.unsendable(w, ex, ex.account)
		return
	}
	ex.status, ex.failed = http.StatusBadGateway, true
	if refused, ok := errors.AsType[refusedError](err); ok {
		// The API's clients retry a 5xx unless told not to, and the token would
		// be refused again.
		w.Header().Set("X-Should-Retry", "false")
		writeError(w, ex.status, "api_error", refused.message(ex.account.ID))
		return
	}
	logger.Error("upstream request failed", append(ex.identity(r), "error", err)...)
	writeError(w, ex.status, "api_error", "switchboard: the request to the upstream failed: "+err.Error())
}

func (ex *exchange) identity(r *http.Request) []any {
	if ex.routed() {
		return []any{"id", ex.id, "account", ex.account.ID}
	}
	return []any{"method", r.Method, "path", r.URL.Path}
}

// Counting can wait, and the router can cut the request off meanwhile as it
// stops, so how long it took and whether its answer broke off are read first. A
// new session is forgotten before the ledger's line is made, so the line says
// what stands.
func (p *proxy) done(r *http.Request, ex *exchange) {
	took, broken := time.Since(ex.started), ex.brokenOff(r.Context())
	p.ended(ex, broken)
	p.weigh(ex)
	f := finishing(r, took, broken)
	p.logRouted(ex, f)
	if forgottenOnceDone(ex.newSession, ex.status) {
		p.forget(ex)
	}
	p.ledger.note(p.line(ex, r.Header, f))
	if ex.status != 0 {
		p.health.record(ex.arrived, ex.failed || f.broken)
	}
}

// A read also fails if the client goes or the router cuts the request off, so
// ctx, the request's, must still stand.
func (ex *exchange) brokenOff(ctx context.Context) bool {
	return ex.tap != nil && ex.tap.broke && ctx.Err() == nil
}

func forgottenOnceDone(newSession bool, status int) bool {
	return newSession && !succeeded(status)
}

// An answer with no closing usage, such as an error, adds nothing.
func (p *proxy) weigh(ex *exchange) {
	if !ex.spends || ex.tap == nil || ex.tap.tokens == nil {
		return
	}
	now := p.now().UTC()
	p.state.answered(*ex.tap.tokens, p.chooser.OnAccount(ex.req, ex.answering().account, now), now)
}

// It returns the account the session is back on, "" if it has none or a later
// choice stands.
func (p *proxy) forget(ex *exchange) string {
	back, forgot := p.chooser.Forget(ex.req)
	if forgot {
		ex.from, ex.answered.from = "", ""
	}
	return back
}

type finish struct {
	took                     time.Duration
	cutOff, canceled, broken bool
}

// The context's cause tells the router stopping from the client going.
func finishing(r *http.Request, took time.Duration, broken bool) finish {
	f := finish{took: took, broken: broken}
	if !broken && r.Context().Err() != nil {
		f.cutOff = errors.Is(context.Cause(r.Context()), errCutOff)
		f.canceled = !f.cutOff
	}
	return f
}

func (f finish) attrs() []any {
	switch {
	case f.cutOff:
		return []any{"cut_off", true}
	case f.canceled:
		return []any{"canceled", true}
	case f.broken:
		return []any{"broken", true}
	}
	return nil
}

// A request that never went upstream isn't told of.
func (p *proxy) ended(ex *exchange, broken bool) {
	if ex.attempts == 0 {
		return
	}
	done := ex.event(StreamDone)
	done.Status, done.Broken = ex.status, broken
	if ex.tap != nil {
		ex.tap.end(done)
		return
	}
	p.stream.publish(done)
}

func (ex *exchange) event(kind string) StreamEvent {
	return StreamEvent{
		Kind:    kind,
		Request: ex.id,
		Attempt: ex.attempts,
		Session: bounded(ex.req.Session),
		Dir:     ex.req.Dir,
		Project: ex.req.Project,
		Model:   bounded(ex.req.Model),
		Pool:    ex.pool,
		Account: ex.answering().account,
		Prompt:  ex.hints.Prompt,
		Class:   ex.hints.Class,
		AgentID: ex.hints.AgentID,
		Check:   ex.req.Check,
		Count:   !ex.spends,
	}
}

// Uncut, unlike event's.
func (ex *exchange) of() key {
	return key{session: ex.req.Session, pool: ex.pool, model: ex.req.Model}
}

// In bytes. A request can send an id or model as long as its header or body.
const boundedMost = 200

func bounded(s string) string {
	return prose.TruncateBytes(s, boundedMost)
}

func (p *proxy) logRouted(ex *exchange, f finish) {
	attrs := []any{
		"id", ex.id,
		"session", status.ShortID(ex.req.Session),
		"model", ex.req.Model,
		"account", ex.account.ID,
	}
	attrs = append(attrs, poolSaid(ex.pool)...)
	attrs = append(attrs, "reason", ex.reason, "status", ex.status)
	if ex.attempts > 1 {
		attrs = append(attrs, "attempts", ex.attempts)
	}
	attrs = append(attrs, "duration", f.took.Round(time.Millisecond))
	logger.Info("routed", append(attrs, f.attrs()...)...)
}

// A client that closed its side of the connection can still read the answer.
func (p *proxy) unread(w http.ResponseWriter, r *http.Request, ex *exchange, err error) {
	f := finishing(r, time.Since(ex.started), false)
	logger.Warn("request refused: body unread", append([]any{"id", ex.id, "method", r.Method, "path", r.URL.Path, "error", err}, f.attrs()...)...)
	ex.req.Session, ex.req.Dir, ex.req.Project, ex.req.Name, ex.req.Pool = p.provider.Session(r.Header), dirOf(r.Header), projectOf(r.Header), nameOf(r.Header), namedPool(r.Header)
	ex.pool = p.pools.current().of(ex.req.Pool)
	ex.status = http.StatusBadRequest
	kind, message := "invalid_request_error", "switchboard: couldn't read the request body"
	if _, tooLarge := errors.AsType[*http.MaxBytesError](err); tooLarge {
		ex.status, kind, message = http.StatusRequestEntityTooLarge, "request_too_large",
			fmt.Sprintf("switchboard: the request body is over its limit of %d MiB", maxBody>>20)
	}
	writeError(w, ex.status, kind, message)
	p.ledger.note(p.line(ex, r.Header, f))
}

// The API's shape, so Claude Code shows the message.
type apiError struct {
	Type  string `json:"type"`
	Error struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
}

func writeError(w http.ResponseWriter, status int, kind, message string) {
	body := apiError{Type: "error"}
	body.Error.Type, body.Error.Message = kind, message
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// A body that can be read again lets the request go out more than once, and
// lets the transport resend one the upstream never began on, as when an HTTP/2
// connection closes under it.
func withBody(r *http.Request, body []byte) *http.Request {
	r = r.WithContext(r.Context())
	r.Body = io.NopCloser(bytes.NewReader(body))
	r.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(body)), nil }
	return r
}

// Random at the start, so ids differ from those of the last run.
var lastID atomic.Uint32

func init() {
	lastID.Store(rand.Uint32())
}

func newID() string {
	return fmt.Sprintf("%08x", lastID.Add(1))
}
