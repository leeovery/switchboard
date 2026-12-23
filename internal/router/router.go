// Package router is the proxy Claude Code sends its requests to. It sends
// each on to the upstream, on the account chosen for it, keeping a session on
// one account while it can; reads every account's usage off the responses,
// and probes where there's no traffic to read; and reports what it knows, and
// takes pins, over a control socket.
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

// Provider is what the router knows of the API it fronts. internal/claude's
// Provider is Claude's.
type Provider interface {
	// Routable reports whether a request to path may go out on another
	// account's token than the one it carries.
	Routable(path string) bool
	// Spends reports whether a request to path spends its account's quota:
	// the success of one that doesn't says nothing of the account's limits.
	Spends(path string) bool
	// Session returns the id of the session a request belongs to, or "" when
	// it doesn't say.
	Session(h http.Header) string
	// Hints returns what a request's header says of it beside its session,
	// as the request ledger keeps it: the prompt it serves, its class and the
	// agent that sent it, among others, each left out where it carries none.
	Hints(h http.Header) ledger.Hints
	// Betas returns the features a request's header asks the API for beyond
	// its version, some of which change what a request costs.
	Betas(h http.Header) []string
	// Asks reads a request's body for the model it asks for, or "" when it
	// doesn't say; whether it's the client's quota check: a request that
	// asks nothing of the model, but spends a token to see the account has
	// quota; and its shape, as the request ledger keeps it, the zero Shape
	// where the body doesn't read as a request.
	Asks(body []byte) (model string, check bool, shape ledger.Shape)
	// Family returns the family a model belongs to. A window reported on a
	// response to one of a family's models counts all of theirs.
	Family(model string) string
	// ThinkingBound reports whether the thinking a model produces is bound to
	// the account that produced it, so a session on the model moved to
	// another account carries on without its earlier reasoning.
	ThinkingBound(model string) bool
	// ThinkingKnown reports whether ThinkingBound knows the model, rather
	// than takes it as bound for want of knowing.
	ThinkingKnown(model string) bool
	// Usage reads the usage a response's headers report: the account's
	// windows, and its extra usage.
	Usage(h http.Header) quota.Usage
	// Classify says what a response, by its status and headers, says of the
	// account the request went out on: whether its limit is reached, it's
	// throttled or its token refused, or the response is the client's as it
	// came.
	Classify(status int, h http.Header) quota.Outcome
	// MarkLimited sets h, the headers of an answer refusing a request over its
	// account's limit, to say so, but not till when: the client shows the
	// answer's message.
	MarkLimited(h http.Header)
	// RestateLimit rewrites h, the headers of an answer refusing a request, to
	// give the limit l, as of now, in place of any they give, each part the
	// client reads of a limit agreeing with the others: the client shows the
	// limit, and till when it holds, in place of the answer's message.
	RestateLimit(h http.Header, l quota.Limit, now time.Time)
	// ErrorMessage returns the message of the error a response's body holds,
	// with token and anything else shaped like one hidden, or "" when it
	// holds none.
	ErrorMessage(body io.Reader, token string) string
	// RefusedReadIn returns why the API refused a probe's read, by the text
	// of the probe's failure alone, as a router from before judged it, which
	// kept nothing else in the state file: none where the text says it
	// wasn't refused.
	RefusedReadIn(text string) quota.ReadRefusal
	// Count reads an answer, by its header, and its body, decoded, as far as
	// it needs, by its content type, calling chars with how many characters
	// of text, thinking and tools' input it has streamed so far as each part
	// of them comes. It returns the tokens the answer's closing usage gives,
	// nil when none came, as for an answer cut short, and what the request
	// ledger keeps of the answer.
	Count(h http.Header, body io.Reader, chars func(int)) (*quota.Tokens, ledger.Reply)
}

// Prober reads an account's usage by spending requests on its token, and
// says which models reported each window. It sends them over transport: the
// router's own, which its requests go upstream on, with their pings, and
// which a wake renews for both, as a sleep can leave its connections dead.
// Where the API refuses the read, its failure says why, as quota.RefusalOf
// reads it.
type Prober interface {
	Probe(ctx context.Context, token string, transport http.RoundTripper) (quota.Probe, error)
}

