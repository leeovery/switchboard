package views

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
)

// EventLine is an event as the Log's Events and LATELY tell it, and events
// prints it: the kind's word, the account it befell and what happened, the
// accounts each names apart, as status.Words part them.
type EventLine struct {
	// Kind is the kind's word, as KindWord gives it.
	Kind string
	// Account is the account it befell: a move's "work → side", a pin's
	// accounts joined with ", ", and none for routing given back to the
	// router, a restart or the router's health.
	Account status.Words
	// What is what happened, in the Log's words, as "its 5-hour window,
	// till 23:58: its session moves to side".
	What status.Words
}

// kindWords are the Log's words for the kinds the router names otherwise.
var kindWords = map[string]string{status.EventRoom: "open"}

// KindWord is the word the Log's Events, its panel and events name the kind
// of event given by: the router's own, cleaned, but "open" for its room,
// room again; a kind from a later router, as it's given, cleaned.
func KindWord(kind string) string {
	if word, ok := kindWords[kind]; ok {
		return word
	}
	return prose.Clean(kind)
}

// restartWords are why a restart fell due, in the Log's words.
var restartWords = map[string]string{
	status.RestartForConfig:  "the config changed",
	status.RestartForUpgrade: "switchboard upgraded",
	status.RestartForZone:    "the time zone changed",
}

// setFrom says where a pin was set or cleared from by hand, by who did it, as
// an event's By gives it, in the Log's words.
var setFrom = map[string]string{"cli": "the command line", "dashboard": "the dashboard"}

// byRouter is the By of a pin the router cleared itself, which it does only
// as the pools change, dropping one whose accounts have all left its pool,
// or whose pool is gone, or one a later pin holds over as two come to be one
// pool's; and clearedByRouter says so, in the Log's words.
const (
	byRouter        = "router"
	clearedByRouter = "the router, as the pools changed"
)

// setBy says who set or cleared a pin, as an event's By gives it, after
// what was set: ", set from the command line", as setFrom has it, or ",
// cleared by the router, as the pools changed"; nothing for anyone else, or
// no one.
func setBy(by string) string {
	if by == byRouter {
		return ", cleared by " + clearedByRouter
	}
	if from, ok := setFrom[by]; ok {
		return ", set from " + from
	}
	return ""
}

// restartWhy is why a restart fell due, in the Log's words, as "the config
// changed": a reason it has no words for as the router gives it, cleaned.
func restartWhy(reason string) string {
	reason = prose.Clean(reason)
	if words, ok := restartWords[reason]; ok {
		return words
	}
	return reason
}

// restartSaid says what befell a restart, the event e, in the Log's words: it
// fell due, and why, as "due: the config changed"; or it's put off, its
// binary refusing to start, and why it refuses, as "put off: invalid config".
func restartSaid(e status.Event) string {
	if held := restartHeld(e); held != "" {
		return "put off: " + held
	}
	if reason := restartWhy(e.Reason); reason != "" {
		return "due: " + reason
	}
	return "due"
}

// restartHeld is why the binary refuses to start, as it said, which held the
// restart, the event e, cleaned: "" for a restart falling due.
func restartHeld(e status.Event) string {
	return prose.Clean(e.Held)
}

// forced says a pool's pin set or cleared with force cleared the own pins
// of its sessions too, naming the pool where there are several, as the
// event's fact f has it, else every session's: nothing of one without.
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

// Telling tells the router's events as their lines, oldest first, as they're
// read, working out their facts over those it tells as eventFacts do: so a
// move whose choice passed an account over under pressure says when that
// account's latest pressure event told said it runs out. Its zero value
// names a window as status.NameOfKey does. A Telling isn't safe for
// concurrent use.
type Telling struct {
	facts eventFacts
}

// NewTelling returns a Telling that names a window by its key as window
// does, as "5-hour" or "Week", with no event told yet.
func NewTelling(window func(key string) string) *Telling {
	return &Telling{facts: eventFacts{name: window}}
}

// NamingPools has t name the pool whose sessions' own pins a pin set or
// cleared with force cleared, by the label label gives it by its id, as
// where the events may be of several pools; nil, as where they're of one
// pool's alone, names none, the pin clearing every session's. It returns t.
func (t *Telling) NamingPools(label func(id string) string) *Telling {
	t.facts.pool = label
	return t
}

// pairing has t tell each hold of events with its lift, as holdLifts pairs
// them, where they're all read before any is told: told one at a time, a
// hold is known to have lifted only as the router ended it. It returns t.
func (t *Telling) pairing(events []Event) *Telling {
	t.facts.holds = holdLifts(events)
	return t
}

// tell is the event e's line, its times in now's time zone, as the Log's
// Events has it, and its facts, worked out over the events told before it.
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

