package status

import (
	"slices"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/prose"
)

// Words are in parts, as the pages draw the accounts and figures apart.
type Words []Part

type Part struct {
	Text string
	Kind PartKind
}

type PartKind int

const (
	PartPlain PartKind = iota
	// Text is the account's id, until Named puts its name there.
	PartAccount
	PartDuration
	PartFigure
	PartUse
	// Drawn as the words around it, but never cut part-way.
	PartTime
)

func (w Words) String() string {
	var b strings.Builder
	for _, p := range w {
		b.WriteString(p.Text)
	}
	return b.String()
}

func (w Words) Named(n Namer) Words {
	named := slices.Clone(w)
	for i, p := range named {
		if p.Kind == PartAccount {
			named[i].Text = n.Named(p.Text).Said()
		}
	}
	return named
}

// Facts fill in what a reason leaves out. Words that would need one not given
// are left out.
type Facts struct {
	// "" if the session didn't move.
	From string
	// For a session rescored, the account found to have the most room.
	To string
	// When the account passed over under pressure runs out.
	Until time.Time
	At    time.Time
	// The session's account is where new sessions go.
	Best bool
	// Its time zone is the one times are shown in.
	Now time.Time
}

// Such as "work reached its cap". Here and in the forms below, a reason the
// dashboard has no words for reads as the router gave it, cleaned.
func EventWords(reason string, f Facts) Words {
	return wordsOf(reason, f).event
}

// Such as "from work, at its cap", or "new session". nil if the session stayed
// where it was.
func RoutingWords(reason string, f Facts) Words {
	if isNew(prose.Clean(reason)) {
		return Words{Plain("new session")}
	}
	if left := LeftWords(reason, f); left != nil {
		return slices.Concat(Words{Plain("from ")}, left)
	}
	return nil
}

func FromWords(from string) Words {
	return Words{Plain("from "), Named(from)}
}

// Such as "work, at its cap": RoutingWords without "from".
func LeftWords(reason string, f Facts) Words {
	if f.From == "" || isNew(prose.Clean(reason)) {
		return nil
	}
	return slices.Concat(Words{Named(f.From), Plain(", ")}, wordsOf(reason, f).routed)
}

// Such as "since it started", or "rescored after 15h idle: personal had the
// most room".
func SessionWords(reason string, f Facts) Words {
	return wordsOf(reason, f).session
}

// Such as "its cap", for a phone, which says the account apart.
func ShortWords(reason string, f Facts) Words {
	w := wordsOf(reason, f)
	if w.short != nil {
		return w.short
	}
	return w.event
}

// Such as "from work · at its cap", or "pinned" if it moved from none.
func BriefWords(reason string, f Facts) Words {
	if isNew(prose.Clean(reason)) {
		return Words{Plain("new session")}
	}
	return briefFrom(f.From, wordsOf(reason, f).brief)
}

// Such as "from work · at its limit", or "after work's limit" if the request
// moved no session.
func BriefTriedWords(reason string, f Facts, tried ...Tried) Words {
	switch {
	case len(tried) == 0:
		return nil
	case f.From == "":
		return TriedWords(tried[0])
	}
	i := slices.IndexFunc(tried, func(t Tried) bool { return t.Account == f.From })
	if i < 0 {
		return BriefWords(reason, f)
	}
	why := prose.Clean(tried[i].Why)
	if said, known := offWords[tried[i].Why]; known {
		why = said.brief
	}
	return briefFrom(f.From, Words{Plain(why)})
}

const briefApart = " · "

func briefFrom(from string, why Words) Words {
	if from == "" {
		return why
	}
	return slices.Concat(FromWords(from), Words{Plain(briefApart)}, why)
}

