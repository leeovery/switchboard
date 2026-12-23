package watch

import (
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

func listHarness(t *testing.T, size Size) *harness {
	t.Helper()
	h := projectsHarness(t, dashboard.Sessions)
	h.start()
	h.deliver(h.update(tea.WindowSizeMsg{Width: size.Width, Height: size.Height})...)
	h.keyed("] +")
	return h
}

func loggedIDs(h *harness) []string {
	var ids []string
	if log := h.model.sessionsTab.shown.Log; log != nil {
		for _, s := range log.Sessions {
			ids = append(ids, s.Session)
		}
	}
	return ids
}

func TestTheListLogsThePeriodsSessions(t *testing.T) {
	h := listHarness(t, Size{Width: 160, Height: 50})
	if got, want := loggedIDs(h), []string{betaOnly, alphaSecond, alphaFirst, gammaOnly}; !slices.Equal(got, want) {
		t.Fatalf("over 30 days, the List lists %v, want %v", got, want)
	}
	if view := h.view(); !strings.Contains(view, "ended today") || !strings.Contains(view, "ended yesterday") || !strings.Contains(view, "- 30 days +  < now >") {
		t.Errorf("over 30 days, the screen reads\n%s\nwant ended today and ended yesterday ruled, and the readout at 30 days", view)
	}
	h.keyed("- -")
	if got, want := loggedIDs(h), []string{betaOnly, alphaSecond, alphaFirst}; h.model.period != views.LengthToday.Now() || !slices.Equal(got, want) {
		t.Fatalf("today, the List lists %v, want %v", got, want)
	}
	var today []string
	for _, s := range heldList(h).Sessions {
		today = append(today, s.Session)
	}
	if got := loggedIDs(h); !slices.Equal(got, today) {
		t.Errorf("today, the List lists %v, want today's List as it was, %v", got, today)
	}
}

func TestOneReadServesProjectsAndTheList(t *testing.T) {
	h := projectsHarness(t, dashboard.Projects)
	h.start()
	if h.model.sessionDays.asked != 1 || h.model.projects.shown.Page == nil {
		t.Fatalf("on Projects, the days were read %d times, its page %v; want once, built", h.model.sessionDays.asked, h.model.projects.shown.Page)
	}
	h.keys(tabKey)
	h.keyed("]")
	if h.model.sessionDays.asked != 1 || h.model.sessionsTab.shown.Log == nil {
		t.Errorf("on the List after Projects, the days were read %d times, its log %v; want none again, the log built", h.model.sessionDays.asked, h.model.sessionsTab.shown.Log)
	}

	h = listHarness(t, Size{Width: 160, Height: 50})
	asked := h.model.sessionDays.asked
	h.keys(shiftTabKey)
	if h.model.view != dashboard.Projects || h.model.sessionDays.asked != asked || h.model.projects.shown.Page == nil {
		t.Errorf("on %s after the List, the days were read %d times, its page %v; want Projects, none read again, its page built", h.model.view, h.model.sessionDays.asked-asked, h.model.projects.shown.Page)
	}
}

func TestTheListLoadsAsProjectsDoes(t *testing.T) {
	h := projectsHarness(t, dashboard.Sessions)
	h.start()
	held := holdingBack[daysReadMsg](h, h.press("]")...)
	if len(held) != 1 || h.model.sessionsTab.shown.Log != nil || !h.model.awaiting() {
		t.Fatalf("its read under way, %d held, its log %v, awaiting %v; want one read held, no log, the List awaiting it", len(held), h.model.sessionsTab.shown.Log, h.model.awaiting())
	}
	h.deliver(held...)
	if h.model.sessionsTab.shown.Log == nil || h.model.awaiting() {
		t.Errorf("its read landed, its log %v, awaiting %v; want its log built", h.model.sessionsTab.shown.Log, h.model.awaiting())
	}
}

func TestTheDialStepsOnTheListAlone(t *testing.T) {
	h := projectsHarness(t, dashboard.Sessions)
	h.start()
	h.keyed("+ <")
	if screen := h.view(); h.model.period != views.LengthThisWeek.Now() || strings.Contains(screen, "< this week >") {
		t.Errorf("on the Switchboard, + and < left %q, the screen reading\n%s\nwant this week, and no readout", h.model.period.Length().Name(), screen)
	}
	h.keyed("] +")
	if screen := h.view(); h.model.period != views.LengthThirtyDays.Now() || !strings.Contains(screen, "- 30 days +  < now >") {
		t.Errorf("on the List, + left %q, the screen reading\n%s\nwant 30 days, the heading reading - 30 days +  < now >", h.model.period.Length().Name(), screen)
	}
	if line := h.keyLine(); strings.Contains(line, "- +") || strings.Contains(line, "< >") {
		t.Errorf("on the List, the key line reads %q, want no - + nor < >", line)
	}
}

func TestTheListsChoiceStaysInViewAndOpensAnEndedSession(t *testing.T) {
	h := withDelta(projectsHarness(t, dashboard.Sessions))
	h.start()
	h.deliver(h.update(tea.WindowSizeMsg{Width: 160, Height: 16})...)
	h.keyed("] +")
	ids := loggedIDs(h)
	if len(ids) != 10 {
		t.Fatalf("over 30 days, the List lists %v, want ten sessions", ids)
	}
	inView := func() bool {
		chosen := h.model.sessionsTab.shown.Chosen.Session
		return slices.ContainsFunc(h.targets(), func(t dashboard.Target) bool { return t.On == dashboard.OnSession && t.Session == chosen })
	}
	for i, id := range ids {
		h.keys(downKey)
		if got := h.model.sessionsTab.shown.Chosen.Session; got != id || !inView() {
			t.Fatalf("after %d ↓, %s chosen, in view %v; want %s, in view", i+1, got, inView(), id)
		}
	}
	if h.model.scroll == 0 {
		t.Errorf("the last chosen, the List is scrolled %d, want it scrolled down to it", h.model.scroll)
	}
	last, opening := ids[len(ids)-1], h.model.opening
	h.keys(enterKey)
	if h.model.opening != opening+1 || h.model.session == nil || h.model.session.id != last {
		t.Errorf("enter on %s, ended ten days back, asked %d pages, opened %+v; want its page", last, h.model.opening-opening, h.model.session)
	}
	h.keys(escKey)
	for range ids {
		h.keys(upKey)
	}
	if h.model.scroll != 0 || !inView() {
		t.Errorf("back at the first, the List is scrolled %d, the choice in view %v; want it at its top, in view", h.model.scroll, inView())
	}
}

func TestTheListsLogIsBuiltOnlyAsWhatItsBuiltOfChanges(t *testing.T) {
	h := listHarness(t, Size{Width: 160, Height: 50})
	logs := h.model.sessionsTab.logs
	h.clock.now = h.clock.now.Add(time.Second)
	h.read(routerDocument(three()...))
	if got := h.model.sessionsTab.logs; got != logs {
		t.Errorf("a look on, nothing changed, the log was built %d times more, want none", got-logs)
	}
	h.keyed("-")
	if got := h.model.sessionsTab.logs; got != logs+1 {
		t.Errorf("the period stepped, the log was built %d times more, want once", got-logs)
	}
}

func routingOf(h *harness, id string) string {
	h.t.Helper()
	screen := h.view()
	before, _, found := strings.Cut(ansi.Strip(rowWith(screen, "  session  ")), "routing")
	if !found {
		h.t.Fatalf("the List draws no routing column:\n%s", screen)
	}
	drawn := rowWith(screen, id[:4]+" ")
	if drawn == "" {
		h.t.Fatalf("the List draws no row of %s:\n%s", id[:4], screen)
	}
	row := []rune(ansi.Strip(drawn))
	if x := utf8.RuneCountInString(before); x < len(row) {
		return strings.TrimSpace(string(row[x:]))
	}
	return ""
}

func TestAPinOfASessionRunningIsDrawnAsTheRouterListsIt(t *testing.T) {
	h := listHarness(t, Size{Width: 160, Height: 50})
	running(h, alphaSecond, "/code/alpha")
	fed := h.model.sessionDays.fed
	for _, step := range []struct {
		reason string
		pinned bool
	}{{status.ReasonPinned, true}, {status.ReasonSticky, false}} {
		runningAs(h, alphaSecond, "/code/alpha", "work", step.reason, "")
		if got := h.model.sessionDays.fed; got != fed {
			t.Fatalf("the tail fed the days %d times, want none, the pin told by the router alone", got-fed)
		}
		if pinned := routingOf(h, alphaSecond) == "pinned"; pinned != step.pinned {
			t.Errorf("the router listing it %q, its routing says pinned %t, want %t:\n%s", step.reason, pinned, step.pinned, h.view())
		}
	}
}

func onTheList(h *harness, id string) bool {
	return slices.ContainsFunc(h.targets(), func(t dashboard.Target) bool { return t.On == dashboard.OnSession && t.Session == id })
}

// At 160 by 16, its first session is chosen and scrolled six rows out of view.
func steppedWaiting(t *testing.T, at time.Time) (*harness, string) {
	t.Helper()
	h := withDelta(projectsHarness(t, dashboard.Sessions))
	h.clock.now = at
	h.start()
	h.deliver(h.update(tea.WindowSizeMsg{Width: 160, Height: 16})...)
	h.keyed("] +")
	h.keys(downKey)
	first := h.model.sessionsTab.shown.Chosen.Session
	h.keyed("j j j j j j")
	if first == "" || onTheList(h, first) {
		t.Fatalf("scrolled six rows, %q chosen, in view %v; want the first chosen, out of view", first, onTheList(h, first))
	}
	return h, first
}

// The days read reach 30 days back, so a step to 12 weeks waits on a read.
func TestAStepAwaitingTheDaysReadRevealsTheChosenSessionAsItLands(t *testing.T) {
	h, first := steppedWaiting(t, start)
	held := holdingBack[daysReadMsg](h, h.press("+")...)
	if len(held) != 1 || h.model.sessionsTab.shown.Log != nil {
		t.Fatalf("stepped to 12 weeks, %d reads held, its log %v; want the read held, no log", len(held), h.model.sessionsTab.shown.Log)
	}
	h.deliver(held...)
	if h.model.period != views.LengthTwelveWeeks.Now() || h.model.sessionsTab.shown.Chosen.Session != first || !onTheList(h, first) {
		t.Errorf("the read landed, %q shown, %s chosen, in view %v; want 12 weeks, %s chosen and in view", h.model.period.Length().Name(), h.model.sessionsTab.shown.Chosen.Session, onTheList(h, first), first)
	}
}

func TestAStepBackBeforeTheReadLandsLeavesTheListWhereItWas(t *testing.T) {
	h, first := steppedWaiting(t, start)
	scroll := h.model.scroll
	holdingBack[daysReadMsg](h, h.press("+")...)
	h.keyed("-")
	if h.model.period != views.LengthThirtyDays.Now() || h.model.sessionsTab.shown.Log == nil || h.model.scroll != scroll || h.model.sessionsTab.shown.Chosen.Session != first {
		t.Errorf("stepped back before the read landed, %q shown, log %v, scroll %d, %s chosen; want 30 days built, scroll %d, %s chosen", h.model.period.Length().Name(), h.model.sessionsTab.shown.Log != nil, h.model.scroll, h.model.sessionsTab.shown.Chosen.Session, scroll, first)
	}
}

func TestTwoStepsAwaitingTheirReadsRevealTheChosenSessionAsTheLogIsBuilt(t *testing.T) {
	h, first := steppedWaiting(t, start)
	held := holdingBack[daysReadMsg](h, h.press("+")...)
	held = append(held, holdingBack[daysReadMsg](h, h.press("+")...)...)
	if h.model.sessionsTab.shown.Log != nil {
		t.Fatalf("stepped twice, its log %v; want no log while its reads are out", h.model.sessionsTab.shown.Log)
	}
	h.deliver(held...)
	if h.model.period != views.LengthTwelveMonths.Now() || h.model.sessionsTab.shown.Chosen.Session != first || !onTheList(h, first) {
		t.Errorf("the reads landed, %q shown, %s chosen, in view %v; want 12 months, %s chosen and in view", h.model.period.Length().Name(), h.model.sessionsTab.shown.Chosen.Session, onTheList(h, first), first)
	}
}

// The tail hasn't been read on the new day, so the log waits on it.
func TestAStepPastMidnightRevealsTheChosenSessionAsTheTailsReadLands(t *testing.T) {
	h, first := steppedWaiting(t, onTheDay(23, 59, 30))
	h.clock.now = onTheDay(24, 0, 5)
	held := holdingBack[tailedMsg](h, h.press("+")...)
	if len(held) != 1 || h.model.sessionsTab.shown.Log != nil {
		t.Fatalf("stepped past midnight, %d reads of the tail held, its log %v; want the read held, no log", len(held), h.model.sessionsTab.shown.Log)
	}
	h.deliver(held...)
	if h.model.period != views.LengthTwelveWeeks.Now() || h.model.sessionsTab.shown.Chosen.Session != first || !onTheList(h, first) {
		t.Errorf("the tail's read landed, %q shown, %s chosen, in view %v; want 12 weeks, %s chosen and in view", h.model.period.Length().Name(), h.model.sessionsTab.shown.Chosen.Session, onTheList(h, first), first)
	}
}

func TestASteppedPeriodKeepsTheChosenSessionInView(t *testing.T) {
	h := withDelta(projectsHarness(t, dashboard.Sessions))
	h.start()
	h.deliver(h.update(tea.WindowSizeMsg{Width: 160, Height: 16})...)
	h.keyed("] +")
	ids := loggedIDs(h)
	for range ids {
		h.keys(downKey)
	}
	last := ids[len(ids)-1]
	if h.model.scroll == 0 || h.model.sessionsTab.shown.Chosen.Session != last {
		t.Fatalf("the last chosen, %s, the List scrolled %d; want it chosen, scrolled to it", h.model.sessionsTab.shown.Chosen.Session, h.model.scroll)
	}
	inView := func() bool {
		return slices.ContainsFunc(h.targets(), func(t dashboard.Target) bool { return t.On == dashboard.OnSession && t.Session == last })
	}
	h.keyed("+")
	if h.model.period != views.LengthTwelveWeeks.Now() || h.model.sessionsTab.shown.Chosen.Session != last || !inView() {
		t.Errorf("stepped to %q, %s chosen, in view %v; want 12 weeks, %s chosen and in view", h.model.period.Length().Name(), h.model.sessionsTab.shown.Chosen.Session, inView(), last)
	}
	h.keyed("- - - -")
	if h.model.period != views.LengthToday.Now() || h.model.sessionsTab.shown.Chosen != (dashboard.Plug{}) || h.model.scroll != 0 {
		t.Errorf("stepped to %q, %+v chosen, scrolled %d; want today, none chosen, the List from its top", h.model.period.Length().Name(), h.model.sessionsTab.shown.Chosen, h.model.scroll)
	}
}

// A session that started on Monday 21 September and ended on the Saturday tells the
// two apart: prose.PastAt dates its start, and now's rules name its day.
func TestTheListOverAPeriodGoneIsMeasuredByItsDial(t *testing.T) {
	h := projectsHarness(t, dashboard.Sessions)
	const spans = "e1000000-0000-4000-8000-000000000005"
	projectsLedgerOf(h).write(slices.Concat(
		projectAsks(spans, "/code/epsilon", start.AddDate(0, 0, -7), 1),
		projectAsks(spans, "/code/epsilon", start.AddDate(0, 0, -2), 1),
	)...)
	h.start()
	h.keyed("] <")
	log := h.model.sessionsTab.shown.Log
	if log == nil || !slices.Contains(loggedIDs(h), spans) {
		t.Fatalf("over last week, the List lists %v, want %s among them", loggedIDs(h), spans)
	}
	now := h.clock.now
	gone := views.DialOf(h.model.period, now, time.Monday, time.Time{})
	if !gone.Gone() {
		t.Fatalf("the dial of %s isn't gone", gone.Name())
	}
	if got, want := h.model.sessionsTab.shown.Measured, dashboard.MeasureLog(log, now, gone); got != want {
		t.Errorf("over last week, the log is measured %+v, want %+v, as the period gone says it", got, want)
	}
	atNow := views.DialOf(views.LengthThisWeek.Now(), now, time.Monday, time.Time{})
	if dashboard.MeasureLog(log, now, gone) == dashboard.MeasureLog(log, now, atNow) {
		t.Errorf("the log measures alike by last week's dial and now's, want %s's start measured apart", spans)
	}
}
