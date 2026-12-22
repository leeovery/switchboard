// Package status builds the status document: every account's usage, or why it
// couldn't be read. `switchboard status` prints it.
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
	"github.com/leeovery/switchboard/internal/prime"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/score"
	"github.com/leeovery/switchboard/internal/tokens"
)

// The sources a document can come from.
const (
	// SourceProbe marks a document built by probing every account.
	SourceProbe = "probe"
	// SourceRouter marks a document from the router: usage read off the
	// responses it forwards, and off probes where there were none.
	SourceRouter = "router"
)

var logger = logs.For("status")

// How the router was found when it was asked for its document and couldn't
// give it, as a Fallback says.
const (
	// RouterNotRunning is nothing answering on the router's socket.
	RouterNotRunning = "not running"
	// RouterUnhealthy is something answering there, but not as a router does.
	RouterUnhealthy = "unhealthy"
	// RouterBeforePools is a router answering that routes by no pools where
	// the config has them, as BeforePools says: one from before pools, still
	// running till its restart, whose document and sessions are every
	// account's, never a pool's, so neither is read as one.
	RouterBeforePools = "before pools"
)

// BeforePoolsSaid says why a router from before pools, as BeforePools has
// it, isn't read as a pool's, nor asked to act on one, and what to do; and
// StartedBeforePools says so short, for the dashboard, whose LATELY and
// refusals say it where a phone's key line has room for no more.
const (
	BeforePoolsSaid    = "the router doesn't route by pools yet, as it started before them: restart it with switchboard service restart"
	StartedBeforePools = "the router started before pools: restart it"
)

// BeforePools reports whether a router answering, reporting the pools it
// routes by or not as reportsPools says, is one from before pools where the
// config has pools, as pools gives them as they stand, asked only of a
// router that reports none. A config without pools reads such a router as
// it always has.
func BeforePools(reportsPools bool, pools func() config.Pools) bool {
	return !reportsPools && len(pools()) > 0
}

// What a move the history makes once does, or waits on, as a Moving's Stage
// says.
const (
	// MoveRunning is the router making the move.
	MoveRunning = "running"
	// MoveAwaitingAPI is the move onto the ids waiting for the API to answer
	// for the accounts' tokens, whose organizations make their ids.
	MoveAwaitingAPI = "awaiting api"
	// MoveAwaitingRestart is the rest of the move waiting for the router to
	// restart onto the accounts' new ids, which its config holds; or, of the
	// move to pools, to take up the first pool its config holds, as it does
	// as it restarts.
	MoveAwaitingRestart = "awaiting restart"
	// MoveFailed is the move failing, the router to make it again.
	MoveFailed = "failed"
	// MoveNoRouter is no router answering to make the move, as a command
	// that finds the history waiting on it tells it, and MoveUntold the
	// router not saying how it stands in time, as when it's busy or
	// restarting.
	MoveNoRouter = "no router"
	MoveUntold   = "untold"
	// MoveOlderRouter is the router running owing no move, as one of a
	// version from before ids were made, as a command that finds the history
	// waiting on it tells it.
	MoveOlderRouter = "older router"
)

// The moves the history makes once, as a Moving's Move names them.
const (
	// MovingIDs is the move of the accounts and their history onto the ids
	// switchboard makes.
	MovingIDs = "ids"
	// MovingPools is the move of the history to pools, after it.
	MovingPools = "pools"
)

// Moving is how a move the history makes once stands, the move of the
// accounts and their history onto the ids switchboard makes, then the move
// of the history to pools: zero where none is owed.
type Moving struct {
	// Stage says what the move does or waits on, such as MoveRunning.
	Stage string `json:"stage"`
	// Move is the move it is, such as MovingPools: "" is MovingIDs, as from
	// a router of a version before pools, which makes that move alone.
	Move string `json:"move,omitempty"`
	// Account is the account, by the id it had, whose token the API hasn't
	// named the organization of, where Stage is MoveAwaitingAPI: "" where
	// that isn't known.
	Account string `json:"account,omitempty"`
	// Why says why the move failed, where Stage is MoveFailed, and why the
	// API hasn't named Account's token's organization, where it's
	// MoveAwaitingAPI.
	Why string `json:"why,omitempty"`
}

// MovingAsked is how move, the move a command finds the history waiting on,
// such as MovingPools, stands, as the command tells it, having asked the
// router how it stands, which told moving, or failed with err, notRunning
// where no router listens: no router to make it, then; the router not
// saying, where it failed otherwise, as by taking too long; one of a version
// from before the move, where the one that answered owes none; else as the
// router tells it.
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