// Such as "started here 14:41, the best", or "moved from work 14:31: work
// reached its cap".
func RunningWords(reason string, f Facts) Words {
	reason = prose.Clean(reason)
	at := ""
	if !f.At.IsZero() {
		at = " " + prose.Dated(f.Now, f.At)
	}
	switch {
	case isNew(reason) && f.Best:
		return Words{Plain("started here" + at + ", the best")}
	case isNew(reason):
		return Words{Plain("started here" + at)}
	case reason == ReasonPinned:
		return Words{Plain("pinned here" + at)}
	case strings.HasPrefix(reason, ReasonPinYields):
		return EventWords(reason, f)
	}
	if left := MovedFrom(reason); left != "" {
		f.From = left
	}
	var came Words
	switch {
	case f.From != "":
		came = Words{Plain("moved from "), Named(f.From), Plain(at)}
	case at != "":
		came = Words{Plain("here since" + at)}
	}
	switch {
	case reason == "":
		return came
	case came == nil:
		return EventWords(reason, f)
	}
	return slices.Concat(came, Words{Plain(": ")}, EventWords(reason, f))
}

// short is nil if the event's words do.
type forms struct {
	event, routed, session, short, brief Words
}

func alike(w Words) forms {
	return forms{event: w, routed: w, session: w, brief: w}
}

func (w forms) briefly(why ...Part) forms {
	w.brief = why
	return w
}

func (w forms) then(clause Words) forms {
	further := func(form Words) Words {
		if form == nil {
			return nil
		}
		return slices.Concat(form, Words{Plain(", ")}, clause)
	}
	return forms{event: further(w.event), routed: further(w.routed), session: further(w.session), short: further(w.short), brief: w.brief}
}

func Plain(text string) Part {
	return Part{Text: text}
}

func Named(id string) Part {
	return Part{Text: prose.Clean(id), Kind: PartAccount}
}

func Time(text string) Part {
	return Part{Text: text, Kind: PartTime}
}

func Figure(text string) Part {
	return Part{Text: text, Kind: PartFigure}
}

func Use(text string) Part {
	return Part{Text: text, Kind: PartUse}
}

// pressured comes first, as it reads a reason's ending, which movedOff and
// pinYields would take as part of why.
var readers = []func(reason string, f Facts) (forms, bool){pressured, settled, rescored, compacted, movedOff, pinYields}

func wordsOf(reason string, f Facts) forms {
	reason = prose.Clean(reason)
	for _, read := range readers {
		if w, ok := read(reason, f); ok {
			return w
		}
	}
	return alike(Words{Plain(reason)})
}

// Such as work, from "moved: work hit its limit".
func MovedFrom(reason string) string {
	account, _, ok := cutAccount(prose.Clean(reason), ReasonMovedOff)
	if !ok {
		return ""
	}
	return account
}

func MovedNothing(reason string) bool {
	return isNew(prose.Clean(reason)) || Kept(reason)
}

// Kept goes by the request's own reason: the session's assignment keeps the
// reason it first came by.
func Kept(reason string) bool {
	reason = prose.Clean(reason)
	return reason == ReasonSticky || reason == ReasonBound
}

func isNew(reason string) bool {
	if base, _, ok := passedOver(reason); ok {
		reason = base
	}
	return reason == ReasonNew
}

const (
	passingOver   = ", "
	underPressure = " under pressure"
)

// Such as "new, personal under pressure".
func PassingOver(reason, account string) string {
	return reason + passingOver + account + underPressure
}

func PassedOver(reason string) string {
	_, account, _ := passedOver(prose.Clean(reason))
	return account
}

// A new reason that names an account must be added here, for RenamedReason to
// rename it.
var reasonsNaming = []string{ReasonMovedOff, ReasonPinYields, ReasonCompacted}

func RenamedReason(reason string, rename func(id string) string) string {
	base, passed, pressed := passedOver(reason)
	if !pressed {
		base = reason
	}
	for _, start := range reasonsNaming {
		rest, started := strings.CutPrefix(base, start)
		if id, why, cut := strings.Cut(rest, " "); started && cut {
			base = start + rename(id) + " " + why
			break
		}
	}
	if pressed {
		return PassingOver(base, rename(passed))
	}
	return base
}