// Config is what a router is built from.
type Config struct {
	// Accounts are the configured accounts, in the order they're shown.
	Accounts config.Accounts
	// Pools are the pools the accounts are in, as the config the router
	// started from has them: none in a config from before pools. Each request
	// is routed within its pool, as the accounts' pools say, which the router
	// takes up afresh, with the pools, once the config file makes others,
	// without waiting for the restart.
	Pools config.Pools
	// Token reads an account's token, by the account's id, from its file: as
	// the router starts, again every so often while Run runs, and whenever
	// the upstream refuses the token it has, which may have been replaced
	// since.
	Token func(id string) (tokens.Token, error)
	// Taken reads when switchboard took an account's token, by the account's
	// id, as the record beside its token file says, failing where that isn't
	// known, with tokens.ErrUnrecorded where there's no record: whenever the
	// router reads a token, it reads its record too. Nil knows of none.
	Taken TakenFunc
	// Formerly gives the id of the account that had the id given before
	// switchboard made ids, reporting false where none did: a session started
	// before then pins its account by that id for as long as it runs, which
	// the router takes for the account's id now. Nil knows of none.
	Formerly func(id string) (string, bool)
	// Unhealed is why the config couldn't be healed as the router started,
	// its accounts' ids or its pools, as serve heals it before it reads it:
	// nil where it was, or needn't be. The router tells of it; where the move
	// to pools is done and the config it starts on names none, it tries
	// again, as it tells of and tries a heal of its own, and else no heal
	// follows till one is needed.
	Unhealed error
	// Upstream is the API's base URL, such as https://api.anthropic.com.
	Upstream string
	Provider Provider
	// Prober reads the usage of accounts the router has had no traffic for,
	// and primes them.
	Prober Prober
	// Policy is the provider's say in which account is best, and which
	// window a request starts.
	Policy score.Policy
	// Prime says when priming starts the accounts' windows: while Run runs,
	// the router primes them on its schedule, and its status gives it.
	Prime config.Prime
	// Now reads the clock as time.Now does: the wall clock, which the router
	// goes by, and the monotonic, which it tells the Mac's sleeps by; in the
	// local time zone, which the days left of a token's year are counted in.
	Now func() time.Time
	// Version is switchboard's, which the control API reports.
	Version string
	// Events hears each of the router's events as it happens, on the
	// goroutine it happens on: see Event. It mustn't block, nor call the
	// router, but can hand an event on to be dealt with elsewhere. Nil hears
	// nothing.
	Events func(Event)
	// Notifier posts the desktop notifications Notifications asks for, and
	// those of the tokens' years, which it has no say in, while Run runs,
	// readied as Run starts, until it stops. Nil posts none.
	Notifier      Notifier
	Notifications config.Notifications
	// History says how long the readings history is kept: a zero Keep keeps
	// it for config.DefaultHistoryKeep.
	History config.History
	// Ledger says how long the request ledger's lines are kept: a zero Keep
	// keeps them for config.DefaultLedgerKeep.
	Ledger config.Ledger
	// Digester folds the sessions of each of the ledger's finished days into
	// their states at its end, which the ledger keeps in the day's digest, as
	// ledger.Digesting says. Nil digests none.
	Digester ledger.Digester
	// Export names the folder the router exports the history into while Run
	// runs, as it starts and hourly after, as export <dir> would: none where
	// it names no folder. Another the config file comes to name is taken up
	// from the next export, without waiting for the restart.
	Export config.Export
	// HomeDir returns the home directory, which Export's folder can start
	// in, as ~/. Nil knows of none.
	HomeDir func() (string, error)
	// Listen is the proxy's address, and StateDir the directory its control
	// socket and state file go in, which only Run uses, and its accounts
	// record, which each probe's organization is held to, and recorded in
	// where the account's isn't known.
	Listen   string
	StateDir string
	// ConfigFile is the config file the router was started from, as Watch
	// found it before the config was read from it: once it makes another
	// valid config while Run runs, the router restarts to take it up. The
	// zero Watched is none.
	ConfigFile Watched
	// Binary is the switchboard binary the router was started as, by the
	// path it was run by, as Watch found it before the config was read: its
	// own copy, where From names the binary it upgrades from, else the binary
	// it upgrades from itself, such as the Homebrew link. A supervised router
	// restarts into it, by that path. The zero Watched is none.
	Binary Watched
	// From is the binary the router upgrades from, where Binary is a copy of
	// its own, as WatchFrom found it before the config was read: the one
	// service install was run by, such as the Homebrew link. Once that leads
	// to another file than the one the copy was made from while Run runs, as
	// after an upgrade, or from the start, the router restarts, copying the
	// new version over its copy as it does. The zero Watched is none: Binary
	// is the binary the router upgrades from, watched as From would be.
	From Watched
	// Zone is the file the system's time zone is read from, /etc/localtime,
	// as Watch found it as the router started: a program reads the time zone
	// once, as it starts, so once that leads to another file, as when the Mac
	// is taken to another time zone, the router restarts, for the priming
	// schedule to keep to the clock's times of day. The zero Watched is none.
	Zone Watched
	// Supervised is set when the router is started again whenever it exits,
	// as launchd starts the service's: it restarts by replacing itself, as
	// Exec says, or else by stopping as it does when ctx ends. A router that
	// isn't logs, once, that a restart is due.
	Supervised bool
	// Exec replaces this process with the program at path, run as argv with
	// env, as launch.Exec does: a supervised router restarts by replacing
	// itself with its binary, by Binary's path, its own copy where it runs
	// one, an upgrade copied over it first, run as Args with Environ,
	// handing its listeners over to the router it becomes, as Handed names
	// them there. It returns only when it fails, and the router then stops,
	// as it does with none, for launchd to start it again.
	Exec func(path string, argv, env []string) error
	// Check runs a program until it exits, returning what it wrote to its
	// standard output, as handover.Run does. A supervised router uses it to
	// ask the binary it restarts into, by Binary's path, or, for an upgrade
	// copied in, by the path of the new version staged beside its copy, run
	// as Args with Environ, whether it could start, as handover.Ask asks,
	// before restarting into it, and holds the restart while it refuses. Nil
	// asks nothing, as of a binary that can't answer.
	Check handover.Runner
	// Args and Environ are the command line and the environment the router
	// was started with, as os.Args and os.Environ give them.
	Args    []string
	Environ []string
	// Handed names the listeners handed over by the router this one
	// replaced, as handover.Variable's value: the router takes them up where
	// they're at the addresses it listens on, in place of listening afresh.
	// "" is none.
	Handed string
	// ExecRetry is how long the router waits to exec its binary again while
	// it isn't there, as for a moment while an upgrade moves its link on.
	// Zero means half a second.
	ExecRetry time.Duration
	// WatchEvery is how often, while Run runs, the router reads the token
	// files again, and looks at the config file, the binary and the time
	// zone's file. Zero means every 3 seconds.
	WatchEvery time.Duration
	// DrainFor is how long requests in flight get to finish once Run's
	// router is stopping, before it cuts them off. Zero means 30 seconds.
	DrainFor time.Duration
	// NotifyFor is how long, from Run's router stopping, what it's still
	// posting, the moves still queued and the limits still gathering get to
	// post, before what's still going is ended. Zero means 3 seconds.
	NotifyFor time.Duration
	// Move moves the accounts and their history onto the ids switchboard
	// makes, where that's owed: as Run starts, it settles the files it takes
	// up before it takes them up, and once it has its history open, runs the
	// rest beside it, again a minute after it fails, until it's done, and its
	// status says it's moving the history meanwhile. Nil moves nothing.
	Move Mover
	// PoolMove moves the history to pools, where that's owed, once Move's
	// move is done: beside the router, again a minute after it fails, or
	// while it waits for the router to take up the first pool, until it's
	// done, its status saying it's moving the history meanwhile. Nil moves
	// nothing.
	PoolMove PoolMover
}

