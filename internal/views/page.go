package views

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
)

// SessionPage is also sessions <id>'s JSON. Fields may be added, never renamed.
type SessionPage struct {
	Session string `json:"session"`
	Dir     string `json:"dir,omitempty"`
	Account string `json:"account,omitempty"`
	status.AccountName
	Model    string              `json:"model,omitempty"`
	Running  bool                `json:"running,omitempty"`
	LastSeen time.Time           `json:"last_seen,omitzero"`
	Models   []SessionModel      `json:"models,omitempty"`
	State    string              `json:"state,omitempty"`
	MoveCost *ledger.Picodollars `json:"move_cost,omitempty"`
	Ended    time.Time           `json:"ended,omitzero"`
	// While no router lists the sessions, the pin its last listing had.
	Pin      string `json:"pin,omitempty"`
	PinLabel string `json:"pin_label,omitempty"`
	// Resumed is the latest return after an IdleHour or more, zero if none.
	Started time.Time `json:"started,omitzero"`
	Resumed time.Time `json:"resumed,omitzero"`
	// A date as 2027-11-04, "" for a running session and where lines are kept
	// for good.
	KeptUntil string           `json:"kept_until,omitempty"`
	Accounts  []SessionAccount `json:"accounts"`
	Moves     []SessionMove    `json:"moves"`
	Turns     []Turn           `json:"turns"`
	Totals    SessionTotals    `json:"totals"`
	Activity  Activity         `json:"-"`
	// Goes are where its models go now, as the router and stream tell. Once the
	// router lists it not, each model's latest account.
	Goes []SessionModel `json:"-"`
	// Auto is where its next request would go were its pin cleared, "" where the
	// router can't say.
	Auto        string `json:"-"`
	ProjectName string `json:"-"`
	// Zero where it would be named by its id, which the heading shows already.
	Shown ShownName `json:"-"`
	// Nil before Named.
	names status.Namer
}

type SessionAccount struct {
	Account string `json:"account"`
	status.AccountName
	From     time.Time `json:"from"`
	To       time.Time `json:"to"`
	Requests int       `json:"requests"`
	Worth
	// An estimate. Nil where no window of the account was read.
	Points map[string]int `json:"points,omitempty"`
}

type SessionMove struct {
	At        time.Time `json:"at"`
	Model     string    `json:"model"`
	From      string    `json:"from"`
	To        string    `json:"to"`
	FromLabel string    `json:"from_label,omitempty"`
	ToLabel   string    `json:"to_label,omitempty"`
	Reason    string    `json:"reason"`
	Written   int       `json:"written"`
	// Nil where its cache would have run out anyway, or the cost isn't known.
	Cost *ledger.Picodollars `json:"cost,omitempty"`
	// Rewrote is set even where the rewrite can't be priced, so Cost is nil.
	Rewrote bool `json:"-"`
}

// Ended is zero while the turn is going. Accounts are its own conversation's,
// so a subagent elsewhere doesn't read as a move, unless it has none.
type Turn struct {
	Turn     int         `json:"turn"`
	Started  time.Time   `json:"started"`
	Ended    time.Time   `json:"ended,omitzero"`
	Requests int         `json:"requests"`
	Tools    []ToolCalls `json:"tools"`
	Read     int         `json:"read"`
	Written  int         `json:"written"`
	Out      int         `json:"out"`
	Worth
	Accounts []string             `json:"accounts"`
	Labels   []string             `json:"labels"`
	Names    []status.AccountName `json:"-"`
}

type ToolCalls struct {
	Tool  string `json:"tool"`
	Times int    `json:"times"`
}

type SessionTotals struct {
	Turns     int     `json:"turns"`
	Requests  int     `json:"requests"`
	FromCache float64 `json:"from_cache"`
	Worth
}

type PageSources struct {
	// Nil without the router, or once the session has ended.
	Routed   *status.Session
	Unlisted bool
	Read     SessionsRead
	// Zero where unheard, as by the verbs.
	Stream Stream
	Prices ledger.Table
	// dayfile.Forever keeps lines for good.
	Keep     time.Duration
	Projects status.Projects
	Now      time.Time
}

// answers are every session's, for the points.
type SessionsRead struct {
	day      LedgerDay
	sessions map[string]ledger.SessionFrom
	answers  takenAnswers
	l        LedgerSessions
}

// The sessions ids name rest on their pages, as the one shown is among them.
// The rest rest on their state.
func ReadSessions(l Ledger, running []status.Session, now time.Time, ids ...string) SessionsRead {
	read := readOn(l, Today(now))
	read.sessions = l.Sessions(nil, append(runningIDs(running), ids...), pagedIfNamed(ids), read.answers.take)
	return read
}

func pagedIfNamed(ids []string) func(string) ledger.Rest {
	return func(id string) ledger.Rest {
		if slices.ContainsFunc(ids, func(given string) bool { return startedBy(id, given) }) {
			return ledger.RestOnPage
		}
		return ledger.RestOnState
	}
}

func ReadSession(l LedgerSessions, now time.Time, id string) SessionsRead {
	read := readOn(l, Today(now))
	read.sessions = l.SessionsOf(nil, []string{id}, onPage, read.answers.take)
	return read
}

// For a page that can't be held on what its read rests on.
func (r SessionsRead) whole(id string) SessionsRead {
	read := readOn(r.l, r.day)
	read.sessions = r.l.SessionsOf(nil, []string{id}, eachWhole, read.answers.take)
	return read
}

