// Package status builds the status document, every account's usage or why it
// couldn't be read, and judges how each account stands at a moment.
package status

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/logs"
	"github.com/leeovery/switchboard/internal/pace"
	"github.com/leeovery/switchboard/internal/prime"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/score"
	"github.com/leeovery/switchboard/internal/tokens"
)

const (
	SourceProbe  = "probe"
	SourceRouter = "router"
)

var logger = logs.For("status")

const (
	RouterNotRunning = "not running"
	// Something answers on the router's socket, but not as a router does.
	RouterUnhealthy = "unhealthy"
	// A router from before pools, still running until it restarts. Its document
	// and sessions are every account's, so are never read as one pool's.
	RouterBeforePools = "before pools"
)

// StartedBeforePools is the short form, for a phone's key line.
const (
	BeforePoolsSaid    = "the router doesn't route by pools yet, as it started before them: restart it with switchboard service restart"
	StartedBeforePools = "the router started before pools: restart it"
)

func BeforePools(reportsPools bool, pools func() config.Pools) bool {
	return !reportsPools && len(pools()) > 0
}

const (
	MoveRunning = "running"
	// The accounts' ids are made from their organizations, which the API names
	// from their tokens.
	MoveAwaitingAPI = "awaiting api"
	// The router restarts onto the new ids, or the first pool, its config
	// holds.
	MoveAwaitingRestart = "awaiting restart"
	MoveFailed          = "failed"
	// Only MovingAsked gives this and the two below: no router answered, it
	// didn't say in time, or it's too old to owe the move.
	MoveNoRouter    = "no router"
	MoveUntold      = "untold"
	MoveOlderRouter = "older router"
)

const (
	MovingIDs   = "ids"
	MovingPools = "pools"
)

// Zero if no move is owed.
type Moving struct {
	Stage string `json:"stage"`
	// "" is MovingIDs, from a router from before pools.
	Move string `json:"move,omitempty"`
	// By the id it had before the move. "" if it isn't known.
	Account string `json:"account,omitempty"`
	Why     string `json:"why,omitempty"`
}

func MovingAsked(move string, moving Moving, err error, notRunning bool) Moving {
	switch {
	case err != nil && notRunning:
		return Moving{Stage: MoveNoRouter, Move: move}
	case err != nil:
		return Moving{Stage: MoveUntold, Move: move}
	case moving == Moving{}:
		return Moving{Stage: MoveOlderRouter, Move: move}
	}
	return moving
}

// Document is printed by `status --json`: fields may be added, never renamed.
type Document struct {
	GeneratedAt time.Time `json:"generated_at"`
	Source      string    `json:"source"`
	// Why the router's document wasn't used. Zero if it was, or if probing was
	// asked for.
	Fallback Fallback `json:"fallback,omitzero"`
	// "" if the config has no pools.
	PoolID    string `json:"pool_id,omitempty"`
	PoolLabel string `json:"pool_label,omitempty"`
	// The account a new session goes to, "" if none has room. A probed document
	// works it out without the pin, which only the router knows.
	Best string `json:"best,omitempty"`
	// The account whose token Claude Code holds.
	Primary string `json:"primary,omitempty"`
	// Zero if priming is off.
	Prime Prime `json:"prime,omitzero"`
	// The fields from Pin to EventsKept are zero unless the router built the
	// document.
	Pin     Pin     `json:"pin,omitzero"`
	Router  Health  `json:"router,omitzero"`
	Restart Restart `json:"restart,omitzero"`
	Moving  Moving  `json:"moving,omitzero"`
	// Zero if the config names no folder.
	Export Export `json:"export,omitzero"`
	// In the last hour, each counted once however many accounts its models went
	// to.
	Sessions int `json:"sessions,omitzero"`
	// Newest first: the pool's, and those of no pool or account.
	Events []Event `json:"events,omitempty"`
	// Of every pool, so a reader can tell which events the router has dropped.
	// Zero if Events are all it keeps, or it's from before it said.
	EventsKept EventsKept `json:"events_kept,omitzero"`
	// Zero with one account, whose own windows say the same.
	Pool Pool `json:"pool,omitzero"`
	// After GeneratedAt, soonest first.
	ComingUp []Upcoming `json:"coming_up,omitempty"`
	// nil if the router has read no account, and in a probed document.
	Demand *Demand `json:"demand,omitempty"`
	// nil but in what a command prints, as working it out costs a dozen plays.
	Margin   *MarginSaid `json:"margin,omitempty"`
	Accounts []Account   `json:"accounts"`

	// Played once and shared by every moment of the document. nil if not played
	// yet, or there's nothing to play.
	weeks *weeksAhead
	// Given by the reader, for the document's moments to name: it holds its own
	// pool's accounts only.
	removed RemovedAccounts
	moved   MovedAccounts
}

