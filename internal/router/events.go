package router

import (
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/pace"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/score"
	"github.com/leeovery/switchboard/internal/status"
)

// Event is news from the router, which Config.Events hears. An event's Pool is
// "" in a config from before pools, and its Dir and Project are "" if none was
// named.
type Event interface {
	event()
}

// SessionStarted comes as a session's first request of Model is answered with
// success.
type SessionStarted struct {
	Session string
	Model   string
	Account string
	Reason  string
	Pool    string
	Dir     string
	Project string
}

// Paced is a long-running session told to ease off, or that there's room for
// more. Used and ComeTo are shares of the pool's largest account an hour.
type Paced struct {
	Session      string
	Dir          string
	Project      string
	Pool         string
	Advice       pace.Advice
	Used, ComeTo float64
}

// LimitReached has no Windows if the upstream gave only its overall verdict.
// Limit identifies the limit while it holds. Again means that same limit was
// reached again, and now holds as Windows and Until say. Resets has only the
// windows that lift before Until.
type LimitReached struct {
	Account string
	Windows []string
	Until   time.Time
	Resets  map[string]time.Time
	Limit   int
	Again   bool
}

func (e LimitReached) asLimit() status.Limit {
	return status.Limit{ID: e.Limit, Windows: e.Windows, Until: e.Until, Resets: e.Resets}
}

// LimitLifted is a limit lifting before its time.
type LimitLifted struct {
	Account string
	Limit   int
}

// Moved has a zero Held for a move by choice, or if From only ran out of room
// with no limit reached. Limit is zero unless Held is HeldByLimit.
type Moved struct {
	Session string
	Model   string
	From    string
	To      string
	Reason  string
	Held    Hold
	Limit   int
	// When the hold that forced the move began, which picks out that hold. Zero
	// for any other move.
	HeldSince time.Time
	Dir       string
	Project   string
	Pool      string
}

// Hold is what held a request back on an account. Zero is nothing.
type Hold int

const (
	HeldByLimit Hold = iota + 1
	HeldByReserve
	// HeldByRefusal is the upstream refusing the account's token, or a model
	// family on it.
	HeldByRefusal
	// HeldByRead is the API refusing the last read of the account's usage.
	HeldByRead
)

// Refused has a "" Family if the account's token is refused, which holds back
// every request.
type Refused struct {
	Account string
	Status  int
	Family  string
	Until   time.Time
	Request string
}

// RefusalLifted is a refusal lifting before its time, the token's if Family is
// "". A family's lifts if its request was refused on every account it went out
// on, as that says more of the request than of the accounts.
type RefusalLifted struct {
	Account string
	Family  string
	Request string
}

// ReadHeld comes only as a hold starts. Status is 0 if unknown. Late is a hold
// that a router from before kept in the state file without telling it: it's old
// news, so no notification posts it. Since is then when it began, zero if
// unknown.
type ReadHeld struct {
	Account string
	Refused quota.ReadRefusal
	Status  int
	Late    bool
	Since   time.Time
}

// ForeignToken is Account's token found by a probe to be another
// subscription's. Each finding is told once.
type ForeignToken struct {
	Account string
}

type HealthChanged struct {
	Healthy bool
	Reason  string
}

// ResetsAt is zero if the prime didn't read it.
type Primed struct {
	Account  string
	Window   string
	ResetsAt time.Time
}

type RestartDue struct {
	Reason string
}

type RestartHeld struct {
	Reason  string
	Refusal string
}

// Pinned is a pool's pin if Session is "", and Account is then the first of
// Accounts. Otherwise it's that session's own pin, to Account.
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

// Unpinned is a pool's pin cleared if Session is "", with no Accounts if only
// Force cleared anything. Otherwise it's that session's own pin.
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
func (Paced) event()          {}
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

func hearing(listeners ...func(Event)) func(Event) {
	listeners = slices.DeleteFunc(listeners, func(l func(Event)) bool { return l == nil })
	return func(e Event) {
		for _, hear := range listeners {
			hear(e)
		}
	}
}

type limitMoves struct {
	LimitReached
	moves
}

func newLimitMoves(e LimitReached) *limitMoves {
	m := &limitMoves{LimitReached: e}
	m.Windows = slices.Clone(e.Windows)
	return m
}

// The news of a limit can come after the news of it reached again, so it holds
// until the latest time told.
func (m *limitMoves) join(e LimitReached) {
	l := reachedToo(m.asLimit(), e.asLimit(), score.Later)
	m.Windows, m.Until, m.Resets = l.Windows, l.Until, l.Resets
}

// lifts is asked of "" if windows is empty.
func limitIn(windows []string, lifts func(key string) time.Time) status.Limit {
	if len(windows) == 0 {
		return status.Limit{Until: lifts("")}
	}
	l := status.Limit{Windows: windows}
	for _, key := range windows {
		l.Until = score.Later(l.Until, lifts(key))
	}
	for _, key := range windows {
		if at := lifts(key); at.Before(l.Until) {
			l.Resets = withTime(l.Resets, key, at)
		}
	}
	return l
}

// of is given a zero time for a window only one of the two names.
func reachedToo(l, more status.Limit, of func(l, more time.Time) time.Time) status.Limit {
	both := limitIn(withEach(l.Windows, more.Windows...), func(key string) time.Time { return of(l.LiftsOff(key), more.LiftsOff(key)) })
	both.ID = l.ID
	return both
}

func endedBy(l status.Limit, end time.Time) status.Limit {
	return limitIn(l.Windows, func(key string) time.Time { return score.Earlier(l.LiftsOff(key), end) })
}

func withTime(times map[string]time.Time, key string, at time.Time) map[string]time.Time {
	if times == nil {
		times = make(map[string]time.Time)
	}
	times[key] = at
	return times
}

func withEach(keys []string, more ...string) []string {
	for _, key := range more {
		if !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
	}
	return keys
}

type moves struct {
	sessions, to []string
}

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

// to is "" unless they all went to one account.
func (m *moves) moved() (count int, to string) {
	if len(m.to) == 1 {
		to = m.to[0]
	}
	return len(m.sessions), to
}