func readOn(l LedgerSessions, day LedgerDay) SessionsRead {
	return SessionsRead{day: day, answers: make(takenAnswers), l: l}
}

// Every request after the horizon is held open, so one the stream tells of
// takes its place. It's before every moment for a session resting on no state.
func (r SessionsRead) heldFrom(id string, now time.Time, pins []time.Time) instant {
	horizon := unsealed
	if base := r.sessions[id].Base; base != nil {
		horizon = endOfDay(dayOf(base.Date))
	}
	return earlier(horizon, pinnedSince(now, pins))
}

func eachWhole(string) ledger.Rest { return ledger.RestWhole }

func onPage(string) ledger.Rest { return ledger.RestOnPage }

// The page drawn while the lines are read, named from the router's listing so
// the heading keeps its shape.
func AskedPage(id string, running []status.Session, projects status.Projects) SessionPage {
	page := SessionPage{Session: id}
	if s := Routed(running, id); s != nil {
		place := listedPlace(*s, sessionPlace{}, projects)
		page.Dir = place.dir
		page.namedAs(ListedSession{Session: id, Dir: place.dir, Project: place.project, Name: place.name})
	}
	return page
}

func (p *SessionPage) namedAs(s ListedSession) {
	p.ProjectName = projectNamedAlone(s.Project)
	if shown, byID := s.shownName(); !byID {
		p.Shown = shown
	}
}

func (r SessionsRead) Named(running []status.Session) []string {
	first := make(map[string]time.Time)
	for id, from := range r.sessions {
		if i := slices.IndexFunc(from.Lines, func(l ledger.Line) bool { return isRequest(&l) && r.day.Holds(l.At) }); i >= 0 {
			first[id] = from.Lines[i].At
		}
	}
	ids := slices.SortedFunc(maps.Keys(first), func(a, b string) int { return cmp.Or(first[a].Compare(first[b]), strings.Compare(a, b)) })
	for _, s := range running {
		if _, ok := first[s.ID]; !ok && !slices.Contains(ids, s.ID) {
			ids = append(ids, s.ID)
		}
	}
	return ids
}

// The page HoldPage holds, built once, but held open from heldFrom, so it's
// read whole again only where the state rested on has sealed what the stream
// tells of. It reports false where neither ledger nor router knows the session.
func SessionPageOf(id string, src PageSources) (SessionPage, bool) {
	held := holdPage(id, src.Read, src.Prices, src.Keep, src.Read.heldFrom(id, src.Now, pinsOf(src.Stream)[id]), src.Now)
	return held.Page(PageLive{Routed: src.Routed, Unlisted: src.Unlisted, Stream: src.Stream, Projects: src.Projects, Now: src.Now})
}

func KeptUntil(date string, now time.Time) string {
	if date == "" {
		return "kept for good"
	}
	until, ok := dayfile.Civil(date)
	if !ok {
		return "kept until " + prose.Clean(date)
	}
	return "kept until " + prose.DayMonthAt(now, until)
}

func KeptUntilSaidWidest(date string) string {
	if until, ok := dayfile.Civil(date); ok {
		return "kept until " + prose.DayMonthYear(until)
	}
	return KeptUntil(date, time.Time{})
}

func ended(l *ledger.Line) time.Time {
	return l.At.Add(time.Duration(l.TotalMS) * time.Millisecond)
}

func idled(prev, next time.Time) bool {
	return next.Sub(prev) >= IdleHour
}

func movesOf(s *story) []SessionMove {
	moves := make([]SessionMove, len(s.moves))
	for i, m := range s.moves {
		moves[i] = SessionMove{At: m.at.UTC(), Model: m.model, From: m.from, To: m.to, Reason: m.reason, Written: m.written, Cost: m.cost, Rewrote: m.rewrote != nil}
	}
	return moves
}

// TurnIndex finds n by arithmetic, as a session of weeks has thousands of turns
// and its page asks at every turn of the wheel. It returns -1 where there's
// none.
func (p SessionPage) TurnIndex(n int) int {
	if n <= 0 {
		return -1
	}
	if len(p.Turns) > 0 {
		if i := p.Turns[0].Turn - n; i >= 0 && i < len(p.Turns) && p.Turns[i].Turn == n {
			return i
		}
	}
	return slices.IndexFunc(p.Turns, func(t Turn) bool { return t.Turn == n })
}

func (p SessionPage) Named(n status.Namer) SessionPage {
	p.names = n
	p.AccountName = namedOf(n, p.Account)
	p.PinLabel = namedOf(n, p.Pin).Label
	p.Models, p.Goes = modelAccountsNamed(p.Models, n), modelAccountsNamed(p.Goes, n)
	p.Accounts = slices.Clone(p.Accounts)
	for i, a := range p.Accounts {
		p.Accounts[i].AccountName = namedOf(n, a.Account)
	}
	p.Moves = slices.Clone(p.Moves)
	for i, m := range p.Moves {
		p.Moves[i].FromLabel, p.Moves[i].ToLabel = namedOf(n, m.From).Label, namedOf(n, m.To).Label
	}
	p.Turns = slices.Clone(p.Turns)
	for i, t := range p.Turns {
		p.Turns[i].Labels, p.Turns[i].Names = make([]string, len(t.Accounts)), make([]status.AccountName, len(t.Accounts))
		for j, id := range t.Accounts {
			p.Turns[i].Names[j] = namedOf(n, id)
			p.Turns[i].Labels[j] = p.Turns[i].Names[j].Label
		}
	}
	return p
}
