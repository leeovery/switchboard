package views

import (
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/pace"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/score"
	"github.com/leeovery/switchboard/internal/status"
)

// EventDetails is the Log's card of an event.
type EventDetails struct {
	Row      LogEvent
	Headline status.Words
	Happened []DetailItem
	// nil unless a cap, a limit or a refusal that a line read tells of.
	KnownFrom *KnownRequest
	// nil unless the event names one account.
	Then *AccountThen
	// nil unless a limit, a cap, a refusal, a hold, or a move a line tells of.
	Followed *Followed
}

type DetailItem struct {
	Name  string
	Value DetailWords
}

type DetailWords []DetailPart

type DetailPart struct {
	Text string
	Kind DetailPartKind
	Use  float64
}

type DetailPartKind int

const (
	DetailSaid DetailPartKind = iota
	DetailValue
	DetailUse
	DetailAccount
)

func (w DetailWords) String() string {
	var b strings.Builder
	for _, p := range w {
		b.WriteString(p.Text)
	}
	return b.String()
}

type KnownRequest struct {
	Request, Session string
	At               time.Time
}

type AccountThen struct {
	Account string
	// Windows is empty if no line read tells them, and Resets zero if unknown.
	Windows  []WindowThen
	Resets   time.Time
	Sessions int
}

type Followed struct {
	Moves []FollowedMove
	// Till is "" if the event doesn't say. Family is set if only that family's
	// requests go elsewhere.
	Till   string
	Family string
	// InAll is nil if no cost is known or the sum overflows. Unpriced counts the
	// rewrites the table can't price, and on overflow the priced ones too.
	InAll    *ledger.Picodollars
	Unpriced int
	Move     *EventMove
}

type FollowedMove struct {
	Key         EventKey
	Session, To string
	Move        *EventMove
}

const sessionsBefore = time.Hour

// Details looks among every event read, those the filter hides included.
func (t EventsTable) Details(key EventKey, read LogRead) (EventDetails, bool) {
	i := slices.IndexFunc(t.told, func(e toldEvent) bool { return e.row.Key.same() == key.same() })
	if i < 0 {
		return EventDetails{}, false
	}
	d := detailing{toldEvent: t.told[i], table: t, read: read}
	return d.details(), true
}

func (t EventsTable) holdsNow(id string) bool {
	return t.heldNow != nil && t.heldNow(id)
}

type detailing struct {
	toldEvent
	table EventsTable
	read  LogRead
}

func (d detailing) details() EventDetails {
	details := EventDetails{Row: d.row, Headline: d.headline()}
	details.Happened = append([]DetailItem{{Name: "event", Value: detailWords(details.Headline)}}, d.happened()...)
	if holdsBack(d.event.Kind) {
		details.KnownFrom = d.knownFrom()
		if details.KnownFrom != nil {
			details.Happened = append(details.Happened, DetailItem{Name: "known from", Value: d.knownWords(*details.KnownFrom)})
		}
	}
	if len(d.row.Accounts) == 1 {
		details.Then = d.then(d.row.Accounts[0])
	}
	details.Followed = d.followed()
	return details
}

func holdsBack(kind string) bool {
	return kind == status.EventLimit || kind == status.EventCap || kind == status.EventRefused || kind == status.EventHeld
}

func (d detailing) headline() status.Words {
	e := d.event
	who, id := account(e.Account), sessionNamed(e.Session, d.row.Dir)
	switch e.Kind {
	case status.EventStarted:
		return slices.Concat(id, clause(" started on "), who)
	case status.EventMoved:
		if why := status.EventWords(e.Reason, status.Facts{From: e.From, To: e.To, Until: d.fact.runsOut, Now: d.row.At}); why.String() != "" {
			return why
		}
		return slices.Concat(id, clause(" moved"))
	case status.EventPressure:
		return slices.Concat(who, clause(" came under pressure"))
	case status.EventCap:
		return slices.Concat(who, clause(" reached its cap"))
	case status.EventLimit:
		return slices.Concat(who, clause(" reached its limit"))
	case status.EventRefused:
		if e.Family != "" {
			return slices.Concat(who, clause("'s "+prose.Clean(e.Family)+" requests refused"))
		}
		return slices.Concat(who, clause("'s token refused"))
	case status.EventHeld:
		return slices.Concat(who, clause(" held"))
	case status.EventForeign:
		return slices.Concat(who, clause(prose.ForeignTokenAfterName))
	case status.EventPrimed:
		return slices.Concat(who, clause(" primed"))
	case status.EventRoom:
		return slices.Concat(who, clause(" open again"))
	case status.EventPin:
		if e.Session != "" {
			return slices.Concat(id, clause(" pinned to "), who)
		}
		return clause("pin set by hand")
	case status.EventAuto:
		if e.Session != "" {
			return slices.Concat(id, clause(" back to the router's choice"))
		}
		return clause("new sessions back to the router's choice")
	case status.EventRestart:
		if restartHeld(e) != "" {
			return clause("restart put off")
		}
		return clause("restart due")
	case status.EventHealth:
		if d.row.Well {
			return clause("the router is healthy again")
		}
		return clause("the router turned unhealthy")
	case status.EventPaced:
		return slices.Concat(id, clause(" "+paceTold(e)))
	}
	return slices.Concat(who, clause(" "+KindWord(e.Kind)))
}

