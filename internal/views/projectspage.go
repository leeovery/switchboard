package views

import (
	"cmp"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/score"
	"github.com/leeovery/switchboard/internal/status"
)

type PeriodInput struct {
	Period Period
	List   SessionList
	// The zero DayFold where none is read.
	Hours      DayFold
	Names      status.Namer
	Prices     ledger.Table
	WeekStarts time.Weekday
	Family     func(model string) string
	Now        time.Time
	// Began is zero where unknown. Of a pool's days, it's the pool's first day of
	// work.
	Began time.Time
	// As [ledger] keep gives it, zero for the default.
	Keep     time.Duration
	Projects status.Projects
}

func (in PeriodInput) span() periodSpan {
	return in.Period.spanAt(dayfile.CivilOf(in.Now), in.WeekStarts)
}

// A period gone lists none of today's List: nothing in it is of now.
func (in PeriodInput) lists() bool {
	return !in.span().gone
}

func (in PeriodInput) listed() SessionList {
	if !in.lists() {
		return SessionList{}
	}
	return in.List
}

type ProjectsPage struct {
	Period     Period
	Rows       []ProjectRow
	All        ProjectTotals
	Most       ProjectsMost
	Unkept     UnkeptDays
	PricesAsOf string

	tallies map[string]*projectTally
	in      PeriodInput
}

type UnkeptDays struct {
	// Zero where no day is unkept. Every is set where all of them are.
	KeptFrom time.Time
	Every    bool
}

func (u UnkeptDays) Said(now time.Time) string {
	switch {
	case u.KeptFrom.IsZero():
		return ""
	case u.Every:
		return "sessions no longer kept"
	}
	return "sessions before " + prose.DayMonthAt(now, u.KeptFrom) + " no longer kept"
}

func (u UnkeptDays) SaysNoSessions() bool {
	return !u.Every
}

// The most of any project's, so the page lays out alike whichever is chosen.
type ProjectsMost struct {
	Versions, Accounts int
	VersionCells       int
}

type ProjectTotals struct {
	Live, Sessions, Requests int
	Worth
}

// Path "" is the sessions with no directory, status.TemporaryFolders those of
// temporary folders, and Name is "" for both.
type ProjectRow struct {
	Path, Name string
	ProjectTotals
	// Nil where either worth is none.
	Share    *float64
	Tokens   Tokens
	ByFamily []FamilyWorth
	// Zero where no request arrived in the period.
	Last time.Time
	// The busiest of its running sessions', Idle where none runs.
	Activity Activity
}

func (r ProjectRow) NoDirectory() bool {
	return r.Path == ""
}

func (r ProjectRow) Temporary() bool {
	return r.Path == status.TemporaryFolders
}

func (r ProjectRow) Pathless() bool {
	return r.NoDirectory() || r.Temporary()
}

func (d SessionDays) Projects(in PeriodInput) ProjectsPage {
	return d.tallied(in).page(in)
}

type SessionLog struct {
	Period   Period
	Sessions []PeriodSession
	All      ProjectTotals
	Unkept   UnkeptDays

	in PeriodInput
}

func (l SessionLog) CountsTold() bool {
	return !l.Unkept.Every
}

func (d SessionDays) SessionLog(in PeriodInput) SessionLog {
	t := d.tallied(in)
	names := t.names()
	sessions := make(map[string]*sessionTally)
	projectNamed := make(map[string]string)
	for _, p := range t.all {
		maps.Copy(sessions, p.sessions)
		for id := range p.sessions {
			projectNamed[id] = names[p.path]
		}
	}
	return SessionLog{
		Period: in.Period, Sessions: periodRows(sessions, in, projectNamed), All: t.totals(), Unkept: t.unkept, in: in,
	}
}

// A session belongs to one project, where it last ran in the period, and starts
// at its first request, even one before the period.
func (d SessionDays) tallied(in PeriodInput) projectTallies {
	span := in.span()
	told := unkept(span, in.Began, d.lines.Oldest(in.Keep, in.Now))
	counted := span.keptOf(told)
	first := counted.first.Format(time.DateOnly)
	hours := in.Period.HoursFold(in.Now, in.WeekStarts, in.Hours, d.TodayFold())
	t := projectTallies{
		all: make(map[string]*projectTally), price: pricing{prices: in.Prices, date: dayfile.DateOf(in.Now)}, v: versions{table: in.Prices, family: in.Family},
		projects: in.Projects, hoursOn: hours.hoursOn(), unkept: told,
	}
	listed := in.listed()
	places := d.sessionPlaces(counted, listed)
	d.each(counted, func(date string, s *foldedSession) {
		p := t.of(places[s.ID])
		p.take(date, s.DaySession, t.price, t.v)
		if date != t.hoursOn {
			return
		}
		if folded, ok := hours.held.held[s.ID]; ok {
			p.hourly(folded.hours, t.price)
		}
	})
	running := make(map[string]bool)
	for _, s := range listed.Sessions {
		if s.Running {
			t.of(places[s.Session]).run(s)
			running[s.Session] = true
		}
	}
	t.ofPeriod(running)
	t.started(d.startedBefore(first))
	if span.gone {
		t.wentOn(d.wentOnAfter(span, in.List))
	}
	return t
}

