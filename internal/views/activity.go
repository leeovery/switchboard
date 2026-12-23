package views

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/score"
	"github.com/leeovery/switchboard/internal/status"
)

const busyWithin = time.Minute

// Activity is what a session, or its models on an account, is doing.
type Activity struct {
	Doing Doing
	// Chars counts the answer's characters so far while Answering, and is zero
	// till the stream counts any.
	Chars int
	// "" if the stream told of no answer.
	answer string
	// Set only while Refused or Throttled.
	Status int
	// Since is when the request in flight went out, or, if Idle or Ended, when it
	// was last at work. Zero if unknown.
	Since    time.Time
	LastSeen time.Time
	// Stale is a request in flight as the router last listed it before it stopped
	// answering. It's still worded as it was, but never counts as at work now.
	Stale bool
}

type Doing int

const (
	Idle Doing = iota
	Asking
	Answering
	Throttled
	Refused
	Ended
)

func (d Doing) rank() int {
	switch d {
	case Answering:
		return 5
	case Asking:
		return 4
	case Throttled:
		return 3
	case Refused:
		return 2
	case Idle:
		return 1
	}
	return 0
}

func (a Activity) InFlight() bool {
	return a.Doing != Idle && a.Doing != Ended
}

func (a Activity) flying() bool {
	return a.InFlight() && !a.Stale
}

func (a Activity) Busy(now time.Time) bool {
	return a.flying() || now.Sub(a.LastSeen) < busyWithin
}

func (a Activity) Works() bool {
	return a.flying()
}

// Underway, unlike Works, counts a stale request, and not a refused one.
func (a Activity) Underway() bool {
	return a.Doing == Asking || a.Doing == Answering || a.Doing == Throttled
}

func (a Activity) Tokens() int {
	return a.Chars / CharsPerToken
}

func (a Activity) live(s Stream) Activity {
	if t, ok := s.Requests[a.answer]; ok && a.Doing == Answering {
		a.Chars = t.doing().Chars
	}
	return a
}

func (a Activity) inUTC() Activity {
	a.Since, a.LastSeen = a.Since.UTC(), a.LastSeen.UTC()
	return a
}

func (a Activity) with(b Activity) Activity {
	seen := score.Later(a.LastSeen, b.LastSeen)
	switch r, s := a.Doing.rank(), b.Doing.rank(); {
	case s > r, s == r && b.InFlight() && b.Since.After(a.Since):
		a = b
	case s == r && !a.InFlight():
		a.Since = score.Later(a.Since, b.Since)
	}
	a.LastSeen = seen
	return a
}

func busiest(activities []Activity) Activity {
	if len(activities) == 0 {
		return Activity{}
	}
	a := activities[0]
	for _, b := range activities[1:] {
		a = a.with(b)
	}
	return a
}

// A throttling passed on has a first byte too, so it reads as answering.
func (t Told) doing() Activity {
	if !t.InFlight() {
		return Activity{}
	}
	a := Activity{Doing: Asking, Since: t.Sent}
	switch {
	case t.Verdict == VerdictLimited || t.Verdict == VerdictRefused:
		a.Doing, a.Status = Refused, t.Status
	case !t.First.IsZero():
		a.Doing, a.Chars, a.answer = Answering, t.Chars, t.Request
	case t.Verdict == VerdictThrottled:
		a.Doing, a.Status = Throttled, t.Status
	}
	return a
}

func (t Told) busierThan(u Told) bool {
	return cmp.Or(
		cmp.Compare(t.doing().Doing.rank(), u.doing().Doing.rank()),
		t.Sent.Compare(u.Sent),
		strings.Compare(t.Request, u.Request),
	) > 0
}

type heard struct {
	busiest Told
	flying  bool
	last    time.Time
}

func (h heard) doing() Activity {
	a := Activity{Since: h.last, LastSeen: h.last}
	if h.flying {
		a = a.with(h.busiest.doing())
	}
	return a
}

// A Hearing shares a hearing between looks, so nothing reading it may change
// it. Quota checks are left out, as they're no session's work.
type hearing struct {
	live  bool
	seats map[Seat]heard
	sat   map[string][]Seat
	told  map[string][]Told
	named map[string]naming
}

func (s Stream) hear() hearing {
	h := hearing{
		live: s.Live, seats: make(map[Seat]heard), sat: make(map[string][]Seat),
		told: make(map[string][]Told), named: make(map[string]naming),
	}
	for t := range s.known() {
		seat, ok := t.Seat()
		if !ok {
			continue
		}
		got := h.seen(seat, t.Heard)
		if t.InFlight() && (!got.flying || t.busierThan(got.busiest)) {
			got.busiest, got.flying = t, true
		}
		h.seats[seat] = got
		if t.Spends() {
			h.told[t.Session] = append(h.told[t.Session], t)
		}
	}
	for seat, at := range s.Seen {
		h.seats[seat] = h.seen(seat, at)
	}
	for _, seats := range h.sat {
		slices.SortFunc(seats, func(x, y Seat) int {
			return cmp.Or(strings.Compare(x.Model, y.Model), strings.Compare(x.Account, y.Account))
		})
	}
	for id, told := range h.told {
		slices.SortFunc(told, func(a, b Told) int { return cmp.Or(a.Sent.Compare(b.Sent), strings.Compare(a.Request, b.Request)) })
		h.named[id] = naming{}.heard(told)
	}
	return h
}

func (h hearing) seen(seat Seat, at time.Time) heard {
	got, sat := h.seats[seat]
	if !sat {
		h.sat[seat.Session] = append(h.sat[seat.Session], seat)
	}
	got.last = score.Later(got.last, at)
	return got
}

// The listing's requests in flight count only till the stream has told of the
// seat, as the stream's first events don't say when they're all in.
func (h hearing) seat(session string, a status.Assignment) Activity {
	got, told := h.seats[Seat{Session: session, Model: a.Model, Account: a.Account}]
	listed := Activity{Since: a.LastSeen, LastSeen: a.LastSeen}
	if h.live && told {
		return listed.with(got.doing())
	}
	return listed.with(got.doing()).with(listedDoing(a))
}

func listedDoing(a status.Assignment) Activity {
	switch a.InFlight {
	case status.Answering:
		return Activity{Doing: Answering, Since: a.LastSeen, LastSeen: a.LastSeen}
	case status.Asking:
		return Activity{Doing: Asking, Since: a.LastSeen, LastSeen: a.LastSeen}
	}
	return Activity{}
}

func (h hearing) saw(id string, now time.Time) bool {
	if !h.live {
		return false
	}
	return slices.ContainsFunc(h.sat[id], func(k Seat) bool {
		got := h.seats[k]
		return got.flying || now.Before(lapsed(got.last))
	})
}

func (h hearing) session(s status.Session) Activity {
	return busiest(h.at(s.ID, "", s.Assignments))
}

func (h hearing) at(id, account string, goes []status.Assignment) []Activity {
	var activities []Activity
	for _, a := range goes {
		if account == "" || a.Account == account {
			activities = append(activities, h.seat(id, a))
		}
	}
	for _, k := range h.sat[id] {
		placed := slices.ContainsFunc(goes, func(a status.Assignment) bool { return a.Model == k.Model && a.Account == k.Account })
		if !placed && (account == "" || k.Account == account) {
			activities = append(activities, h.seats[k].doing())
		}
	}
	return activities
}
