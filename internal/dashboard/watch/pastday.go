package watch

import (
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/views"
)

type pastDay struct {
	fold views.DayFold
	// "" till a read lands. read counts those that have.
	date string
	read int
	// It was read while the tail still owed some of the day's lines, so it's read
	// again once the tail has read them.
	early bool
	// The date a read under way reads, "" for none.
	reading string
}

type pastDayReadMsg struct {
	date  string
	early bool
	fold  views.DayFold
}

func (m Model) pastDayWanted(now time.Time) (string, bool) {
	date, gone, ok := m.period.Day(now, m.cfg.WeekStarts)
	if !ok || !gone {
		return "", false
	}
	return date, m.view == dashboard.Projects || m.view == dashboard.Accounts && m.accounts.shown.View() != dashboard.AccountsTokens
}

// Yesterday's fold, read as the day turned, is read again once the tail has read
// the day's last lines. None is read while the tail's own fold charts the day:
// that waits for the tail to be read today.
func (m Model) readPastDay() (Model, tea.Cmd) {
	now := m.now()
	date, wanted := m.pastDayWanted(now)
	d := m.pastDay
	if !wanted || d.reading != "" || m.cfg.Ledger == nil || d.date == date && !d.early || m.hoursFold(now).Tailed() {
		return m, nil
	}
	early := m.owes(date, now)
	if d.date == date && early {
		return m, nil
	}
	l, keep, pool := m.cfg.Ledger, m.cfg.LedgerKeep, m.cfg.PoolRead
	m.pastDay.reading = date
	return m, func() tea.Msg {
		return pastDayReadMsg{date: date, early: early, fold: views.ReadDayFold(l, date, keep, now, pool)}
	}
}

// Dropped if the dial has left the day since.
func (m Model) pastDayRead(msg pastDayReadMsg) Model {
	m.pastDay.reading = ""
	if date, gone, ok := m.period.Day(m.now(), m.cfg.WeekStarts); ok && gone && date == msg.date {
		m.pastDay = pastDay{fold: msg.fold, date: msg.date, read: m.pastDay.read + 1, early: msg.early}
	}
	return m
}

func (m Model) pastDayHeld(now time.Time) views.DayFold {
	if date, gone, ok := m.period.Day(now, m.cfg.WeekStarts); ok && gone && date == m.pastDay.date {
		return m.pastDay.fold
	}
	return views.DayFold{}
}

func (m Model) hoursFold(now time.Time) views.DayFold {
	return m.period.HoursFold(now, m.cfg.WeekStarts, m.pastDayHeld(now), m.sessionDays.tailed.TodayFold())
}

// The tail's fold can't stand for a day gone, as it lacks the lines filed since
// the tail was last read on it.
func (m Model) hoursReady(now time.Time) bool {
	date, wanted := m.pastDayWanted(now)
	switch {
	case m.cfg.Ledger == nil || !wanted:
		return true
	case m.hoursFold(now).Tailed():
		return false
	}
	return m.pastDay.date == date
}

// The tail is asked for at every message till a read lands on today, as one asked
// before midnight may land after it and leave the page waiting.
func (m Model) hoursWaited(now time.Time) Model {
	if _, wanted := m.pastDayWanted(now); wanted && m.hoursFold(now).Tailed() {
		m.tail.due = m.tail.due || !m.tail.busy()
	}
	return m
}

// The tail is followed for this till it has read the lines of the day it owes.
func (m Model) pastDayTailed(now time.Time) bool {
	date, wanted := m.pastDayWanted(now)
	return wanted && (m.pastDay.date == date && m.pastDay.early || m.hoursFold(now).Tailed())
}

func (m Model) owes(date string, now time.Time) bool {
	return slices.Contains(m.owed(now), date)
}

func (m Model) owed(now time.Time) []string {
	owed := slices.Concat(m.sessionDays.tailed.Owed(now), m.tail.missed(views.Today(now)))
	return slices.Compact(slices.Sorted(slices.Values(owed)))
}

// fed is -1 if a read charts the day rather than the tail, so the page isn't built
// again as the tail grows. Both are zero for a period of more than a day.
type hoursOf struct {
	fed, read int
}

func (m Model) hoursOf(now time.Time, hours views.DayFold) hoursOf {
	if _, _, ok := m.period.Day(now, m.cfg.WeekStarts); !ok {
		return hoursOf{}
	}
	of := hoursOf{fed: -1, read: m.pastDay.read}
	if hours.Tailed() {
		of.fed = m.sessionDays.fed
	}
	return of
}