// Document is the status of every configured account, as `status --json`
// prints it. Fields may be added to it, never renamed.
type Document struct {
	GeneratedAt time.Time `json:"generated_at"`
	// Source says where the usage came from, such as SourceProbe.
	Source string `json:"source"`
	// Fallback says why a document built by probing isn't the router's, when
	// the router was asked for its own first: zero in the router's own, and
	// in one probed as asked.
	Fallback Fallback `json:"fallback,omitzero"`
	// PoolID and PoolLabel are the id and the label of the pool the document
	// is of, whose accounts, primary, pin, room and sessions it holds, as
	// every document of a config with pools is one pool's: "" in a config
	// from before pools. Pool, below, is the room new sessions in it have.
	PoolID    string `json:"pool_id,omitempty"`
	PoolLabel string `json:"pool_label,omitempty"`
	// Best is the account of the pool to use next: of those with room in the
	// windows every model shares, the one whose quota most needs using, or,
	// from the router, of those the pool's pin names while one has room,
	// passing over those under pressure while another isn't. Empty when
	// there's none.
	Best string `json:"best,omitempty"`
	// Primary is the id of the pool's primary account, whose token Claude
	// Code holds: empty only when no account is marked the primary.
	Primary string `json:"primary,omitempty"`
	// Prime is the priming schedule: zero when priming is off.
	Prime Prime `json:"prime,omitzero"`
	// Pin is the pool's pin, as the router holds it, naming the pool's
	// accounts alone: zero when it names none of them, and in a document
	// that isn't the router's.
	Pin Pin `json:"pin,omitzero"`
	// Router is the router's health: zero in a document that isn't the
	// router's.
	Router Health `json:"router,omitzero"`
	// Restart is the restart the router has due: zero when none is, and in a
	// document that isn't the router's.
	Restart Restart `json:"restart,omitzero"`
	// Moving is how the router's move of the accounts and their history onto
	// the ids switchboard makes stands, which it makes once, as it first
	// starts on a version that makes them: the history waits on it
	// meanwhile. Zero where none is owed, and in a document that isn't the
	// router's.
	Moving Moving `json:"moving,omitzero"`
	// Export is how the router's export of the history on a schedule stands:
	// zero where the config names no folder, and in a document that isn't
	// the router's.
	Export Export `json:"export,omitzero"`
	// Sessions is how many of the pool's sessions the router has sent
	// anywhere in the last hour, each counted once however many accounts its
	// models went to: zero in a document that isn't the router's.
	Sessions int `json:"sessions,omitzero"`
	// Events are what has happened lately, as the router tells of it, the
	// newest first: those of the pool and its accounts, and those of no pool
	// or account; none in a document that isn't the router's.
	Events []Event `json:"events,omitempty"`
	// EventsKept are the ids of the events the router kept as it built the
	// document, every pool's, which Events are those of the pool among: zero
	// where Events are every one it kept, as in a config without pools, in a
	// document that isn't the router's, and in one from before it told them.
	EventsKept EventsKept `json:"events_kept,omitzero"`
	// Pool is the accounts new sessions can go to now, taken as one: zero
	// with one account, whose own windows say the same.
	Pool Pool `json:"pool,omitzero"`
	// ComingUp is what's coming to the accounts after the document was
	// built, soonest first.
	ComingUp []Upcoming `json:"coming_up,omitempty"`
	// Demand is the pool's use as the router's forecast takes it: nil where
	// the router has read no account, and in a document that isn't the
	// router's.
	Demand   *Demand   `json:"demand,omitempty"`
	Accounts []Account `json:"accounts"`

	// weeks is where each account's shared week is heading, as the
	// document's forecast has it: played once, by WorkedOut, or as the first
	// moment of a document that wasn't is worked out, for every window and
	// moment of it to read, as the document stood then; nil where it has
	// nothing to play, or it isn't played yet.
	weeks *weeksAhead
	// removed are the accounts the accounts record keeps that the document
	// doesn't hold, as WithRemoved gives them, and moved those configured in
	// another pool than its, as WithMoved gives them, for its moments to
	// name.
	removed RemovedAccounts
	moved   MovedAccounts
}

// WithRemoved is the document whose moments name the accounts of removed, as
// RemovedOf gives them, as Moment's Named does: the reader of a document
// knows them, from the accounts record, where the document doesn't.
func (d Document) WithRemoved(removed RemovedAccounts) Document {
	d.removed = removed
	return d
}

// WithMoved is the document whose moments name the accounts of moved, as
// MovedOf gives them, as Moment's Named does: the reader of a pool's
// document knows them, from the config, where the document, of its pool's
// accounts alone, doesn't.
func (d Document) WithMoved(moved MovedAccounts) Document {
	d.moved = moved
	return d
}

// WithMovedOf is the document whose moments name the accounts of
// configured that pools place in another pool than the document's, as
// MovedOf gives them, for a reader that hasn't worked them out for the
// document's pool already, as the dashboard has.
func (d Document) WithMovedOf(pools config.Pools, configured config.Accounts) Document {
	return d.WithMoved(MovedOf(pools, configured, d.PoolID))
}

