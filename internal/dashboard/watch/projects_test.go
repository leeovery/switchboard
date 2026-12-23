package watch

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/logs"
	"github.com/leeovery/switchboard/internal/logs/logstest"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

type projectsLedger struct {
	daysCounted
	t     *testing.T
	state string
}

func (l *projectsLedger) write(lines ...ledger.Held) {
	l.t.Helper()
	writeLines(l.t, l.state, lines...)
}

// alpha is worth most, and gamma worked yesterday only.
const (
	alphaFirst  = "a1000000-0000-4000-8000-000000000001"
	alphaSecond = "a2000000-0000-4000-8000-000000000002"
	betaOnly    = "b1000000-0000-4000-8000-000000000003"
	gammaOnly   = "c1000000-0000-4000-8000-000000000004"
)

// Ten days back and worth more together than alpha's, so delta tops 30 days and is
// gone from this week.
var deltaSessions = []string{
	"d1000000-0000-4000-8000-000000000001", "d2000000-0000-4000-8000-000000000002", "d3000000-0000-4000-8000-000000000003",
	"d4000000-0000-4000-8000-000000000004", "d5000000-0000-4000-8000-000000000005", "d6000000-0000-4000-8000-000000000006",
}

func projectAsks(session, project string, at time.Time, n int) []ledger.Held {
	lines := make([]ledger.Held, n)
	for i := range lines {
		t := at.Add(time.Duration(i) * time.Minute).UTC()
		lines[i] = ledger.Held{
			At: t, Request: fmt.Sprintf("%s-%d", session, t.UnixNano()), Session: session, Kind: ledger.KindMessage, Dir: project, Project: project,
			Account: "work", Model: opus, Status: 200, Class: ledger.ClassMain, Usage: json.RawMessage(hourUsage),
		}
	}
	return lines
}

// Weeks start on Monday, the day the clock starts on. alpha has four requests
// today and beta two, and gamma one yesterday.
func projectsHarness(t *testing.T, opening dashboard.View) *harness {
	t.Helper()
	h := routedHarness(t, routerDocument(three()...))
	l := &projectsLedger{t: t, state: t.TempDir()}
	l.Ledger = ledger.NewFollower(l.state, h.clock.Now, ledger.Caps{Shared: policy.Shared}, views.DigestVersion, logs.For("watch"))
	l.write(slices.Concat(
		projectAsks(alphaFirst, "/code/alpha", start.Add(-3*time.Hour), 3),
		projectAsks(alphaSecond, "/code/alpha", start.Add(-2*time.Hour), 1),
		projectAsks(betaOnly, "/code/beta", start.Add(-time.Hour), 2),
		projectAsks(gammaOnly, "/code/gamma", start.AddDate(0, 0, -1), 1),
	)...)
	cfg := h.config(Size{Width: 160, Height: 50})
	cfg.Ledger, cfg.Accounts, cfg.WeekStarts, cfg.View = l, threeConfigured, time.Monday, opening
	h.model = New(t.Context(), cfg)
	return h
}

func withDelta(h *harness) *harness {
	l := h.model.cfg.Ledger.(*projectsLedger)
	for i, id := range deltaSessions {
		l.write(projectAsks(id, "/code/delta", start.AddDate(0, 0, -10).Add(time.Duration(i)*time.Hour), 1)...)
	}
	return h
}

func running(h *harness, id, project string) {
	h.t.Helper()
	runningAs(h, id, project, "work", "", "")
}

func runningAs(h *harness, id, project, account, reason, inFlight string) {
	h.t.Helper()
	h.source.sessions = []status.Session{{ID: id, Assignments: []status.Assignment{
		{Model: opus, Account: account, Dir: project, Project: project, Reason: reason, AssignedAt: h.clock.now, LastSeen: h.clock.now, InFlight: inFlight},
	}}}
	h.tickUntilAsked()
}