// Router is switchboard's router: the proxy, the scheduler that chooses the
// account each request goes out on, the live state of every account's usage,
// the primes and the rounds that read the accounts with no traffic to read
// them by, the router's own health, what has happened lately, the request stream of
// what befalls each request as it happens, the request ledger of each once
// it's done, the exports of its history into the folder the config names,
// the control API that reports on it all, the desktop
// notifications of what befalls the accounts, and its upkeep, which keeps it
// in step with what it was started from.
type Router struct {
	cfg      Config
	upstream *url.URL
	accounts accounts
	state    *state
	sessions *sessions
	// pinning is held across each change of a pool's pin and its telling
	// the state, so no other change comes between them, and the state's copy
	// is the pins the sessions hold.
	pinning sync.Mutex
	// scheduler is the proxy's chooser, which also says where it would send
	// each session's next request, as the sessions are listed.
	scheduler *scheduler
	// recent keeps the router's newest events, and emit tells each of them
	// to whatever hears them.
	recent *recent
	emit   func(Event)
	// stream tells its readers of what befalls each routed request as it
	// happens.
	stream *stream
	// file keeps what should outlast the router, once Run has loaded it.
	file *stateFile
	// history keeps each account's readings as they change, ledger each
	// routed request's line, and eventFiles each version of the events
	// recent keeps, once Run has opened them.
	history    *history
	ledger     *requestLedger
	eventFiles *events.Writer
	probes     *probes
	health     *health
	proxy      *proxy
	// primer is nil when priming is off.
	primer *primer
	// rounds probe the accounts nothing has read lately.
	rounds *rounds
	// inFlight counts the proxy's requests in flight.
	inFlight *inFlight
	upkeep   *upkeep
	// imports take in the history import stages, one import at a time.
	imports *imports
	// exports export the history into the folder the config names.
	exports *exports
	// moving moves the accounts and their history onto the ids switchboard
	// makes, then the history to pools, where each is owed.
	moving *moving
	// notifications is nil when the router posts none.
	notifications *notifications
	started       time.Time
	// proxyAddr is the address the proxy listens on, once Run has it
	// listening.
	proxyAddr string
}