func (d Document) WithRemoved(removed RemovedAccounts) Document {
	d.removed = removed
	return d
}

func (d Document) WithMoved(moved MovedAccounts) Document {
	d.moved = moved
	return d
}

func (d Document) WithMovedOf(pools config.Pools, configured config.Accounts) Document {
	return d.WithMoved(MovedOf(pools, configured, d.PoolID))
}

const (
	// Told once the session's first request is answered with success.
	EventStarted  = "started"
	EventPressure = "pressure"
	// A window reaching the account's reserve, so the router's own choices pass
	// the account over.
	EventCap     = "cap"
	EventLimit   = "limit"
	EventMoved   = "moved"
	EventRefused = "refused"
	// The API refused the account's read. Only a clean read lifts it, which
	// EventRoom then tells.
	EventHeld = "held"
	// The token is another subscription's, so nothing goes out on the account.
	EventForeign = "foreign"
	EventPrimed  = "primed"
	EventRoom    = "room"
	EventPin     = "pin"
	// Routing given back to the router: a pin cleared.
	EventAuto = "auto"
	// A restart falling due, or held because the binary refuses to start.
	EventRestart = "restart"
	EventHealth  = "health"
	// A long-running session told to ease off, or that there's room for more.
	EventPaced = "paced"
)

// EventsKept spans the ids of the events the router holds, of every pool. Zero
// if it holds none.
type EventsKept struct {
	Oldest int `json:"oldest"`
	Newest int `json:"newest"`
}

type Event struct {
	// Rises by one an event, from 1 as the router starts.
	ID   int       `json:"id"`
	At   time.Time `json:"at"`
	Kind string    `json:"kind"`
	// Of a pool's pin, the first of Accounts. Of a session's own pin or auto,
	// the one it names or named.
	Account string `json:"account,omitempty"`
	// The accounts a pool's pin names, in the config's order.
	Accounts []string `json:"accounts,omitempty"`
	// Only a session's start or move, a pin, an auto and a pace told name one. One
	// of those with none is from before pools, so is the first pool's.
	Pool    string `json:"pool,omitempty"`
	Session string `json:"session,omitempty"`
	Model   string `json:"model,omitempty"`
	// Each is "" if it wasn't known yet, or the router is from before it said.
	Dir     string `json:"dir,omitempty"`
	Project string `json:"project,omitempty"`
	// To is also where the sessions a limit, a cap, a refusal or a hold moved
	// went, if all went to one account.
	From string `json:"from,omitempty"`
	To   string `json:"to,omitempty"`
	// Of a hold, and of the room when it lifts, the cause in StaleCause.Said's
	// words.
	Reason string `json:"reason,omitempty"`
	// Of a restart, why the binary refuses to start. "" for one falling due.
	Held string `json:"held,omitempty"`
	// Of room again, those that had held the account back.
	Windows []string `json:"windows,omitempty"`
	// When each window that joined a limit or a cap after it began did, by key.
	// One left out was held from At.
	Joined map[string]time.Time `json:"joined,omitempty"`
	// When it lifts, resets, ends or runs out. Set on a hold only if it lifts
	// in the same run of the router.
	Until time.Time `json:"until,omitzero"`
	// When a limit lifts off each window it leaves before Until, by key. nil on
	// one from before events kept them.
	Resets map[string]time.Time `json:"resets,omitempty"`
	// When a recent rate is measured from, or when a hold told late began.
	Since time.Time `json:"since,omitzero"`
	// The sessions moved while it held, each once.
	Count int `json:"count,omitzero"`
	// Of a limit, its Limit.ID. Of a move, the event id of the limit that
	// counts it, 0 if none does.
	Limit int `json:"limit,omitzero"`
	// Of a move, the id of the event that counts it, 0 if none does.
	ForcedBy int `json:"forced_by,omitzero"`
	// Of a cap, the reserve as it was reached.
	Reserve float64 `json:"reserve,omitzero"`
	// Of a pace told, what the session used and what it was to come to, each a
	// share of the pool's largest account an hour.
	Advice pace.Advice `json:"advice,omitempty"`
	Used   float64     `json:"used,omitzero"`
	ComeTo float64     `json:"come_to,omitzero"`
	// Family is "" if every request was refused.
	Status int    `json:"status,omitzero"`
	Family string `json:"family,omitempty"`
	// Move is a pool's pin that moves running sessions too. Force cleared every
	// session's own pin in the pool.
	Move  bool `json:"move,omitzero"`
	Force bool `json:"force,omitzero"`
	// Such as "cli". "" if it wasn't said.
	By string `json:"by,omitempty"`
}