// wellAgain reports whether e tells of the router's health well again,
// which its mark is coloured apart for, LATELY's and the Log's alike.
func wellAgain(e status.Event) bool {
	return e.Kind == status.EventHealth && prose.Clean(e.Reason) == ""
}

// tellers tell an event of each kind the Log knows, its facts given: its
// account, and what happened, its times shown beside at, when it happened.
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
}

// loggedStart tells of a session starting: the account it started on, and
// nothing more.
func loggedStart(e status.Event, _ eventFact, _ time.Time) (status.Words, status.Words) {
	return account(e.Account), nil
}

// loggedMove tells of a session's move, from and to, as "work → side", and
// why, as status.EventWords says: a choice that passed an account over under
// pressure with when that account runs out, as its facts have it.
func loggedMove(e status.Event, f eventFact, at time.Time) (status.Words, status.Words) {
	moves := status.Words{status.Named(e.From), status.Plain(" → "), status.Named(e.To)}
	facts := status.Facts{From: e.From, To: e.To, Until: f.runsOut, Now: at}
	return moves, status.EventWords(e.Reason, facts)
}

// loggedPressure tells of an account coming under pressure: "its 5-hour to
// run out at 16:05".
func loggedPressure(e status.Event, f eventFact, at time.Time) (status.Words, status.Words) {
	what := "under pressure"
	if !e.Until.IsZero() {
		what = "its " + firstOr(f.windows, "window") + " to run out at " + prose.Dated(at, e.Until)
	}
	return account(e.Account), clause(what)
}

// loggedCap tells of an account reaching its cap: "95% of its 5-hour
// window", the use a window's, in the windows it began with, and the
// sessions it moved, as they move.
func loggedCap(e status.Event, f eventFact, _ time.Time) (status.Words, status.Words) {
	what := clause(its(f.windows, "its window"))
	if e.Reserve > 0 {
		what = status.Words{status.Use(prose.Percent(capUse(e))), status.Plain(" of " + what.String())}
	}
	return account(e.Account), append(what, moving(f, true)...)
}

// capUse is how much of its window an account had used as it reached its
// cap, the event e: all but its reserve.
func capUse(e status.Event) float64 {
	return 1 - e.Reserve
}

// loggedLimit tells of an account reaching its limit: "its 5-hour window,
// till 23:58", in the windows it began with, those it lifts off at other times
// apart, "its 5-hour window, till 19:00, and its Fable week window, till Sat
// 14:00", when its account is back said first, and the sessions it moved.
func loggedLimit(e status.Event, f eventFact, at time.Time) (status.Words, status.Words) {
	said := make([]string, len(f.lifts))
	for i, l := range f.lifts {
		said[i] = its(l.windows, "its limit") + till(l.at, at)
	}
	return account(e.Account), append(clause(strings.Join(said, ", and ")), moving(f, false)...)
}

// loggedRefusal tells of the upstream refusing an account's requests: "its
// token refused (401), till 14:00", or of a model family's alone, "its opus
// requests refused (403), till 14:00", and the sessions it moved.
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

// loggedHold tells of an account held as the API refused its read: why, as
// the router gives the cause, and the status it answered, "subscription
// lapsed (403)"; till when, where it has lifted, as its facts say; and the
// sessions it moved, as their next requests came.
func loggedHold(e status.Event, f eventFact, at time.Time) (status.Words, status.Words) {
	what := holdCause(e)
	if e.Status != 0 {
		what += " (" + strconv.Itoa(e.Status) + ")"
	}
	return account(e.Account), append(clause(what+heldTill(f.lifted, at)), moving(f, true)...)
}

// holdCause is why the API refused the read that held an account, the hold
// e or the room again its lift brought, as the router gives the cause,
// cleaned: "subscription lapsed" or "token refused".
func holdCause(e status.Event) string {
	return prose.Clean(e.Reason)
}

// holdSaid says an account was held, the hold e, and why, as holdCause has
// it, and till when, where it has lifted, as its facts f say, at at, when it
// began: "held (subscription lapsed), till 08:24", or "held" where it says
// neither.
func holdSaid(e status.Event, f eventFact, at time.Time) string {
	said := "held"
	if cause := holdCause(e); cause != "" {
		said += " (" + cause + ")"
	}
	return said + heldTill(f.lifted, at)
}

// holdsTill is till when a hold holds, as no time lifts it.
const holdsTill = "a read comes back clean"

// liftedSaid says a hold lifted, as room again e tells it, and why it held,
// as holdCause has it: "lifted (subscription lapsed)", "" where e names no
// hold.
func liftedSaid(e status.Event) string {
	if cause := holdCause(e); cause != "" {
		return "lifted (" + cause + ")"
	}
	return ""
}