func selectionInView(h *harness) bool {
	selected := h.model.projects.shown.Selection()
	return slices.ContainsFunc(h.targets(), func(t dashboard.Target) bool { return t.On == dashboard.OnSession && t.Session == selected })
}

func rowsOf(h *harness) []string {
	var paths []string
	for _, r := range h.model.projects.shown.Page.Rows {
		paths = append(paths, r.Path)
	}
	return paths
}

func TestProjectsReadsItsDaysOnceAndAgainOnlyFurtherBack(t *testing.T) {
	h := projectsHarness(t, dashboard.Overview)
	h.start()
	if h.model.sessionDays.asked != 0 {
		t.Fatalf("on the Overview, Projects' days were read %d times, want none", h.model.sessionDays.asked)
	}
	h.keys(tabKey, tabKey)
	now := h.clock.now
	from := func(p views.Period) time.Time { return p.From(now, time.Monday) }
	if h.model.view != dashboard.Projects || h.model.sessionDays.asked != 1 || !h.model.sessionDays.from.Equal(from(views.LengthThisWeek.Now())) {
		t.Fatalf("on %s, the days were read %d times, from %v; want Projects, read once from %v", h.model.view, h.model.sessionDays.asked, h.model.sessionDays.from, from(views.LengthThisWeek.Now()))
	}
	steps := []struct {
		key    string
		period views.Period
		asked  int
	}{
		{"-", views.LengthToday.Now(), 1},
		{"+", views.LengthThisWeek.Now(), 1},
		{"+", views.LengthThirtyDays.Now(), 2},
		{"-", views.LengthThisWeek.Now(), 2},
		{"+", views.LengthThirtyDays.Now(), 2},
		{"+", views.LengthTwelveWeeks.Now(), 3},
		{"+", views.LengthTwelveMonths.Now(), 4},
		{"-", views.LengthTwelveWeeks.Now(), 4},
	}
	for _, s := range steps {
		h.deliver(h.press(s.key)...)
		if h.model.period != s.period || h.model.sessionDays.asked != s.asked {
			t.Fatalf("after %s, %q shown, the days were read %d times; want %q, read %d", s.key, h.model.period.Length().Name(), h.model.sessionDays.asked, s.period.Length().Name(), s.asked)
		}
	}
	if want := from(views.LengthTwelveMonths.Now()); !h.model.sessionDays.from.Equal(want) {
		t.Errorf("the days held are from %v, want the furthest back read, %v", h.model.sessionDays.from, want)
	}
	h.keys(tabKey, shiftTabKey)
	if h.model.sessionDays.asked != 4 {
		t.Errorf("shown again, the days were read %d times, want 4: none again", h.model.sessionDays.asked)
	}
}

// Fails the first fails times it's asked, as with too many files open.
type beginsFlaky struct {
	*projectsLedger
	began        time.Time
	fails, asked int
}

func (l *beginsFlaky) FirstDay(time.Time) (time.Time, error) {
	l.asked++
	if l.asked <= l.fails {
		return time.Time{}, errors.New("too many open files")
	}
	return l.began, nil
}

func TestTheSessionsDaysAskWhereTheLedgerBeginsTillItSays(t *testing.T) {
	log := logstest.Capture(t)
	h := projectsHarness(t, dashboard.Projects)
	began := dayfile.DayStart(start.Local(), -10)
	l := &beginsFlaky{projectsLedger: h.model.cfg.Ledger.(*projectsLedger), began: began, fails: 2}
	h.model.cfg.Ledger = l
	h.start()
	from := func(p views.Period) time.Time { return p.From(h.clock.now, time.Monday) }
	steps := []struct {
		name         string
		asked        int
		began, reads time.Time
	}{
		{name: "this week", asked: 1, reads: from(views.LengthThisWeek.Now())},
		{name: "30 days", asked: 2, reads: from(views.LengthThirtyDays.Now())},
		{name: "12 weeks", asked: 3, began: began, reads: began},
		{name: "12 months", asked: 3, began: began, reads: began},
	}
	for i, s := range steps {
		if i > 0 {
			h.deliver(h.press("+")...)
		}
		if d, b := h.model.sessionDays, h.model.begun; l.asked != s.asked || !b.began.Equal(s.began) || !d.from.Equal(s.reads) {
			t.Fatalf("over %s, asked %d times, the days begin %v, read from %v; want asked %d, beginning %v, read from %v",
				s.name, l.asked, b.began, d.from, s.asked, s.began, s.reads)
		}
	}
	if got := beginningsUntold(log); got != 1 {
		t.Errorf("the log reads\n%s\nwant one warning that the ledger couldn't say where it begins, of two failures", log)
	}
}