// The kinds of event the router tells of, as an Event's Kind says.
const (
	// EventStarted is a session first remembered on an account, for its
	// requests of a model, once its first is answered with success.
	EventStarted = "started"
	// EventPressure is an account coming under pressure.
	EventPressure = "pressure"
	// EventCap is a window of an account reaching its reserve, so the
	// router's own choices pass the account over, with the sessions the cap
	// moved.
	EventCap = "cap"
	// EventLimit is an account reaching its limit, with the sessions the
	// limit moved.
	EventLimit = "limit"
	// EventMoved is a session's requests of a model moving to another
	// account.
	EventMoved = "moved"
	// EventRefused is the upstream refusing requests on an account, with the
	// sessions the refusal moved.
	EventRefused = "refused"
	// EventHeld is an account held back from every request as the API
	// refused its read, its subscription ended or its token refused, with
	// the sessions the hold moved. No time lifts it: a read that comes back
	// clean does, which room again tells.
	EventHeld = "held"
	// EventForeign is an account's token found to be another subscription's,
	// so the account takes no requests till it has one of its own.
	EventForeign = "foreign"
	// EventPrimed is a prime starting an account's window.
	EventPrimed = "primed"
	// EventRoom is an account that could take no request, at its limit or its
	// cap, or held, having room again.
	EventRoom = "room"
	// EventPin is routing set by hand: the pool's pin, or a session's own.
	EventPin = "pin"
	// EventAuto is routing given back to the router: the pool's pin cleared,
	// or a session's own.
	EventAuto = "auto"
	// EventRestart is a restart falling due, or held, as the router's binary
	// refuses to start.
	EventRestart = "restart"
	// EventHealth is the router turning unhealthy, or healthy again.
	EventHealth = "health"
)

// EventsKept are the ids of the oldest and the newest of the events the
// router keeps, of every pool, as it numbers them one after another as it
// runs: so a pool's document, whose events leave other pools' out, tells
// which of those it didn't give it no longer keeps. Zero where it keeps none.
type EventsKept struct {
	Oldest int `json:"oldest"`
	Newest int `json:"newest"`
}

// Event is something that happened lately, as the router tells of it: what
// kind of thing, and the rest as each kind needs, left out where it doesn't.
type Event struct {
	// ID rises by one an event, from 1 as the router starts, so a reader
	// tells which are new.
	ID int       `json:"id"`
	At time.Time `json:"at"`
	// Kind says what happened, such as EventLimit.
	Kind string `json:"kind"`
	// Account is the account it befell: the one a session started on, or that
	// came under pressure, reached its cap or its limit, was refused or held,
	// had its token found another subscription's, was primed or has room
	// again. Of a pin, the first of the pool's pin's Accounts, or the one a
	// session's own pin names; of an auto, the one a session's own named.
	Account string `json:"account,omitempty"`
	// Accounts are the accounts the pool's pin names, in the order
	// configured, as it's set or cleared.
	Accounts []string `json:"accounts,omitempty"`
	// Pool is the id of the pool the event is of, of a kind that names it,
	// as KindNamesItsPool has it: of a pin's or an auto's, the pool whose pin
	// it is; of a session's start or move, the pool its request was routed
	// within. None of one from before pools, as the move to pools gives those
	// the first pool, so one naming none once it's done is the first's; and
	// none of every other kind.
	Pool string `json:"pool,omitempty"`
	// Session and Model are the session that started or moved, and the model
	// whose requests did; Session is the one whose own pin was set or
	// cleared, too.
	Session string `json:"session,omitempty"`
	Model   string `json:"model,omitempty"`
	// Dir is the directory the session ran in as the event befell it, as the
	// request ledger gives one, and Project its project, which ProjectOf
	// reads with Dir: each "" where none was known yet, and from a router
	// from before it said.
	Dir     string `json:"dir,omitempty"`
	Project string `json:"project,omitempty"`
	// From and To are the accounts a session moved from and to. To is where
	// the sessions a limit, a cap, a refusal or a hold moved went, too, when
	// they all went to one.
	From string `json:"from,omitempty"`
	To   string `json:"to,omitempty"`
	// Reason says why: why a session went to its account, as the router's log
	// has it, why a restart is due, or why the router turned unhealthy. Of a
	// hold, and of room again as a hold lifts, it's the hold's cause, as
	// StaleCause's Said has it: "subscription lapsed" or "token refused".
	Reason string `json:"reason,omitempty"`
	// Held is, of a restart's, why the router's binary refuses to start, as
	// it said, which holds the restart: "" for one falling due.
	Held string `json:"held,omitempty"`
	// Windows are the keys of the windows it's of: those a limit was reached
	// in, those at a cap's reserve, the one a prime started, the one under
	// pressure, or those that held back an account that has room again.
	Windows []string `json:"windows,omitempty"`
	// Joined is, of a limit's or a cap's, when each of its windows that
	// joined it after it began did, by key, as the limit, or the cap, reached
	// again while it held came to hold it too: the account's 5-hour window
	// joining the cap of its Fable week, say. A window it leaves out came to
	// be held as it began, at At, as did each of an event told before events
	// kept Joined.
	Joined map[string]time.Time `json:"joined,omitempty"`
	// Until is when a limit lifts, the last of a cap's windows resets, a
	// refusal ends, a window a prime started resets, a window under pressure
	// runs out, or a hold lifts: set on a hold only where it lifts in the
	// same run of the router as it began, within the days an event can
	// change.
	Until time.Time `json:"until,omitzero"`
	// Resets holds, of a limit's, by key, when it lifts off each window it
	// lifts off before Until, as the account's Limit gives them. A limit told
	// of before events kept them gives none.
	Resets map[string]time.Time `json:"resets,omitempty"`
	// Since is when the rate an account came under pressure at is measured
	// from, when it's its recent rate; or when a hold told late began, set
	// on a hold only then, where the state file says.
	Since time.Time `json:"since,omitzero"`
	// Count is how many sessions a limit, a cap, a refusal or a hold moved
	// while it held, each once.
	Count int `json:"count,omitzero"`
	// Limit is, of a limit's event, the limit's identity, as the account's
	// Limit gives it while it holds; and of a move's, the id of the limit's
	// event the move is counted in, as one of the sessions that limit moved,
	// zero for a move it doesn't count. It's zero for an event of any other
	// kind.
	Limit int `json:"limit,omitzero"`
	// ForcedBy is, of a move's, the id of the event it's counted in, as one
	// of the sessions it moved: a limit's, a cap's, a refusal's or a hold's;
	// zero for a move none counts.
	ForcedBy int `json:"forced_by,omitzero"`
	// Reserve is, of a cap's, the account's reserve as the cap came.
	Reserve float64 `json:"reserve,omitzero"`
	// Status is the upstream's answer refusing requests, or, of a hold, the
	// API's refusing the read; and Family, for a request refused alone, the
	// model family the refusal holds back.
	Status int    `json:"status,omitzero"`
	Family string `json:"family,omitempty"`
	// Move and Force are, of a pool's pin set, that it moves the pool's
	// running sessions too, and that it cleared the own pin of every session
	// in the pool; Force is the latter of a pool's pin cleared, too.
	Move  bool `json:"move,omitzero"`
	Force bool `json:"force,omitzero"`
	// By says who set or cleared a pin, such as "cli": "" where what did
	// didn't say.
	By string `json:"by,omitempty"`
}

