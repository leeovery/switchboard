package views

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/score"
	"github.com/leeovery/switchboard/internal/status"
)

type SessionList struct {
	GeneratedAt time.Time       `json:"generated_at"`
	PricesAsOf  string          `json:"prices_as_of"`
	Sessions    []ListedSession `json:"sessions"`
	Today       SessionsToday   `json:"today"`
}

// Fields may be added to it, never renamed.
type ListedSession struct {
	Session string `json:"session"`
	// "" where neither names one. The home is ~.
	Dir string `json:"dir,omitempty"`
	// From the same source as Dir, read through a scratchpad to the project it was made for, or
	// status.TemporaryFolders.
	Project string `json:"project,omitempty"`
	// From the same source as Dir. "" for a session started outside every terminal session that run
	// reads, or before run told one.
	Name string `json:"name,omitempty"`
	// Account and Model follow the main thread's latest request, else the model the router saw
	// last.
	Account string `json:"account,omitempty"`
	status.AccountName
	Model   string `json:"model,omitempty"`
	Running bool   `json:"running,omitempty"`
	// LastSeen, Models, State and MoveCost are of a running session alone. State is "" where
	// nothing is in flight. MoveCost is nil where its cache would have run out anyway, or it isn't
	// known.
	LastSeen time.Time           `json:"last_seen,omitzero"`
	Models   []SessionModel      `json:"models,omitempty"`
	State    string              `json:"state,omitempty"`
	MoveCost *ledger.Picodollars `json:"move_cost,omitempty"`
	// Ended is set only for one the router doesn't list.
	Ended time.Time `json:"ended,omitzero"`
	// Zero where the ledger holds no first request. It can be on an earlier day.
	Started  time.Time `json:"started,omitzero"`
	Requests int       `json:"requests"`
	Worth
	Moved *Move `json:"moved,omitempty"`
	// Ended where nothing has seen it within IdleHour.
	Activity Activity    `json:"-"`
	Mark     RowMark     `json:"-"`
	Routing  RoutingSaid `json:"-"`
}

type SessionModel struct {
	Model   string `json:"model"`
	Account string `json:"account"`
	status.AccountName
	Reason string `json:"reason"`
	// Zero where not known.
	Since time.Time `json:"-"`
}

// Cost is nil where the cache would have run out anyway, or it isn't known.
type Move struct {
	At        time.Time           `json:"at"`
	From      string              `json:"from"`
	FromLabel string              `json:"from_label,omitempty"`
	Reason    string              `json:"reason"`
	Cost      *ledger.Picodollars `json:"cost,omitempty"`
}

type SessionsToday struct {
	Sessions int `json:"sessions"`
	Requests int `json:"requests"`
	Worth
}

const (
	SessionsFromRouter = "router"
	// SessionsFromLedger lists none as running: the router isn't running, can't be asked, or
	// doesn't route the pool.
	SessionsFromLedger = "ledger"
)

func SessionsSource(asked, unlisted bool) string {
	if !asked || unlisted {
		return SessionsFromLedger
	}
	return SessionsFromRouter
}

type SessionSources struct {
	Running []status.Session
	// Without a router, a session is idle, not ended, till IdleHour after its last request.
	Unlisted bool
	// Zero where unheard, as by the verbs.
	Stream   Stream
	Ledger   Ledger
	Prices   ledger.Table
	Projects status.Projects
	Now      time.Time
}

type ListLive struct {
	Running  []status.Session
	Unlisted bool
	Stream   Stream
	Projects status.Projects
	Now      time.Time
}

func ListSessions(src SessionSources) SessionList {
	held, _ := HoldSessions(src.Prices).Fed(src.Ledger, Taken{}, ListWanted(src.Running, src.Stream), src.Now)
	return held.List(ListLive{Running: src.Running, Unlisted: src.Unlisted, Stream: src.Stream, Projects: src.Projects, Now: src.Now})
}

func (l SessionList) Named(n status.Namer) SessionList {
	l.Sessions = slices.Clone(l.Sessions)
	for i, s := range l.Sessions {
		l.Sessions[i] = s.named(n)
	}
	return l
}

func (s ListedSession) named(n status.Namer) ListedSession {
	s.AccountName = namedOf(n, s.Account)
	s.Models = modelAccountsNamed(s.Models, n)
	s.Routing.Words, s.Routing.Brief = s.Routing.Words.Named(n), s.Routing.Brief.Named(n)
	if s.Moved != nil {
		moved := *s.Moved
		moved.FromLabel = namedOf(n, moved.From).Label
		s.Moved = &moved
	}
	return s
}

func modelAccountsNamed(models []SessionModel, n status.Namer) []SessionModel {
	named := slices.Clone(models)
	for i, m := range named {
		named[i].AccountName = namedOf(n, m.Account)
	}
	return named
}

func listOf(stories map[string]*story, by lister, prices ledger.Table) SessionList {
	list := SessionList{GeneratedAt: by.now.UTC(), PricesAsOf: prices.AsOf, Sessions: []ListedSession{}}
	for _, id := range listedIDs(stories, by.routed) {
		s := stories[id]
		if s == nil {
			s = newStory(prices, Today(by.now))
		}
		if _, running := by.routed[id]; !running && s.requests == 0 {
			continue
		}
		listed := by.listed(id, s)
		list.Sessions = append(list.Sessions, listed)
		list.Today.Requests += listed.Requests
		list.Today.add(listed.Worth)
	}
	list.Today.Sessions = len(list.Sessions)
	slices.SortFunc(list.Sessions, inListOrder)
	return list
}

