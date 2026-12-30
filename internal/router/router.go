// Package router is the proxy Claude Code sends its requests to. It sends each
// on to the API on the account chosen for it, keeps track of every account's
// usage, and reports it and takes pins over a control socket.
package router

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/events"
	"github.com/leeovery/switchboard/internal/handover"
	"github.com/leeovery/switchboard/internal/identity"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/logs"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/redact"
	"github.com/leeovery/switchboard/internal/score"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/tokens"
)

var logger = logs.For("router")

// Provider is what the router knows of the API it fronts. internal/claude has
// Claude's.
type Provider interface {
	// Routable is whether a request to path may go out on another account's
	// token than its own.
	Routable(path string) bool
	// Spends is whether a request to path spends quota. If it doesn't, its
	// success says nothing of the account's limits.
	Spends(path string) bool
	// Session returns "" if the request doesn't say.
	Session(h http.Header) string
	Hints(h http.Header) ledger.Hints
	// Betas are the features a request asks for beyond the API's version, some
	// of which change what it costs.
	Betas(h http.Header) []string
	// Asks returns "" for model if the body doesn't say. check is the client's
	// quota check, which spends a token only to see that there's quota.
	Asks(body []byte) (model string, check bool, shape ledger.Shape)
	// Family's models share their windows: one reported for one of them counts
	// them all.
	Family(model string) string
	// ThinkingBound is whether a session on model loses its earlier reasoning
	// if it moves to another account.
	ThinkingBound(model string) bool
	// ThinkingKnown is false if ThinkingBound says true only for want of
	// knowing the model.
	ThinkingKnown(model string) bool
	Usage(h http.Header) quota.Usage
	Classify(status int, h http.Header) quota.Outcome
	// MarkLimited says a limit is reached, but not till when, so the client
	// shows the answer's own message.
	MarkLimited(h http.Header)
	// RestateLimit makes every part the client reads of a limit agree. The
	// client then shows the limit, and till when, in place of the answer's
	// message.
	RestateLimit(h http.Header, l quota.Limit, now time.Time)
	// ErrorMessage hides token and anything shaped like one. It returns "" if
	// the body holds no error.
	ErrorMessage(body io.Reader, token string) string
	// RefusedReadIn judges a probe's failure by its text, which is all that an
	// older router's state file kept.
	RefusedReadIn(text string) quota.ReadRefusal
	// Count calls chars with how many characters have streamed so far. It
	// returns nil tokens if the answer was cut short before its closing usage.
	Count(h http.Header, body io.Reader, chars func(int)) (*quota.Tokens, ledger.Reply)
}

// Prober reads an account's usage by spending requests on its token. It must
// use transport, the router's own, which is renewed after a sleep that may have
// left its connections dead. quota.RefusalOf must be able to read why the API
// refused.
type Prober interface {
	Probe(ctx context.Context, token string, transport http.RoundTripper) (quota.Probe, error)
}

type Config struct {
	Accounts config.Accounts
	// None in a config from before pools. A change to them is taken up without
	// a restart.
	Pools config.Pools
	// Called as the router starts, every so often after, and whenever the
	// upstream refuses the token.
	Token func(id string) (tokens.Token, error)
	// nil knows of none.
	Taken TakenFunc
	// It gives the account that had an id before switchboard made ids: a
	// session started then pins its account by that id as long as it runs. nil
	// knows of none.
	Formerly func(id string) (string, bool)
	// Why the config couldn't be healed before it was read, nil if it was or
	// needn't be. The router logs it, and tries again if it's still needed.
	Unhealed error
	// Such as https://api.anthropic.com.
	Upstream string
	Provider Provider
	Prober   Prober
	Policy   score.Policy
	Prime    config.Prime
	// It must give the monotonic clock too, which tells the Mac's sleeps, and
	// local time, which a token's days left are counted in.
	Now     func() time.Time
	Version string
	// Called on the goroutine the event happens on, so it mustn't block, nor
	// call the router. nil hears nothing.
	Events func(Event)
	// nil posts nothing. The ends of tokens' years are posted whatever
	// Notifications says.
	Notifier      Notifier
	Notifications config.Notifications
	// A zero Keep, here and in Ledger, is the config's default.
	History config.History
	Ledger  config.Ledger
	// nil digests nothing.
	Digester ledger.Digester
	Export   config.Export
	// A change to it is taken up without a restart. The zero Pace tells no session.
	Pace config.Pace
	// nil knows of none.
	HomeDir  func() (string, error)
	Listen   string
	StateDir string
	// ConfigFile, Binary, From and Zone are each as Watch found them before the
	// config was read. The router restarts for another valid config, another time
	// zone, or a change to the binary it upgrades from: From, or Binary if From is
	// none. The zero Watched is none.
	ConfigFile Watched
	// What the router was started as and restarts into: its own copy if From is
	// set.
	Binary Watched
	// The binary upgrades arrive at, such as Homebrew's link, if Binary is the
	// router's own copy of it.
	From Watched
	// /etc/localtime. A program reads the time zone only as it starts.
	Zone Watched
	// Set if something starts the router again whenever it exits, as launchd
	// does. Only then does it restart itself.
	Supervised bool
	// It replaces this process, returning only if it fails. The router then
	// stops for launchd to start it again, as it does if this is nil.
	Exec func(path string, argv, env []string) error
	// It asks the binary the router would restart into whether it could start.
	// nil asks nothing.
	Check handover.Runner
	// As os.Args and os.Environ give them.
	Args    []string
	Environ []string
	// handover.Variable's value, naming the listeners the router before this
	// one handed over. "" is none.
	Handed string
	// How long to wait before trying the binary again while it isn't there.
	// Zero is half a second.
	ExecRetry time.Duration
	// Zero is 3 seconds.
	WatchEvery time.Duration
	// Zero is 30 seconds.
	DrainFor time.Duration
	// Zero is 3 seconds.
	NotifyFor time.Duration
	// nil moves nothing.
	Move Mover
	// It starts only once Move is done. nil moves nothing.
	PoolMove PoolMover
}