// Same reports whether e tells what o does, field for field, times as the
// same instants: a version of an event the router tells again unchanged is
// the same, so what's built of the one stands for the other.
func (e Event) Same(o Event) bool {
	return e.ID == o.ID && e.At.Equal(o.At) && e.Kind == o.Kind && e.Account == o.Account && slices.Equal(e.Accounts, o.Accounts) && e.Pool == o.Pool &&
		e.Session == o.Session && e.Model == o.Model && e.Dir == o.Dir && e.Project == o.Project && e.From == o.From && e.To == o.To &&
		e.Reason == o.Reason && e.Held == o.Held && slices.Equal(e.Windows, o.Windows) && maps.EqualFunc(e.Joined, o.Joined, time.Time.Equal) && e.Until.Equal(o.Until) &&
		maps.EqualFunc(e.Resets, o.Resets, time.Time.Equal) &&
		e.Since.Equal(o.Since) && e.Count == o.Count && e.Limit == o.Limit && e.ForcedBy == o.ForcedBy && e.Reserve == o.Reserve &&
		e.Status == o.Status && e.Family == o.Family && e.Move == o.Move && e.Force == o.Force && e.By == o.By
}

// AsLimit is what the router's event e, of a limit, tells of it, as the
// account's Limit gives one: or of a cap, which holds each window it names
// till its until.
func (e Event) AsLimit() Limit {
	return Limit{ID: e.Limit, Windows: e.Windows, Until: e.Until, Resets: e.Resets}
}

// LiftsOff is when the limit the event tells of lifts off the window with the
// given key, one it names, as Limit's LiftsOff has it.
func (e Event) LiftsOff(key string) time.Time {
	return e.AsLimit().LiftsOff(key)
}

// Back is when the account is back from the limit the event tells of, as
// Limit's Back has it.
func (e Event) Back(shared func(key string) bool) time.Time {
	return e.AsLimit().Back(shared)
}

// Fallback is why a document was built by probing though the router was
// asked for its own first.
type Fallback struct {
	// Router is how the router was found: RouterNotRunning, RouterUnhealthy
	// or RouterBeforePools.
	Router string `json:"router"`
	// Reason says what was wrong with its answer, when it answered.
	Reason string `json:"reason,omitempty"`
}

// Refusal is why the router, found as f has it while it isn't read, can't
// be given the dashboard's order: ErrStartedBeforePools for a router from
// before pools, which answers, else ErrNoRouter.
func (f Fallback) Refusal() error {
	if f.Router == RouterBeforePools {
		return ErrStartedBeforePools
	}
	return ErrNoRouter
}

// Health is how the router has fared with the requests it routed over the
// last five minutes: how many it answered, and how many of those it failed
// itself, rather than passing on the upstream's answer.
type Health struct {
	Healthy  bool `json:"healthy"`
	Requests int  `json:"requests"`
	Failures int  `json:"failures"`
	// Reason says why the router is unhealthy; empty while it's healthy.
	Reason string `json:"reason,omitempty"`
}

// Why a restart falls due, as a Restart's Reason, and a restart's event's,
// give it.
const (
	// RestartForConfig is the config file changed, into another valid config.
	RestartForConfig = "config changed"
	// RestartForUpgrade is the binary leading to another file than the one
	// running, as after an upgrade.
	RestartForUpgrade = "upgraded"
	// RestartForZone is the system's time zone changed.
	RestartForZone = "time zone changed"
)

// Restart is a restart the router has due, having found what it was started
// from changed, such as its config file. The service's router restarts
// itself once no request is in flight, unless its binary refuses to start,
// which holds it; one run by hand, only when it's run again.
type Restart struct {
	// Reason says why it's due, such as "config changed".
	Reason string `json:"reason"`
	// Since is when the router found it due.
	Since time.Time `json:"since"`
	// InFlight is how many requests the router had in flight as it gave the
	// document.
	InFlight int `json:"in_flight"`
	// Exporting is the folder of the export of the history under way as it
	// gave the document, which the restart waits for: "" while none is, and
	// where none would hold it, as for a router run by hand, or a restart
	// held.
	Exporting string `json:"exporting,omitempty"`
	// ByHand is set when the router was run by hand, with serve.
	ByHand bool `json:"by_hand,omitempty"`
	// Held says why the router's binary refuses to start, as it said, which
	// holds the restart until the config file or the binary changes: "" while
	// it isn't held.
	Held string `json:"held,omitempty"`
}