func passedOver(reason string) (base, account string, ok bool) {
	rest, ok := strings.CutSuffix(reason, underPressure)
	base, account, found := strings.CutLast(rest, passingOver)
	if !ok || !found || strings.Contains(account, " ") {
		return "", "", false
	}
	return base, account, true
}

// Pressure is only ever judged in the 5-hour window. Its words replace why the
// choice was made, unless the session was forced off its account.
func pressured(reason string, f Facts) (forms, bool) {
	base, account, ok := passedOver(reason)
	if !ok {
		return forms{}, false
	}
	w := Words{Named(account), Plain(" came under pressure")}
	if !f.Until.IsZero() {
		w = append(w, Plain(", its 5-hour to run out at "+prose.Befell(f.Now, f.Until)))
	}
	if why, ok := forced(base, f); ok {
		return why.then(w), true
	}
	return alike(w).briefly(Named(account), Plain(" under pressure")), true
}

func forced(reason string, f Facts) (forms, bool) {
	if w, ok := movedOff(reason, f); ok {
		return w, true
	}
	return pinYields(reason, f)
}

func settled(reason string, f Facts) (forms, bool) {
	given := Words{Plain(reason)}
	switch reason {
	case ReasonNew:
		return forms{event: Words{Plain("started")}, session: Words{Plain("since it started")}}, true
	case ReasonSticky:
		return forms{event: Words{Plain("sticky")}, routed: given, session: Words{Plain("sticky")}, brief: Words{Plain("sticky")}}, true
	case ReasonBound:
		kept := Words{Plain("kept for its thinking")}
		return forms{event: kept, routed: given, session: kept, brief: kept}, true
	case ReasonPinned:
		return alike(Words{Plain("pinned here")}).briefly(Plain("pinned")), true
	case ReasonPoolPin, ReasonGlobalPin, ReasonMovedByPin:
		return alike(pinnedTo(f.To)).briefly(Plain("pinned")), true
	case ReasonBack:
		return alike(Words{Plain("back where it was")}), true
	}
	return forms{}, false
}

func pinnedTo(account string) Words {
	if account == "" {
		return Words{Plain("pinned")}
	}
	return Words{Plain("pinned to "), Named(account)}
}

func rescored(reason string, f Facts) (forms, bool) {
	rest, ok := strings.CutPrefix(reason, ReasonRescored)
	idle, ends := strings.CutSuffix(rest, rescoredIdle)
	if !ok || !ends || idle == "" {
		return forms{}, false
	}
	why := Words{Plain(ReasonRescored), {Text: idle, Kind: PartDuration}, Plain(rescoredIdle)}
	w := alike(why)
	if f.To != "" {
		w.session = append(slices.Clone(why), Plain(": "), Named(f.To), Plain(" had the most room"))
	}
	return w, true
}

func compacted(reason string, _ Facts) (forms, bool) {
	rest, ok := strings.CutPrefix(reason, ReasonCompacted)
	account, rest, named := strings.Cut(rest, compactedResets)
	share, ends := strings.CutSuffix(rest, compactedLeft)
	if !ok || !named || !ends || account == "" || strings.Contains(account, " ") || !wholePercent(share) {
		return forms{}, false
	}
	return alike(Words{Plain(ReasonCompacted), Named(account), Plain(compactedResets), Figure(share), Plain(compactedLeft)}).briefly(Plain("compacted")), true
}

func wholePercent(s string) bool {
	digits, ok := strings.CutSuffix(s, "%")
	return ok && digits != "" && strings.Trim(digits, "0123456789") == ""
}

const (
	AtCap   = "at its cap"
	AtLimit = "at its limit"
)

type offSaid struct{ event, routed, short, brief string }