// Same compares every field, times as instants. A new field must be added here.
func (e Event) Same(o Event) bool {
	return e.ID == o.ID && e.At.Equal(o.At) && e.Kind == o.Kind && e.Account == o.Account && slices.Equal(e.Accounts, o.Accounts) && e.Pool == o.Pool &&
		e.Session == o.Session && e.Model == o.Model && e.Dir == o.Dir && e.Project == o.Project && e.From == o.From && e.To == o.To &&
		e.Reason == o.Reason && e.Held == o.Held && slices.Equal(e.Windows, o.Windows) && maps.EqualFunc(e.Joined, o.Joined, time.Time.Equal) && e.Until.Equal(o.Until) &&
		maps.EqualFunc(e.Resets, o.Resets, time.Time.Equal) &&
		e.Since.Equal(o.Since) && e.Count == o.Count && e.Limit == o.Limit && e.ForcedBy == o.ForcedBy && e.Reserve == o.Reserve &&
		e.Advice == o.Advice && e.Used == o.Used && e.ComeTo == o.ComeTo &&
		e.Status == o.Status && e.Family == o.Family && e.Move == o.Move && e.Force == o.Force && e.By == o.By
}

// A cap reads as a limit too, holding each window until Until.
func (e Event) AsLimit() Limit {
	return Limit{ID: e.Limit, Windows: e.Windows, Until: e.Until, Resets: e.Resets}
}

func (e Event) LiftsOff(key string) time.Time {
	return e.AsLimit().LiftsOff(key)
}

func (e Event) Back(shared func(key string) bool) time.Time {
	return e.AsLimit().Back(shared)
}

type Fallback struct {
	Router string `json:"router"`
	Reason string `json:"reason,omitempty"`
}

func (f Fallback) Refusal() error {
	if f.Router == RouterBeforePools {
		return ErrStartedBeforePools
	}
	return ErrNoRouter
}

// Health covers the last five minutes. Failures are the router's own, never the
// upstream's answers it passed on.
type Health struct {
	Healthy  bool   `json:"healthy"`
	Requests int    `json:"requests"`
	Failures int    `json:"failures"`
	Reason   string `json:"reason,omitempty"`
}

const (
	RestartForConfig  = "config changed"
	RestartForUpgrade = "upgraded"
	RestartForZone    = "time zone changed"
)

// The service's router restarts itself once no request is in flight, unless its
// binary refuses to start. One run by hand never does.
type Restart struct {
	Reason   string    `json:"reason"`
	Since    time.Time `json:"since"`
	InFlight int       `json:"in_flight"`
	// The folder of an export the restart waits for. "" if none holds it up.
	Exporting string `json:"exporting,omitempty"`
	ByHand    bool   `json:"by_hand,omitempty"`
	// Why the binary refuses to start, which holds the restart until the config
	// or the binary changes. "" if it isn't held.
	Held string `json:"held,omitempty"`
}

func (r Restart) Due() bool {
	return r.Reason != ""
}

type Export struct {
	Dir string `json:"dir"`
	// The last success since the router started, zero if none.
	At time.Time `json:"at,omitzero"`
	// When the export under way began, zero if none is. One can sit waiting on
	// macOS asking the user to allow it.
	Running time.Time `json:"running,omitzero"`
	// "" once an export succeeds.
	Error string `json:"error,omitempty"`
}