func (d SessionDays) sessionPlaces(s periodSpan, list SessionList) map[string]sessionPlace {
	places := make(map[string]sessionPlace)
	ranIn := func(id string, q sessionPlace) { places[id] = places[id].after(q) }
	d.each(s, func(_ string, s *foldedSession) { ranIn(s.ID, s.place()) })
	for _, s := range list.Sessions {
		if s.Running {
			ranIn(s.Session, s.place())
		}
	}
	return places
}

func (d SessionDays) wentOnAfter(s periodSpan, list SessionList) map[string]bool {
	on := make(map[string]bool)
	d.each(s.after(), func(_ string, s *foldedSession) {
		if !s.LastRequest.IsZero() {
			on[s.ID] = true
		}
	})
	for _, s := range list.Sessions {
		if s.Running {
			on[s.Session] = true
		}
	}
	return on
}

// None where the day work began isn't known, as no day can then be told from
// one before it.
func unkept(s periodSpan, began time.Time, oldest OldestDay) UnkeptDays {
	first, last := begunFrom(s.first, began), s.last
	if !s.gone || began.IsZero() || first.After(last) || oldest.kept(first.Format(time.DateOnly)) {
		return UnkeptDays{}
	}
	return UnkeptDays{KeptFrom: dayfile.CivilOf(oldest.Day.Start), Every: !oldest.kept(last.Format(time.DateOnly))}
}

func (s periodSpan) keptOf(unkept UnkeptDays) periodSpan {
	if unkept.KeptFrom.After(s.first) {
		s.first = unkept.KeptFrom
	}
	return s
}

// The fold of the tail may be of yesterday, where the day turned since the tail
// was read, so its day comes from the fold, not the days gone.
func (d SessionDays) each(s periodSpan, f func(date string, s *foldedSession)) {
	first, through, today := s.first.Format(time.DateOnly), s.through().Format(time.DateOnly), s.today.Format(time.DateOnly)
	for _, day := range d.days {
		if day.date >= first && day.date <= through && day.date < today && day.date != d.today.Date {
			for _, s := range day.sessions {
				f(day.date, &foldedSession{DaySession: s})
			}
		}
	}
	if d.today.Date >= first && d.today.Date <= through {
		for _, s := range d.held.held {
			f(d.today.Date, s)
		}
	}
}

// begun holds the starts found by walking back past the days held.
func (d SessionDays) startedBefore(first string) map[string]time.Time {
	started := make(map[string]time.Time, len(d.begun))
	maps.Copy(started, d.begun)
	note := func(s *DaySession) {
		if was, ok := started[s.ID]; !s.FirstRequest.IsZero() && (!ok || s.FirstRequest.Before(was)) {
			started[s.ID] = s.FirstRequest
		}
	}
	for _, day := range d.days {
		if day.date < first {
			for i := range day.sessions {
				note(&day.sessions[i])
			}
		}
	}
	if d.today.Date < first {
		for _, s := range d.held.held {
			note(&s.DaySession)
		}
	}
	return started
}

func (p ProjectsPage) Project(path string) (ProjectPage, bool) {
	i := slices.IndexFunc(p.Rows, func(r ProjectRow) bool { return r.Path == path })
	if i < 0 {
		return ProjectPage{}, false
	}
	return p.tallies[path].page(p.Rows[i], p.in, p.Unkept), true
}

type projectTallies struct {
	all      map[string]*projectTally
	price    pricing
	v        versions
	projects status.Projects
	hoursOn  string
	unkept   UnkeptDays
}

func (t projectTallies) of(ran sessionPlace) *projectTally {
	path := t.projects.Of(ran.project, ran.dir)
	p, ok := t.all[path]
	if !ok {
		p = &projectTally{path: path, sessions: make(map[string]*sessionTally), families: familySums{}, models: modelTally{},
			accounts: make(map[string]Worth), days: dayWorths{}, hours: hourWorths{date: t.hoursOn}}
		t.all[path] = p
	}
	return p
}

func (t projectTallies) wentOn(on map[string]bool) {
	for _, p := range t.all {
		for id, st := range p.sessions {
			st.wentOn = on[id]
		}
	}
}

func (t projectTallies) ofPeriod(running map[string]bool) {
	for path, p := range t.all {
		maps.DeleteFunc(p.sessions, func(id string, st *sessionTally) bool { return !st.inPeriod(running[id]) })
		if len(p.sessions) == 0 {
			delete(t.all, path)
		}
	}
}

func (st *sessionTally) inPeriod(running bool) bool {
	return running || st.requests > 0
}