// Due reports whether a restart is due.
func (r Restart) Due() bool {
	return r.Reason != ""
}

// Export is how the router's export of the history on a schedule stands, as
// the config's [export] dir sets it, since the router started: zero where the
// config names no folder.
type Export struct {
	// Dir is the folder it exports into, a ~/ the config gives at its start
	// the home directory.
	Dir string `json:"dir"`
	// At is when an export into it last succeeded: zero before one has.
	At time.Time `json:"at,omitzero"`
	// Running is when the export into it under way began, as one waiting on
	// macOS asking the user to allow it waits: zero while none is.
	Running time.Time `json:"running,omitzero"`
	// Error is why the last export failed, in plain words: "" once one
	// succeeds.
	Error string `json:"error,omitempty"`
}

// Pin sends every new session to the best of Accounts, and with Move, every
// session that was running on another account when it was set too, on its
// next request.
type Pin struct {
	// Accounts are the ids of the accounts pinned, in the order configured.
	Accounts []string  `json:"accounts"`
	Since    time.Time `json:"since"`
	Move     bool      `json:"move"`
}

// pinRead is a pin as JSON may give it: Account names its one account, as a
// switchboard from before pins named several wrote it.
type pinRead struct {
	Accounts []string  `json:"accounts"`
	Account  string    `json:"account"`
	Since    time.Time `json:"since"`
	Move     bool      `json:"move"`
}

// UnmarshalJSON reads a pin, one that names its account alone, as a
// switchboard from before pins named several wrote it, as a pin to that one.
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

// IsZero reports whether there's no pin: it names no account.
func (p Pin) IsZero() bool {
	return len(p.Accounts) == 0
}

// Has reports whether the pin names the account with the given id.
func (p Pin) Has(id string) bool {
	return slices.Contains(p.Accounts, id)
}

// Account is one account's status.
type Account struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	// Primary is set on the primary account.
	Primary bool `json:"primary,omitempty"`
	// Reserve is the share of every window the router leaves unused on the
	// account.
	Reserve float64 `json:"reserve,omitempty"`
	// Plan is the plan the account's subscription is on, as configured, one
	// of config.Plans: "" where that isn't known.
	Plan string `json:"plan,omitempty"`
	// TokenSet is whether the account's token file is there, and usable: not
	// where it holds another subscription's token, as TokenForeign says.
	TokenSet bool `json:"token_set"`
	// TokenForeign is set where the router found the token the account's
	// file holds another subscription's, as a probe on it named another
	// organization than the account's: nothing goes out on the account till
	// it has a token of its own, and Error says what puts it right. It's
	// false in a document that isn't the router's.
	TokenForeign bool `json:"token_foreign,omitempty"`
	// TokenTaken is when switchboard took the account's token, as it
	// recorded it, and TokenGoodUntil when the token's year is up, a setup
	// token's lifetime later: each zero where it isn't known, as of a token
	// switchboard didn't write.
	TokenTaken     time.Time `json:"token_taken,omitzero"`
	TokenGoodUntil time.Time `json:"token_good_until,omitzero"`
	// FetchedAt is when Usage was read; zero when it wasn't.
	FetchedAt time.Time `json:"fetched_at,omitzero"`
	quota.Usage
	// Lapsed are the keys of the windows that have lapsed, in Usage's order:
	// the window a request starts, its reset passed with nothing read since,
	// which reads empty, as it isn't running until a request starts it.
	Lapsed []string `json:"lapsed,omitempty"`
	// AtReserve are the keys of the windows that have reached the reserve,
	// short of their limits, in Usage's order: while there are any, the
	// router's own choices pass the account over for the requests those
	// windows count, and only a pin spends the reserve.
	AtReserve []string `json:"at_reserve,omitempty"`
	// Error says why Usage couldn't be read.
	Error string `json:"error,omitempty"`
	// RefusedRead is why the API refused the account's last read, as the
	// read's failure says it, which holds the account back from every request
	// till a read comes back clean: "" where it didn't, and in a document
	// from a router from before it said, whose Error alone says it.
	RefusedRead quota.ReadRefusal `json:"refused_read,omitempty"`
	// Limit is the limit the router saw the account reach, while it holds:
	// zero when there's none, and in a document that isn't the router's.
	Limit Limit `json:"limit,omitzero"`
	// Refused is the upstream's refusal of requests on the account the router
	// saw, while it holds: zero when there's none, and in a document that
	// isn't the router's.
	Refused Refusal `json:"refused,omitzero"`
	// Pressure is how fast the router has seen the account's pressure window
	// used, and where that's heading: zero when it can't say, and in a
	// document that isn't the router's.
	Pressure Pressure `json:"pressure,omitzero"`
	// Rates are how fast the router has seen the account's windows used
	// lately, in Usage's order: those it has a recent rate or a fast rate of
	// alone, and none in a document that isn't the router's.
	Rates []Rate `json:"rates,omitempty"`
	// Sessions is how many sessions the router has sent to the account in the
	// last hour: zero in a document that isn't the router's.
	Sessions int `json:"sessions,omitzero"`
}