type startOn time.Time

func (s startOn) FirstDay(time.Time) (time.Time, error) {
	return time.Time(s), nil
}

// The sessions' days can't show a second ask of an empty ledger: the first answer
// bounds every period at today, so no later read comes till a turn starts afresh.
func TestWhereTheWorkBeginsIsAskedTillADayIsTold(t *testing.T) {
	log := logstest.Capture(t)
	ledgerStart := startOn(start)
	failed := beginning{err: errors.New("too many open files")}
	steps := []struct {
		name string
		told beginning
		asks bool
	}{
		{name: "failing to say", told: failed, asks: true},
		{name: "failing again", told: failed, asks: true},
		{name: "holding no day yet", told: beginning{began: todayStart, none: true}, asks: true},
		{name: "telling a day", told: beginning{began: dayfile.DayStart(start.Local(), -3)}, asks: false},
		{name: "a read that didn't ask", told: beginning{}, asks: false},
	}
	var b begun
	if b.beganAsked(ledgerStart) == nil {
		t.Fatal("unknown, where the work begins isn't asked")
	}
	for _, s := range steps {
		b = b.told(s.told)
		if asks := b.beganAsked(ledgerStart) != nil; asks != s.asks {
			t.Errorf("after %s, asked %t, want %t", s.name, asks, s.asks)
		}
	}
	if got := beginningsUntold(log); got != 1 {
		t.Errorf("the log reads\n%s\nwant one warning that the ledger couldn't say where it begins, of two failures", log)
	}
}

func TestProjectsLoadsTillItsDaysAreRead(t *testing.T) {
	h := projectsHarness(t, dashboard.Projects)
	reads := []struct {
		name  string
		msgs  func() []tea.Msg
		built string
	}{
		{"as it's first shown", h.init, "/code/alpha /code/beta"},
		{"after a step further back", func() []tea.Msg { return h.press("+") }, "/code/alpha /code/beta /code/gamma"},
	}
	for _, r := range reads {
		held := holdingBack[daysReadMsg](h, r.msgs()...)
		if s := h.model.projects.shown; len(held) != 1 || !h.model.sessionDays.reading || !h.model.awaiting() || s.Page != nil || s.Project != nil {
			t.Fatalf("%s, its read under way, %d held, reading %v, awaiting %v, its page %v; want one read held, Projects awaiting it, no page", r.name, len(held), h.model.sessionDays.reading, h.model.awaiting(), s.Page)
		}
		if strings.Contains(h.view(), "alpha") {
			t.Errorf("%s, its read under way, the screen draws alpha's row:\n%s\nwant no page", r.name, h.view())
		}
		h.deliver(held...)
		if h.model.sessionDays.reading || h.model.awaiting() || h.model.projects.shown.Page == nil {
			t.Fatalf("%s, its read landed, reading %v, awaiting %v, its page %v; want its page built", r.name, h.model.sessionDays.reading, h.model.awaiting(), h.model.projects.shown.Page)
		}
		if got := strings.Join(rowsOf(h), " "); got != r.built {
			t.Errorf("%s, its read landed, the rows are %s, want %s", r.name, got, r.built)
		}
	}
	held := holdingBack[daysReadMsg](h, h.press("+")...)
	h.deliver(h.press("-")...)
	if !h.model.sessionDays.reading || h.model.projects.shown.Page == nil || h.model.awaiting() {
		t.Errorf("a step back within the days held as a read further back runs, reading %v, its page %v, awaiting %v; want its page built and drawn, not loading", h.model.sessionDays.reading, h.model.projects.shown.Page, h.model.awaiting())
	}
	h.deliver(held...)
}

