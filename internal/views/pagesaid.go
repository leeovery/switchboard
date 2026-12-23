package views

import (
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
)

// Only the named model's moves count: models are routed apart.
func (p SessionPage) MovedOnto() (SessionMove, bool) {
	moves := p.modelMoves()
	if len(moves) == 0 || moves[len(moves)-1].To != p.Account {
		return SessionMove{}, false
	}
	return moves[len(moves)-1], true
}

func (p SessionPage) RanOn() (first string, moves []SessionMove) {
	moves = p.modelMoves()
	if len(moves) > 0 {
		return moves[0].From, moves
	}
	return p.Account, nil
}

func (p SessionPage) modelMoves() []SessionMove {
	return slices.DeleteFunc(slices.Clone(p.Moves), func(m SessionMove) bool { return m.Model != p.Model })
}

type MoveForm int

const (
	MoveWide MoveForm = iota
	MoveShort
)

func (m SessionMove) Said(form MoveForm) status.Words {
	words, worth := status.EventWords, status.Words{status.Plain(" · "), status.Figure(prose.Tokens(m.Written)), status.Plain(" cached again, ")}
	if form == MoveShort {
		words, worth = status.ShortWords, status.Words{status.Plain(", ")}
	}
	said := words(m.Reason, status.Facts{From: m.From, To: m.To})
	if last := len(said) - 1; last < 0 || said[last] != status.Named(m.To) {
		said = slices.Concat(said, status.Words{status.Plain(" → "), status.Named(m.To)})
	}
	cost := rewriteSaid(m.Rewrote, m.Cost)
	switch {
	case cost == "":
		return said
	case m.Cost == nil:
		return slices.Concat(said, worth, status.Words{status.Plain(cost)})
	}
	return slices.Concat(said, worth, status.Words{status.Figure(cost)})
}

type WhereSaid struct {
	// OnSince is empty where it's named on no account, and once it's over.
	OnSince status.Words
	Why     status.Words
	Short   status.Words
}

func (w WhereSaid) named(n status.Namer) WhereSaid {
	if n == nil {
		return w
	}
	return WhereSaid{OnSince: w.OnSince.Named(n), Why: w.Why.Named(n), Short: w.Short.Named(n)}
}

func (w WhereSaid) Words() status.Words {
	return slices.Concat(w.OnSince, w.Why)
}

func (p SessionPage) Where(now time.Time) WhereSaid {
	return p.where(now, datesSaid).named(p.names)
}

// The page measures with every time at its widest, so its layout doesn't move
// as the clock turns a day.
func (p SessionPage) WhereSaidWidest(now time.Time) WhereSaid {
	return p.where(now, datesWidest).named(p.names)
}

func (p SessionPage) DoingSaidWidest(now time.Time) []string {
	if !p.Runs() {
		return []string{Activity{Doing: Ended, Since: now.AddDate(0, 0, -1)}.Said(now)}
	}
	doings := []Activity{
		{Doing: Asking}, {Doing: Answering}, {Doing: Throttled, Status: 429}, {Doing: Refused, Status: 403},
		{Doing: Idle, Since: now.Add(time.Second - IdleHour)},
	}
	said := make([]string, len(doings))
	for i, a := range doings {
		said[i] = a.Said(now)
	}
	return said
}

func (p SessionPage) RanSaidWidest(now time.Time) string {
	if p.Started.IsZero() {
		return ""
	}
	widest := SessionPage{Started: now.Add(time.Minute - 24*time.Hour), Activity: Activity{Doing: Idle}}
	switch {
	case !p.Runs():
		widest.Activity = Activity{Doing: Ended, Since: now}
	case !p.Resumed.IsZero():
		widest.Resumed = now.AddDate(0, 0, -1)
	}
	return widest.RanSaid(now)
}

type dating struct {
	past  func(now, t time.Time) string
	later func(now, start, t time.Time) string
}

var (
	datesSaid   = dating{past: prose.Past, later: prose.Later}
	datesWidest = dating{past: prose.PastWidest, later: prose.LaterWidest}
)

func (p SessionPage) where(now time.Time, dates dating) WhereSaid {
	if !p.Runs() {
		return p.ranOn(now, dates)
	}
	if p.Account == "" {
		return WhereSaid{}
	}
	on := status.Words{status.Plain("on "), status.Named(p.Account)}
	if m, ok := p.MovedOnto(); ok {
		return cameBy(on, m, now, dates)
	}
	why := p.whyOn()
	facts := status.Facts{To: p.Account, Now: now}
	switch {
	case why.Reason == "" || why.Reason == status.ReasonNew:
		return WhereSaid{OnSince: append(on, status.Plain(" since it started"))}
	case status.MovedNothing(why.Reason):
		return WhereSaid{OnSince: append(on, status.Plain(" since it started")), Why: slices.Concat(status.Words{status.Plain(": ")},
			status.SessionWords(why.Reason, facts)), Short: status.ShortWords(why.Reason, facts)}
	case !why.Since.IsZero():
		return cameBy(on, SessionMove{At: why.Since, Model: p.Model, From: status.MovedFrom(why.Reason), To: p.Account, Reason: why.Reason}, now, dates)
	}
	return WhereSaid{OnSince: on, Why: slices.Concat(status.Words{status.Plain(": ")}, status.SessionWords(why.Reason, facts)),
		Short: status.ShortWords(why.Reason, facts)}
}