// New builds a router for the accounts configured. An account without a
// usable token is listed, but nothing goes out on it until its token file
// holds one, even when that's every account.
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
	r.upkeep = newUpkeep(cfg, accounts, state, changes, primer, inFlight, awake, r.exports, newAccountsRecord(cfg, accounts, moving.idsOwed), emit)
	return r, nil
}

// noHome is the home directory of a router given none: never found.
func noHome() (string, error) {
	return "", errors.New("the router was given no home directory")
}

// tendHistory has the history's writers, the readings history's, the
// router's events' and the request ledger's, each compress and prune its
// files at once where that's due, as on its first round of a day, and
// returns once they have, failing once ctx has ended or a writer has
// stopped. The history must be open.
func (r *Router) tendHistory(ctx context.Context) error {
	for _, tend := range []func(context.Context) error{r.history.tendNow, r.eventFiles.TendNow, r.ledger.tendNow} {
		if err := tend(ctx); err != nil {
			return err
		}
	}
	return nil
}

// restartComing reports whether the router is to restart itself, as
// upkeep's restartComing says.
func (r *Router) restartComing() bool {
	return r.upkeep.restartComing()
}

// wallClock reads now without its monotonic reading, which stops while a Mac
// sleeps: kept, it would have the router take a night asleep for no time at
// all, and a session's cache for warm long after it went cold.
func wallClock(now func() time.Time) func() time.Time {
	return func() time.Time { return now().Round(0) }
}

// Proxy is the handler Claude Code's requests come to.
func (r *Router) Proxy() http.Handler {
	return r.inFlight.count(r.proxy)
}

// Status reports the usage of every account of a pool as the router knows
// it, with how many of the pool's sessions each has, and all have, the best
// account to use next, the priming schedule, with when it next primes each
// account, the pool's pin, the router's own health, a restart it has due,
// what has happened lately, and, worked out of all that once it's set, as
// WorkedOut says, each window's even pace and allowance, the pool's room and
// what's coming up: of the pool GET /status answers for asking for none,
// else, where every pool is fenced, of the first, where a request naming none
// is routed.
func (r *Router) Status() status.Document {
	t := r.state.pools.current()
	pool, err := t.asked("")
	if err != nil {
		pool = t.of("")
	}
	return r.statusOf(r.state.poolReadOf(t, pool))
}

// statusOf is the status document of the pool rd reads, as Status gives it.
func (r *Router) statusOf(rd poolRead) status.Document {
	return r.assembled(rd).WorkedOut(r.cfg.Policy)
}

// accountStatus reports the status of the account with the given id as Status
// gives it, its windows' even pace and allowance among it, without working
// out the pool or what's coming up, which it doesn't need: a session's
// account is asked for every few seconds, as a statusline shows it.
func (r *Router) accountStatus(id string) status.Account {
	a, _ := r.assembled(r.state.everyAccount()).AccountWorkedOut(id, r.cfg.Policy)
	return a
}

// assembled is the document of the pool rd reads, as Status gives it, but
// for what's worked out of it. The router's health, its restart, its moves,
// its export, its priming and the events that name no pool are every pool's.
func (r *Router) assembled(rd poolRead) status.Document {
	now := r.cfg.Now()
	pin := rd.pin(r.sessions.pinsNow(), r.accounts)
	doc := r.state.documentOf(rd, pin.Accounts)
	doc.PoolID, doc.PoolLabel = rd.named()
	doc.Pin = pin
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
