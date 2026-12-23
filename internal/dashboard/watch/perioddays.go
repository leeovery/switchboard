package watch

import (
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/score"
	"github.com/leeovery/switchboard/internal/views"
)

// One read of the period serves both Projects and the List.
type periodDays struct {
	// days is of the days before today, from the start of from. It's nil till a
	// read lands.
	days *views.SessionDays
	from time.Time
	// read and fed count the changes to days and tailed, for what's built of them.
	read int
	// What the ledger's tail fed: today, and the days gone that no read stands for
	// yet.
	tailed  views.SessionDays
	fed     int
	reading bool
	// A read that a later one overtook is dropped.
	asked int
	// The date the days were last bounded or read on.
	boundOn string
}

type daysReadMsg struct {
	asked int
	days  views.SessionDays
	from  time.Time
	on    string
	beginning
}

func (m Model) readsDays() bool {
	switch m.view {
	case dashboard.Projects:
		return true
	case dashboard.Sessions:
		return m.sessionsTab.shown.Shown == dashboard.SessionsList
	}
	return false
}

// Only the days before today are read, as today is always the tail's.
func (m Model) readDays() (Model, tea.Cmd) {
	d := m.sessionDays
	if !m.readsDays() || d.reading || m.cfg.Ledger == nil {
		return m, nil
	}
	now := m.now()
	from := m.daysFrom(now)
	if d.days != nil && !from.Before(d.from) {
		return m, nil
	}
	l, pool, start := m.cfg.Ledger, m.cfg.PoolRead, m.begun.beganAsked(m.ledgerStart())
	m.sessionDays.asked++
	m.sessionDays.reading = true
	asked := m.sessionDays.asked
	return m, func() tea.Msg {
		msg := daysReadMsg{asked: asked, on: dayfile.DateOf(now)}
		if start != nil {
			msg.beginning = ledgerBegan(start, now)
			from = score.Later(from, msg.began)
		}
		msg.days, msg.from = views.ReadSessionDays(l, from, now, pool), from
		return msg
	}
}

func (m Model) daysFrom(now time.Time) time.Time {
	return score.Later(m.period.From(now, m.cfg.WeekStarts), m.begun.began)
}

func (m Model) daysRead(msg daysReadMsg) Model {
	if msg.asked != m.sessionDays.asked {
		return m
	}
	m.sessionDays.reading = false
	m.sessionDays.days, m.sessionDays.from, m.sessionDays.boundOn = &msg.days, msg.from, msg.on
	m.sessionDays.tailed = m.sessionDays.withoutRead(m.sessionDays.tailed)
	m.sessionDays.read++
	return m.learned(msg.beginning)
}

// Once a day, the days before from go, so a dashboard left open holds no more as
// days turn. It isn't counted as a read: a page reads its period's days alone, and
// is built afresh as the day turns anyway.
func (d periodDays) bounded(from time.Time, on string) periodDays {
	if d.days == nil || d.reading || d.boundOn == on {
		return d
	}
	d.boundOn = on
	if !d.from.Before(from) {
		return d
	}
	days := d.days.From(from, d.tailed)
	d.days, d.from = &days, from
	d.tailed = d.withoutRead(d.tailed)
	return d
}

// A day the tail fed goes only if the days read hold a later copy of it, or start
// after it.
func (d periodDays) withoutRead(days views.SessionDays) views.SessionDays {
	if d.days == nil {
		return days
	}
	return days.Without(*d.days)
}

type daysFeed struct {
	days views.SessionDays
	// A read of the days has been asked, so each day gone is kept. Till then only
	// today is, as the first read takes every day gone.
	keeps bool
	// The days before today to read again whole, oldest first.
	owed []string
	pool views.PoolRead
}

func (m Model) daysFeed(now time.Time) daysFeed {
	f := daysFeed{days: m.sessionDays.tailed, keeps: m.sessionDays.asked > 0, pool: m.cfg.PoolRead}
	if f.keeps {
		f.owed = m.owed(now)
	}
	return f
}

// Every day the tail read whole is taken in, owed or not, so a line another reader
// awaited reaches these days too.
func (f daysFeed) fed(read tailLines, now time.Time) views.SessionDays {
	if !f.keeps {
		return f.days.Tailed(read.gained, read.afresh, nil, nil, now, f.pool).TodayAlone()
	}
	return f.days.Tailed(read.gained, read.afresh, f.owed, read.days, now, f.pool)
}