func TestProjectsReturnsToWhereTheUserWasOnceAStepBacksReadLands(t *testing.T) {
	t.Run("the project still listed", func(t *testing.T) {
		h := withDelta(projectsHarness(t, dashboard.Projects))
		h.start()
		h.update(tea.WindowSizeMsg{Width: 108, Height: 24})
		h.keys(rightKey, downKey)
		held := holdingBack[daysReadMsg](h, h.press("+")...)
		if s := h.model.projects.shown; len(held) != 1 || s.Page != nil || s.InSessions {
			t.Fatalf("its read under way, %d held, its page %v, in sessions %v; want no page, as the first read draws", len(held), s.Page, s.InSessions)
		}
		h.deliver(held...)
		if s := h.model.projects.shown; s.Chosen != "/code/alpha" || !s.InSessions || s.Selection() != alphaFirst || !selectionInView(h) {
			t.Errorf("its read landed, %s chosen, in sessions %v, %s selected, in view %v; want alpha, its SESSIONS, %s, in view", s.Chosen, s.InSessions, s.Selection(), selectionInView(h), alphaFirst)
		}
	})
	t.Run("the project gone", func(t *testing.T) {
		h := projectsHarness(t, dashboard.Projects)
		h.start()
		const epsilon = "e1000000-0000-4000-8000-000000000005"
		running(h, epsilon, "/code/epsilon")
		h.keys(downKey, downKey, rightKey)
		if s := h.model.projects.shown; s.Chosen != "/code/epsilon" || !s.InSessions {
			t.Fatalf("after ↓ ↓ →, %s chosen, in sessions %v; want epsilon, its SESSIONS", s.Chosen, s.InSessions)
		}
		held := holdingBack[daysReadMsg](h, h.press("+")...)
		h.source.sessions = nil
		h.tickUntilAsked()
		h.deliver(held...)
		if s := h.model.projects.shown; s.Chosen != "/code/alpha" || s.InSessions || s.Selected != "" || h.model.scroll != 0 {
			t.Errorf("its read landed, epsilon gone, %s chosen, in sessions %v, %q selected, scrolled %d; want the top row, alpha, the list with the choice, none selected, from its top", s.Chosen, s.InSessions, s.Selected, h.model.scroll)
		}
	})
}