// Move also moves running sessions, each at its next request.
type Pin struct {
	Accounts []string  `json:"accounts"`
	Since    time.Time `json:"since"`
	Move     bool      `json:"move"`
}

// Account is how a switchboard from before pins named several accounts wrote
// one.
type pinRead struct {
	Accounts []string  `json:"accounts"`
	Account  string    `json:"account"`
	Since    time.Time `json:"since"`
	Move     bool      `json:"move"`
}

func (p *Pin) UnmarshalJSON(data []byte) error {
	var j pinRead
	if err := json.Unmarshal(data, &j); err != nil {
		return err
	}
	*p = Pin{Accounts: j.Accounts, Since: j.Since, Move: j.Move}
	if len(p.Accounts) == 0 && j.Account != "" {
		p.Accounts = []string{j.Account}
	}
	return nil
}

func (p Pin) IsZero() bool {
	return len(p.Accounts) == 0
}

func (p Pin) Has(id string) bool {
	return slices.Contains(p.Accounts, id)
}

type Account struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Primary bool   `json:"primary,omitempty"`
	// The share of every window the router leaves unused.
	Reserve float64 `json:"reserve,omitempty"`
	// "" if it isn't known.
	Plan string `json:"plan,omitempty"`
	// False too for a token that's another subscription's.
	TokenSet bool `json:"token_set"`
	// The token is another subscription's, so nothing goes out on the account.
	// Only the router finds this.
	TokenForeign bool `json:"token_foreign,omitempty"`
	// Zero if not known, as for a token switchboard didn't write.
	TokenTaken     time.Time `json:"token_taken,omitzero"`
	TokenGoodUntil time.Time `json:"token_good_until,omitzero"`
	// When Usage was read, zero if it never was.
	FetchedAt time.Time `json:"fetched_at,omitzero"`
	quota.Usage
	// The window a request starts, once its reset has passed with nothing read
	// since. It reads empty, and isn't running until a request starts it.
	Lapsed []string `json:"lapsed,omitempty"`
	// Windows at the reserve but short of their limit. Only a pin spends the
	// reserve.
	AtReserve []string `json:"at_reserve,omitempty"`
	Error     string   `json:"error,omitempty"`
	// Holds back every request until a read comes back clean. "" if it wasn't
	// refused, or the router is from before it said, when only Error tells.
	RefusedRead quota.ReadRefusal `json:"refused_read,omitempty"`
	// The fields from here down are zero unless the router built the document.
	// Limit and Refused are zero once they lift.
	Limit    Limit    `json:"limit,omitzero"`
	Refused  Refusal  `json:"refused,omitzero"`
	Pressure Pressure `json:"pressure,omitzero"`
	// Only the windows with a recent or a fast rate, in Usage's order.
	Rates []Rate `json:"rates,omitempty"`
	// The sessions sent to the account in the last hour.
	Sessions int `json:"sessions,omitzero"`
}

// Limit holds the requests its windows count, or every request if it names
// none, until Until, whatever the windows read. Resets gives the windows it
// lifts off sooner, by key. ID counts from 1 as the router starts.
type Limit struct {
	ID      int                  `json:"id,omitzero"`
	Windows []string             `json:"windows,omitempty"`
	Until   time.Time            `json:"until"`
	Resets  map[string]time.Time `json:"resets,omitempty"`
}

func (l Limit) holds(now time.Time) bool {
	return l.Until.After(now)
}

// Lifts returns when the limit lets go of the last window that applies counts,
// and that window's key. The key is "" if it names no window, and until is zero
// if none it names counts.
func (l Limit) Lifts(applies func(key string) bool) (until time.Time, last string) {
	if len(l.Windows) == 0 {
		return l.Until, ""
	}
	for _, key := range l.Windows {
		if !applies(key) {
			continue
		}
		lifts, sooner := l.Resets[key]
		if !sooner {
			lifts = l.Until
		}
		if !lifts.Before(until) {
			until, last = lifts, key
		}
	}
	return until, last
}

func (l Limit) LiftsOff(key string) time.Time {
	until, _ := l.Lifts(is(key))
	return until
}