// Limit is a limit an account reached, as the upstream answered a request on
// it: the windows it named as reached, if any, and when the account is to
// have room again. Until then it has none for the requests those windows
// count, or for any request when they're none, whatever its windows read. ID
// is the limit's identity, which it keeps while it holds, as the router
// counts its limits from 1 as it starts: its event gives it as its Limit.
// Resets holds, by key, when the limit lifts off each window it lifts off
// before Until, as that window resets first: a router from before it kept
// them gives none, whose limit held every window it names till Until.
type Limit struct {
	ID      int                  `json:"id,omitzero"`
	Windows []string             `json:"windows,omitempty"`
	Until   time.Time            `json:"until"`
	Resets  map[string]time.Time `json:"resets,omitempty"`
}

// holds reports whether the limit still holds any of its windows at now.
func (l Limit) holds(now time.Time) bool {
	return l.Until.After(now)
}

// Lifts returns when the limit lifts off the requests applies says which
// windows count, the last of those windows it names having reset, and the key
// of that window, "" where it names none, so holds every request. It's zero
// where it names none that counts them.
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

// LiftsOff returns when the limit lifts off the window with the given key: as
// it ends, where it names none, and zero where it names others alone.
func (l Limit) LiftsOff(key string) time.Time {
	until, _ := l.Lifts(is(key))
	return until
}

// Bars reports whether the limit holds back, at now, the requests applies
// says which windows count, as Lifts has it.
func (l Limit) Bars(now time.Time, applies func(key string) bool) bool {
	until, _ := l.Lifts(applies)
	return until.After(now)
}

// Back is when the account can take requests of some model again, as shared
// says which windows every model shares: as the limit lifts off those it
// names, before a model's own, or, where it names none of them, as it ends.
func (l Limit) Back(shared func(key string) bool) time.Time {
	if back, _ := l.Lifts(shared); !back.IsZero() {
		return back
	}
	return l.Until
}

// AsOf is the limit as it stands at now, naming the windows it holds still:
// zero once it has lifted off them all.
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

// is returns what reports whether a window's key is the one given.
func is(key string) func(string) bool {
	return func(other string) bool { return other == key }
}

// Refusal is the upstream refusing requests on an account, answering with
// Status, as the router saw it: until Until, the account has no room for them,
// whatever its windows read. They're every request, or, when Family is set,
// the requests of that model family alone.
type Refusal struct {
	Until  time.Time `json:"until"`
	Status int       `json:"status"`
	Family string    `json:"family,omitempty"`
}

// holds reports whether the refusal still holds at now.
func (r Refusal) holds(now time.Time) bool {
	return r.Until.After(now)
}

// Rate is how fast the router has seen a window used lately, as a share of it
// an hour, never negative: its rise over the last half hour, as
// score.RecentRate measures it, and its fast rate, as forecast.Fast smooths
// its rises.
type Rate struct {
	// Window is the window's key, such as "7d".
	Window string  `json:"window"`
	Rate   float64 `json:"rate"`
	// Since is when the rate is measured from: zero where the entry gives the
	// window's fast rate alone, as only a recent rate has one.
	Since time.Time `json:"since,omitzero"`
	// Fast is the window's fast rate, which a week's forecast goes by.
	Fast float64 `json:"fast,omitempty"`
}

// recent reports whether r gives its window's recent rate: it's measured from
// a time.
func (r Rate) recent() bool {
	return !r.Since.IsZero()
}

// RatesOf returns how fast each of an account's windows, as last read, in the
// order given, has been used lately, at now, by its key: its recent rate, as
// score.RecentRate judges it over the window's trail, and its fast rate, as
// fast gives it then; those that have either alone.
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

// Pressure is how fast the router has seen an account's pressure window
// used, and where, at that rate, it's heading. While it runs out before it
// resets, the account is under pressure: a choice made afresh passes it over
// for an account that isn't.
type Pressure struct {
	// Window is the window's key, such as "5h".
	Window string `json:"window"`
	// Rate is the share of the window used an hour: its recent rate, as a
	// Rate is, while it has one, else its use since it started.
	Rate float64 `json:"rate"`
	// Recent is set when Rate is its recent rate, and Since is when that's
	// measured from.
	Recent bool      `json:"recent,omitempty"`
	Since  time.Time `json:"since,omitzero"`
	// RunsOut is when, at Rate, the window reaches where the account's room
	// ends: where its reserve starts, or its limit, without one or where the
	// pool's pin spends it. Zero when it never does, at no rate, and when it
	// has already.
	RunsOut time.Time `json:"runs_out,omitzero"`
	// Under is set when RunsOut comes before the window resets.
	Under bool `json:"under,omitempty"`
}

