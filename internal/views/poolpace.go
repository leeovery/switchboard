package views

import (
	"cmp"
	"math"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/pace"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/score"
	"github.com/leeovery/switchboard/internal/status"
)

// PoolPace is what switchboard pace prints. Every use is a share of the pool's largest account an
// hour, over From to To.
type PoolPace struct {
	Pool      string `json:"pool,omitempty"`
	PoolLabel string `json:"pool_label,omitempty"`
	// Zero while it's status.PaceStarting.
	From    time.Time          `json:"from,omitzero"`
	To      time.Time          `json:"to,omitzero"`
	Unknown status.PaceUnknown `json:"unknown,omitempty"`
	// nil while Unknown.
	Used *float64 `json:"used,omitempty"`
	// As status.Pace has it.
	Recent  *float64  `json:"recent,omitempty"`
	CanTake float64   `json:"can_take"`
	Until   time.Time `json:"until,omitzero"`
	// How the pool stands now, where the hook goes by how it has stood for half an hour. "" on pace,
	// while slowing, over a longer span, and if the pool can take nothing.
	Advice pace.Advice `json:"advice,omitempty"`
	// CanTake over Used, 0 without Advice or with nothing used.
	Scale        float64 `json:"scale,omitzero"`
	PercentWorth float64 `json:"percent_worth,omitzero"`
	// nil while the pool's sessions are told of its pace, false if the config says not to.
	Told     *bool         `json:"told,omitempty"`
	Sessions []PaceSession `json:"sessions"`

	lastHour bool
	slowing  bool
	// Sessions hold the one asked for alone, so Facts and Rows are of it.
	one bool
}

type PaceSession struct {
	Session string `json:"session"`
	Name    string `json:"name,omitempty"`
	PaceUse
	// 0 unless the pool leans and the session is asked to come to something.
	ComeTo    float64         `json:"come_to,omitzero"`
	Untold    status.Untold   `json:"untold,omitempty"`
	Main      PaceUse         `json:"main"`
	Subagents []PacedSubagent `json:"subagents,omitempty"`
}

type PacedSubagent struct {
	ID string `json:"id"`
	PaceUse
}

// PaceUse's Used is 0 while the pool's is unknown. Worth is in dollars.
type PaceUse struct {
	Used  float64 `json:"used"`
	Worth float64 `json:"worth"`
}

// PoolPaceOf shows p with every session that used anything in it.
func PoolPaceOf(p Paced) PoolPace {
	shown := p.shown()
	for _, s := range p.Sessions {
		if s.Worth > 0 {
			shown.Sessions = append(shown.Sessions, p.session(s, shown.Advice))
		}
	}
	return shown
}

// Paced is a pool's pace, of the last hour unless PaceSince took it over a longer span.
type Paced struct {
	status.Pace
	since bool
}

func LastHour(p status.Pace) Paced {
	return Paced{Pace: p}
}

func (p Paced) shown() PoolPace {
	shown := PoolPace{
		Pool: p.PoolID, PoolLabel: p.PoolLabel, From: p.From, To: p.To, Unknown: p.Unknown, CanTake: p.CanTake, Until: p.Until,
		PercentWorth: p.PercentWorth, Told: p.Told, Sessions: []PaceSession{}, lastHour: !p.since,
	}
	if p.Unknown != "" {
		return shown
	}
	shown.Used, shown.Recent = &p.Used, p.Recent
	if shown.lastHour && p.CanTake > 0 {
		recent := *cmp.Or(p.Recent, &p.Used)
		shown.Advice = pace.Leans(p.Used, recent, p.CanTake)
		shown.slowing = pace.Slowing(p.Used, recent, p.CanTake)
	}
	if shown.Advice != pace.AdviceNone && p.Used > 0 {
		shown.Scale = p.CanTake / p.Used
	}
	return shown
}

func (p Paced) session(s status.PacedSession, advice pace.Advice) PaceSession {
	shown := PaceSession{Session: s.ID, Name: s.Name, Used: s.Used, Worth: s.Worth, Untold: s.Untold}
	if advice != pace.AdviceNone {
		shown.ComeTo = s.ComeTo
	}
	main := s.Worth
	for _, a := range s.Subagents {
		main -= a.Worth
		shown.Subagents = append(shown.Subagents, PacedSubagent{ID: a.ID, Used: a.Used, Worth: a.Worth})
	}
	shown.Main = PaceUse{Used: s.Main, Worth: withoutSliver(main)}
	return shown
}

// Dollars taken from dollars can leave a sliver, either side of nothing.
func withoutSliver(dollars float64) float64 {
	return max(math.Round(dollars*1e9)/1e9, 0)
}