func (d periodDays) tailFed(days views.SessionDays) periodDays {
	days = d.withoutRead(days)
	if days.Told(d.tailed) {
		d.fed++
	}
	d.tailed = days
	return d
}

// The tail must have been read today. Otherwise its fold of a day now gone, which
// may lack lines, would stand for that day, as it would just past midnight or
// after a night asleep.
func (m Model) daysReady(now time.Time) bool {
	return m.cfg.Ledger == nil || m.daysReached(now) && m.tail.readOn(views.Today(now))
}

func (m Model) daysReached(now time.Time) bool {
	d := m.sessionDays
	return d.days != nil && !m.daysFrom(now).Before(d.from)
}

// Reports whether the page already built can stay up meanwhile. If only the tail
// is behind, it's read at once, not at the next look.
func (m Model) daysWaited(now time.Time, built bool, period views.Period) (Model, bool) {
	if !m.daysReached(now) {
		return m, false
	}
	m.tail.due = m.tail.due || !m.tail.busy()
	return m, built && period == m.period
}

// Call it only once daysReady. Today is the tail's, however late a read of the
// days lands.
func (m Model) joinedDays() views.SessionDays {
	if m.cfg.Ledger == nil {
		return views.SessionDays{}
	}
	return m.sessionDays.tailed.Joined(*m.sessionDays.days)
}

type periodBuiltOf struct {
	// The reads of the days landed, the feeds of the tail that changed them, and
	// the folds of a day gone landed.
	read, fed, folds int
	period           views.Period
	day              string
	hour             int
	listed           []runningKey
}

func (m Model) daysBuiltOf(now time.Time, listed []runningKey) periodBuiltOf {
	if m.gone(now) {
		listed = wentOn(listed)
	}
	return periodBuiltOf{
		read: m.sessionDays.read, fed: m.sessionDays.fed, folds: m.pastDay.read, period: m.period, day: dayfile.DateOf(now),
		hour: todayHour(m.period, now, m.cfg.WeekStarts), listed: listed,
	}
}

func (b periodBuiltOf) same(o periodBuiltOf) bool {
	return b.read == o.read && b.fed == o.fed && b.folds == o.folds && b.period == o.period && b.day == o.day && b.hour == o.hour &&
		slices.Equal(b.listed, o.listed)
}

// A page of a period gone lists no session running now, but it tells that a
// session of the period went on after it.
func wentOn(listed []runningKey) []runningKey {
	var running []runningKey
	for _, k := range listed {
		if k.running {
			running = append(running, runningKey{id: k.id, running: true})
		}
	}
	return running
}

// A page is built again if any of these changes. What a running session is doing,
// and its mark, are left zero, as the page's Live tells those without a build.
type runningKey struct {
	id, dir, project, account, model string
	routing, routingCost             string
	running                          bool
	mark                             views.RowMark
	doing                            views.Doing
	since                            time.Time
	status                           int
	stale                            bool
}

func listingKeys(list views.SessionList, of func(views.ListedSession) bool) []runningKey {
	var keys []runningKey
	for _, s := range list.Sessions {
		if !of(s) {
			continue
		}
		k := runningKey{
			id: s.Session, dir: s.Dir, project: s.Project, account: s.Account, model: s.Model,
			routing: s.Routing.Words.String(), routingCost: s.Routing.CostSaid(), running: s.Running,
		}
		if a := s.Activity; !s.Running {
			k.mark, k.doing, k.since, k.status, k.stale = s.Mark, a.Doing, a.Since, a.Status, a.Stale
		}
		keys = append(keys, k)
	}
	return keys
}

func (m Model) periodInput(now time.Time, list views.SessionList) views.PeriodInput {
	return views.PeriodInput{
		Period: m.period, List: list, Hours: m.pastDayHeld(now), Names: m.moment(now), Prices: m.cfg.Prices, WeekStarts: m.cfg.WeekStarts,
		Family: m.cfg.Family, Now: now, Began: m.begun.began, Keep: m.cfg.LedgerKeep, Projects: m.cfg.Projects,
	}
}