// pressureOf is how an account's pressure window, as policy names it, stands
// at now, as the router gives it, the account being c, its rate the pace its
// window is used at: when, at that rate, the window reaches where c's room
// ends, at c's reserve; and whether that's before it resets while the
// account can take a request of some model at that reserve, as takes reports,
// asked only then.
func pressureOf(policy score.Policy, pace score.Pace, c score.Candidate, takes func(reserve float64) bool, now time.Time) Pressure {
	p := policy.PressureOf(c, now)
	return Pressure{
		Window: policy.Pressure, Rate: pace.Rate, Recent: pace.Recent, Since: pace.Since.UTC(),
		RunsOut: p.RunsOut.UTC(), Under: p.Under && takes(c.Reserve),
	}
}

// Prober reads an account's usage with its token. Where the API refuses the
// read, its failure says why, as quota.RefusalOf reads it.
type Prober interface {
	Probe(ctx context.Context, token string) (quota.Probe, error)
}

// Collector builds a status document by probing every account.
type Collector struct {
	Prober Prober
	// Policy is the provider's say in which account is best, and which
	// window a prime starts.
	Policy score.Policy
	// Prime says when priming starts the accounts' windows, whose schedule
	// the document gives.
	Prime config.Prime
	// Token reads an account's token, by the account's id, from its file.
	Token func(id string) (tokens.Token, error)
	// Taken reads when switchboard took the token given as the account's, by
	// the account's id, from the record beside its file, failing where that
	// isn't known, with tokens.ErrUnrecorded where there's no record. Nil
	// knows of none.
	Taken func(id string, token tokens.Token) (time.Time, error)
	// Now reads the clock. Concurrent probes call it.
	Now func() time.Time
}

// Collect probes every account that has a usable token, all at once, and
// reports them in the order given, as they stand once read, with when each
// token was taken where that's known, along with the best of them, the
// priming schedule over those with a window to prime, as primable says, and
// what's worked out of them, as WorkedOut says. An account without one isn't
// probed: its status says why, and what would put it right.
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

// primable are the ids of the accounts given, in their order, that have a
// usable token and may have the window a request starts, as policy names it:
// all but those lacking says lack it.
func primable(policy score.Policy, accounts []Account) []string {
	var ids []string
	for _, a := range accounts {
		if a.TokenSet && !slices.Contains(a.lacking(policy), policy.Started) {
			ids = append(ids, a.ID)
		}
	}
	return ids
}

// Configured is an account's status as the config gives it, before anything
// is read of it: its id and label, whether it's the primary, its reserve and
// its plan.
func Configured(a config.Account) Account {
	return Account{ID: a.ID, Label: a.Label, Primary: a.Primary, Reserve: a.Reserve, Plan: a.Plan}
}

// AsOf is the account, its windows as read, as it stands at now: a window
// that has lapsed, as policy judges, reads empty, and the account notes the
// windows that have lapsed, and those that have reached its reserve.
func (a Account) AsOf(policy score.Policy, now time.Time) Account {
	a.Lapsed = policy.Lapsed(a.Windows, now)
	a.Windows = policy.AsOf(a.Windows, now)
	a.AtReserve = score.AtReserve(a.Windows, a.Reserve, now)
	return a
}

// Heading is where a window is heading, and whether it's at the rate the
// router saw it used over the last half hour.
type Heading struct {
	score.Projection
	// Recent is set when it heads there at that recent rate, rather than at
	// the pace its use since it started sets, or as a week's forecast has it,
	// and Since is when that rate is measured from.
	Recent bool
	Since  time.Time
}

// project says where the account's window w is heading at now, as policy
// names the window pressure is judged in: that one at the rate the router saw
// it used over the last half hour, where it has that rate, so it heads where
// the router judges it to; any other, and that one without the rate, at the
// pace its use since it started sets.
func (a Account) project(w quota.Window, now time.Time, policy score.Policy) Heading {
	if rate, ok := a.rate(w.Key); ok && w.Key == policy.Pressure {
		return Heading{Projection: score.ProjectAt(w, rate.Rate, now), Recent: true, Since: rate.Since}
	}
	return Heading{Projection: score.Project(w, now)}
}

// RunOut is where an account's window runs out at the pace it's heading at:
// when, and whether it's where the account's reserve starts, which holds it
// back there, rather than at its limit; and the heading it goes by.
type RunOut struct {
	At      time.Time
	Reserve bool
	Heading
}

// project says where doc's account a's window w is heading at now, as policy
// names its roles, and when that reaches its floor, as floor has it, before
// it resets, At zero where it doesn't: from when the document was read, as
// readAt has it, so it stays put while the document does rather than moving
// with the clock; and nowhere once the window has reset since. The shared
// week, while it has room left, heads as the document's forecast has it,
// where it has one, as headingOf says; any other window, and the week of a
// document without a forecast, as the account's project says, reaching its
// floor where score.Reaches has it.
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

// readAt is when doc was read, which its projections go from, as the
// router's own pressure is judged then: when it was built, else now.
func (d Document) readAt(now time.Time) time.Time {
	return cmp.Or(d.GeneratedAt, now)
}

// runOutOf says where the account a's window w runs out at now, as policy
// names its roles, as the router's pressure judges it and the dashboard shows
// it, reporting false where it doesn't before it resets: where its use,
// heading as doc's project says, reaches its floor, which is its reserve,
// where that would hold the account back, as reserveHolds says, else its
// limit. A run-out the clock has reached, as of a document left on screen
// while the router doesn't answer, is past, not to come: there's none, and
// nowhere it heads.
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

