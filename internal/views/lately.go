package views

import (
	"cmp"
	"slices"
	"strconv"
	"time"

	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
)

type Sentence struct {
	ID          int
	At          time.Time
	Kind        string
	Well        bool
	Full, Short Said
}

type Said struct {
	Subject, Words, Object, Rest status.Words
}

func (s Said) String() string {
	return slices.Concat(s.Subject, s.Words, s.Object, s.Rest).String()
}

func Lately(m status.Moment, n int, dirs SessionDirs) []Sentence {
	return toldFrom(m, given(m), n, overview, dirs)
}

type side struct {
	tells func(e status.Event) bool
	tell  func(t latelyTeller, e status.Event, f eventFact) (kind string, full, short Said)
}

func InLately(kind string) bool {
	_, ok := latelyTellers[kind]
	return ok
}

var overview = side{
	tells: func(e status.Event) bool { return InLately(e.Kind) },
	tell: func(t latelyTeller, e status.Event, f eventFact) (string, Said, Said) {
		full, short := latelyTellers[e.Kind](t, e, f)
		return e.Kind, full, short
	},
}

func given(m status.Moment) []Event {
	events := make([]Event, len(m.Events))
	for i, e := range m.Events {
		events[i] = Event{Key: EventKey{ID: e.ID}, Event: e}
	}
	return events
}

func toldFrom(m status.Moment, events []Event, n int, from side, dirs SessionDirs) []Sentence {
	var told []Event
	for _, e := range events {
		if from.tells(e.Event) {
			told = append(told, e)
		}
	}
	t, facts := latelyTeller{now: m.Now, dirs: dirs}, latelyFacts(m, events)
	shown := unfolded(told, n)
	sentences := make([]Sentence, len(shown))
	for i, e := range shown {
		kind, full, short := from.tell(t, e.Event, facts[e.Key.same()])
		sentences[i] = Sentence{ID: e.Key.ID, At: e.Event.At, Kind: kind, Well: wellAgain(e.Event), Full: full, Short: short}
	}
	return sentences
}

// The facts build on each other, so events go in as the routers told them, by
// run and id, not newest first.
func latelyFacts(m status.Moment, events []Event) map[eventKey]eventFact {
	told := slices.SortedFunc(slices.Values(events), func(a, b Event) int {
		return cmp.Or(a.Key.Run.Compare(b.Key.Run), cmp.Compare(a.Key.ID, b.Key.ID))
	})
	facts := eventFacts{name: m.NameOf, holds: holdLifts(events)}
	byKey := make(map[eventKey]eventFact, len(told))
	for _, e := range told {
		byKey[e.Key.same()] = facts.told(e)
	}
	return byKey
}

// A move whose line is too old to show shows itself, which can push another
// line off, so it loops till nothing changes.
func unfolded(events []Event, n int) []Event {
	alone := make(map[eventKey]bool)
	for {
		var kept []Event
		lines := make(map[eventKey]bool)
		for _, e := range events {
			if len(kept) >= n {
				break
			}
			if into, ok := lineOf(e); ok && !alone[into] {
				continue
			}
			kept, lines[e.Key.same()] = append(kept, e), true
		}
		more := false
		for _, e := range events {
			if into, ok := lineOf(e); ok && !alone[into] && !lines[into] {
				alone[into], more = true, true
			}
		}
		if !more {
			return kept
		}
	}
}

func lineOf(e Event) (eventKey, bool) {
	into := foldedInto(e.Event)
	return EventKey{Run: e.Key.Run, ID: into}.same(), into != 0
}

// A router from before forced_by gives a limit's moves the limit's id alone.
func foldedInto(e status.Event) int {
	if e.Kind != status.EventMoved {
		return 0
	}
	return cmp.Or(e.ForcedBy, e.Limit)
}

type latelyTeller struct {
	now  time.Time
	dirs SessionDirs
}

// A pace told is left out: it befell no account, and one an hour from each long
// session would crowd out what did.
var latelyTellers = map[string]func(t latelyTeller, e status.Event, f eventFact) (full, short Said){
	status.EventStarted:  latelyTeller.started,
	status.EventMoved:    latelyTeller.moved,
	status.EventPressure: latelyTeller.pressured,
	status.EventCap:      latelyTeller.held,
	status.EventLimit:    latelyTeller.held,
	status.EventRefused:  latelyTeller.held,
	status.EventHeld:     latelyTeller.held,
	status.EventForeign:  latelyTeller.disowned,
	status.EventPrimed:   latelyTeller.befallen,
	status.EventRoom:     latelyTeller.befallen,
	status.EventPin:      latelyTeller.pinned,
	status.EventAuto:     latelyTeller.unpinned,
	status.EventRestart:  latelyTeller.restarting,
	status.EventHealth:   latelyTeller.turned,
}

func (t latelyTeller) started(e status.Event, f eventFact) (Said, Said) {
	s := Said{Subject: t.session(e), Words: clause(" started on "), Object: account(e.Account), Rest: t.startedWhy(e, f, false)}
	return s, s
}

func (t latelyTeller) startedWhy(e status.Event, f eventFact, saysBest bool) status.Words {
	switch prose.Clean(e.Reason) {
	case "", status.ReasonNew:
		if saysBest {
			return clause(", the best")
		}
		return nil
	case status.ReasonPinned, status.ReasonPoolPin, status.ReasonGlobalPin:
		return clause(", as pinned")
	}
	return slices.Concat(clause(": "), status.EventWords(e.Reason, t.facts(f, "", e.Account)))
}