func runningIDs(running []status.Session) []string {
	ids := make([]string, len(running))
	for i, s := range running {
		ids[i] = s.ID
	}
	return ids
}

func listedIDs(told map[string]*story, routed map[string]status.Session) []string {
	ids := slices.Collect(maps.Keys(told))
	for id := range routed {
		if _, ok := told[id]; !ok {
			ids = append(ids, id)
		}
	}
	return ids
}

// routed is the router's listing as it gave it. running and goes have the stream's moves since. All
// three hold only sessions that still run.
type lister struct {
	routed   map[string]status.Session
	running  []status.Session
	goes     map[string][]status.Assignment
	unlisted bool
	h        hearing
	projects status.Projects
	now      time.Time
}

func newLister(running []status.Session, unlisted bool, s Stream, projects status.Projects, now time.Time) lister {
	by := lister{
		routed: make(map[string]status.Session, len(running)), goes: make(map[string][]status.Assignment),
		unlisted: unlisted, h: s.hearing(), projects: projects, now: now,
	}
	by.running = runningNow(s.placed(running, by.h), now)
	for _, session := range by.running {
		by.goes[session.ID] = session.Assignments
	}
	for _, session := range running {
		if _, runs := by.goes[session.ID]; runs {
			by.routed[session.ID] = session
		}
	}
	return by
}

func (by lister) listed(id string, s *story) ListedSession {
	listed := ListedSession{Session: id, Requests: s.requests, Worth: s.worth}
	p := by.place(id, s)
	listed.Dir, listed.Project, listed.Name = p.dir, p.project, p.name
	if s.begun {
		listed.Started, listed.Ended = s.first.arrived(), s.last.arrived()
	}
	listed.Account, listed.Model = by.names(id, s.naming)
	if session, running := by.routed[id]; running {
		listed.run(session, s, by.now)
	}
	listed.Activity = by.activity(id, s)
	listed.cameBy(s.moveOnto(listed.Model, listed.Account))
	return listed
}

func (by lister) dir(id string, s *story) string {
	return listedDir(by.routed[id], s.dir)
}

func (by lister) place(id string, s *story) sessionPlace {
	return listedPlace(by.routed[id], s.sessionPlace, by.projects)
}

func listedDir(routed status.Session, lines string) string {
	return cmp.Or(routedDir(routed), lines)
}

func listedPlace(routed status.Session, lines sessionPlace, projects status.Projects) sessionPlace {
	if a, ok := routedAt(routed); ok {
		lines = sessionPlace{dir: a.Dir, project: a.Project, name: a.SessionName}
	}
	lines.project = projects.Of(lines.project, lines.dir)
	return lines
}

func routedDir(s status.Session) string {
	a, _ := routedAt(s)
	return a.Dir
}

func routedAt(s status.Session) (status.Assignment, bool) {
	named := slices.DeleteFunc(slices.Clone(s.Assignments), func(a status.Assignment) bool { return a.Dir == "" })
	if len(named) == 0 {
		return status.Assignment{}, false
	}
	return slices.MaxFunc(named, func(a, b status.Assignment) int { return a.LastSeen.Compare(b.LastSeen) }), true
}

func (by lister) names(id string, lines naming) (account, model string) {
	return lines.with(by.h.named[id]).names(by.goes[id])
}

// A session has ended where neither the router's listing, the live stream nor, without a router,
// its last line has seen it within IdleHour.
func (by lister) activity(id string, s *story) Activity {
	session, listed := by.routed[id]
	session.ID = id
	a := by.h.session(session).inUTC()
	if !s.begun {
		return by.known(a)
	}
	last := s.last.arrived()
	a = a.with(Activity{Since: s.last.ended(), LastSeen: last})
	if listed || by.h.saw(id, by.now) || by.unlisted && by.now.Before(lapsed(last)) {
		return by.known(a)
	}
	return Activity{Doing: Ended, Since: last, LastSeen: last}
}

// A request in flight with no router listing the sessions is Stale.
func (by lister) known(a Activity) Activity {
	a.Stale = by.unlisted && a.InFlight()
	return a
}

func (l *ListedSession) run(session status.Session, s *story, now time.Time) {
	l.Running, l.Ended = true, time.Time{}
	for _, a := range session.Assignments {
		l.Models = append(l.Models, SessionModel{Model: a.Model, Account: a.Account, Reason: a.Reason, Since: cameAt(a)})
		l.LastSeen = score.Later(l.LastSeen, a.LastSeen.UTC())
		l.State = busier(l.State, a.InFlight)
	}
	flying := func(model string) bool {
		return slices.ContainsFunc(session.Assignments, func(a status.Assignment) bool { return a.Model == model && a.InFlight != "" })
	}
	if cost, ok := s.moveCost(now, flying); ok {
		l.MoveCost = &cost
	}
}

func busier(a, b string) string {
	switch {
	case a == status.Answering || b == status.Answering:
		return status.Answering
	case a == status.Asking || b == status.Asking:
		return status.Asking
	}
	return ""
}

func inListOrder(a, b ListedSession) int {
	switch {
	case a.Running != b.Running:
		if a.Running {
			return -1
		}
		return 1
	case a.Running:
		return byStart(a, b)
	}
	return cmp.Or(b.Ended.Compare(a.Ended), strings.Compare(a.Session, b.Session))
}

func byStart(a, b ListedSession) int {
	return cmp.Or(startedFirst(a.Started, b.Started), strings.Compare(a.Session, b.Session))
}

func startedFirst(a, b time.Time) int {
	switch {
	case a.IsZero() != b.IsZero():
		if a.IsZero() {
			return 1
		}
		return -1
	}
	return a.Compare(b)
}
