package dashboard

import (
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/dashboard/flex"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/theme"
	"github.com/leeovery/switchboard/internal/views"
)

type LogPanel struct {
	Of LogView
	// The columns as they showed when it opened: they lay COLUMNS out, so a tick never moves as
	// it's ticked.
	Laid     LogTicks
	Columns  LogTicks
	Filter   views.LogFilter
	Shows    views.EventFilter
	Lines    views.LogCount
	Events   views.EventCount
	Moment   status.Moment
	Sessions []views.LogSession
	Now      time.Time
	// 0 is the left side, 1 the right.
	side int
	on   [2]tickOn
	// What it picked as it opened: their sessions and models stay listed though today counts none
	// of them, so one let go can be ticked again.
	openedFilter views.LogFilter
	openedShows  views.EventFilter
}

func (p LogPage) Panel() LogPanel {
	return LogPanel{
		Of: p.Shown, Laid: p.Columns, Columns: p.Columns, Filter: p.Filter, Shows: p.Shows, openedFilter: p.Filter, openedShows: p.Shows,
	}
}

func (p LogPanel) TickedSessions() []string {
	return slices.Concat(sessionsOf(p.Of, p.openedFilter, p.openedShows), p.chosenSessions())
}

func (p LogPanel) chosenSessions() []string {
	return sessionsOf(p.Of, p.Filter, p.Shows)
}

func sessionsOf(of LogView, filter views.LogFilter, shows views.EventFilter) []string {
	if of == LogEvents {
		return shows.Sessions
	}
	return filter.Sessions
}

func (p LogPage) Applied(panel LogPanel) LogPage {
	p.Columns, p.Filter, p.Shows = panel.Columns, panel.Filter, panel.Shows
	return p.refiltered(panel.Of)
}

type tickGroup int

const (
	columnTick tickGroup = iota
	eventKindTick
	accountTick
	modelTick
	rowKindTick
	failedTick
	sessionTick
)

type tickOn struct {
	group tickGroup
	id    string
}

type tick struct {
	on     tickOn
	name   string
	ticked bool
	after  line
	toggle func(LogPanel) LogPanel
}

var tickedNameInk = ink{token: theme.TextPrimary}

const tickBox = 2

func (t tick) words() line {
	if t.ticked {
		return slices.Concat(line{{"■ ", keyInk}, {t.name, tickedNameInk}}, t.after)
	}
	return slices.Concat(line{{"□ ", dimInk}, {t.name, mutedInk}}, t.after)
}

func (p LogPanel) Moved(by int) LogPanel {
	ticks := p.sideTicks(p.side)
	if len(ticks) == 0 {
		return p
	}
	p.on[p.side] = ticks[min(max(p.cursor(ticks)+by, 0), len(ticks)-1)].on
	return p
}

func (p LogPanel) Sided(by int) LogPanel {
	p.side = min(max(p.side+by, 0), 1)
	return p
}

func (p LogPanel) Ticked() LogPanel {
	ticks := p.sideTicks(p.side)
	if len(ticks) == 0 {
		return p
	}
	return ticks[p.cursor(ticks)].toggle(p)
}

func (p LogPanel) cursor(ticks []tick) int {
	return max(slices.IndexFunc(ticks, func(t tick) bool { return t.on == p.on[p.side] }), 0)
}

func (p LogPanel) sideTicks(side int) []tick {
	if side == 0 {
		if p.Of == LogEvents {
			return p.eventKindTicks()
		}
		return p.columnTicks()
	}
	var ticks []tick
	for _, row := range p.choiceRows() {
		ticks = append(ticks, row.ticks...)
	}
	return append(ticks, p.sessionTicks()...)
}

func (p LogPanel) laidColumns() (shown, hidden []LogColumn) {
	for _, c := range EveryLogColumn()[1:] {
		if p.Laid.Shows(c) {
			shown = append(shown, c)
			continue
		}
		hidden = append(hidden, c)
	}
	return shown, hidden
}