var offWords = map[string]offSaid{
	WhyReserve:           {event: " reached its cap", routed: AtCap, short: "its cap", brief: AtCap},
	WhyLimit:             {event: " reached its limit", routed: AtLimit, short: "its limit", brief: AtLimit},
	WhyRefused:           {event: " refused the request", routed: "refused", short: "refused", brief: "refused"},
	WhyReadRefused:       {event: " had its read refused", routed: readRefused, short: readRefused, brief: readRefused},
	WhySubscriptionEnded: heldOff(StaleLapsed, prose.SubscriptionLapsedShort),
	WhyReadTokenRefused:  heldOff(StaleRefused, readRefused),
	WhyNoRoom:            {event: " had no room", routed: "with no room", short: "no room", brief: "no room"},
}

// Never "refused" on its own, which is the upstream refusing a request.
const readRefused = "read refused"

func heldOff(cause StaleCause, short string) offSaid {
	full, _ := cause.Said()
	return offSaid{event: "'s " + full, routed: full, short: short, brief: full}
}

// Why is in the router's words, such as "hit its limit".
type Tried struct {
	Account, Why string
}

var triedWords = map[string]string{
	WhyLimit:   "'s limit",
	WhyRefused: " refused it",
}

// Such as "after work's limit, personal's limit".
func TriedWords(tried ...Tried) Words {
	var w Words
	for i, t := range tried {
		lead := ", "
		if i == 0 {
			lead = "after "
		}
		why, known := triedWords[t.Why]
		if !known {
			why = " " + prose.Clean(t.Why)
		}
		w = append(w, Plain(lead), Named(t.Account), Plain(why))
	}
	return w
}

func movedOff(reason string, _ Facts) (forms, bool) {
	account, why, ok := cutAccount(reason, ReasonMovedOff)
	if !ok {
		return forms{}, false
	}
	said, known := offWords[why]
	if !known {
		return alike(Words{Plain(ReasonMovedOff), Named(account), Plain(" " + why)}).briefly(Plain(why)), true
	}
	event := Words{Named(account), Plain(said.event)}
	return forms{event: event, routed: Words{Plain(said.routed)}, session: event, short: Words{Plain(said.short)}, brief: Words{Plain(said.brief)}}, true
}

func pinYields(reason string, _ Facts) (forms, bool) {
	account, why, ok := cutAccount(reason, ReasonPinYields)
	if !ok {
		return forms{}, false
	}
	said := " " + why
	if heldBy(why) != 0 {
		said = offWords[why].event
	}
	return alike(Words{Plain("its pin to "), Named(account), Plain(" yields: "), Named(account), Plain(said)}).briefly(Plain("pin yields")), true
}

func cutAccount(reason, start string) (account, why string, ok bool) {
	rest, started := strings.CutPrefix(reason, start)
	account, why, cut := strings.Cut(rest, " ")
	return account, why, started && cut
}

func (m Moving) Said() string {
	restart, upgrade := prose.MoveWaitsRestart, prose.MoveWaitsUpgrade
	if m.Move == MovingPools {
		restart, upgrade = prose.MoveWaitsPools, prose.MoveWaitsPoolsUpgrade
	}
	held := map[string]string{
		MoveRunning:         prose.MoveRunning,
		MoveAwaitingAPI:     prose.MoveWaitsAPI(m.Account, m.Why),
		MoveAwaitingRestart: restart,
		MoveNoRouter:        prose.MoveWaitsRouter,
		MoveUntold:          prose.MoveWaitsUntold,
		MoveOlderRouter:     upgrade,
		MoveFailed:          prose.MoveFailed(m.Why),
	}[m.Stage]
	if held == "" {
		return m.Waits()
	}
	return m.Waits() + ": " + held
}

func (m Moving) Waits() string {
	if m.Move == MovingPools {
		return prose.HistoryMovingPools
	}
	return prose.HistoryMoving
}