func (l Limit) Bars(now time.Time, applies func(key string) bool) bool {
	until, _ := l.Lifts(applies)
	return until.After(now)
}

// Back is when some model's requests can be taken again: when the shared
// windows are let go, even if a model's own is still held.
func (l Limit) Back(shared func(key string) bool) time.Time {
	if back, _ := l.Lifts(shared); !back.IsZero() {
		return back
	}
	return l.Until
}

// AsOf is zero once every window it named has lifted. Left with none, it would
// read as holding every request.
func (l Limit) AsOf(now time.Time) Limit {
	stands := l
	stands.Windows = slices.DeleteFunc(slices.Clone(l.Windows), func(key string) bool { return !l.Bars(now, is(key)) })
	if !l.holds(now) || len(stands.Windows) == 0 && len(l.Windows) > 0 {
		return Limit{}
	}
	stands.Resets = maps.Clone(l.Resets)
	maps.DeleteFunc(stands.Resets, func(_ string, lifts time.Time) bool { return !lifts.After(now) })
	if len(stands.Resets) == 0 {
		stands.Resets = nil
	}
	return stands
}

func is(key string) func(string) bool {
	return func(other string) bool { return other == key }
}

// Family is "" if every request is refused.
type Refusal struct {
	Until  time.Time `json:"until"`
	Status int       `json:"status"`
	Family string    `json:"family,omitempty"`
}

func (r Refusal) holds(now time.Time) bool {
	return r.Until.After(now)
}

// Rate and Fast are shares of the window an hour.
type Rate struct {
	Window string  `json:"window"`
	Rate   float64 `json:"rate"`
	// Zero if the entry gives a fast rate only.
	Since time.Time `json:"since,omitzero"`
	// What a week's forecast goes by.
	Fast float64 `json:"fast,omitempty"`
}

func (r Rate) recent() bool {
	return !r.Since.IsZero()
}

func RatesOf(windows []quota.Window, trails map[string][]score.Reading, fast map[string]float64, now time.Time) []Rate {
	var rates []Rate
	for _, w := range windows {
		r := Rate{Window: w.Key, Fast: fast[w.Key]}
		rate, since, recent := score.RecentRate(w, trails[w.Key], now)
		if recent {
			r.Rate, r.Since = rate, since.UTC()
		}
		if recent || r.Fast > 0 {
			rates = append(rates, r)
		}
	}
	return rates
}

// An account under pressure is passed over for one that isn't, when a choice is
// made afresh.
type Pressure struct {
	Window string `json:"window"`
	// The share of the window used an hour: its recent rate if it has one, else
	// its use since it started.
	Rate   float64   `json:"rate"`
	Recent bool      `json:"recent,omitempty"`
	Since  time.Time `json:"since,omitzero"`
	// When the window reaches the reserve, or the limit if there's none or a
	// pin spends it. Zero if it never does, or already has.
	RunsOut time.Time `json:"runs_out,omitzero"`
	// RunsOut comes before the reset, and the account can still take some
	// request.
	Under bool `json:"under,omitempty"`
}

func pressureOf(policy score.Policy, pace score.Pace, c score.Candidate, takes func(reserve float64) bool, now time.Time) Pressure {
	p := policy.PressureOf(c, now)
	return Pressure{
		Window: policy.Pressure, Rate: pace.Rate, Recent: pace.Recent, Since: pace.Since.UTC(),
		RunsOut: p.RunsOut.UTC(), Under: p.Under && takes(c.Reserve),
	}
}

// A refused read's error must be one quota.RefusalOf can read.
type Prober interface {
	Probe(ctx context.Context, token string) (quota.Probe, error)
}

type Collector struct {
	Prober Prober
	Policy score.Policy
	Prime  config.Prime
	Token  func(id string) (tokens.Token, error)
	// Fails with tokens.ErrUnrecorded if there's no record. nil knows of none.
	Taken func(id string, token tokens.Token) (time.Time, error)
	// Called by several probes at once.
	Now func() time.Time
}