func (p LogPanel) columnTicks() []tick {
	shown, hidden := p.laidColumns()
	var ticks []tick
	for _, c := range slices.Concat(shown, hidden) {
		ticks = append(ticks, tick{
			on: tickOn{columnTick, c.Name()}, name: c.Name(), ticked: p.Columns.Shows(c),
			toggle: func(p LogPanel) LogPanel { p.Columns = p.Columns.Toggled(c); return p },
		})
	}
	return ticks
}

func (p LogPanel) eventKindTicks() []tick {
	every := make([]string, len(eventKinds))
	for i, k := range eventKinds {
		every[i] = k.kind
	}
	ticks := make([]tick, len(eventKinds))
	for i, k := range every {
		ticks[i] = tick{
			on: tickOn{eventKindTick, k}, name: views.KindWord(k), ticked: views.Ticks(p.Shows.Kinds, k),
			toggle: func(p LogPanel) LogPanel { p.Shows.Kinds = views.Toggled(p.Shows.Kinds, every, k); return p },
		}
	}
	return ticks
}

type choiceRow struct {
	label string
	ticks []tick
	words line
}

func (p LogPanel) choiceRows() []choiceRow {
	rows := []choiceRow{{label: "accounts", ticks: p.accountTicks()}}
	if p.Of == LogRequests {
		rows = append(rows,
			choiceRow{label: "models", ticks: p.modelTicks()},
			choiceRow{label: "kinds", ticks: p.rowKindTicks()},
			choiceRow{label: "failed", ticks: []tick{p.failedTick()}},
		)
	}
	return append(rows, choiceRow{label: "sessions", words: line{{"every one, unless some are ticked", mutedInk}}})
}

func (p LogPanel) accountTicks() []tick {
	every := make([]string, len(p.Moment.Accounts))
	for i, a := range p.Moment.Accounts {
		every[i] = a.ID
	}
	chosen := p.Filter.Accounts
	if p.Of == LogEvents {
		chosen = p.Shows.Accounts
	}
	ticks := make([]tick, len(p.Moment.Accounts))
	for i, a := range p.Moment.Accounts {
		ticks[i] = tick{
			on: tickOn{accountTick, a.ID}, name: name(a), ticked: views.Ticks(chosen, a.ID),
			toggle: func(p LogPanel) LogPanel {
				if p.Of == LogEvents {
					p.Shows.Accounts = views.Toggled(p.Shows.Accounts, every, a.ID)
					return p
				}
				p.Filter.Accounts = views.Toggled(p.Filter.Accounts, every, a.ID)
				return p
			},
		}
	}
	return ticks
}

func (p LogPanel) modelTicks() []tick {
	every := p.Lines.ModelsListed(slices.Concat(p.openedFilter.Models, p.Filter.Models))
	ticks := make([]tick, len(every))
	for i, m := range every {
		ticks[i] = tick{
			on: tickOn{modelTick, m}, name: modelNamed(m), ticked: views.Ticks(p.Filter.Models, m),
			toggle: func(p LogPanel) LogPanel { p.Filter.Models = views.Toggled(p.Filter.Models, every, m); return p },
		}
	}
	return ticks
}

func (p LogPanel) rowKindTicks() []tick {
	counts := map[views.RowKind]int{views.RowRequest: p.Lines.Requests, views.RowCheck: p.Lines.Checks, views.RowCount: p.Lines.Counts}
	every := views.RowKinds()
	ticks := make([]tick, len(every))
	for i, k := range every {
		ticks[i] = tick{
			on: tickOn{rowKindTick, rowKindNames[k]}, name: rowKindNames[k], ticked: views.Ticks(p.Filter.Kinds, k),
			after:  line{{" " + prose.Grouped(counts[k]), mutedInk}},
			toggle: func(p LogPanel) LogPanel { p.Filter.Kinds = views.Toggled(p.Filter.Kinds, every, k); return p },
		}
	}
	return ticks
}

func (p LogPanel) failedTick() tick {
	return tick{
		on: tickOn{group: failedTick}, name: "only those that failed", ticked: p.Filter.Failed,
		after:  line{{" " + prose.Grouped(p.Lines.Failed), mutedInk}},
		toggle: func(p LogPanel) LogPanel { p.Filter.Failed = !p.Filter.Failed; return p },
	}
}

