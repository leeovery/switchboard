package views

import (
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
)

// AccountLately is Detail's LATELY for one account, or for every account if id
// is "", newest first.
func AccountLately(m status.Moment, id string, n int, dirs SessionDirs) []Sentence {
	return toldFrom(m, given(m), n, sideOf(id), dirs)
}

// AccountLatelyTo is AccountLately as it stood at until, worded at m's Now.
// held is oldest first, as ReadLatelyTo reads it.
func AccountLatelyTo(m status.Moment, held []Event, id string, until time.Time, n int, dirs SessionDirs) []Sentence {
	since, of := latelyFrom(until), sideOf(id)
	within := side{tells: func(e status.Event) bool { return !e.At.Before(since) && of.tells(e) }, tell: of.tell}
	var newest []Event
	for _, e := range slices.Backward(held) {
		if e.Event.At.Before(until) {
			newest = append(newest, e)
		}
	}
	return toldFrom(m, newest, n, within, dirs)
}

// A pool's events are filtered only after stoodAt: a move recorded in another
// pool still counts in the event that forced it, as the router counted it.
func ReadLatelyTo(filed Events, until time.Time) []Event {
	whole, shows := filteredBy(filed)
	stood := stoodAt(readBetween(whole, latelyFrom(until).Add(-FactsReach), until).Events(), until)
	return slices.DeleteFunc(stood, func(e Event) bool { return !shows(e.Event) })
}

func sideOf(id string) side {
	if id == "" {
		return everyAccount
	}
	return accountSide{id: id}.side()
}

var unnamed = []string{status.EventAuto, status.EventRestart, status.EventHealth}

var everyAccount = side{
	tells: func(e status.Event) bool { return overview.tells(e) && !slices.Contains(unnamed, e.Kind) },
	tell: func(t latelyTeller, e status.Event, f eventFact) (string, Said, Said) {
		kind, full, _ := overview.tell(t, e, f)
		if e.Kind == status.EventStarted {
			full.Rest = t.startedWhy(e, f, true)
		}
		return kind, full, full
	},
}

type accountSide struct {
	id string
}

func (s accountSide) side() side {
	return side{tells: s.tells, tell: s.tell}
}

func (s accountSide) tells(e status.Event) bool {
	switch e.Kind {
	case status.EventStarted, status.EventPressure, status.EventForeign, status.EventPrimed, status.EventRoom:
		return e.Account == s.id
	case status.EventCap, status.EventLimit, status.EventRefused, status.EventHeld:
		return e.Account == s.id || s.cameFrom(e)
	case status.EventMoved:
		return e.To == s.id
	case status.EventPin:
		return s.pinned(e)
	}
	return false
}

func (s accountSide) cameFrom(e status.Event) bool {
	return e.Account != s.id && e.To == s.id && e.Count > 0
}

func (s accountSide) pinned(e status.Event) bool {
	if e.Session != "" {
		return e.Account == s.id
	}
	return slices.Contains(pinnedNames(e), s.id)
}

func (s accountSide) tell(t latelyTeller, e status.Event, f eventFact) (string, Said, Said) {
	kind, said := s.told(t, e, f)
	return kind, said, said
}

func (s accountSide) told(t latelyTeller, e status.Event, f eventFact) (string, Said) {
	switch e.Kind {
	case status.EventStarted:
		return e.Kind, Said{Subject: t.session(e), Words: clause(" started here"), Rest: t.startedWhy(e, f, true)}
	case status.EventMoved:
		return e.Kind, t.cameHere(e, f)
	case status.EventPressure:
		return e.Kind, t.pressedHere(e)
	case status.EventCap, status.EventLimit, status.EventRefused, status.EventHeld:
		if s.cameFrom(e) {
			return status.EventMoved, cameFromHeld(e, f, t.now)
		}
		full, _ := befell(e, f, t.now)
		return e.Kind, heldBack(nil, e, f, full, false)
	case status.EventPin:
		return e.Kind, s.pinnedHere(t, e)
	case status.EventForeign:
		return e.Kind, Said{Words: clause(prose.ForeignToken)}
	}
	full, _ := befell(e, f, t.now)
	return e.Kind, Said{Words: clause(full)}
}

func (t latelyTeller) cameHere(e status.Event, f eventFact) Said {
	said := Said{Subject: t.session(e), Words: clause(" came from "), Object: account(e.From)}
	if why := status.EventWords(e.Reason, t.facts(f, e.From, e.To)); why.String() != "" {
		said.Rest = slices.Concat(clause(": "), why)
	}
	return said
}

func (t latelyTeller) pressedHere(e status.Event) Said {
	if e.Until.IsZero() {
		return Said{Words: clause("came under pressure")}
	}
	return Said{Words: clause("came under pressure: out "), Object: clause("~" + prose.Befell(t.now, e.Until)), Rest: clause(" at this pace")}
}

func cameFromHeld(e status.Event, f eventFact, now time.Time) Said {
	what, _ := befell(e, f, now)
	return Said{Subject: clause(prose.SessionCount(f.moved)), Words: clause(" came from "), Object: account(e.Account),
		Rest: slices.Concat(clause(": "), account(e.Account), clause(" "+what))}
}

func (s accountSide) pinnedHere(t latelyTeller, e status.Event) Said {
	if e.Session != "" {
		return Said{Subject: t.session(e), Words: clause(" pinned here, by hand")}
	}
	others := slices.DeleteFunc(pinnedNames(e), func(name string) bool { return name == s.id })
	if len(others) == 0 {
		return Said{Words: clause("pinned here, by hand")}
	}
	return Said{Words: clause("pinned with "), Object: joined(others, prose.And), Rest: clause(", by hand")}
}