// Collect doesn't probe an account without a usable token: its Error says why.
func (c Collector) Collect(ctx context.Context, accounts []config.Account) Document {
	statuses := make([]Account, len(accounts))
	var wg sync.WaitGroup
	for i, acct := range accounts {
		statuses[i] = Configured(acct)
		token, err := c.Token(acct.ID)
		if err != nil {
			statuses[i].Error = err.Error()
			logger.Debug("not probed: no usable token", "account", acct.ID, "error", err)
			continue
		}
		statuses[i].TokenSet = true
		statuses[i] = c.withTokenTaken(statuses[i], token)
		wg.Go(func() { c.probe(ctx, &statuses[i], token) })
	}
	wg.Wait()
	now := c.Now()
	for i, a := range statuses {
		statuses[i] = a.AsOf(c.Policy, now)
	}
	doc := Document{
		GeneratedAt: now.UTC(),
		Source:      SourceProbe,
		Best:        ProbedBest(c.Policy, statuses, now),
		Primary:     PrimaryOf(statuses),
		Accounts:    statuses,
	}
	if schedule, ok := prime.New(c.Prime.Day, primable(c.Policy, statuses), c.Policy); ok {
		doc.Prime = Priming(schedule)
	}
	return doc.WorkedOut(c.Policy)
}

func primable(policy score.Policy, accounts []Account) []string {
	var ids []string
	for _, a := range accounts {
		if a.TokenSet && !slices.Contains(a.lacking(policy), policy.Started) {
			ids = append(ids, a.ID)
		}
	}
	return ids
}

func Configured(a config.Account) Account {
	return Account{ID: a.ID, Label: a.Label, Primary: a.Primary, Reserve: a.Reserve, Plan: a.Plan}
}

func (a Account) AsOf(policy score.Policy, now time.Time) Account {
	// Judged before AsOf empties the windows it's judged by.
	a.Lapsed = policy.Lapsed(a.Windows, now)
	a.Windows = policy.AsOf(a.Windows, now)
	a.AtReserve = score.AtReserve(a.Windows, a.Reserve, now)
	return a
}

type Heading struct {
	score.Projection
	// At the rate of the last half hour, rather than the use since the window
	// started or a week's forecast.
	Recent bool
	Since  time.Time
}

// The pressure window goes by its recent rate, so it heads where the router
// judges it to.
func (a Account) project(w quota.Window, now time.Time, policy score.Policy) Heading {
	if rate, ok := a.rate(w.Key); ok && w.Key == policy.Pressure {
		return Heading{Projection: score.ProjectAt(w, rate.Rate, now), Recent: true, Since: rate.Since}
	}
	return Heading{Projection: score.Project(w, now)}
}

// Reserve is set if it runs out at the account's reserve, rather than its
// limit.
type RunOut struct {
	At      time.Time
	Reserve bool
	Heading
}

// The shared week heads as the forecast has it, unless it's spent. At is zero
// if the window doesn't run out before its reset.
func (d Document) project(a Account, w quota.Window, now time.Time, policy score.Policy) RunOut {
	out := RunOut{Reserve: d.reserveHolds(a)}
	if w.ResetBy(now) {
		return out
	}
	if ahead, ok := d.weekAhead(a.ID, w, policy); ok && !score.Spent(w) {
		out.Heading, out.At = headingOf(ahead)
		return out
	}
	from := d.readAt(now)
	out.Heading = a.project(w, from, policy)
	out.At, _ = score.Reaches(w, out.Projection, d.floor(a), from)
	return out
}

// Projections, even paces and allowances go from when the document was read, so
// they hold still while it's on screen rather than move with the clock.
func (d Document) readAt(now time.Time) time.Time {
	return cmp.Or(d.GeneratedAt, now)
}

// A run-out the clock has passed, in a document left on screen while the router
// doesn't answer, is no run-out and no heading.
func (d Document) runOutOf(a Account, w quota.Window, now time.Time, policy score.Policy) (RunOut, bool) {
	out := d.project(a, w, now, policy)
	switch {
	case out.At.IsZero():
		return out, false
	case !out.At.After(now):
		return RunOut{}, false
	}
	return out, true
}

// A pin that names the account spends its reserve.
func (d Document) reserveHolds(a Account) bool {
	return a.Reserve > 0 && !d.Pin.Has(a.ID)
}