func (t latelyTeller) moved(e status.Event, f eventFact) (Said, Said) {
	words := status.Words{status.Plain(" moved "), status.Named(e.From), status.Plain(" → "), status.Named(e.To)}
	why := status.EventWords(e.Reason, t.facts(f, e.From, e.To))
	if why.String() != "" {
		words = append(words, status.Plain(": "))
	}
	before, object, after := atAccount(why)
	s := Said{Subject: t.session(e), Words: slices.Concat(words, before), Object: object, Rest: after}
	return s, s
}

func (t latelyTeller) pressured(e status.Event, f eventFact) (Said, Said) {
	full := Said{Subject: account(e.Account), Words: clause(" came under pressure")}
	short := Said{Subject: account(e.Account), Words: clause(" under pressure")}
	if e.Until.IsZero() {
		return full, short
	}
	out := clause("~" + prose.Befell(t.now, e.Until))
	full.Words = clause(" came under pressure: its " + firstOr(f.windows, "window") + " runs out ")
	short.Words = clause(" under pressure: out ")
	full.Object, short.Object = out, out
	return full, short
}

func (t latelyTeller) held(e status.Event, f eventFact) (Said, Said) {
	full, short := befell(e, f, t.now)
	return heldBack(account(e.Account), e, f, " "+full, false), heldBack(account(e.Account), e, f, " "+short, true)
}

func (latelyTeller) disowned(e status.Event, _ eventFact) (Said, Said) {
	who := account(e.Account)
	return Said{Subject: who, Words: clause(prose.ForeignTokenAfterName)}, Said{Subject: who, Words: clause(": " + prose.ForeignTokenShort)}
}

func (t latelyTeller) befallen(e status.Event, f eventFact) (Said, Said) {
	full, short := befell(e, f, t.now)
	return Said{Subject: account(e.Account), Words: clause(" " + full)}, Said{Subject: account(e.Account), Words: clause(" " + short)}
}

func befell(e status.Event, f eventFact, now time.Time) (full, short string) {
	switch e.Kind {
	case status.EventCap:
		return "reached its cap", status.AtCap
	case status.EventLimit:
		return "reached its " + prose.ListOf(f.windows, "limit"), status.AtLimit
	case status.EventRefused:
		answer := status.RefusalAnswer(e.Status, e.Family)
		return answer, answer
	case status.EventHeld:
		return holdSaid(e, f, e.At.In(now.Location())), "held"
	case status.EventPrimed:
		return "primed: " + its(f.windows, "its window") + " started", "primed"
	case status.EventRoom:
		if said := roomSaid(e, f); said != "" {
			return OpenAgain + ": " + said, OpenAgain
		}
		return OpenAgain, OpenAgain
	}
	return "", ""
}

func (t latelyTeller) pinned(e status.Event, _ eventFact) (Said, Said) {
	who, accounts := "new sessions go to ", pinnedTo(e)
	switch {
	case e.Session != "":
		who, accounts = t.session(e).String()+" goes to ", account(e.Account)
	case e.Move:
		who = "new and running sessions go to "
	}
	full := Said{Subject: clause("pin"), Words: clause(" set by hand: " + who), Object: accounts}
	short := Said{Subject: clause("pin"), Words: clause(" set: " + who), Object: accounts}
	return full, short
}

func (t latelyTeller) unpinned(e status.Event, _ eventFact) (Said, Said) {
	who := clause("new sessions")
	if e.Session != "" {
		who = t.session(e)
	}
	s := Said{Subject: who, Words: clause(" back to auto")}
	return s, s
}

func (latelyTeller) restarting(e status.Event, _ eventFact) (Said, Said) {
	s := Said{Subject: clause("restart"), Words: clause(" " + restartSaid(e))}
	return s, s
}

func (latelyTeller) turned(e status.Event, _ eventFact) (Said, Said) {
	s := Said{Subject: clause("the router"), Words: clause(" is healthy again")}
	if reason := prose.Clean(e.Reason); reason != "" {
		s.Words = clause(" turned unhealthy: " + reason)
	}
	return s, s
}

func (t latelyTeller) facts(f eventFact, from, to string) status.Facts {
	return status.Facts{From: from, To: to, Until: f.runsOut, Now: t.now}
}

func heldBack(subject status.Words, e status.Event, f eventFact, what string, short bool) Said {
	s := Said{Subject: subject, Words: clause(what)}
	if f.moved == 0 {
		return s
	}
	count := prose.SessionCount(f.moved)
	if short {
		count = strconv.Itoa(f.moved)
	}
	to := status.Words{status.Plain("other accounts")}
	if f.to != "" {
		to = status.Words{status.Named(f.to)}
	}
	s.Words = clause(what + ": ")
	s.Object = clause(count)
	s.Rest = slices.Concat(clause(" moved to "), to)
	return s
}

func atAccount(words status.Words) (before, account, after status.Words) {
	i := slices.IndexFunc(words, func(p status.Part) bool { return p.Kind == status.PartAccount })
	if i < 0 {
		return words, nil, nil
	}
	return words[:i], words[i : i+1], words[i+1:]
}

func pinnedTo(e status.Event) status.Words {
	return joined(pinnedNames(e), prose.And)
}

func pinnedNames(e status.Event) []string {
	if names := cleaned(e.Accounts); len(names) > 0 {
		return names
	}
	return cleaned([]string{e.Account})
}

func (t latelyTeller) session(e status.Event) status.Words {
	return sessionNamed(e.Session, t.dirs.of(e))
}
