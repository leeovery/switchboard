package views

import (
	"iter"
	"maps"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/ledger"
)

// The stream's characters give both an answer's estimated tokens and its "characters".
const CharsPerToken = 4

// The zero Stream hears nothing. Its map and moves are copied before any change.
type Stream struct {
	// Set from when the stream opens until the watch forgets what it told.
	Live bool
	// In flight, or ended or lost and kept till the ledger's tail reads its line, or an hour past
	// last hearing for one with none.
	Requests map[string]Told
	// So a request whose line takes over never changes when its seat was last seen, nor since when
	// it's idle.
	Seen map[Seat]time.Time
	// A move says what brought a model until the model has a line of its own. Only one no listing
	// has shown done puts the model where it went.
	Moves []Moved
	// nil where each look hears it afresh.
	heard *Hearing
}

func (s Stream) unlisted() []Moved {
	return slices.DeleteFunc(slices.Clone(s.Moves), func(m Moved) bool { return m.Listed })
}

type Told struct {
	Request             string
	Session, Dir, Model string
	// The account it went out on last, or the one its client's answer came from.
	Account string
	// "" where it carries none.
	Prompt, Class, AgentID string
	// Neither spends quota.
	Check, Count bool
	// First is since it last went out.
	Sent, First time.Time
	// Zero while none has been counted.
	Chars int
	// Since it last went out.
	Verdict Verdict
	// Zero where its client went first.
	Status int
	Broken bool
	Ended  time.Time
	// Lost: in flight when the watch forgot the stream, and not told of since.
	Lost  bool
	Heard time.Time
}

type Verdict int

const (
	VerdictLimited Verdict = iota + 1
	VerdictThrottled
	VerdictRefused
)

type Moved struct {
	Request, Session, Model string
	From, To, Reason        string
	At                      time.Time
	Listed                  bool
}

// An answer's streaming aside, which a row in flight counts on as it's drawn (RequestRow.Live).
func (s Stream) SameRows(o Stream) bool {
	return s.Live == o.Live && slices.Equal(s.Moves, o.Moves) && maps.EqualFunc(s.Requests, o.Requests, Told.SameRow) && maps.Equal(s.Seen, o.Seen)
}

type Seat struct {
	Session, Model, Account string
}

func (t Told) Seat() (Seat, bool) {
	session := t.countedSession()
	return Seat{Session: session, Model: t.Model, Account: t.Account}, session != ""
}

func (t Told) SameRow(o Told) bool {
	t.Chars, t.Heard, o.Chars, o.Heard = 0, time.Time{}, 0, time.Time{}
	return t == o
}

// A status of 0 means the client went first. A request the router cut off looks the same till its
// line says.
func (t Told) ending() ledger.Ending {
	return ledger.Ending{Status: t.Status, Canceled: t.Status == 0, Broken: t.Broken}
}

func (t Told) InFlight() bool {
	return t.Ended.IsZero() && !t.Lost
}

func (t Told) Spends() bool {
	return !t.Check && !t.Count
}

func (t Told) countedSession() string {
	if t.Check {
		return ""
	}
	return t.Session
}

// The router chooses an account as a request arrives, moments before it goes upstream, longer for a
// slow body.
const arrivesWithin = time.Minute

// The stream tells when a request went upstream, not when it arrived, so this is the earliest day
// its line may be filed on. One sent within arrivesWithin after midnight gives the day before.
func (t Told) FiledOn() (LedgerDay, bool) {
	if t.Sent.IsZero() {
		return LedgerDay{}, false
	}
	return Today(t.Sent.Add(-arrivesWithin)), true
}

func (t Told) FiledSurely() bool {
	day, ok := t.FiledOn()
	return ok && Today(t.Sent).Date == day.Date
}

// Two days where the sending can't say which.
func (t Told) linedOn() []LedgerDay {
	filed, ok := t.FiledOn()
	switch {
	case !ok:
		return nil
	case t.FiledSurely():
		return []LedgerDay{filed}
	}
	return []LedgerDay{filed, toldOn(t)}
}

func (t Told) FiledAs(l *ledger.Line) bool {
	return t.filedAs(flightOf(l))
}

func (t Told) filedAs(f flight) bool {
	return f.is(t.Request, t.Sent)
}

// A page is built of this alone, so another session's telling doesn't rebuild it.
func (s Stream) Of(session string) Stream {
	of := Stream{Live: s.Live}
	for id, t := range s.Requests {
		if t.Session != session {
			continue
		}
		if of.Requests == nil {
			of.Requests = make(map[string]Told)
		}
		of.Requests[id] = t
	}
	for k, at := range s.Seen {
		if k.Session != session {
			continue
		}
		if of.Seen == nil {
			of.Seen = make(map[Seat]time.Time)
		}
		of.Seen[k] = at
	}
	for _, m := range s.Moves {
		if m.Session == session {
			of.Moves = append(of.Moves, m)
		}
	}
	return of
}

// While s isn't live, a request in flight in it is unknown: the watch keeps what s told as it
// stood.
func (s Stream) known() iter.Seq[Told] {
	return func(yield func(Told) bool) {
		for _, t := range s.Requests {
			if (s.Live || !t.InFlight()) && !yield(t) {
				return
			}
		}
	}
}

// A sending once told stands, so a row stays where it sat in flight as its line fills it in.
func (s Stream) sentOf(f flight) (time.Time, bool) {
	t, told := s.Requests[f.request]
	if !told || !t.filedAs(f) {
		return time.Time{}, false
	}
	return t.Sent, true
}