// SESSIONS is scrolled further than showing the selection takes, so a step that
// only showed it would move it.
func TestProjectsDialStepKeepsTheSelectionScrolledInView(t *testing.T) {
	steps := []struct {
		name string
		step func(h *harness)
	}{
		{"within the days held", func(h *harness) {
			h.deliver(h.press("+")...)
			if h.model.sessionDays.reading {
				h.t.Fatal("the step to 12 weeks asked for a read, want the days held to reach it")
			}
		}},
		{"further back", func(h *harness) {
			held := holdingBack[daysReadMsg](h, h.press("+")...)
			if len(held) != 1 {
				h.t.Fatalf("the step to 12 weeks held %d reads, want one", len(held))
			}
			h.deliver(held...)
		}},
	}
	for _, st := range steps {
		t.Run(st.name, func(t *testing.T) {
			h := withDelta(projectsHarness(t, dashboard.Projects))
			h.start()
			h.update(tea.WindowSizeMsg{Width: 108, Height: 24})
			h.deliver(h.press("+")...)
			if st.name == "within the days held" {
				h.deliver(h.press("+")...)
				h.deliver(h.press("-")...)
			}
			h.keys(rightKey)
			for range deltaSessions {
				h.keys(downKey)
			}
			scrolled := h.model.scroll
			h.keys(upKey)
			if s := h.model.projects.shown; s.Chosen != "/code/delta" || s.Selection() != deltaSessions[1] || scrolled == 0 || h.model.scroll != scrolled || !selectionInView(h) {
				t.Fatalf("over 30 days, → and ↓ to the last, then ↑, %s chosen, %s selected, scrolled %d, in view %v; want delta's last but one, still scrolled %d", s.Chosen, s.Selection(), h.model.scroll, selectionInView(h), scrolled)
			}
			st.step(h)
			if s := h.model.projects.shown; h.model.period != views.LengthTwelveWeeks.Now() || s.Chosen != "/code/delta" || !s.InSessions || s.Selection() != deltaSessions[1] || h.model.scroll != scrolled || !selectionInView(h) {
				t.Errorf("over %s, %s chosen, in sessions %v, %s selected, scrolled %d, in view %v; want 12 weeks, delta's SESSIONS, %s, scrolled %d, in view", h.model.period.Length().Name(), s.Chosen, s.InSessions, s.Selection(), h.model.scroll, selectionInView(h), deltaSessions[1], scrolled)
			}
		})
	}
}

func TestProjectsRebuiltScrollsSessionsNoFurtherThanItGoes(t *testing.T) {
	h := withDelta(projectsHarness(t, dashboard.Projects))
	h.model.cfg.Ledger.(*projectsLedger).write(projectAsks("d8000000-0000-4000-8000-000000000008", "/code/delta", start.Add(-30*time.Minute), 1)...)
	h.start()
	h.update(tea.WindowSizeMsg{Width: 108, Height: 24})
	h.deliver(h.press("+")...)
	h.keys(downKey, upKey)
	for range deltaSessions {
		h.keys(tea.KeyPressMsg{Code: 'j', Text: "j"})
	}
	if s := h.model.projects.shown; s.Chosen != "/code/delta" || s.InSessions || h.model.scroll == 0 {
		t.Fatalf("over 30 days, delta chosen by ↓ ↑ and j to SESSIONS' foot, %s chosen, in sessions %v, scrolled %d; want delta, the list with the choice, scrolled", s.Chosen, s.InSessions, h.model.scroll)
	}
	h.deliver(h.press("-")...)
	if s := h.model.projects.shown; s.Chosen != "/code/delta" || h.model.scroll != 0 {
		t.Fatalf("over this week, its one session today, %s chosen, scrolled %d; want delta, scrolled no further than its one line goes, 0", s.Chosen, h.model.scroll)
	}
	h.deliver(h.press("+")...)
	if h.model.scroll != 0 {
		t.Errorf("back over 30 days, SESSIONS scrolled %d, want 0: the offset gone as this week's lines went no further", h.model.scroll)
	}
}

func TestProjectsWithoutALedgerShowsTheSessionsRunning(t *testing.T) {
	h := routedHarness(t, routerDocument(three()...))
	cfg := h.config(Size{Width: 160, Height: 50})
	cfg.Ledger, cfg.Accounts, cfg.WeekStarts, cfg.View = nil, threeConfigured, time.Monday, dashboard.Projects
	h.model = New(t.Context(), cfg)
	h.start()
	if h.model.sessionDays.asked != 0 || h.model.awaiting() || !strings.Contains(h.view(), "no sessions") {
		t.Fatalf("without a ledger, read %d times, awaiting %v, the screen:\n%s\nwant no read, nothing awaited, and no sessions said", h.model.sessionDays.asked, h.model.awaiting(), h.view())
	}
	running(h, betaOnly, "/code/beta")
	if got := strings.Join(rowsOf(h), " "); got != "/code/beta" || !strings.Contains(h.view(), "beta") {
		t.Errorf("without a ledger, beta's session running, the rows are %q; want beta's alone, drawn", got)
	}
}