// loggedForeign tells of an account's token found to be another
// subscription's: "its token is another subscription's".
func loggedForeign(e status.Event, _ eventFact, _ time.Time) (status.Words, status.Words) {
	return account(e.Account), clause(prose.ForeignToken)
}

// loggedPrime tells of a prime starting an account's window: "its 5-hour
// window started, resets at 12:05".
func loggedPrime(e status.Event, f eventFact, at time.Time) (status.Words, status.Words) {
	what := its(f.windows, "its window") + " started"
	if !e.Until.IsZero() {
		what += ", resets at " + prose.Dated(at, e.Until)
	}
	return account(e.Account), clause(what)
}

// loggedRoom tells of an account with room again, as roomSaid says: "its
// 5-hour window reset", "hold lifted (subscription lapsed)", or nothing more
// where it names neither a window nor a hold.
func loggedRoom(e status.Event, f eventFact, _ time.Time) (status.Words, status.Words) {
	return account(e.Account), clause(roomSaid(e, f))
}

// roomSaid says what lifted as an account had room again, the event e: the
// hold its read refused, as "hold lifted (subscription lapsed)", then the
// windows that held it back, as "its 5-hour window reset"; "" where it names
// neither.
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

// loggedPin tells of routing set by hand: the global pin's accounts, "new
// sessions go there", or with its move, "new and running sessions go
// there", with force, every session's own pin cleared too; or a session's
// own pin's account, "this session goes there"; and who set it, as setBy says.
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

// loggedAuto tells of routing given back to the router: "new sessions back
// from personal to the router's choice", or of a session's own pin, "this
// session back from side to the router's choice"; the global pin's with
// force, every session's own pin cleared too; and who did it, as setBy says.
// It names no account in the account column.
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

// loggedRestart tells of a restart falling due, or held, as restartSaid says:
// "due: the config changed".
func loggedRestart(e status.Event, _ eventFact, _ time.Time) (status.Words, status.Words) {
	return nil, clause(restartSaid(e))
}

// loggedHealth tells of the router's health turning: "unhealthy: <its
// reason>", or "healthy again".
func loggedHealth(e status.Event, _ eventFact, _ time.Time) (status.Words, status.Words) {
	if reason := prose.Clean(e.Reason); reason != "" {
		return nil, clause("unhealthy: " + reason)
	}
	return nil, clause("healthy again")
}

// moving tells of the sessions a limit, a cap, a refusal or a hold moved, as
// its facts count them, after a colon: "its 3 sessions move to side", "its
// session moves to side", or where they went to several accounts, "its 3
// sessions move to other accounts"; a cap's and a hold's, as their next
// requests come.
// It's nothing where it moved none. The count is a figure, which rises in
// place as its moves count.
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

// its names the windows given as the account's, as prose.ListOf names them:
// "its 5-hour window", or "its 5-hour and week windows"; none where none is
// given.
func its(names []string, none string) string {
	if len(names) == 0 {
		return none
	}
	return "its " + prose.ListOf(names, "window")
}

// till says until when what's told holds, as status.Till says it, as ",
// till 23:58", shown beside at: nothing where it doesn't say.
func till(until, at time.Time) string {
	return clauseAfter(status.Till(at, until))
}

// heldTill says until when a hold held, lifted at lifted, as
// status.HeldTill says it, as ", till 08:24", or a week or more after at,
// ", till 28 Sep 15:08": nothing where it doesn't say.
func heldTill(lifted, at time.Time) string {
	return clauseAfter(status.HeldTill(at, lifted))
}

// clauseAfter is the clause said after a comma: nothing where it's "".
func clauseAfter(said string) string {
	if said == "" {
		return ""
	}
	return ", " + said
}

// pinAccounts are the global pin's accounts, as pinnedNames has them, joined
// with ", ".
func pinAccounts(e status.Event) status.Words {
	return joined(pinnedNames(e), ", ")
}

// joined are the accounts named, run together as a list whose last is
// joined by last, as prose.Joiner joins them: ", " between them, but last
// before the last, as prose.And runs them together as English does.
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

// cleaned are the ids given, cleaned, but those that clean to nothing.
func cleaned(ids []string) []string {
	var names []string
	for _, id := range ids {
		if name := prose.Clean(id); name != "" {
			names = append(names, name)
		}
	}
	return names
}

// account is the account with the given id, as the account column names
// it: none for "".
func account(id string) status.Words {
	if prose.Clean(id) == "" {
		return nil
	}
	return status.Words{status.Named(id)}
}

// clause is words around no account: none for "".
func clause(text string) status.Words {
	if text == "" {
		return nil
	}
	return status.Words{status.Plain(text)}
}

// firstOr is the first of names, or none where there are none.
func firstOr(names []string, none string) string {
	if len(names) == 0 {
		return none
	}
	return names[0]
}