// PaceNamed finds the one session given names among the paces. A session in several pools is shown
// in the one it used most in. If none has it but the router is still reading a pool's use, it's that
// pool's pace, which says so. It reports false if none has it otherwise.
func PaceNamed(given string, paces []Paced) (PoolPace, SessionNamed, bool) {
	var ids []string
	for _, p := range paces {
		for _, s := range p.Sessions {
			ids = append(ids, s.ID)
		}
	}
	named := NamedAmong(given, ids)
	var in Paced
	var found *status.PacedSession
	for _, p := range paces {
		i := slices.IndexFunc(p.Sessions, func(s status.PacedSession) bool { return s.ID == named.ID })
		if i >= 0 && (found == nil || p.Sessions[i].Worth > found.Worth) {
			in, found = p, &p.Sessions[i]
		}
	}
	if found == nil {
		i := slices.IndexFunc(paces, func(p Paced) bool { return !p.since && p.Unknown == status.PaceStarting })
		if i < 0 || named.Several != nil {
			return PoolPace{}, named, false
		}
		return PoolPaceOf(paces[i]), named, true
	}
	shown := in.shown()
	shown.one = true
	shown.Sessions = []PaceSession{in.session(*found, shown.Advice)}
	return shown, named, true
}

// PaceCells is a phone's width, which every line keeps to.
const PaceCells = 52

const (
	PaceLabelCells = 13
	paceGap        = 2
)

type PaceFact struct{ Label, Says string }

func (p PoolPace) Span(now time.Time) string {
	if p.lastHour {
		return "last hour"
	}
	return "since " + prose.PastAt(now, p.From)
}

func (p PoolPace) Facts(now time.Time) []PaceFact {
	facts := p.poolFacts
	if p.one {
		facts = p.sessionFacts
	}
	return append(facts(now), p.telling()...)
}

// telling is nil over a longer span, which asks nothing of a session anyway.
func (p PoolPace) telling() []PaceFact {
	if !p.lastHour || p.Told == nil || *p.Told {
		return nil
	}
	return []PaceFact{{"telling", "off in the config: no session is told"}}
}

func (p PoolPace) poolFacts(now time.Time) []PaceFact {
	if p.Used == nil {
		return append([]PaceFact{{"using", "not known yet"}}, p.capacityAlone(now)...)
	}
	facts := []PaceFact{{"using", prose.PercentHundredths(*p.Used) + anHour}, {"can take", p.canTake(now)}}
	switch {
	case p.Advice == pace.AdviceEase:
		facts = append(facts, PaceFact{"ease off", "to " + prose.Percent(p.Scale) + " of what's used, biggest first"})
	case p.Advice == pace.AdviceRoom && p.Scale == 0:
		facts = append(facts, PaceFact{"room for", "all of it"})
	case p.Advice == pace.AdviceRoom:
		facts = append(facts, PaceFact{"room for", p.more()})
	case p.slowing:
		facts = append(facts, PaceFact{"slowing", prose.PercentHundredths(*p.Recent) + " an hour in the " + recentSpan()})
	case p.onPace():
		facts = append(facts, PaceFact{"on pace", ""})
	}
	return facts
}

// more never says more times than there's room for.
func (p PoolPace) more() string {
	switch times := int(p.Scale + score.Tolerance); {
	case times >= 10:
		return "over 10 times as much"
	case times >= 2:
		return prose.Times(times) + " as much"
	}
	return prose.Percent(p.Scale-1) + " more"
}

func (p PoolPace) onPace() bool {
	return p.lastHour && p.Used != nil && p.CanTake > 0 && p.Advice == pace.AdviceNone && !p.slowing
}

func recentSpan() string {
	return "last " + prose.Counted(pace.RecentMinutes, "minute")
}

const anHour = " of an account an hour"

func (p PoolPace) canTake(now time.Time) string {
	if p.CanTake <= 0 {
		return p.canTakeNothing(now)
	}
	most := prose.PercentHundredths(p.CanTake)
	if p.Until.IsZero() {
		return most
	}
	return most + ", until more comes back " + prose.Dated(now, p.Until)
}

func (p PoolPace) canTakeNothing(now time.Time) string {
	if p.Until.IsZero() {
		return "nothing for now"
	}
	return "nothing until more comes back " + prose.Dated(now, p.Until)
}

// With no use above it to say of what the figure is.
func (p PoolPace) capacityAlone(now time.Time) []PaceFact {
	if p.CanTake <= 0 {
		return []PaceFact{{"can take", p.canTakeNothing(now)}}
	}
	facts := []PaceFact{{"can take", prose.PercentHundredths(p.CanTake) + anHour}}
	if !p.Until.IsZero() {
		facts = append(facts, PaceFact{"until", "more comes back " + prose.Dated(now, p.Until)})
	}
	return facts
}