func (p SessionPage) whyOn() SessionModel {
	i := slices.IndexFunc(p.Goes, func(m SessionModel) bool { return m.Model == p.Model && m.Account == p.Account })
	if i < 0 {
		return SessionModel{}
	}
	return p.Goes[i]
}

func cameBy(on status.Words, m SessionMove, now time.Time, dates dating) WhereSaid {
	lead := ", "
	if strings.HasPrefix(m.Reason, status.ReasonPinYields) {
		lead = ": "
	}
	return WhereSaid{
		OnSince: append(on, status.Plain(" since "), status.Time(dates.past(now, m.At))),
		Why:     slices.Concat(status.Words{status.Plain(lead)}, movedWords(m, status.SessionWords, now)),
		Short:   movedWords(m, status.ShortWords, now),
	}
}

func movedWords(m SessionMove, words func(reason string, f status.Facts) status.Words, now time.Time) status.Words {
	said := words(m.Reason, status.Facts{From: m.From, To: m.To, Now: now})
	if m.From == "" || !strings.HasPrefix(m.Reason, status.ReasonMovedOff) {
		return said
	}
	return slices.Concat(status.Words{status.Plain("moved from "), status.Named(m.From), status.Plain(": ")}, said)
}

func (p SessionPage) ranOn(now time.Time, dates dating) WhereSaid {
	first, moves := p.RanOn()
	if first == "" {
		return WhereSaid{}
	}
	ran := status.Words{status.Plain("ran on "), status.Named(first)}
	why, short := ran, slices.Clone(ran)
	for _, m := range moves {
		then := status.Words{status.Plain(", then "), status.Named(m.To), status.Plain(" from "), status.Time(dates.later(now, p.Started, m.At)), status.Plain(": ")}
		facts := status.Facts{From: m.From, To: m.To, Now: now}
		why = slices.Concat(why, then, status.EventWords(m.Reason, facts))
		short = slices.Concat(short, then, status.ShortWords(m.Reason, facts))
	}
	return WhereSaid{Why: why, Short: short}
}

func (p SessionPage) StartedSaid(now time.Time) string {
	if p.Started.IsZero() {
		return ""
	}
	return prose.Past(now, p.Started)
}

func (p SessionPage) RanSaid(now time.Time) string {
	switch {
	case p.Started.IsZero():
		return ""
	case !p.Runs():
		return "ran " + prose.Span(p.Activity.Since.Sub(p.Started))
	case !p.Resumed.IsZero():
		return "resumed " + prose.Past(now, p.Resumed)
	}
	return prose.Span(now.Sub(p.Started))
}

type Stay struct {
	SessionAccount
	Said  string
	cents ledger.Picodollars
}

// Cents shadows Worth's: its rounding is reconciled to the session's, so the
// rows add up to TURNS' total.
func (s Stay) Cents() string {
	return s.centsAt(s.cents)
}

func (s Stay) WorthSaid() string {
	return s.centsWithin(s.cents, stayWorthMost)
}

// Only the account its latest request went to runs to now, never one the router
// has picked but not yet used.
func (p SessionPage) Stays(now time.Time) []Stay {
	if len(p.Accounts) == 0 {
		return nil
	}
	first := slices.MinFunc(p.Accounts, func(a, b SessionAccount) int { return a.From.Compare(b.From) }).From
	last := slices.MaxFunc(p.Accounts, func(a, b SessionAccount) int { return a.To.Compare(b.To) })
	dated := !prose.SameDay(now, first, now)
	amounts := make([]ledger.Picodollars, len(p.Accounts))
	for i, a := range p.Accounts {
		amounts[i] = a.amount()
	}
	cents := toTheCent(amounts)
	stays := make([]Stay, len(p.Accounts))
	for i, a := range p.Accounts {
		to := a.To
		if p.Runs() && a.Account == last.Account {
			to = time.Time{}
		}
		stays[i] = Stay{SessionAccount: a, Said: prose.Stint(now, a.From, to, dated), cents: cents[i]}
	}
	return stays
}

// Not whether the router lists it: one the stream tells of first, or whose
// router stopped answering, runs all the same.
func (p SessionPage) Runs() bool {
	return p.Activity.Doing != Ended
}

// Only what the answer streams changes, so the page isn't rebuilt as it does.
func (p SessionPage) Live(s Stream) SessionPage {
	p.Activity = p.Activity.live(s)
	return p
}

