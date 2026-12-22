package router

import (
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/score"
	"github.com/leeovery/switchboard/internal/status"
)

// Event is news from the router that something outside it may want to act
// on, such as by notifying the user: SessionStarted, LimitReached,
// LimitLifted, Moved, Refused, RefusalLifted, ReadHeld, ForeignToken,
// HealthChanged, Primed, RestartDue, RestartHeld, Pinned or Unpinned.
// Config.Events hears each as it happens.
type Event interface {
	event()
}

// SessionStarted is a session first remembered, for its requests of Model:
// the first of them answered with success, as its answer comes, on Account,
// where the session went as the routed line's Reason says, within Pool, the
// id of the pool its request was routed within: none in a config from before
// pools. Dir is the directory it runs in, and Project its project, as its
// assignment has them: "" where none was named.
type SessionStarted struct {
	Session string
	Model   string
	Account string
	Reason  string
	Pool    string
	Dir     string
	Project string
}

// LimitReached is an account's limit reached, as the upstream answered a
// request on it: Windows are the keys of those it's reached in, which can be
// none when only its overall verdict said so, and Until is when the account is
// to have room again. Limit is the limit's identity, which it keeps while it
// holds, and a new limit takes afresh: one reached while none holds, or
// naming windows the one that holds names none of. Again is set when it's
// the limit that holds, reached again, which now holds as Windows and Until
// say. Resets is when it lifts off each window it lifts off before Until, by
// key, as the status document's Limit gives them.
type LimitReached struct {
	Account string
	Windows []string
	Until   time.Time
	Resets  map[string]time.Time
	Limit   int
	Again   bool
}

// asLimit is the limit reached, as the status document gives one.
func (e LimitReached) asLimit() status.Limit {
	return status.Limit{ID: e.Limit, Windows: e.Windows, Until: e.Until, Resets: e.Resets}
}

// LimitLifted is the limit an account reached lifting on Account before its
// time, Limit its identity, as LimitReached gave it: the answer to a request
// sent since, or a probe, read each window it was reached in with room, or,
// of a limit reached in none named, the account took a request.
type LimitLifted struct {
	Account string
	Limit   int
}

// Moved is a session's requests of a model moving to another account, and
// why, as the routed line's reason says. Held is what held the request back
// on From, as the choice that moved the session found it, where the session
// had to leave From as it couldn't take the request, its own pin yielding
// from it included: zero for a move by choice, as by pin or after an idle
// hour, whatever held From back, and where only From's windows left it no
// room, with no limit reached. Limit is the identity of the limit that held
// the request back, as LimitReached gives it, where Held is HeldByLimit, and
// zero otherwise. Dir is the directory the session runs in, and Project its
// project, as its assignment has them once moved: "" where none was named.
type Moved struct {
	Session string
	Model   string
	From    string
	To      string
	Reason  string
	Held    Hold
	Limit   int
	// HeldSince is when the refusals of the account's read that hold it
	// began, of a move its hold forced, as the state has them, which picks
	// out the hold it counts in: zero for any other move.
	HeldSince time.Time
	Dir       string
	Project   string
	// Pool is the id of the pool the request was routed within, as the
	// accounts' view had it: none in a config from before pools.
	Pool string
}

// Hold is what held a request back on an account it couldn't go out on,
// which forces a session there to move: zero for nothing.
type Hold int

const (
	// HeldByLimit is a limit the account reached.
	HeldByLimit Hold = iota + 1
	// HeldByReserve is the account's reserve, which its windows have
	// reached: the account is at its cap.
	HeldByReserve
	// HeldByRefusal is the upstream refusing the account's token, or the
	// request's model family on it.
	HeldByRefusal
	// HeldByRead is the API refusing the account's last read, which holds
	// it back from every request till a read comes back clean.
	HeldByRead
)