func TestProjectsPagesAreBuiltOnlyAsWhatTheyreBuiltOfChanges(t *testing.T) {
	h := projectsHarness(t, dashboard.Projects)
	h.start()
	built := func(pages, projects int, after string) {
		t.Helper()
		if got := h.model.projects; got.pages != pages || got.projects != projects {
			t.Errorf("after %s, the page was built %d times and the project's %d, want %d and %d", after, got.pages, got.projects, pages, projects)
		}
	}
	built(1, 1, "it opened")
	h.update(frameMsg{gen: h.model.frames})
	h.update(tea.WindowSizeMsg{Width: 120, Height: 50})
	h.tickUntilAsked()
	built(1, 1, "a frame, a resize and a look")
	h.keys(downKey)
	built(1, 2, "↓")
	h.deliver(h.press("-")...)
	built(2, 3, "-")
	running(h, betaOnly, "/code/beta")
	built(3, 4, "a session started running")
}

// Projects draws a session's doing on its project's row too.
var periodTabs = []struct {
	name   string
	open   func(t *testing.T) *harness
	builds func(m Model) int
	doing  func(m Model, id string) []views.Doing
}{
	{
		name:   "Projects",
		open:   func(t *testing.T) *harness { h := projectsHarness(t, dashboard.Projects); h.start(); return h },
		builds: func(m Model) int { return m.projects.pages },
		doing: func(m Model, id string) []views.Doing {
			doing := []views.Doing{m.projects.shown.Page.Rows[0].Activity.Doing}
			return append(doing, doingOf(m.projects.shown.Project.Sessions, id)...)
		},
	},
	{
		name:   "the List",
		open:   func(t *testing.T) *harness { return listHarness(t, Size{Width: 160, Height: 50}) },
		builds: func(m Model) int { return m.sessionsTab.logs },
		doing:  func(m Model, id string) []views.Doing { return doingOf(m.sessionsTab.shown.Log.Sessions, id) },
	},
}

func doingOf(rows []views.PeriodSession, id string) []views.Doing {
	var doing []views.Doing
	for _, s := range rows {
		if s.Session == id {
			doing = append(doing, s.Activity.Doing)
		}
	}
	return doing
}

func TestWhatASessionRunningDoesIsDrawnWithoutABuild(t *testing.T) {
	for _, tt := range periodTabs {
		t.Run(tt.name, func(t *testing.T) {
			h := tt.open(t)
			running(h, alphaSecond, "/code/alpha")
			builds := tt.builds(h.model)
			for _, step := range []struct {
				inFlight string
				doing    views.Doing
				asking   bool
			}{{status.Asking, views.Asking, true}, {"", views.Idle, false}} {
				runningAs(h, alphaSecond, "/code/alpha", "work", "", step.inFlight)
				if got := tt.builds(h.model); got != builds {
					t.Errorf("as the router listed it %q in flight, the page was built %d times more, want none", step.inFlight, got-builds)
				}
				doing := tt.doing(h.model, alphaSecond)
				if len(doing) == 0 || slices.ContainsFunc(doing, func(d views.Doing) bool { return d != step.doing }) {
					t.Errorf("as the router listed it %q in flight, what's drawn of it does %v, want each %v", step.inFlight, doing, step.doing)
				}
				if asking := strings.Contains(h.view(), status.Asking); asking != step.asking {
					t.Errorf("as the router listed it %q in flight, the screen says asking %t, want %t:\n%s", step.inFlight, asking, step.asking, h.view())
				}
			}
		})
	}
}