func (d detailing) happened() []DetailItem {
	e := d.event
	var items itemList
	switch e.Kind {
	case status.EventStarted:
		items.add("session", d.sessionWords())
		items.add("model", valued(ledger.ShortModelID(e.Model)))
		if !isNewReason(e.Reason) {
			items.add("why", detailWords(status.EventWords(e.Reason, status.Facts{To: e.Account, Until: d.fact.runsOut, Now: d.row.At})))
		}
	case status.EventMoved:
		items.add("session", d.sessionWords())
		items.add("model", valued(ledger.ShortModelID(e.Model)))
		items.add("from", accountWords(e.From))
		items.add("to", accountWords(e.To))
	case status.EventPressure:
		items.add("window", d.windowsWords())
		items.add("runs out", d.timeWords(e.Until))
		items.add("rate since", d.timeWords(e.Since))
	case status.EventCap:
		items.add("its cap", d.capWords())
		d.joinedItems(&items)
	case status.EventLimit:
		items.add("its limit", d.windowsWords())
		d.joinedItems(&items)
		d.liftItems(&items)
	case status.EventRefused:
		if e.Status != 0 {
			items.add("answer", valued(strconv.Itoa(e.Status)))
		}
		items.add("family", valued(prose.Clean(e.Family)))
		items.add("till", d.timeWords(e.Until))
	case status.EventHeld:
		items.add("why", valued(holdCause(e)))
		if e.Status != 0 {
			items.add("answer", valued(strconv.Itoa(e.Status)))
		}
		items.add("held since", d.heldWords(e.Since))
		switch {
		case !d.fact.lifted.IsZero():
			items.add("lifted", d.heldWords(d.fact.lifted))
		case d.fact.holding && d.table.holdsNow(e.Account):
			items.add("till", saidWords(holdsTill))
		}
	case status.EventPrimed:
		items.add("window", d.windowsWords())
	case status.EventRoom:
		items.add("window", d.windowsWords())
		items.add("hold", valued(liftedSaid(e)))
	case status.EventPin, status.EventAuto:
		items = d.pinned()
	case status.EventRestart:
		items.add("why", saidWords(restartWhy(e.Reason)))
		items.add("put off", saidWords(restartHeld(e)))
	case status.EventHealth:
		items.add("why", saidWords(prose.Clean(e.Reason)))
	case status.EventPaced:
		items = d.paced()
	}
	return items
}

type itemList []DetailItem

func (l *itemList) add(name string, value DetailWords) {
	if value.String() != "" {
		*l = append(*l, DetailItem{Name: name, Value: value})
	}
}

func (d detailing) pinned() itemList {
	e := d.event
	var items itemList
	name := "accounts"
	if e.Kind == status.EventAuto {
		name = "from"
	}
	if e.Session != "" {
		items.add("session", d.sessionWords())
		items.add(name, accountWords(e.Account))
	} else {
		items.add(name, accountWords(e.Accounts...))
	}
	if e.Kind == status.EventPin && e.Session == "" {
		goes := "new sessions"
		if e.Move {
			goes = "new and running sessions"
		}
		items.add("goes", saidWords(goes))
	}
	if e.Force {
		items.add("own pins", saidWords(ownPinsCleared(d.fact)))
	}
	if e.By == byRouter {
		items.add("cleared by", saidWords(clearedByRouter))
	} else {
		items.add("set from", saidWords(setFrom[e.By]))
	}
	return items
}

func (d detailing) paced() itemList {
	e := d.event
	comeTo := "ease to"
	if e.Advice == pace.AdviceRoom {
		comeTo = "go up to"
	}
	var items itemList
	items.add("session", d.sessionWords())
	items.add("project", valued(projectNamedAlone(d.row.Project)))
	items.add("pool", valued(prose.Clean(d.fact.pool)))
	items.add("used", valued(accountAnHour(e.Used)))
	items.add(comeTo, valued(accountAnHour(e.ComeTo)))
	return items
}