// reserveHolds reports whether the account's reserve holds it back once its
// use reaches it: it has one, and the pool's pin doesn't name it, as a pin
// spends it.
func (d Document) reserveHolds(a Account) bool {
	return a.Reserve > 0 && !d.Pin.Has(a.ID)
}

// rate returns how fast the router has seen the account's window with the
// given key used lately, reporting false when it has no recent rate of it.
func (a Account) rate(key string) (Rate, bool) {
	r, ok := a.ratesOf(key)
	if !ok || !r.recent() {
		return Rate{}, false
	}
	return r, true
}

// fast is the router's fast rate of the account's window with the given key,
// a share of it an hour: 0 where it gives none.
func (a Account) fast(key string) float64 {
	r, _ := a.ratesOf(key)
	return r.Fast
}

// ratesOf returns the rates the router gives of the account's window with the
// given key, reporting false where it gives none.
func (a Account) ratesOf(key string) (Rate, bool) {
	i := slices.IndexFunc(a.Rates, func(r Rate) bool { return r.Window == key })
	if i < 0 {
		return Rate{}, false
	}
	return a.Rates[i], true
}

// underPressure reports whether the account is under pressure at now: the
// router found it so as it read it, and its pressure window hasn't reset
// since, as the router, judging pressure afresh, finds none in a window that
// has.
func (a Account) underPressure(now time.Time) bool {
	w, _ := a.Window(a.Pressure.Window)
	return a.Pressure.Under && !w.ResetBy(now)
}

// PrimaryOf returns the id of the primary among accounts, or "" when none is
// marked the primary.
func PrimaryOf(accounts []Account) string {
	i := slices.IndexFunc(accounts, func(a Account) bool { return a.Primary })
	if i < 0 {
		return ""
	}
	return accounts[i].ID
}

// probe fills in an account's usage, or why it couldn't be read, and logs
// how the probe went.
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

// Best is the account of those given that a new session goes to, the global
// pin naming those pinned: the router's choice afresh, as
// score.Policy.Choose makes it, for a new session's request that only what
// holds back every model holds back, counting the windows every model shares,
// of the accounts with a usable token that aren't shut, each judged for
// pressure at the rate the router saw its pressure window used, as its
// Pressure gives it. It's empty when none can take one.
func Best(policy score.Policy, accounts []Account, pinned []string, now time.Time) string {
	return best(policy, accounts, pinned, now, func(a Account) float64 { return a.Pressure.Rate })
}

// ProbedBest is Best of the accounts probing read, nothing pinned, as probing
// doesn't know the pin: each judged for pressure at the pace its reading alone
// gives, as a router that had read it only so would judge it.
func ProbedBest(policy score.Policy, accounts []Account, now time.Time) string {
	return best(policy, accounts, nil, now, func(a Account) float64 { return a.readPace(policy, now) })
}

// best is Best, each account judged for pressure at the rate rate gives it.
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

// readPace is how fast the account's pressure window, as policy names it, is
// being used at now, as its reading alone says: its use since it started, as
// score.PaceOf has it without a trail, or 0 where that can't be said.
func (a Account) readPace(policy score.Policy, now time.Time) float64 {
	w, ok := a.Window(policy.Pressure)
	if !ok {
		return 0
	}
	pace, _ := score.PaceOf(w, nil, now)
	return pace.Rate
}

// Shut reports whether the account can take no request of any model at
// now, whatever its windows read: it's turned away, as turnedAway says, or a
// limit holds back every request, as policy says which windows every model
// shares.
func (a Account) Shut(now time.Time, policy score.Policy) bool {
	return a.Limit.Bars(now, policy.IsShared) || a.turnedAway(now)
}

// tokenRefused reports whether the upstream refuses the account's token at
// now, holding back every request, rather than a model family's alone.
func (a Account) tokenRefused(now time.Time) bool {
	return a.Refused.holds(now) && a.Refused.Family == ""
}

// turnedAway reports whether the account can take no request at now,
// whatever its windows read, as its token is refused: the router saw the
// upstream refuse it, as tokenRefused says, or the API refused its last
// read, as refusedRead says, which holds till a read comes back clean.
func (a Account) turnedAway(now time.Time) bool {
	return a.tokenRefused(now) || a.refusedRead() != 0
}

// Takes reports whether the account can take requests at now, whatever its
// windows read: nothing bars it, as Barred says.
func (a Account) Takes(now time.Time) bool {
	return a.Barred(now) == 0
}

// Bar is what bars an account from every request, whatever its windows
// read, as Account's Barred has it: zero where nothing does.
type Bar int

const (
	// BarForeign is an account whose token is another subscription's, which
	// is no usable token of its own, as TokenForeign says.
	BarForeign Bar = iota + 1
	// BarTokenless is an account the router has no usable token for, as
	// TokenSet says.
	BarTokenless
	// BarTokenRefused is an account whose token the router saw the upstream
	// refuse, while that holds, as tokenRefused says.
	BarTokenRefused
	// BarReadRefused is an account whose last read the API refused, as
	// RefusedRead says, till a read comes back clean.
	BarReadRefused
)

// Barred is what bars the account from every request at now, whatever its
// windows read, the first of the causes as Bar orders them: zero where
// nothing does, the router having a usable token of the account's own, and
// the account not turned away, the causes turnedAway judges by.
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