func TestASessionStartingMovingOrEndingBuildsThePeriodAgain(t *testing.T) {
	steps := []struct {
		name   string
		change func(h *harness)
	}{
		{"started running", func(h *harness) { runningAs(h, betaOnly, "/code/beta", "work", "", "") }},
		{"moved to another project", func(h *harness) { runningAs(h, betaOnly, "/code/alpha", "work", "", "") }},
		{"moved to another account", func(h *harness) { runningAs(h, betaOnly, "/code/alpha", "side", "", "") }},
		{"ended", func(h *harness) { h.source.sessions = nil; h.tickUntilAsked() }},
	}
	for _, tt := range periodTabs {
		t.Run(tt.name, func(t *testing.T) {
			h := tt.open(t)
			for _, step := range steps {
				builds := tt.builds(h.model)
				step.change(h)
				if got := tt.builds(h.model) - builds; got != 1 {
					t.Errorf("as a session %s, the page was built %d times, want once", step.name, got)
				}
			}
		})
	}
}

func TestProjectsKeepsTheChoiceAcrossRebuilds(t *testing.T) {
	h := withDelta(projectsHarness(t, dashboard.Projects))
	h.start()
	h.update(tea.WindowSizeMsg{Width: 108, Height: 24})
	h.deliver(h.press("+")...)
	if got := strings.Join(rowsOf(h), " "); got != "/code/delta /code/alpha /code/beta /code/gamma" {
		t.Fatalf("over 30 days the rows are %s, want delta, alpha, beta and gamma", got)
	}
	h.keys(downKey, rightKey, downKey)
	if s := h.model.projects.shown; s.Chosen != "/code/alpha" || !s.InSessions || s.Selection() != alphaFirst {
		t.Fatalf("after ↓ → ↓, %s chosen, in sessions %v, %s selected; want alpha, second, its SESSIONS, its first ended last", s.Chosen, s.InSessions, s.Selection())
	}
	h.deliver(h.press("-")...)
	if s := h.model.projects.shown; s.Chosen != "/code/alpha" || s.Selection() != alphaFirst || !s.InSessions {
		t.Errorf("rebuilt over this week, alpha first, %s chosen, %s selected, in sessions %v; want both kept", s.Chosen, s.Selection(), s.InSessions)
	}
	h.deliver(h.press("+")...)
	h.keys(leftKey, upKey, rightKey)
	for range deltaSessions {
		h.keys(downKey)
	}
	if s := h.model.projects.shown; s.Chosen != "/code/delta" || s.Selection() != deltaSessions[0] || h.model.scroll == 0 {
		t.Fatalf("after ← ↑ → and ↓ to its last, %s chosen, %s selected, SESSIONS scrolled %d; want delta, its first, listed last, scrolled", s.Chosen, s.Selection(), h.model.scroll)
	}
	h.deliver(h.press("-")...)
	if s := h.model.projects.shown; s.Chosen != "/code/alpha" || s.InSessions || s.Selected != "" || h.model.scroll != 0 {
		t.Errorf("delta gone from this week's list, %s chosen, in sessions %v, %q selected, SESSIONS scrolled %d; want the top row, alpha, the list with the choice, none selected, from its top", s.Chosen, s.InSessions, s.Selected, h.model.scroll)
	}
}

func TestProjectsHoldsTheTopRowOnceItsSessionsAreTaken(t *testing.T) {
	takings := []struct {
		name string
		take func(h *harness)
	}{
		{"→", func(h *harness) { h.keys(rightKey) }},
		{"a click on its session", func(h *harness) {
			h.t.Helper()
			i := slices.IndexFunc(h.targets(), func(t dashboard.Target) bool { return t.On == dashboard.OnSession && t.Session == alphaSecond })
			if i < 0 {
				h.t.Fatalf("no target for alpha's second session among %+v", h.targets())
			}
			h.clickOn(h.targets()[i])
		}},
	}
	for _, tk := range takings {
		t.Run(tk.name, func(t *testing.T) {
			h := withDelta(projectsHarness(t, dashboard.Projects))
			h.start()
			h.deliver(h.press("+")...)
			h.deliver(h.press("-")...)
			tk.take(h)
			h.deliver(h.press("+")...)
			if s := h.model.projects.shown; s.Chosen != "/code/alpha" || !s.InSessions {
				t.Errorf("after %s, then over 30 days, delta top, %s chosen, in sessions %v; want alpha kept, its SESSIONS", tk.name, s.Chosen, s.InSessions)
			}
		})
	}
}