type Router struct {
	cfg      Config
	upstream *url.URL
	accounts accounts
	state    *state
	sessions *sessions
	// Held across each change of a pool's pin and telling the state of it, so
	// the state's copy is always the pins the sessions hold.
	pinning   sync.Mutex
	scheduler *scheduler
	recent    *recent
	emit      func(Event)
	stream    *stream
	file      *stateFile
	// eventFiles is nil until Run has opened all three.
	history    *history
	ledger     *requestLedger
	eventFiles *events.Writer
	probes     *probes
	health     *health
	proxy      *proxy
	// nil if priming is off.
	primer   *primer
	rounds   *rounds
	inFlight *inFlight
	upkeep   *upkeep
	imports  *imports
	exports  *exports
	moving   *moving
	pacing   *pacing
	// nil if the router posts none.
	notifications *notifications
	started       time.Time
	// "" until Run is listening.
	proxyAddr string
}

// New lists an account that has no usable token, but nothing goes out on it
// until its token file holds one.
func New(cfg Config) (*Router, error) {
	clock := cfg.Now
	cfg.Now = wallClock(cfg.Now)
	if cfg.Taken == nil {
		cfg.Taken = unrecorded
	}
	if cfg.HomeDir == nil {
		cfg.HomeDir = noHome
	}
	accounts := resolve(cfg.Accounts, cfg.Token, cfg.Taken)
	upstream, err := url.Parse(cfg.Upstream)
	if err != nil {
		return nil, fmt.Errorf("upstream: %w", redact.URLError(err))
	}
	changes := newChanges()
	pools := newMembership(recordIn(cfg.StateDir), movedIn(cfg.StateDir), func(id string) string { return accounts.idNow(cfg.Formerly, id) }, cfg.HomeDir)
	pools.follow(cfg.Accounts, cfg.Pools)
	state := newState(accounts, pools, cfg.Policy, cfg.Provider.Family, cfg.Now, changes.note, changes.routine)
	history := newHistory(cfg.History, cfg.Now)
	state.history = history.note
	sessions := newSessions(cfg.Now, changes.note, changes.routine)
	sessions.bound = cfg.Provider.ThinkingBound
	recent := newRecent(state, sessions, cfg.Now)
	listeners := []func(Event){cfg.Events, recent.hear}
	told := newYearsTold(changes.note)
	var notices *notifications
	if cfg.Notifier != nil {
		notices = newNotifications(cfg.Notifications, cfg.Notifier, state, told, cfg.Now)
		notices.postFor = cmp.Or(cfg.NotifyFor, finishWait)
		listeners = append(listeners, notices.hear)
	}
	emit := hearing(listeners...)
	transport := newPool()
	moving := newMoving(cfg.Move, cfg.PoolMove)
	organizations := organizations{record: identity.NewFile(cfg.StateDir), owed: moving.idsOwed}
	probes := newProbes(cfg.Prober, transport, state, organizations, changes.note, cfg.Now, emit)
	health := newHealth(cfg.Now, emit)
	health.closed = func() string { return pools.current().closed }
	recent.judge = health.look
	scheduler := &scheduler{
		accounts: accounts, state: state, sessions: sessions, probes: probes,
		due: state.due, dueAgain: state.dueAgain, now: cfg.Now, emit: emit,
	}
	primer := newPrimer(cfg.Prime, accounts, state, probes, cfg.Now)
	rounds := newRounds(accounts, state, probes, primer)
	inFlight := newInFlight()
	stream := newStream(cfg.Now)
	requests := newRequestLedger(cfg.Ledger, ledger.CapsOf(cfg.Accounts, cfg.Policy.Shared), cfg.Digester, cfg.Now)
	pacing := newPacing(state, sessions, requests, cfg.Policy, cfg.Now, emit)
	pacing.configure(cfg.Pace)
	history.pruning, history.held = requests.summariseBeforePrune, moving.holds
	moving.released = func() {
		requests.roundAgain()
		history.roundAgain()
	}
	awake := &wakes{now: clock, woke: func() {
		transport.renew()
		health.wake()
	}}
	r := &Router{
		cfg:       cfg,
		upstream:  upstream,
		accounts:  accounts,
		state:     state,
		sessions:  sessions,
		scheduler: scheduler,
		recent:    recent,
		emit:      emit,
		stream:    stream,
		file:      newStateFile(cfg.Now, changes, sessions, accounts, state, told, pools.heirs(cfg.Accounts, cfg.Pools), cfg.Provider.RefusedReadIn),
		history:   history,
		ledger:    requests,
		imports:   newImports(),
		moving:    moving,
		pacing:    pacing,
		probes:    probes,
		health:    health,
		proxy: &proxy{
			upstream:       upstream,
			transport:      transport,
			accounts:       accounts,
			readToken:      cfg.Token,
			tokenTaken:     cfg.Taken,
			formerly:       cfg.Formerly,
			tokensReplaced: changes.note,
			state:          state,
			pools:          pools,
			provider:       cfg.Provider,
			chooser:        scheduler,
			health:         health,
			emit:           emit,
			stream:         stream,
			ledger:         requests,
			pacing:         pacing,
			routing:        newInFlight(),
			now:            cfg.Now,
			errorLog:       logs.StdLogger("router", slog.LevelWarn),
		},
		primer:        primer,
		rounds:        rounds,
		inFlight:      inFlight,
		notifications: notices,
		started:       cfg.Now().UTC(),
	}
	pools.swapped = r.repool
	r.file.emit = emit
	r.exports = newExports(cfg, r.tendHistory, r.restartComing, r.moving.owed)
	r.upkeep = newUpkeep(cfg, accounts, state, changes, primer, inFlight, awake, r.exports, pacing, newAccountsRecord(cfg, accounts, moving.idsOwed), emit)
	return r, nil
}

