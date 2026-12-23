package watch

import (
	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/views"
)

type keptReach struct {
	filter views.LogFilter
	// The earliest day that may hold a line the filter keeps, "" if none may.
	from string
	read bool
}

type reachMsg struct {
	reach keptReach
}

func (r keptReach) of(f views.LogFilter) bool {
	return r.read && r.filter.Equal(f)
}

type filedReach struct {
	// Without its sessions, as only kinds and accounts are looked for.
	shows views.EventFilter
	// The earliest day holding an event the filter keeps, "" if none does.
	from string
	read bool
}

type filedReachMsg struct {
	reach filedReach
}

func (r filedReach) of(f views.EventFilter) bool {
	f.Sessions = nil
	return r.read && r.shows.Equal(f)
}

func reaches(from string, span views.LedgerDay) bool {
	return from == "" || from >= span.Date
}

func (t logTab) wantsReach(rows int) bool {
	f, bounds := t.page.Reach()
	return bounds && !t.reach.of(f) && t.oldest.Day.Date != "" && t.page.WantsDayBefore(rows)
}

// If something bounds how far back the table goes, that has to be known first, or
// it would read on past the last day that could add to it.
func (t logTab) wantsDayBefore(rows int) bool {
	f, bounds := t.page.Reach()
	return t.page.WantsDayBefore(rows) && (!bounds || t.reach.of(f)) && (!t.boundsFiled() || t.filedReach.of(t.page.Shows))
}

// No summary tells the days of an event's kind or account, so how far back they go
// is read from the router's files.
func (t logTab) boundsFiled() bool {
	return t.page.Shown == dashboard.LogEvents && t.page.Shows.Bounds() && t.filed.Day.Date != ""
}

func (t logTab) wantsFiledReach(rows int) bool {
	return t.boundsFiled() && !t.filedReach.of(t.page.Shows) && t.page.WantsDayBefore(rows)
}

func (t logTab) atReach() bool {
	f, bounds := t.page.Reach()
	kept := bounds && t.reach.of(f) && reaches(t.reach.from, t.from)
	return kept || t.boundsFiled() && t.filedReach.of(t.page.Shows) && reaches(t.filedReach.from, t.from)
}

func (m Model) readReach() (Model, tea.Cmd) {
	r, oldest := m.logReaders(), m.log.oldest.Day
	filter, _ := m.log.page.Reach()
	m.log.reading = true
	return m, func() tea.Msg {
		return reachMsg{reach: keptReach{filter: filter, from: filter.KeptFrom(r.pool.Days(r.ledger).Days(oldest.Start)), read: true}}
	}
}

func (m Model) reachRead(msg reachMsg) Model {
	m.log.reading, m.log.reach = false, msg.reach
	return m
}

func (m Model) readFiledReach() (Model, tea.Cmd) {
	filed, from, now := m.cfg.Events, m.log.filed.Day.Start, m.now()
	shows := m.log.page.Shows
	shows.Sessions = nil
	m.log.reading = true
	return m, func() tea.Msg {
		return filedReachMsg{reach: filedReach{shows: shows, from: shows.FiledFrom(filed, from, now), read: true}}
	}
}

func (m Model) filedReachRead(msg filedReachMsg) Model {
	m.log.reading, m.log.filedReach = false, msg.reach
	return m
}