func ownPinsCleared(f eventFact) string {
	if f.pool == "" {
		return "every session's cleared"
	}
	return prose.Pool(f.pool) + "'s sessions' cleared"
}

func isNewReason(reason string) bool {
	reason = prose.Clean(reason)
	return reason == "" || reason == status.ReasonNew
}

func (d detailing) sessionWords() DetailWords {
	id := status.ShownID(d.event.Session)
	if id == "" {
		return nil
	}
	w := valued(id)
	if dir := SessionDirName(d.row.Dir); dir != "" {
		w = append(w, DetailPart{Text: " " + dir})
	}
	return w
}

func (d detailing) windowsWords() DetailWords {
	return valued(its(d.fact.windows, ""))
}

func (d detailing) joinedItems(items *itemList) {
	for _, w := range d.fact.joined {
		items.add("and", slices.Concat(valued(w.name), saidWords(" · joined "), d.timeWords(w.at)))
	}
}

func (d detailing) liftItems(items *itemList) {
	named := eventFacts{name: d.table.names}
	lifts := named.liftsOf(d.event, d.event.Windows)
	name := "till"
	for _, l := range lifts {
		value := d.timeWords(l.at)
		if len(lifts) > 1 {
			value = append(value, saidWords(" · "+prose.List(l.windows))...)
		}
		items.add(name, value)
		name = "and"
	}
}

func (d detailing) capWords() DetailWords {
	if d.event.Reserve <= 0 {
		return d.windowsWords()
	}
	used := capUse(d.event)
	return DetailWords{{Text: prose.Percent(used), Kind: DetailUse, Use: used}, {Text: " of " + its(d.fact.windows, "its window")}}
}

func (d detailing) followedTill() string {
	switch d.event.Kind {
	case status.EventHeld:
		return status.HeldTill(d.row.At, d.fact.lifted)
	case status.EventLimit:
		return status.Till(d.row.At, backFrom(d.event))
	}
	return status.Till(d.row.At, d.event.Until)
}

func (d detailing) timeWords(t time.Time) DetailWords {
	return d.shownWords(prose.Dated, t)
}

func (d detailing) heldWords(t time.Time) DetailWords {
	return d.shownWords(prose.DatedAfar, t)
}

func (d detailing) shownWords(shows func(now, t time.Time) string, t time.Time) DetailWords {
	if t.IsZero() {
		return nil
	}
	return valued(shows(d.row.At, t))
}

func (d detailing) knownWords(k KnownRequest) DetailWords {
	at := valued(prose.ToTheSecond(d.row.At, k.At.In(d.row.At.Location())))
	if id := status.ShownID(k.Session); id != "" {
		return slices.Concat(valued(id), saidWords("'s request at "), at)
	}
	return slices.Concat(saidWords("a request at "), at)
}

func valued(text string) DetailWords {
	if text == "" {
		return nil
	}
	return DetailWords{{Text: text, Kind: DetailValue}}
}

func accountWords(ids ...string) DetailWords {
	var w DetailWords
	for _, id := range cleaned(ids) {
		if len(w) > 0 {
			w = append(w, DetailPart{Text: ", "})
		}
		w = append(w, DetailPart{Text: id, Kind: DetailAccount})
	}
	return w
}

func saidWords(text string) DetailWords {
	if text == "" {
		return nil
	}
	return DetailWords{{Text: text}}
}

func detailWords(w status.Words) DetailWords {
	said := make(DetailWords, len(w))
	for i, p := range w {
		said[i] = DetailPart{Text: p.Text}
		switch p.Kind {
		case status.PartPlain, status.PartTime:
		case status.PartAccount:
			said[i].Kind = DetailAccount
		default:
			said[i].Kind = DetailValue
		}
	}
	return said
}

// Only the days read whole are searched, so no card tells of a day held
// through a filter.
func (d detailing) onAccount(id string, at time.Time) []*loggedLine {
	var on []*loggedLine
	for l := range d.read.linesFrom(d.read.wholeFrom()) {
		if !l.row.At.After(at) && (l.row.Account == id || triedOn(l, id, "")) {
			on = append(on, l)
		}
	}
	slices.SortStableFunc(on, func(a, b *loggedLine) int { return a.row.At.Compare(b.row.At) })
	return on
}

func triedOn(l *loggedLine, id, why string) bool {
	return slices.ContainsFunc(l.routed.tried, func(t ledger.Tried) bool { return t.Account == id && (why == "" || t.Why == why) })
}