func (t Turn) Took(now time.Time) (minutes string, going bool) {
	end, going := t.end(now)
	return prose.Minutes(t.Started, end), going
}

func (t Turn) end(now time.Time) (end time.Time, going bool) {
	if t.Ended.IsZero() {
		return now, true
	}
	return t.Ended, false
}

func (t Turn) TookSaid(now time.Time) string {
	end, going := t.end(now)
	took := prose.MinutesWithin(t.Started, end)
	if going {
		took += prose.Ellipsis
	}
	return took
}

func TookSaidWidest() string {
	var start time.Time
	return Turn{Started: start}.TookSaid(start.Add(998 * time.Minute))
}

func (t Turn) RequestsSaid() string {
	return prose.Grouped(t.Requests)
}

func TurnRequestsSaidWidest() string {
	return Turn{Requests: 9_999}.RequestsSaid()
}

const ToolsNamed = 3

func (t Turn) ToolsSaid() string {
	return t.ToolsSaidFirst(ToolsNamed)
}

func (t Turn) ToolsSaidFirst(n int) string {
	each := t.ToolsEach()
	return strings.Join(each[:min(n, len(each))], ", ")
}

func (t Turn) ToolsEach() []string {
	said := make([]string, 0, ToolsNamed)
	for _, c := range t.Tools[:min(len(t.Tools), ToolsNamed)] {
		said = append(said, prose.Clean(c.Tool)+" ×"+prose.Grouped(c.Times))
	}
	return said
}

func ToolsSaidWidest() string {
	tools := make([]ToolCalls, ToolsNamed)
	for i := range tools {
		tools[i] = ToolCalls{Tool: claude.WidestTool, Times: 999}
	}
	return Turn{Tools: tools}.ToolsSaid()
}

const (
	turnWorthMost = 99_999 * (ledger.Dollar / 100)
	stayWorthMost = 999_999 * (ledger.Dollar / 100)
)

func (t Turn) WorthSaid() string {
	return t.centsWithin(t.amount().ToTheCent(), turnWorthMost)
}

func WorthSaidWidest() []string {
	return worthSaidWidest(turnWorthMost)
}

func StayWorthSaidWidest() []string {
	return worthSaidWidest(stayWorthMost)
}

func worthSaidWidest(most ledger.Picodollars) []string {
	past := most + ledger.Dollar/100
	none := Worth{Unpriced: []string{unpriced}}
	return []string{Worth{Amount: &past}.centsWithin(past, most), none.Cents()}
}

const stayRequestsMost = 99_999

func (a SessionAccount) RequestsSaid() string {
	return prose.CountedWithin(a.Requests, stayRequestsMost, "request")
}

func StayRequestsSaidWidest() string {
	return SessionAccount{Requests: stayRequestsMost + 1}.RequestsSaid()
}

func PointsWordsWidest(keys []string, form PointsForm) []status.Words {
	most := SessionAccount{Points: make(map[string]int, len(keys))}
	for _, key := range keys {
		most.Points[key] = pointsMost + 1
	}
	return most.PointsWords(form)
}

// Shares are summed across a window's resets, so a long session can pass a
// hundred.
const pointsMost = 999

func pointsHeld(points int) string {
	return prose.GroupedWithin(points, pointsMost)
}

func (p SessionPage) PointsKeys() []string {
	var keys []string
	for _, a := range p.Accounts {
		for _, key := range a.PointsKeys() {
			if !slices.Contains(keys, key) {
				keys = append(keys, key)
			}
		}
	}
	return keys
}

type PointsForm int

const (
	PointsWide PointsForm = iota
	PointsShort
)

func (a SessionAccount) PointsWords(form PointsForm) []status.Words {
	return a.pointsWords(form, pointsHeld)
}

func (a SessionAccount) pointsWords(form PointsForm, figure func(int) string) []status.Words {
	keys := a.PointsKeys()
	said := make([]status.Words, len(keys))
	for i, key := range keys {
		points := a.Points[key]
		lead, count := status.Plain(" · "), status.Words{status.Figure(figure(points))}
		of := " of " + status.InProse(status.NameOfKey(key))
		if i == 0 {
			lead = status.Plain("≈ ")
		}
		if form == PointsWide {
			of = " of its " + status.InProse(status.NameOfKey(key))
		}
		if i == 0 && form == PointsWide {
			count = append(count, status.Plain(strings.TrimPrefix(prose.Counted(points, "point"), prose.Grouped(points))))
		}
		said[i] = slices.Concat(status.Words{lead}, count, status.Words{status.Plain(of)})
	}
	return said
}

func (a SessionAccount) PointsKeys() []string {
	keys := slices.SortedFunc(maps.Keys(a.Points), status.CompareWindows(claude.Policy()))
	return slices.DeleteFunc(keys, func(key string) bool { return a.Points[key] == 0 })
}

func (a SessionAccount) PointsSaid() string {
	return slices.Concat(a.pointsWords(PointsWide, prose.Grouped)...).String()
}