// Each tick's words are left to onlyPane, which knows the widths.
func (p LogPanel) sessionTicks() []tick {
	chosen := p.chosenSessions()
	ticks := make([]tick, len(p.Sessions))
	for i, s := range p.Sessions {
		ticks[i] = tick{
			on: tickOn{sessionTick, s.ID}, ticked: slices.Contains(chosen, s.ID),
			toggle: func(p LogPanel) LogPanel {
				if p.Of == LogEvents {
					p.Shows.Sessions = toggledIn(p.Shows.Sessions, s.ID)
					return p
				}
				p.Filter.Sessions = toggledIn(p.Filter.Sessions, s.ID)
				return p
			},
		}
	}
	return ticks
}

func toggledIn(choice []string, one string) []string {
	if i := slices.Index(choice, one); i >= 0 {
		return slices.Delete(slices.Clone(choice), i, i+1)
	}
	return append(slices.Clone(choice), one)
}

const (
	sessionDirAt      = 8
	sessionAccountAt  = 22
	sessionCountGap   = 1
	sessionDoingApart = 9
)

const sessionCountMost = 99_999

func sessionCountCells() int {
	return len(prose.Grouped(sessionCountMost))
}

const sessionStarted = "started "

func sessionDoingMost() int {
	return len(sessionStarted) + len(prose.TimeOfDayWidest())
}

func (p LogPanel) sessionParts() []flex.Part {
	count, tail := sessionCountCells(), sessionDoingApart+sessionDoingMost()
	account := labelColumn(recordedNatural(widestNamed(accountNames(p.Moment.Accounts))))
	account.Narrows = 2
	return []flex.Part{
		{Natural: todayAt[p.Of], Narrows: 1},
		{Least: sessionAccountAt, Natural: sessionAccountAt},
		account,
		{Least: count, Natural: count, Gap: sessionCountGap},
		{Least: tail, Natural: tail},
	}
}

type sessionColumns struct {
	at, account, cells int
}

func (p LogPanel) sessionColumns(width int) sessionColumns {
	s, _ := flex.Lay(width, p.sessionParts()...)
	last := s[len(s)-1]
	return sessionColumns{at: s[0].Size, account: s[2].Size, cells: last.At + last.Size - s[1].At}
}

func (p LogPanel) sessionWords(s views.LogSession, account int) line {
	count := p.sessionCount(s.Lines)
	if p.Of == LogEvents {
		count = p.sessionCount(s.Events)
	}
	countEnd := sessionAccountAt + account + sessionCountGap + sessionCountCells()
	words := line{{status.ShownID(s.ID), secondaryInk}}
	words = padTo(words, sessionDirAt-tickBox, line{{views.SessionDirName(s.Dir), mutedInk}})
	words = padTo(words, sessionAccountAt-tickBox, line{{labelledIn(named(p.Moment, s.Account), account), accountInk}})
	words = padTo(words, max(countEnd-tickBox-count[:1].width(), words.width()+sessionCountGap), count)
	if doing := sessionDoing(s, p.Now); doing.text != "" {
		words = padTo(words, max(countEnd+sessionDoingApart-tickBox, words.width()+p.doingGap()), line{doing})
	}
	return words
}

func (p LogPanel) sessionCount(n int) line {
	if p.Of == LogEvents {
		return countedSaid(n, "event", secondaryInk, mutedInk)
	}
	return line{{prose.Grouped(n), secondaryInk}, {" today", mutedInk}}
}

func (p LogPanel) doingGap() int {
	return sessionDoingApart - p.sessionCount(sessionCountMost)[1:].width()
}

func sessionDoing(s views.LogSession, now time.Time) span {
	switch doing, since := s.Doing(now); doing {
	case views.LogAsking:
		return span{"asking", asKnown(s.Activity, doingInk)}
	case views.LogStarted:
		return span{sessionStarted + prose.TimeOfDay(now, since), mutedInk}
	case views.LogIdle:
		if since.IsZero() {
			return span{"idle", mutedInk}
		}
		return span{"idle " + prose.SeenAgo(now, since), mutedInk}
	case views.LogEnded:
		return span{"ended " + prose.TimeOfDay(now, since), mutedInk}
	}
	return span{}
}