// Refused is the upstream refusing the request with the id Request on an
// account, answering with Status: its token, which holds back every request,
// or, when Family is set, the request alone, which holds back the requests of
// that model family, either until Until, unless RefusalLifted tells of it
// lifting sooner.
type Refused struct {
	Account string
	Status  int
	Family  string
	Until   time.Time
	Request string
}

// RefusalLifted is a refusal on Account lifting before its time: of every
// request, its token refused, when Family is "", as the account goes out on
// another token, each such refusal in force; or of the requests of Family,
// as the request with the id Request, which the upstream refused there, was
// refused on every account it went out on, which says more of the request
// than of the accounts.
type RefusalLifted struct {
	Account string
	Family  string
	Request string
}

// ReadHeld is an account held back from every request as the API refused a
// probe's read of it, none refused before it since a read came back clean:
// Refused says why, and Status is the status the API answered with, 0 where
// its failure didn't say. It's told as the hold starts alone, not as reads
// are refused again while it holds, nor as a restart finds in the state file
// a hold told before; its lift is room again, as the accounts are looked at.
// Late is a hold the state file kept, never told, as a router from before
// kept it, told once as the router starts, and Since when it began, zero
// where that's unknown: Status is 0, as nothing kept it. One told late is
// old news, which no notification posts.
type ReadHeld struct {
	Account string
	Refused quota.ReadRefusal
	Status  int
	Late    bool
	Since   time.Time
}

// ForeignToken is the token of Account found to be another subscription's,
// as a probe on it named another organization than the account's: nothing
// goes out on the account till a probe on a token it holds finds its own. It
// tells of each finding once, not of every probe that finds it so again.
type ForeignToken struct {
	Account string
}

// HealthChanged is the router turning unhealthy, saying why, or healthy
// again.
type HealthChanged struct {
	Healthy bool
	Reason  string
}

// Primed is a prime starting an account's window with the key Window, which
// resets at ResetsAt, zero when the prime didn't read it.
type Primed struct {
	Account  string
	Window   string
	ResetsAt time.Time
}

// RestartDue is a restart falling due, for Reason, such as "config changed",
// as the status document's restart gives it.
type RestartDue struct {
	Reason string
}

// RestartHeld is the restart due, for Reason, held, as the router's binary
// refuses to start, saying why: Refusal. It tells of the refusal, and of a
// restart falling due again while the refusal still holds it.
type RestartHeld struct {
	Reason  string
	Refusal string
}

// Pinned is routing set by hand: where Session is "", the pool's pin, to
// Accounts, in the order configured, Account the first of them, moving the
// pool's running sessions too where Move is set, and having cleared the own
// pin of every session in the pool where Force is; else that session's own
// pin, to Account, Dir the directory the session runs in and Project its
// project, in the pool, as sessions.placeIn has them. By says who set it.
// Pool is the id of the pool: the pin's, or the session's; none in a config
// from before pools.
type Pinned struct {
	Accounts    []string
	Account     string
	Session     string
	Dir         string
	Project     string
	Move, Force bool
	By          By
	Pool        string
}

// Unpinned is routing given back to the router: where Session is "", the
// pool's pin cleared, which named Accounts, none when only Force cleared
// anything, with the own pin of every session in the pool where Force is
// set; else that session's own pin cleared, which named Account, Dir the
// directory the session runs in and Project its project, in the pool, as
// sessions.placeIn has them. By says who cleared it. Pool is the id of the
// pool, as Pinned's is.
type Unpinned struct {
	Accounts []string
	Account  string
	Session  string
	Dir      string
	Project  string
	Force    bool
	By       By
	Pool     string
}

func (SessionStarted) event() {}
func (LimitReached) event()   {}
func (LimitLifted) event()    {}
func (Moved) event()          {}
func (Refused) event()        {}
func (RefusalLifted) event()  {}
func (ReadHeld) event()       {}
func (ForeignToken) event()   {}
func (HealthChanged) event()  {}
func (Primed) event()         {}
func (RestartDue) event()     {}
func (RestartHeld) event()    {}
func (Pinned) event()         {}
func (Unpinned) event()       {}