func (a Account) rate(key string) (Rate, bool) {
	r, ok := a.ratesOf(key)
	if !ok || !r.recent() {
		return Rate{}, false
	}
	return r, true
}

func (a Account) fast(key string) float64 {
	r, _ := a.ratesOf(key)
	return r.Fast
}

func (a Account) ratesOf(key string) (Rate, bool) {
	i := slices.IndexFunc(a.Rates, func(r Rate) bool { return r.Window == key })
	if i < 0 {
		return Rate{}, false
	}
	return a.Rates[i], true
}

// The router judges pressure afresh, and finds none in a window that has reset.
func (a Account) underPressure(now time.Time) bool {
	w, _ := a.Window(a.Pressure.Window)
	return a.Pressure.Under && !w.ResetBy(now)
}

func PrimaryOf(accounts []Account) string {
	i := slices.IndexFunc(accounts, func(a Account) bool { return a.Primary })
	if i < 0 {
		return ""
	}
	return accounts[i].ID
}

func (c Collector) probe(ctx context.Context, account *Account, token tokens.Token) {
	started := time.Now()
	probed, err := c.Prober.Probe(ctx, token.Reveal())
	took := time.Since(started).Round(time.Millisecond)
	if err != nil {
		account.Error, account.RefusedRead = err.Error(), quota.RefusalOf(err)
		logger.Warn("probe failed", "account", account.ID, "duration", took, "error", err)
		return
	}
	account.Usage, account.FetchedAt = probed.Usage, c.Now().UTC()
	logger.Debug("probed account", "account", account.ID, "duration", took, "windows", len(probed.Windows))
	for _, f := range probed.Failures {
		logger.Warn("window unread", "account", account.ID, "window", f.Window, "error", f.Error)
	}
}

// Best is where the router would send a new session, "" if no account has room.
func Best(policy score.Policy, accounts []Account, pinned []string, now time.Time) string {
	return best(policy, accounts, pinned, now, func(a Account) float64 { return a.Pressure.Rate })
}

// Nothing is pinned, as probing doesn't know the pin.
func ProbedBest(policy score.Policy, accounts []Account, now time.Time) string {
	return best(policy, accounts, nil, now, func(a Account) float64 { return a.readPace(policy, now) })
}

func best(policy score.Policy, accounts []Account, pinned []string, now time.Time, rate func(Account) float64) string {
	var candidates []score.Candidate
	for _, a := range accounts {
		if a.TokenSet && !a.Shut(now, policy) {
			candidates = append(candidates, score.Candidate{ID: a.ID, Windows: a.Windows, Reserve: a.Reserve, Rate: rate(a)})
		}
	}
	c, _ := policy.Choose(candidates, pinned, policy.IsShared, "", now)
	return c.ID
}

func (a Account) readPace(policy score.Policy, now time.Time) float64 {
	w, ok := a.Window(policy.Pressure)
	if !ok {
		return 0
	}
	pace, _ := score.PaceOf(w, nil, now)
	return pace.Rate
}

// Shut goes by the router's limit and refusals only, so an account whose
// windows read spent isn't shut.
func (a Account) Shut(now time.Time, policy score.Policy) bool {
	return a.Limit.Bars(now, policy.IsShared) || a.turnedAway(now)
}

func (a Account) tokenRefused(now time.Time) bool {
	return a.Refused.holds(now) && a.Refused.Family == ""
}

func (a Account) turnedAway(now time.Time) bool {
	return a.tokenRefused(now) || a.refusedRead() != 0
}

// Takes ignores limits and windows: an account out of quota still takes
// requests here.
func (a Account) Takes(now time.Time) bool {
	return a.Barred(now) == 0
}

// Bar is zero if nothing bars the account. Barred gives the first that holds,
// in this order.
type Bar int

const (
	BarForeign Bar = iota + 1
	BarTokenless
	// Refused as the router saw it, until a known time.
	BarTokenRefused
	// Refused when last read, until a read comes back clean.
	BarReadRefused
)

func (a Account) Barred(now time.Time) Bar {
	switch {
	case a.TokenForeign:
		return BarForeign
	case !a.TokenSet:
		return BarTokenless
	case a.tokenRefused(now):
		return BarTokenRefused
	case a.refusedRead() != 0:
		return BarReadRefused
	}
	return 0
}
