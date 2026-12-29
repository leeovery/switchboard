package views

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/pace"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
)

// EventLine is an event as the Log's Events, LATELY and events tell it.
type EventLine struct {
	Kind    string
	Account status.Words
	What    status.Words
}

var kindWords = map[string]string{status.EventRoom: "open"}

func KindWord(kind string) string {
	if word, ok := kindWords[kind]; ok {
		return word
	}
	return prose.Clean(kind)
}

var restartWords = map[string]string{
	status.RestartForConfig:  "the config changed",
	status.RestartForUpgrade: "switchboard upgraded",
	status.RestartForZone:    "the time zone changed",
}

var setFrom = map[string]string{"cli": "the command line", "dashboard": "the dashboard"}

// The router clears a pin itself only as the pools change.
const (
	byRouter        = "router"
	clearedByRouter = "the router, as the pools changed"
)

func setBy(by string) string {
	if by == byRouter {
		return ", cleared by " + clearedByRouter
	}
	if from, ok := setFrom[by]; ok {
		return ", set from " + from
	}
	return ""
}

func restartWhy(reason string) string {
	reason = prose.Clean(reason)
	if words, ok := restartWords[reason]; ok {
		return words
	}
	return reason
}

func restartSaid(e status.Event) string {
	if held := restartHeld(e); held != "" {
		return "put off: " + held
	}
	if reason := restartWhy(e.Reason); reason != "" {
		return "due: " + reason
	}
	return "due"
}

func restartHeld(e status.Event) string {
	return prose.Clean(e.Held)
}

func forced(e status.Event, f eventFact) string {
	switch {
	case !e.Force:
		return ""
	case f.pool == "":
		return ", every session's own pin cleared too"
	default:
		return ", the own pins of " + prose.Pool(f.pool) + "'s sessions cleared too"
	}
}

// Telling tells events oldest first, its facts worked out over those told
// before. The zero value works. Not safe for concurrent use.
type Telling struct {
	facts eventFacts
}

func NewTelling(window func(key string) string) *Telling {
	return &Telling{facts: eventFacts{name: window}}
}

func (t *Telling) NamingPools(label func(id string) string) *Telling {
	t.facts.pool = label
	return t
}

// pairing is for events all read before any is told. Told one at a time, a hold
// is known to have lifted only if the router ended it.
func (t *Telling) pairing(events []Event) *Telling {
	t.facts.holds = holdLifts(events)
	return t
}

func (t *Telling) tell(read Event, now time.Time) (EventLine, eventFact) {
	e := read.Event
	at := e.At.In(now.Location())
	fact := t.facts.told(read)
	line := EventLine{Kind: KindWord(e.Kind)}
	if tell, ok := tellers[e.Kind]; ok {
		line.Account, line.What = tell(e, fact, at)
	} else {
		line.Account, line.What = account(e.Account), clause(prose.Clean(e.Reason))
	}
	return line, fact
}

func wellAgain(e status.Event) bool {
	return e.Kind == status.EventHealth && prose.Clean(e.Reason) == ""
}

var tellers = map[string]func(e status.Event, f eventFact, at time.Time) (account, what status.Words){
	status.EventStarted:  loggedStart,
	status.EventMoved:    loggedMove,
	status.EventPressure: loggedPressure,
	status.EventCap:      loggedCap,
	status.EventLimit:    loggedLimit,
	status.EventRefused:  loggedRefusal,
	status.EventHeld:     loggedHold,
	status.EventForeign:  loggedForeign,
	status.EventPrimed:   loggedPrime,
	status.EventRoom:     loggedRoom,
	status.EventPin:      loggedPin,
	status.EventAuto:     loggedAuto,
	status.EventRestart:  loggedRestart,
	status.EventHealth:   loggedHealth,
	status.EventPaced:    loggedPace,
}

func loggedStart(e status.Event, _ eventFact, _ time.Time) (status.Words, status.Words) {
	return account(e.Account), nil
}

func loggedMove(e status.Event, f eventFact, at time.Time) (status.Words, status.Words) {
	moves := status.Words{status.Named(e.From), status.Plain(" → "), status.Named(e.To)}
	facts := status.Facts{From: e.From, To: e.To, Until: f.runsOut, Now: at}
	return moves, status.EventWords(e.Reason, facts)
}

func loggedPressure(e status.Event, f eventFact, at time.Time) (status.Words, status.Words) {
	what := "under pressure"
	if !e.Until.IsZero() {
		what = "its " + firstOr(f.windows, "window") + " to run out at " + prose.Dated(at, e.Until)
	}
	return account(e.Account), clause(what)
}

func loggedCap(e status.Event, f eventFact, _ time.Time) (status.Words, status.Words) {
	what := clause(its(f.windows, "its window"))
	if e.Reserve > 0 {
		what = status.Words{status.Use(prose.Percent(capUse(e))), status.Plain(" of " + what.String())}
	}
	return account(e.Account), append(what, moving(f, true)...)
}

func capUse(e status.Event) float64 {
	return 1 - e.Reserve
}

func loggedLimit(e status.Event, f eventFact, at time.Time) (status.Words, status.Words) {
	said := make([]string, len(f.lifts))
	for i, l := range f.lifts {
		said[i] = its(l.windows, "its limit") + till(l.at, at)
	}
	return account(e.Account), append(clause(strings.Join(said, ", and ")), moving(f, false)...)
}

func loggedRefusal(e status.Event, f eventFact, at time.Time) (status.Words, status.Words) {
	what := "its token refused"
	if e.Family != "" {
		what = "its " + prose.Clean(e.Family) + " requests refused"
	}
	if e.Status != 0 {
		what += " (" + strconv.Itoa(e.Status) + ")"
	}
	return account(e.Account), append(clause(what+till(e.Until, at)), moving(f, false)...)
}