// knownFrom is, of the requests on the account up to the event, the first to
// tell what it tells after the last that told otherwise.
func (d detailing) knownFrom() *KnownRequest {
	var first *loggedLine
	for _, l := range d.onAccount(d.event.Account, d.event.At) {
		switch tells, otherwise := d.knowing(l); {
		case tells && first == nil:
			first = l
		case otherwise:
			first = nil
		}
	}
	if first == nil {
		return nil
	}
	return &KnownRequest{Request: first.row.Request, Session: first.row.Session, At: first.row.At}
}

// An answer broken off or cut off after it began still counts as answered,
// though its row failed.
func (d detailing) knowing(l *loggedLine) (tells, otherwise bool) {
	e, r := d.event, &l.row
	on := r.Account == e.Account
	switch e.Kind {
	case status.EventCap:
		atCap, read := d.reads(l, score.HeldAtCap)
		return on && atCap, on && read && !atCap
	case status.EventLimit:
		spent, _ := d.reads(l, score.HeldAtLimit)
		spent = on && spent
		return triedOn(l, e.Account, status.WhyLimit) || on && r.Status == http.StatusTooManyRequests || spent, on && ledger.Answered(r.Status) && !spent
	case status.EventRefused:
		if e.Family != "" && (claude.Provider{}).Family(r.Model) != prose.Clean(e.Family) {
			return false, false
		}
		refused := on && (r.Status == http.StatusUnauthorized || r.Status == http.StatusForbidden)
		return triedOn(l, e.Account, status.WhyRefused) || refused, on && ledger.Answered(r.Status)
	}
	return false, false
}

func (d detailing) reads(l *loggedLine, least score.Hold) (held, read bool) {
	for _, w := range l.shown.windowsRead(d.event.Reserve) {
		if len(d.event.Windows) > 0 && !slices.Contains(d.event.Windows, w.Key) {
			continue
		}
		read, held = true, held || w.Held >= least
	}
	return held, read
}

func (d detailing) then(id string) *AccountThen {
	then := &AccountThen{Account: id}
	sessions := make(map[string]bool)
	for _, l := range d.onAccount(id, d.event.At) {
		if session := l.row.CountedSession; session != "" && !l.row.At.Before(d.event.At.Add(-sessionsBefore)) {
			sessions[session] = true
		}
		if windows := l.shown.windowsRead(d.event.Reserve); l.row.Account == id && len(windows) > 0 {
			then.Windows = windowsThen(windows, d.table.names)
		}
	}
	then.Sessions, then.Resets = len(sessions), d.resets(then.Windows)
	return then
}

func (d detailing) resets(windows []WindowThen) time.Time {
	e := d.event
	switch {
	case !e.Until.IsZero() && e.Kind == status.EventLimit:
		return backFrom(d.event)
	case !e.Until.IsZero() && (e.Kind == status.EventCap || e.Kind == status.EventPrimed):
		return e.Until
	case len(windows) == 0:
		return time.Time{}
	}
	if len(e.Windows) > 0 {
		if i := slices.IndexFunc(windows, func(w WindowThen) bool { return w.Key == e.Windows[0] }); i >= 0 {
			return windows[i].Resets
		}
	}
	return slices.MinFunc(windows, func(a, b WindowThen) int { return quota.CompareKeys(a.Key, b.Key) }).Resets
}

func (d detailing) followed() *Followed {
	switch {
	case d.event.Kind == status.EventMoved && d.row.Move != nil:
		return &Followed{Move: d.row.Move}
	case !holdsBack(d.event.Kind):
		return nil
	}
	f := &Followed{Till: d.followedTill(), Family: prose.Clean(d.event.Family)}
	var inAll Worth
	priced := 0
	for _, e := range d.table.told {
		if e.event.Kind != status.EventMoved || foldedInto(e.event) != d.event.ID || !e.row.Key.Run.Equal(d.row.Key.Run) {
			continue
		}
		f.Moves = append(f.Moves, FollowedMove{Key: e.row.Key, Session: e.event.Session, To: e.event.To, Move: e.row.Move})
		switch m := e.row.Move; {
		case m != nil && m.Cost != nil:
			inAll.addAmount(*m.Cost)
			priced++
		case m != nil && m.Rewrote:
			f.Unpriced++
		}
	}
	f.InAll = inAll.Amount
	if inAll.tooLarge() {
		f.Unpriced += priced
	}
	return f
}

// InAllSaid is "" if no move wrote its context again, and "unpriced" if none
// that did can be priced.
func (f Followed) InAllSaid() string {
	switch {
	case f.InAll == nil && f.Unpriced > 0:
		return unpriced
	case f.InAll == nil:
		return ""
	case f.Unpriced > 0:
		return Worth{Amount: f.InAll}.Cents() + PartUnpriced
	}
	return Worth{Amount: f.InAll}.Cents()
}