func noHome() (string, error) {
	return "", errors.New("the router was given no home directory")
}

// The history must be open.
func (r *Router) tendHistory(ctx context.Context) error {
	for _, tend := range []func(context.Context) error{r.history.tendNow, r.eventFiles.TendNow, r.ledger.tendNow} {
		if err := tend(ctx); err != nil {
			return err
		}
	}
	return nil
}

func (r *Router) restartComing() bool {
	return r.upkeep.restartComing()
}

// The monotonic clock stops while a Mac sleeps. With it, a night asleep would
// count as no time at all, and a session's cache as warm long after it went
// cold.
func wallClock(now func() time.Time) func() time.Time {
	return func() time.Time { return now().Round(0) }
}

func (r *Router) Proxy() http.Handler {
	return r.inFlight.count(r.proxy)
}

// Status gives the pool the verbs act on, or the first if every pool is fenced.
func (r *Router) Status() status.Document {
	t := r.state.pools.current()
	pool, err := t.asked("")
	if err != nil {
		pool = t.of("")
	}
	return r.statusOf(r.state.poolReadOf(t, pool))
}

func (r *Router) statusOf(rd poolRead) status.Document {
	return r.assembled(rd).WorkedOut(r.cfg.Policy)
}

// A statusline asks for this every few seconds, so it doesn't work out the pool
// or what's coming up.
func (r *Router) accountStatus(id string) status.Account {
	a, _ := r.assembled(r.state.everyAccount()).AccountWorkedOut(id, r.cfg.Policy)
	return a
}

// All that a pool's forecasts are played from.
func playable(state *state, sessions *sessions, rd poolRead) status.Document {
	pin := rd.pin(sessions.pinsNow(), state.accounts)
	doc := state.documentOf(rd, pin.Accounts)
	doc.Pin = pin
	return doc
}

func (r *Router) assembled(rd poolRead) status.Document {
	now := r.cfg.Now()
	doc := playable(r.state, r.sessions, rd)
	doc.PoolID, doc.PoolLabel = rd.named()
	doc.Router = r.health.report()
	doc.Restart = r.upkeep.restartDue()
	doc.Moving = r.moving.report()
	doc.Export = r.exports.report()
	doc.Events, doc.EventsKept = rd.events(r.recent.keptWithIDs())
	if r.primer != nil {
		doc.Prime = r.primer.report(now, rd.routes)
	}
	var byAccount map[string]int
	byAccount, doc.Sessions = r.sessions.active(now, rd.routes)
	for i, a := range doc.Accounts {
		doc.Accounts[i].Sessions = byAccount[a.ID]
	}
	return doc
}