func loggedHold(e status.Event, f eventFact, at time.Time) (status.Words, status.Words) {
	what := holdCause(e)
	if e.Status != 0 {
		what += " (" + strconv.Itoa(e.Status) + ")"
	}
	return account(e.Account), append(clause(what+heldTill(f.lifted, at)), moving(f, true)...)
}

func holdCause(e status.Event) string {
	return prose.Clean(e.Reason)
}

func holdSaid(e status.Event, f eventFact, at time.Time) string {
	said := "held"
	if cause := holdCause(e); cause != "" {
		said += " (" + cause + ")"
	}
	return said + heldTill(f.lifted, at)
}

const holdsTill = "a read comes back clean"

func liftedSaid(e status.Event) string {
	if cause := holdCause(e); cause != "" {
		return "lifted (" + cause + ")"
	}
	return ""
}

func loggedForeign(e status.Event, _ eventFact, _ time.Time) (status.Words, status.Words) {
	return account(e.Account), clause(prose.ForeignToken)
}

func loggedPrime(e status.Event, f eventFact, at time.Time) (status.Words, status.Words) {
	what := its(f.windows, "its window") + " started"
	if !e.Until.IsZero() {
		what += ", resets at " + prose.Dated(at, e.Until)
	}
	return account(e.Account), clause(what)
}

func loggedRoom(e status.Event, f eventFact, _ time.Time) (status.Words, status.Words) {
	return account(e.Account), clause(roomSaid(e, f))
}

func roomSaid(e status.Event, f eventFact) string {
	var said []string
	if lifted := liftedSaid(e); lifted != "" {
		said = append(said, "hold "+lifted)
	}
	if len(f.windows) > 0 {
		said = append(said, its(f.windows, "")+" reset")
	}
	return strings.Join(said, ", ")
}

func loggedPin(e status.Event, f eventFact, _ time.Time) (status.Words, status.Words) {
	if e.Session != "" {
		return account(e.Account), clause("this session goes there" + setBy(e.By))
	}
	what := "new sessions go there"
	if e.Move {
		what = "new and running sessions go there"
	}
	return pinAccounts(e), clause(what + forced(e, f) + setBy(e.By))
}

func loggedAuto(e status.Event, f eventFact, _ time.Time) (status.Words, status.Words) {
	who, from := "new sessions back", e.Accounts
	if e.Session != "" {
		who, from = "this session back", []string{e.Account}
	}
	what := status.Words{status.Plain(who)}
	if names := cleaned(from); len(names) > 0 {
		what = append(what, status.Plain(" from "))
		what = append(what, joined(names, prose.And)...)
	}
	return nil, append(what, status.Plain(" to the router's choice"+forced(e, f)+setBy(e.By)))
}

func loggedRestart(e status.Event, _ eventFact, _ time.Time) (status.Words, status.Words) {
	return nil, clause(restartSaid(e))
}

func loggedHealth(e status.Event, _ eventFact, _ time.Time) (status.Words, status.Words) {
	if reason := prose.Clean(e.Reason); reason != "" {
		return nil, clause("unhealthy: " + reason)
	}
	return nil, clause("healthy again")
}

func loggedPace(e status.Event, _ eventFact, _ time.Time) (status.Words, status.Words) {
	return nil, clause(paceTold(e) + ", from " + percentOfAnAccount(e.Used) + " to " + accountAnHour(e.ComeTo))
}

func paceTold(e status.Event) string {
	if e.Advice == pace.AdviceRoom {
		return "told there's room"
	}
	return "told to ease off"
}

func percentOfAnAccount(share float64) string {
	return prose.Points(share) + "%"
}

func accountAnHour(share float64) string {
	return percentOfAnAccount(share) + " of an account an hour"
}

func moving(f eventFact, asTheyCome bool) status.Words {
	if f.moved == 0 {
		return nil
	}
	w := status.Words{status.Plain(": its session moves to ")}
	where, as := "another account", " as its next request comes"
	if f.moved > 1 {
		w = slices.Concat(status.Words{status.Plain(": its ")}, CountedWords(f.moved, "session"), status.Words{status.Plain(" move to ")})
		where, as = "other accounts", " as their next requests come"
	}
	if f.to != "" {
		w = append(w, status.Named(f.to))
	} else {
		w = append(w, status.Plain(where))
	}
	if asTheyCome {
		w = append(w, status.Plain(as))
	}
	return w
}

func its(names []string, none string) string {
	if len(names) == 0 {
		return none
	}
	return "its " + prose.ListOf(names, "window")
}

func till(until, at time.Time) string {
	return clauseAfter(status.Till(at, until))
}

func heldTill(lifted, at time.Time) string {
	return clauseAfter(status.HeldTill(at, lifted))
}

func clauseAfter(said string) string {
	if said == "" {
		return ""
	}
	return ", " + said
}

func pinAccounts(e status.Event) status.Words {
	return joined(pinnedNames(e), ", ")
}

func joined(names []string, last string) status.Words {
	var w status.Words
	for i, name := range names {
		if joiner := prose.Joiner(i, len(names), last); joiner != "" {
			w = append(w, status.Plain(joiner))
		}
		w = append(w, status.Named(name))
	}
	return w
}

func cleaned(ids []string) []string {
	var names []string
	for _, id := range ids {
		if name := prose.Clean(id); name != "" {
			names = append(names, name)
		}
	}
	return names
}

func account(id string) status.Words {
	if prose.Clean(id) == "" {
		return nil
	}
	return status.Words{status.Named(id)}
}

func clause(text string) status.Words {
	if text == "" {
		return nil
	}
	return status.Words{status.Plain(text)}
}

func firstOr(names []string, none string) string {
	if len(names) == 0 {
		return none
	}
	return names[0]
}