func (t projectTallies) started(started map[string]time.Time) {
	for _, p := range t.all {
		for id, st := range p.sessions {
			if at, ok := started[id]; ok && (st.firstRequest.IsZero() || at.Before(st.firstRequest)) {
				st.firstRequest = at
			}
		}
	}
}

func (t projectTallies) names() map[string]string {
	paths := slices.DeleteFunc(slices.Collect(maps.Keys(t.all)), func(p string) bool { return p == status.TemporaryFolders })
	return status.ProjectNames(paths, math.MaxInt)
}

func (t projectTallies) page(in PeriodInput) ProjectsPage {
	names := t.names()
	page := ProjectsPage{Period: in.Period, All: t.totals(), Unkept: t.unkept, PricesAsOf: in.Prices.AsOf, tallies: t.all, in: in}
	listed := in.listed()
	for _, p := range t.all {
		page.Rows = append(page.Rows, p.row(names[p.path], listed, t.v, page.All))
		byModel := p.byModel(t.v)
		page.Most.Versions = max(page.Most.Versions, len(byModel))
		page.Most.Accounts = max(page.Most.Accounts, len(p.accounts))
		for _, v := range byModel {
			page.Most.VersionCells = max(page.Most.VersionCells, ansi.StringWidth(v.Version.Name))
		}
	}
	slices.SortFunc(page.Rows, func(a, b ProjectRow) int {
		return cmp.Or(cmp.Compare(b.amount(), a.amount()), strings.Compare(a.Name, b.Name), strings.Compare(a.Path, b.Path))
	})
	return page
}

func (t projectTallies) totals() ProjectTotals {
	var all ProjectTotals
	sessions := make(map[string]bool)
	for _, p := range t.all {
		all.Live += p.live
		all.Requests += p.requests
		all.add(p.worth)
		for id := range p.sessions {
			sessions[id] = true
		}
	}
	all.Sessions = len(sessions)
	return all
}

type projectTally struct {
	path     string
	sessions map[string]*sessionTally
	live     int
	requests int
	worth    Worth
	tokens   Tokens
	families familySums
	models   modelTally
	accounts map[string]Worth
	days     dayWorths
	hours    hourWorths
	last     time.Time
}

type sessionTally struct {
	id string
	sessionPlace
	requests                  int
	worth                     Worth
	firstRequest, lastRequest time.Time
	lastLine                  time.Time
	naming                    naming
	lastDay                   string
	moves                     []dayMove
	wentOn                    bool
}

func (p *projectTally) session(id string) *sessionTally {
	s, ok := p.sessions[id]
	if !ok {
		s = &sessionTally{id: id}
		p.sessions[id] = s
	}
	return s
}

func (p *projectTally) take(date string, s DaySession, price pricing, v versions) {
	st := p.session(s.ID)
	st.sessionPlace = st.after(s.place())
	st.lastLine = score.Later(st.lastLine, s.Last)
	st.naming = st.naming.with(s.naming)
	if date >= st.lastDay {
		st.lastDay, st.moves = date, s.moves
	}
	if !s.FirstRequest.IsZero() && (st.firstRequest.IsZero() || s.FirstRequest.Before(st.firstRequest)) {
		st.firstRequest = s.FirstRequest
	}
	st.lastRequest = score.Later(st.lastRequest, s.LastRequest)
	p.last = score.Later(p.last, s.LastRequest)
	for _, u := range s.Uses {
		w := price.worth(u.Spent)
		st.requests += u.Requests
		st.worth.add(w)
		p.requests += u.Requests
		p.worth.add(w)
		p.tokens.count(u.Tokens)
		if u.Model != "" {
			p.families.add(v.familyOf(u.Model), w)
		}
		p.models.worth(v, u.Model, w, u.Tokens, u.Account)
		if u.Account != "" {
			on := p.accounts[u.Account]
			on.add(w)
			p.accounts[u.Account] = on
		}
		p.days.add(date, w)
	}
}

func (p *projectTally) hourly(hours accountHours, price pricing) {
	for _, on := range hours {
		for h := range on {
			p.hours.worth[h].add(price.worth(on[h]))
		}
	}
}

func (p *projectTally) run(s ListedSession) {
	p.live++
	p.session(s.Session)
}

func (p *projectTally) row(name string, list SessionList, v versions, all ProjectTotals) ProjectRow {
	return ProjectRow{
		Path: p.path, Name: name,
		Live: p.live, Sessions: len(p.sessions), Requests: p.requests, Worth: p.worth,
		Share: shareOf(p.worth, all.amount()), Tokens: p.tokens,
		ByFamily: v.byFamily(p.families), Last: p.last, Activity: p.doingIn(list),
	}
}

func (p *projectTally) doingIn(list SessionList) Activity {
	var doing Activity
	for _, s := range list.Sessions {
		if _, ours := p.sessions[s.Session]; ours && s.Running {
			doing = doing.with(s.Activity)
		}
	}
	return doing
}