func TestProjectsRebuiltKeepsTheSelectionInView(t *testing.T) {
	h := withDelta(projectsHarness(t, dashboard.Projects))
	h.start()
	h.update(tea.WindowSizeMsg{Width: 108, Height: 24})
	h.deliver(h.press("+")...)
	h.keys(rightKey)
	var inView []string
	for _, tg := range h.targets() {
		if tg.On == dashboard.OnSession {
			inView = append(inView, tg.Session)
		}
	}
	if len(inView) == 0 || len(inView) == len(deltaSessions) {
		t.Fatalf("SESSIONS shows %d of delta's %d sessions at 108×24, want some, not all", len(inView), len(deltaSessions))
	}
	for range len(inView) - 1 {
		h.keys(downKey)
	}
	selected := h.model.projects.shown.Selection()
	if selected != inView[len(inView)-1] || h.model.scroll != 0 {
		t.Fatalf("%s selected, scrolled %d; want the last in view, %s, unscrolled", selected, h.model.scroll, inView[len(inView)-1])
	}
	running(h, "d7000000-0000-4000-8000-000000000007", "/code/delta")
	if got := h.model.projects.shown.Selection(); got != selected || !selectionInView(h) {
		t.Errorf("a session of delta's started running, %s selected, in view %v; want %s kept in view", got, selectionInView(h), selected)
	}
}

func TestProjectsKeysMoveTheChoiceBetweenTheListAndSessions(t *testing.T) {
	h := projectsHarness(t, dashboard.Projects)
	h.start()
	if line := h.keyLine(); !strings.Contains(line, "↑↓ project") || !strings.Contains(line, "→ its sessions") || strings.Contains(line, "enter") {
		t.Errorf("in the list, the key line reads %q, want ↑↓ project and → its sessions, no enter", line)
	}
	opening := h.model.opening
	h.keys(enterKey)
	if h.model.opening != opening {
		t.Errorf("enter in the list opened a session's page, want it to do nothing")
	}
	h.keys(downKey)
	if got := h.model.projects.shown.Chosen; got != "/code/beta" {
		t.Fatalf("after ↓, %s chosen, want beta", got)
	}
	h.keys(upKey, rightKey)
	if s := h.model.projects.shown; !s.InSessions || s.Selection() != alphaSecond {
		t.Fatalf("after ↑ →, in sessions %v, %s selected; want SESSIONS, alpha's second, ended last, first", s.InSessions, s.Selection())
	}
	if line := h.keyLine(); !strings.Contains(line, "↑↓ session") || !strings.Contains(line, "← projects") || !strings.Contains(line, "enter its page") {
		t.Errorf("in SESSIONS, the key line reads %q, want ↑↓ session, ← projects and enter its page", line)
	}
	h.keys(downKey)
	if got := h.model.projects.shown.Selection(); got != alphaFirst {
		t.Errorf("after ↓ in SESSIONS, %s selected, want alpha's first", got)
	}
	h.keys(leftKey)
	if s := h.model.projects.shown; s.InSessions || s.Chosen != "/code/alpha" {
		t.Errorf("after ←, in sessions %v, %s chosen; want the list, alpha still chosen", s.InSessions, s.Chosen)
	}
	h.keys(rightKey, enterKey)
	if h.model.opening != opening+1 {
		t.Errorf("enter in SESSIONS asked to open no session's page, want %s's", alphaFirst)
	}
}