// hearing returns what hears each event with every one of listeners that
// isn't nil, in turn.
func hearing(listeners ...func(Event)) func(Event) {
	listeners = slices.DeleteFunc(listeners, func(l func(Event)) bool { return l == nil })
	return func(e Event) {
		for _, hear := range listeners {
			hear(e)
		}
	}
}

// limitMoves is a limit an account reached, as each time it's reached again
// while it holds joins it, and the sessions it has moved.
type limitMoves struct {
	LimitReached
	moves
}

func newLimitMoves(e LimitReached) *limitMoves {
	m := &limitMoves{LimitReached: e}
	m.Windows = slices.Clone(e.Windows)
	return m
}

// join takes in the limit reached again while it holds: in other windows,
// perhaps, and until later. The news of a limit can come after the news of
// it reached again, so it holds until the latest it's told of.
func (m *limitMoves) join(e LimitReached) {
	l := reachedToo(m.asLimit(), e.asLimit())
	m.Windows, m.Until, m.Resets = l.Windows, l.Until, l.Resets
}

// limitIn is the limit in windows till until, which lifts off each window as
// lifts says, where that's sooner.
func limitIn(windows []string, until time.Time, lifts func(key string) time.Time) status.Limit {
	l := status.Limit{Windows: windows, Until: until}
	for _, key := range windows {
		if at := lifts(key); at.Before(until) {
			l.Resets = withTime(l.Resets, key, at)
		}
	}
	return l
}

// reachedToo is l, reached again as more says while it holds: in the windows
// of both, lifting off each as the later of them does.
func reachedToo(l, more status.Limit) status.Limit {
	windows, until, _ := widen(l.Windows, l.Until, more.Windows, more.Until)
	return limitIn(windows, until, func(key string) time.Time { return score.Later(l.LiftsOff(key), more.LiftsOff(key)) })
}

// endedBy is l, ending at end where it would hold past it.
func endedBy(l status.Limit, end time.Time) status.Limit {
	return limitIn(l.Windows, score.Earlier(l.Until, end), l.LiftsOff)
}

// withTime is times, made where it's nil, with at as key's.
func withTime(times map[string]time.Time, key string, at time.Time) map[string]time.Time {
	if times == nil {
		times = make(map[string]time.Time)
	}
	times[key] = at
	return times
}

// widen returns windows with each of more that isn't among them after them,
// and the later of until and later, reporting whether that changed either:
// what holds an account back, reached again while it holds, in more windows
// perhaps, and till later.
func widen(windows []string, until time.Time, more []string, later time.Time) ([]string, time.Time, bool) {
	had, was := len(windows), until
	windows, until = withEach(windows, more...), score.Later(until, later)
	return windows, until, len(windows) != had || !until.Equal(was)
}

// withEach returns keys with each of more that isn't among them after them.
func withEach(keys []string, more ...string) []string {
	for _, key := range more {
		if !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
	}
	return keys
}

// moves are the sessions a limit, a cap, a refusal or a hold has moved, each
// once, with the accounts they went to, each once, in the order they came.
type moves struct {
	sessions, to []string
}

// add takes in a session moved to the account with the id to, reporting
// whether it changed what the event of what moved it gives: how many
// sessions it moved, or where they went.
func (m *moves) add(session, to string) bool {
	count, went := m.moved()
	if !slices.Contains(m.sessions, session) {
		m.sessions = append(m.sessions, session)
	}
	if !slices.Contains(m.to, to) {
		m.to = append(m.to, to)
	}
	nowCount, nowWent := m.moved()
	return nowCount != count || nowWent != went
}

// moved returns how many sessions have moved, and the account they went to
// when they all went to one, "" otherwise.
func (m *moves) moved() (count int, to string) {
	if len(m.to) == 1 {
		to = m.to[0]
	}
	return len(m.sessions), to
}