// Why says, in lines, why the use isn't known. nil while it is.
func (p PoolPace) Why() []string {
	var why []string
	switch p.Unknown {
	case status.PaceStarting:
		why = []string{"The router started a moment ago, and is still", "reading what was used before."}
	case status.PaceTooLittleUse:
		why = []string{"Too little was used in the last day to measure by."}
	}
	if p.Unknown != "" && len(p.Sessions) > 0 {
		why = append(why, "What's below is worth at API prices.")
	}
	return why
}

// Rows are each session's name, figures and note, or the parts of the one asked for. A name is cut
// so its row fits PaceCells.
func (p PoolPace) Rows() [][]string {
	if p.one {
		return p.parts()
	}
	rows := make([][]string, len(p.Sessions))
	var figures, notes int
	for i, s := range p.Sessions {
		rows[i] = []string{"", p.figures(s), s.note()}
		figures, notes = max(figures, utf8.RuneCountInString(rows[i][1])), max(notes, utf8.RuneCountInString(rows[i][2]))
	}
	for i, s := range p.Sessions {
		rows[i][0] = prose.Truncate(s.shownName(), PaceCells-figures-notes-2*paceGap)
	}
	return rows
}

func (s PaceSession) shownName() string {
	return cmp.Or(prose.Clean(s.Name), status.ShortID(prose.Clean(s.Session)))
}

func (p PoolPace) figures(s PaceSession) string {
	if s.ComeTo > 0 {
		return prose.Points(s.Used) + " → " + prose.Points(s.ComeTo)
	}
	return p.figure(s.PaceUse)
}

func (p PoolPace) figure(u PaceUse) string {
	if p.Used == nil {
		return worthOf(u.Worth).GroupedCents()
	}
	return prose.Points(u.Used)
}

func worthOf(dollars float64) ledger.Picodollars {
	return ledger.Picodollars(math.Round(dollars * float64(ledger.Dollar)))
}

func (s PaceSession) note() string {
	switch {
	case s.Untold == status.UntoldLighter:
		return "others use more"
	case s.Untold != "":
		return "too " + string(s.Untold) + " to be told"
	case len(s.Subagents) > 0:
		return prose.Counted(len(s.Subagents), "subagent")
	}
	return ""
}

func (p PoolPace) sessionFacts(now time.Time) []PaceFact {
	s := p.Sessions[0]
	facts := []PaceFact{{"session", prose.Truncate(s.shownName(), PaceCells-PaceLabelCells)}}
	if p.Used == nil {
		facts = append(facts, PaceFact{"used", p.figure(s.PaceUse)})
	} else {
		facts = append(facts, PaceFact{"using", prose.PercentHundredths(s.Used) + anHour})
	}
	if p.CanTake <= 0 {
		facts = append(facts, PaceFact{"can take", p.canTakeNothing(now)})
	}
	switch {
	case s.ComeTo > 0 && p.Advice == pace.AdviceEase:
		facts = append(facts, PaceFact{"ease off", "to " + prose.PercentHundredths(s.ComeTo)})
	case s.ComeTo > 0:
		facts = append(facts, PaceFact{"room to", "go up to " + prose.PercentHundredths(s.ComeTo)})
	case s.Untold == status.UntoldLighter:
		facts = append(facts, PaceFact{s.note() + ", so not asked", ""})
	case s.Untold != "":
		facts = append(facts, PaceFact{s.note(), ""})
	case p.slowing:
		facts = append(facts, PaceFact{"slowing", "the pool, in the " + recentSpan()})
	case p.onPace():
		facts = append(facts, PaceFact{"on pace", ""})
	}
	return facts
}

// The session's main conversation and its subagents, the most use first.
func (p PoolPace) parts() [][]string {
	s := p.Sessions[0]
	type part struct {
		name string
		PaceUse
	}
	var parts []part
	if s.Main.Worth > 0 {
		parts = append(parts, part{name: "main", PaceUse: s.Main})
	}
	for _, a := range s.Subagents {
		parts = append(parts, part{name: status.ShortID(prose.Clean(a.ID)), PaceUse: a.PaceUse})
	}
	slices.SortStableFunc(parts, func(a, b part) int { return cmp.Compare(b.Worth, a.Worth) })
	rows := make([][]string, len(parts))
	for i, a := range parts {
		rows[i] = []string{a.name, p.figure(a.PaceUse)}
	}
	return rows
}
