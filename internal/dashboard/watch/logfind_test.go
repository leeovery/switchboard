package watch

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/events"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/logs"
	"github.com/leeovery/switchboard/internal/pace"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

const (
	apiSession  = "a9100000-0000-4000-8000-000000000001"
	docsSession = "d0c50000-0000-4000-8000-000000000002"
	webSession  = "0eb00000-0000-4000-8000-000000000003"
)

func ranIn(request, session, dir string, d time.Duration) ledger.Held {
	l := arrived(request, "work", d)
	l.Session, l.Dir = session, dir
	return l
}

func foundIDs(h *harness) []string {
	var ids []string
	for _, s := range h.model.log.page.Finding.Found.Sessions {
		ids = append(ids, strings.TrimSpace(s.ID+" "+s.Dir))
	}
	return ids
}

var (
	escape = tea.KeyPressMsg{Code: tea.KeyEscape}
	enter  = tea.KeyPressMsg{Code: tea.KeyEnter}
)

func TestTheFindWalksBackADayAtATimeWhileOpenOnceARun(t *testing.T) {
	state := t.TempDir()
	writeLines(t, state,
		ranIn("0a000001", apiSession, "~/Code/api", -3*day),
		ranIn("0a000002", docsSession, "~/Code/api-docs", -day),
		ranIn("0a000003", webSession, "~/Code/web", -time.Minute),
	)
	h := newHarness(t, probedWithoutTheRouter())
	l := onTheLog(h, state)
	h.start()
	opened := len(l.days)

	summed := h.press("/")
	if typed := h.press("w"); slices.ContainsFunc(typed, func(msg tea.Msg) bool { _, ok := msg.(findReadMsg); return ok }) {
		t.Error("typed while a read for the find was under way, the find read again, want one read at a time")
	}
	h.keys(escape)
	h.deliver(summed...)
	if got := l.days[opened:]; len(got) > 0 {
		t.Errorf("closed as it began, the find read the days %v, want none", got)
	}

	h.typed("/", "a", "p", "i")
	walked := slices.Clone(l.days[opened:])
	if want := []string{dayfile.DateOf(past(-day)), dayfile.DateOf(past(-3 * day))}; !slices.Equal(walked, want) {
		t.Errorf("the find read the days %v, want %v: newest first, none whose summary names no session", walked, want)
	}
	want := []string{docsSession + " ~/Code/api-docs", apiSession + " ~/Code/api"}
	if got := foundIDs(h); !slices.Equal(got, want) {
		t.Errorf("api finds %q, want %q", got, want)
	}
	if got := h.keyLine(); got != "↑↓ pick · enter filter · esc cancel" {
		t.Errorf("while the find is open, the key line reads %q, want its keys alone", got)
	}

	h.keys(escape)
	read := len(l.days)
	h.read(probedWithoutTheRouter())
	h.typed("/", "a", "p", "i")
	if len(l.days) != read {
		t.Errorf("closed, then open again, the find read the days %v, want none read again", l.days[read:])
	}
	if got := foundIDs(h); !slices.Equal(got, want) {
		t.Errorf("open again, api finds %q, want %q, as the days read were held", got, want)
	}
}

func TestTheFindHoldsTheDaysSummariesWhileOpenAlone(t *testing.T) {
	state := t.TempDir()
	writeLines(t, state, ranIn("0a000001", apiSession, "~/Code/api", -3*day), ranIn("0a000002", webSession, "~/Code/web", -time.Minute))
	h := newHarness(t, probedWithoutTheRouter())
	onTheLog(h, state)
	h.start()
	summaries := func() int { return len(h.model.log.find.summaries) }

	reading := h.press("/")
	h.keys(escape)
	h.deliver(reading...)
	if held := summaries(); held > 0 {
		t.Errorf("closed as its read of the days' summaries was under way, the find holds %d of them once it lands, want none", held)
	}
	h.typed("/", "a", "p", "i")
	if summaries() == 0 {
		t.Fatal("open, the find holds none of the days' summaries, want them read")
	}
	h.keys(escape)
	if held := summaries(); held > 0 {
		t.Errorf("closed by esc, the find holds %d of the days' summaries, want none", held)
	}
	h.typed("/", "a", "p", "i")
	if got, want := foundIDs(h), []string{apiSession + " ~/Code/api"}; !slices.Equal(got, want) {
		t.Errorf("open again, api finds %q, want %q, the days' summaries read afresh", got, want)
	}
	h.keys(enter)
	if held := summaries(); held > 0 {
		t.Errorf("closed by enter's pick, the find holds %d of the days' summaries, want none", held)
	}
}

func TestTheFindReadsTheDaysSummariesAfreshAsItOpens(t *testing.T) {
	state := t.TempDir()
	h := newHarness(t, probedWithoutTheRouter())
	onTheLog(h, state)
	h.clock.now = onTheDay(13, 0, 0)
	h.start()
	h.typed("/")
	h.keys(escape)

	writeLines(t, state, arrivedAt("0d000001", onTheDay(23, 0, 0)))
	h.clock.now = onTheDay(24, 1, 0)
	h.read(probedWithoutTheRouter())
	h.typed("/")
	if got, want := foundIDs(h), []string{idD28C}; !slices.Equal(got, want) {
		t.Errorf("past midnight, the find finds %q, want %q, of the day before, its summary read afresh", got, want)
	}
}

func TestTheFindDropsASummariesReadOfAnEarlierOpening(t *testing.T) {
	state := t.TempDir()
	h := newHarness(t, probedWithoutTheRouter())
	onTheLog(h, state)
	h.clock.now = onTheDay(13, 0, 0)
	h.start()
	stale := h.press("/")
	h.keys(escape)

	writeLines(t, state, arrivedAt("0d000001", onTheDay(23, 0, 0)))
	h.clock.now = onTheDay(24, 1, 0)
	h.read(probedWithoutTheRouter())
	h.typed("/")
	h.deliver(stale...)
	if got, want := foundIDs(h), []string{idD28C}; !slices.Equal(got, want) {
		t.Errorf("open again as the read of its last opening came, the find finds %q, want %q, of the day before, its summary read afresh", got, want)
	}
}

func TestEnterOnAnEarlierDaysSessionShowsItsLinesAlonePausedAtItsNewest(t *testing.T) {
	state := t.TempDir()
	var today []ledger.Held
	for i := range 45 {
		today = append(today, ranIn(fmt.Sprintf("0c%06d", i), webSession, "~/Code/web", -time.Duration(50-i)*time.Minute))
	}
	writeLines(t, state, today...)
	writeLines(t, state, ranIn("0b000001", apiSession, "~/Code/api", -3*day), ranIn("0b000002", apiSession, "~/Code/api", -3*day+time.Minute))
	h := newHarness(t, probedWithoutTheRouter())
	onTheLog(h, state)
	h.start()
	if h.model.log.from.Date != dayfile.DateOf(past(0)) {
		t.Fatalf("the Log spans from %s as it opens, want today alone, its view filled", h.model.log.from.Date)
	}

	h.typed("/", "a", "p", "i")
	var reading []tea.Msg
	for _, reach := range h.update(enter) {
		reading = append(reading, h.update(reach)...)
	}
	h.keys(escape)
	h.deliver(reading...)
	if got, want := h.model.log.from.Date, dayfile.DateOf(past(0)); got != want || h.model.log.page.Paused() {
		t.Errorf("the filter let go as the tables read back, they span from %s, paused %t; want %s, the day the read under way read let go, and following",
			got, h.model.log.page.Paused(), want)
	}

	h.typed("/", "a", "p", "i")
	h.keys(enter)
	p := h.model.log.page
	if !slices.Equal(p.Filter.Sessions, []string{apiSession}) || !slices.Equal(p.Shows.Sessions, []string{apiSession}) {
		t.Errorf("the tables keep the sessions %v and %v, want api's alone in both", p.Filter.Sessions, p.Shows.Sessions)
	}
	if got, want := h.model.log.from.Date, dayfile.DateOf(past(-3*day)); got != want {
		t.Errorf("the tables span from %s, want %s, api's day", got, want)
	}
	if row, _, ok := p.Chosen(); !ok || !p.Paused() || row.Request != "0b000002" {
		t.Errorf("the table chose %q, paused %t; want it paused at api's newest line, 0b000002", row.Request, p.Paused())
	}
	if got := shownRequests(h); !slices.Equal(got, []string{"0b000001", "0b000002"}) {
		t.Errorf("the Requests show %v, want api's lines alone", got)
	}

	h.typed("f")
	panel := h.model.log.panel
	listed := slices.IndexFunc(panel.Sessions, func(s views.LogSession) bool { return s.ID == apiSession })
	if listed < 0 || panel.Sessions[listed].Dir != "~/Code/api" || !slices.Contains(panel.Filter.Sessions, apiSession) {
		t.Errorf("the panel lists %+v, ticking %v; want api among them, in ~/Code/api, ticked", panel.Sessions, panel.Filter.Sessions)
	}
}

func TestEnterOnARunningSessionReadsBackItsEarlierLinesToFillTheView(t *testing.T) {
	state := t.TempDir()
	var today []ledger.Held
	for i := range 60 {
		today = append(today, ranIn(fmt.Sprintf("0c%06d", i), webSession, "~/Code/web", -time.Duration(70-i)*time.Minute))
	}
	writeLines(t, state, today...)
	writeLines(t, state,
		ranIn("0b000001", apiSession, "~/Code/api", -day),
		ranIn("0b000002", apiSession, "~/Code/api", -5*time.Minute), ranIn("0b000003", apiSession, "~/Code/api", -4*time.Minute),
	)
	h := newHarness(t, probedWithoutTheRouter())
	onTheLog(h, state)
	h.start()
	if h.model.log.from.Date != dayfile.DateOf(past(0)) {
		t.Fatalf("the Log spans from %s as it opens, want today alone, its view filled", h.model.log.from.Date)
	}

	h.typed("/", "a", "p", "i")
	h.keys(enter)
	if h.model.log.page.Paused() {
		t.Fatal("found as running, api's lines are paused at, want them followed")
	}
	if got, want := shownRequests(h), []string{"0b000001", "0b000002", "0b000003"}; !slices.Equal(got, want) {
		t.Errorf("filtered to api, the Requests show %v, want %v, yesterday's read back to fill the view", got, want)
	}
}

func TestAFoundSessionReadsBackNoFurtherThanItsFirstDay(t *testing.T) {
	tests := []struct {
		name  string
		ran   []int
		reach int
	}{
		{name: "api ran the two days before today", ran: []int{1, 2}, reach: 2},
		{name: "api ran first six days before today", ran: []int{2, 6}, reach: 6},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			state := t.TempDir()
			var lines []ledger.Held
			for i := range 60 {
				lines = append(lines, ranIn(fmt.Sprintf("0c%06d", i), webSession, "~/Code/web", -time.Duration(70-i)*time.Minute))
			}
			for d := 1; d <= 30; d++ {
				for i := range 20 {
					lines = append(lines, ranIn(fmt.Sprintf("0d%02d%04d", d, i), webSession, "~/Code/web", -time.Duration(d)*day+time.Duration(i)*time.Minute))
				}
			}
			for _, d := range tt.ran {
				lines = append(lines, ranIn(fmt.Sprintf("0b%06d", d), apiSession, "~/Code/api", -time.Duration(d)*day+time.Hour))
			}
			lines = append(lines, ranIn("0b100001", apiSession, "~/Code/api", -5*time.Minute), ranIn("0b100002", apiSession, "~/Code/api", -4*time.Minute))
			writeLines(t, state, lines...)
			h := newHarness(t, probedWithoutTheRouter())
			l := onTheLog(h, state)
			h.start()
			h.typed("/", "a", "p", "i")
			found := len(l.days)

			h.keys(enter)
			ran := append([]int{0}, tt.ran...)
			var want []string
			for d := 1; d <= tt.reach; d++ {
				if slices.ContainsFunc(ran, func(r int) bool { return r >= d-1 && r <= d+1 }) {
					want = append(want, dayfile.DateOf(past(-time.Duration(d)*day)))
				}
			}
			if got := l.days[found:]; !slices.Equal(got, want) {
				t.Errorf("found api, the Log read the lines of the days %v, want %v: those to api's first day whose summaries or their neighbours' name it", got, want)
			}
			first := dayfile.DateOf(past(-time.Duration(tt.reach) * day))
			if from, days := h.model.log.from.Date, held(h.model.log.read, "days"); from != first || days != tt.reach+1 {
				t.Errorf("found api, the Log spans from %s, its read holding %d days; want from %s, api's first day, holding each day since", from, days, first)
			}
		})
	}
}

// Each day read back is read whole, so the days read can be counted. No summary
// bounds the failed, nor the Events of every kind.
func TestARefilteredTableReadsBackNoFurtherThanTheDaysSummariesSayItsLinesReach(t *testing.T) {
	applied := func(tick func(*views.LogFilter)) func(h *harness) {
		return func(h *harness) {
			h.keyed("f")
			tick(&h.model.log.panel.Filter)
			h.keys(enter)
		}
	}
	settled := func(h *harness) {
		for range 40 {
			h.deliver(h.update(frameMsg{gen: h.model.frames})...)
		}
	}
	checksAlone := applied(func(f *views.LogFilter) { f.Kinds = []views.RowKind{views.RowCheck} })
	ofNoLines := applied(func(f *views.LogFilter) { f.Accounts = []string{"personal"} })
	eventsAfterNoLines := func(h *harness) {
		ofNoLines(h)
		settled(h)
		h.typed("]")
	}
	failedAfterChecks := func(h *harness) {
		checksAlone(h)
		settled(h)
		applied(func(f *views.LogFilter) { f.Kinds, f.Failed = []views.RowKind{views.RowRequest}, true })(h)
	}
	foundAPI := func(h *harness) {
		h.typed("/", "a", "p", "i")
		h.keys(enter)
	}
	tests := []struct {
		name          string
		checked       int
		found, filter func(h *harness)
		reach         int
	}{
		{name: "the Requests through checks alone, none on any day", filter: checksAlone},
		{name: "the Requests through checks alone, the first a week back", checked: 7, filter: checksAlone, reach: 7},
		{name: "the failed after checks alone, the first a week back", checked: 7, filter: failedAfterChecks, reach: 7},
		{name: "the Requests through an account of no lines", filter: ofNoLines},
		{name: "the Events after the Requests through an account of no lines", filter: eventsAfterNoLines, reach: 20},
		{name: "the Events after a find", found: foundAPI, filter: func(h *harness) { h.typed("]") }, reach: 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			state := t.TempDir()
			var lines []ledger.Held
			var pins []events.Line
			for i := range 60 {
				lines = append(lines, ranIn(fmt.Sprintf("0c%06d", i), apiSession, "~/Code/api", -time.Duration(70-i)*time.Minute))
			}
			for d := 1; d <= 30; d++ {
				for i := range 20 {
					lines = append(lines, ranIn(fmt.Sprintf("0d%02d%04d", d, i), webSession, "~/Code/web", -time.Duration(d)*day+time.Duration(i)*time.Minute))
				}
				pins = append(pins, events.Line{ID: d, At: past(-time.Duration(d) * day), Kind: status.EventPin, Accounts: []string{"work"}, Run: past(-40 * day)})
			}
			lines = append(lines, ranIn("0b000003", apiSession, "~/Code/api", -3*day+time.Hour))
			if tt.checked > 0 {
				check := ranIn("0e000001", webSession, "~/Code/web", -time.Duration(tt.checked)*day+time.Hour)
				check.Kind = ledger.KindCheck
				lines = append(lines, check)
			}
			writeLines(t, state, lines...)
			writeEvents(t, state, pins...)
			h := newHarness(t, probedWithoutTheRouter())
			h.update(tea.WindowSizeMsg{Width: 150, Height: 50})
			l := onTheLog(h, state)
			h.model.cfg.Events = events.NewReader(state, h.clock.Now, logs.For("watch"))
			h.start()
			if tt.found != nil {
				tt.found(h)
			}
			if got := shownRequests(h); len(got) != 60 {
				t.Fatalf("the Requests show %d lines, want today's 60, which fill the view", len(got))
			}
			before := len(l.days)

			tt.filter(h)
			settled(h)
			var want []string
			for d := 1; d <= tt.reach; d++ {
				want = append(want, dayfile.DateOf(past(-time.Duration(d)*day)))
			}
			if got := l.days[before:]; !slices.Equal(got, want) {
				t.Errorf("the Log read back the days %v, want %v", got, want)
			}
		})
	}
}

func TestTheEventsRefilteredToAKindReadBackNoFurtherThanItsFirstEventFiled(t *testing.T) {
	settled := func(h *harness) {
		for range 40 {
			h.deliver(h.update(frameMsg{gen: h.model.frames})...)
		}
	}
	tests := []struct {
		name  string
		kinds []string
		reach int
	}{
		{name: "limits alone, the first 25 days back", kinds: []string{status.EventLimit}, reach: 25},
		{name: "a kind none was filed of", kinds: []string{status.EventCap}, reach: 20},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			state := t.TempDir()
			var lines []ledger.Held
			var filed []events.Line
			for d := range 31 {
				for i := range 20 {
					lines = append(lines, ranIn(fmt.Sprintf("0d%02d%04d", d, i), webSession, "~/Code/web", -time.Duration(d)*day+time.Duration(i)*time.Minute))
				}
				if d > 0 {
					filed = append(filed, events.Line{ID: d, At: past(-time.Duration(d) * day), Kind: status.EventPin, Accounts: []string{"work"}, Run: past(-40 * day)})
				}
			}
			limit := past(-25*day + time.Hour)
			filed = append(filed, events.Line{ID: 100, At: limit, Kind: status.EventLimit, Account: "side", Windows: []string{"5h"}, Run: past(-40 * day)})
			writeLines(t, state, lines...)
			writeEvents(t, state, filed...)
			h := newHarness(t, probedWithoutTheRouter())
			h.update(tea.WindowSizeMsg{Width: 150, Height: 50})
			l := onTheLog(h, state)
			h.model.cfg.Events = events.NewReader(state, h.clock.Now, logs.For("watch"))
			h.start()
			h.typed("]")
			settled(h)
			before := len(l.days)

			h.keyed("f")
			h.model.log.panel.Shows.Kinds = tt.kinds
			h.keys(enter)
			settled(h)
			var want []string
			for d := 21; d <= tt.reach; d++ {
				want = append(want, dayfile.DateOf(past(-time.Duration(d)*day)))
			}
			if got := l.days[before:]; !slices.Equal(got, want) {
				t.Errorf("the Events read back the days %v, want %v", got, want)
			}
			if got := h.model.log.from.Date; got != dayfile.DateOf(past(-time.Duration(tt.reach)*day)) {
				t.Errorf("the tables span from %s, want %d days back", got, tt.reach)
			}
		})
	}
}

// The session's first request, two days back, was lost as the router went away:
// the router filed that it started but wrote no line, so its lines begin today.
func TestTheEventsOfASessionPausedAtTheirTopReadBackPastItsFirstLine(t *testing.T) {
	state := t.TempDir()
	var lines []ledger.Held
	for i := range 60 {
		lines = append(lines, ranIn(fmt.Sprintf("0c%06d", i), apiSession, "~/Code/api", -time.Duration(70-i)*time.Minute))
	}
	for d := 1; d <= 30; d++ {
		for i := range 20 {
			lines = append(lines, ranIn(fmt.Sprintf("0d%02d%04d", d, i), webSession, "~/Code/web", -time.Duration(d)*day+time.Duration(i)*time.Minute))
		}
	}
	writeLines(t, state, lines...)
	lost := past(-2*day + time.Hour)
	writeEvents(t, state,
		events.Line{ID: 1, At: lost, Kind: status.EventStarted, Account: "work", Session: apiSession, Model: opus, Reason: "new", Run: past(-40 * day)},
		events.Line{ID: 1, At: past(-70 * time.Minute), Kind: status.EventStarted, Account: "work", Session: apiSession, Model: opus, Reason: "new", Run: past(-80 * time.Minute)},
	)
	h := newHarness(t, probedWithoutTheRouter())
	h.update(tea.WindowSizeMsg{Width: 150, Height: 50})
	onTheLog(h, state)
	h.model.cfg.Events = events.NewReader(state, h.clock.Now, logs.For("watch"))
	h.start()
	h.typed("/", "a", "p", "i")
	h.keys(enter)
	h.typed("]")
	for range 10 {
		h.keys(tea.KeyPressMsg{Code: tea.KeyUp})
		for range 10 {
			h.deliver(h.update(frameMsg{gen: h.model.frames})...)
		}
	}
	if !slices.ContainsFunc(h.model.log.page.Events.Rows, func(e views.LogEvent) bool { return e.At.Equal(lost) }) {
		t.Errorf("the Events through api, paused at their top, never show it started two days back, the tables spanning from %s", h.model.log.from.Date)
	}
}

func TestTheEventsOfAFoundSessionTellThePaceItWasTold(t *testing.T) {
	state := t.TempDir()
	writeLines(t, state, ranIn("0a000001", apiSession, "~/Code/api", -10*time.Minute), ranIn("0a000002", webSession, "~/Code/web", -9*time.Minute))
	told := func(id int, session string) events.Line {
		return events.Line{ID: id, At: past(-5 * time.Minute), Kind: status.EventPaced, Session: session, Advice: pace.AdviceEase, Used: 0.0095, ComeTo: 0.0078, Run: past(-day)}
	}
	writeEvents(t, state, told(1, apiSession), told(2, webSession))
	h := newHarness(t, probedWithoutTheRouter())
	onTheLog(h, state)
	h.model.cfg.Events = events.NewReader(state, h.clock.Now, logs.For("watch"))
	h.start()

	h.typed("/", "a", "p", "i")
	h.keys(enter)
	h.typed("]")
	rows := h.model.log.page.Events.Rows
	if len(rows) != 1 || rows[0].Kind != status.EventPaced || rows[0].Session != apiSession {
		t.Errorf("found, api's Events are %+v, want the pace it was told alone", rows)
	}
}

func TestEscOnTheLogClosesTheFindThenFollowsThenLetsTheFilterGo(t *testing.T) {
	state := t.TempDir()
	writeLines(t, state,
		ranIn("0a000001", apiSession, "~/Code/api", -5*time.Minute), ranIn("0a000002", apiSession, "~/Code/api", -4*time.Minute),
		ranIn("0a000003", webSession, "~/Code/web", -3*time.Minute),
	)
	h := newHarness(t, probedWithoutTheRouter())
	onTheLog(h, state)
	h.start()
	h.typed("/", "a", "p", "i")
	h.keys(enter, tea.KeyPressMsg{Code: tea.KeyUp})
	h.typed("/")

	steps := []struct {
		name                     string
		finding, paused, filters bool
	}{
		{name: "the find closed", paused: true, filters: true},
		{name: "following again", filters: true},
		{name: "the filter let go"},
		{name: "nothing more"},
	}
	for _, step := range steps {
		h.keys(escape)
		p := h.model.log.page
		if p.Finding.Open != step.finding || p.Paused() != step.paused || p.Filtered() != step.filters {
			t.Errorf("after esc, %s: finding %t, paused %t, filtered %t; want %t, %t, %t",
				step.name, p.Finding.Open, p.Paused(), p.Filtered(), step.finding, step.paused, step.filters)
		}
	}
	if got := shownRequests(h); !slices.Equal(got, []string{"0a000001", "0a000002", "0a000003"}) {
		t.Errorf("the filter let go, the Requests show %v, want every session's", got)
	}
}

func TestTheFindOnACrampedTerminalDrawsItsLine(t *testing.T) {
	state := t.TempDir()
	writeLines(t, state, ranIn("0a000001", apiSession, "~/Code/api", -time.Minute))
	h := newHarness(t, probedWithoutTheRouter())
	onTheLog(h, state)
	h.deliver(h.update(tea.WindowSizeMsg{Width: 150, Height: 10})...)
	h.start()
	h.typed("/", "a", "p", "q")

	if !h.model.finding() {
		t.Fatal("/ then a, p and q on a cramped terminal, the find isn't open")
	}
	rows := strings.Split(h.view(), "\n")
	if got := strings.TrimSpace(rows[len(rows)-2]); !strings.HasPrefix(got, "/ apq▏") {
		t.Errorf("/ then a, p and q on a cramped terminal, the state line's row reads %q, want the find's line, / apq▏", got)
	}
	_, statusRow := h.drawnAt("router not running")
	for y := statusRow + 1; y < len(rows)-2; y++ {
		if strings.TrimSpace(rows[y]) != "" {
			t.Errorf("cramped, the find open, row %d reads %q, want it blank, as the view's rows are", y, rows[y])
		}
	}
}

func TestSlashOpensNoFindWhereItsLineHasNoRow(t *testing.T) {
	for _, tt := range []struct {
		name          string
		width, height int
		opens         bool
	}{
		{name: "wide, 4 rows", width: 150, height: 4},
		{name: "wide, 5 rows", width: 150, height: 5, opens: true},
		{name: "a phone, 7 rows", width: 52, height: 7},
		{name: "a phone, 8 rows", width: 52, height: 8, opens: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			state := t.TempDir()
			writeLines(t, state, ranIn("0a000001", apiSession, "~/Code/api", -time.Minute))
			h := newHarness(t, probedWithoutTheRouter())
			onTheLog(h, state)
			h.deliver(h.update(tea.WindowSizeMsg{Width: tt.width, Height: tt.height})...)
			h.start()
			listed := slices.ContainsFunc(h.model.logListings(), func(k keyListing) bool { return k.Key.Key == "/" && k.works })
			h.typed("/")
			if h.model.finding() != tt.opens || listed != tt.opens {
				t.Errorf("/ opened the find: %t, listed as working: %t; want %t", h.model.finding(), listed, tt.opens)
			}
		})
	}
}

func TestTheFindDrawsItsLineBeforeTheLogsFirstReadLands(t *testing.T) {
	state := t.TempDir()
	writeLines(t, state, ranIn("0a000001", idD28C, "~/Code/web", -time.Minute))
	h := newHarness(t, probedWithoutTheRouter())
	onTheLog(h, state)
	unread := h.holdingReads(h.init()...)
	if len(unread) == 0 || h.model.log.page.Read {
		t.Fatal("the Log's first read landed, want it held")
	}

	h.typed("/", "d")
	stateRow := func() string {
		rows := strings.Split(h.view(), "\n")
		return strings.TrimSpace(rows[len(rows)-2])
	}
	if got := stateRow(); !strings.HasPrefix(got, "/ d▏") || !strings.HasSuffix(got, "no sessions") {
		t.Errorf("/ then d before the Log's first read lands, the state line's row reads %q, want the find's line, finding none yet", got)
	}
	h.deliver(unread...)
	if got := stateRow(); !h.model.log.page.Read || !strings.HasPrefix(got, "/ d▏") || !strings.Contains(got, "d28c web  today") {
		t.Errorf("the Log's first read landed with the find open, the state line's row reads %q, want the find's line still, d28c found today", got)
	}
}

func TestThePanelsSlashOpensTheFind(t *testing.T) {
	h := newHarness(t, probedWithoutTheRouter())
	onTheLog(h, t.TempDir())
	h.start()
	h.typed("f", "/")
	if h.model.open != nothingOpen || !h.model.finding() {
		t.Errorf("/ on the panel left %d open, finding %t; want the panel closed, the find open", h.model.open, h.model.finding())
	}
}

func typingKey(r rune) tea.KeyPressMsg {
	return tea.KeyPressMsg{Code: r, Text: string(r)}
}

func TestTheFindTypesAtItsCursor(t *testing.T) {
	a, p, i, x := typingKey('a'), typingKey('p'), typingKey('i'), typingKey('x')
	e, acute, thumb := typingKey('e'), typingKey('\u0301'), typingKey('👍')
	left, right := tea.KeyPressMsg{Code: tea.KeyLeft}, tea.KeyPressMsg{Code: tea.KeyRight}
	home, end := tea.KeyPressMsg{Code: tea.KeyHome}, tea.KeyPressMsg{Code: tea.KeyEnd}
	backspace, del := tea.KeyPressMsg{Code: tea.KeyBackspace}, tea.KeyPressMsg{Code: tea.KeyDelete}
	space := tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
	tests := []struct {
		name   string
		msgs   []tea.Msg
		typed  string
		cursor int
	}{
		{name: "typed", msgs: []tea.Msg{a, p, i}, typed: "api", cursor: 3},
		{name: "a space typed", msgs: []tea.Msg{a, space}, typed: "a ", cursor: 2},
		{name: "typed after ←", msgs: []tea.Msg{a, i, left, p}, typed: "api", cursor: 2},
		{name: "→", msgs: []tea.Msg{a, p, i, left, left, right}, typed: "api", cursor: 2},
		{name: "→ at the end", msgs: []tea.Msg{a, p, i, right}, typed: "api", cursor: 3},
		{name: "home then typed", msgs: []tea.Msg{p, i, home, a}, typed: "api", cursor: 1},
		{name: "end then typed", msgs: []tea.Msg{a, p, home, end, i}, typed: "api", cursor: 3},
		{name: "backspace at the cursor", msgs: []tea.Msg{a, p, x, i, left, backspace}, typed: "api", cursor: 2},
		{name: "backspace at the start", msgs: []tea.Msg{a, p, i, home, backspace}, typed: "api", cursor: 0},
		{name: "delete at the cursor", msgs: []tea.Msg{a, x, p, i, home, right, del}, typed: "api", cursor: 1},
		{name: "delete at the end", msgs: []tea.Msg{a, p, i, del}, typed: "api", cursor: 3},
		{name: "an emoji taken back whole", msgs: []tea.Msg{a, thumb, backspace}, typed: "a", cursor: 1},
		{name: "a combining mark joining its letter", msgs: []tea.Msg{e, acute}, typed: "e\u0301", cursor: 1},
		{name: "an accented letter taken back whole", msgs: []tea.Msg{e, acute, backspace}, typed: "", cursor: 0},
		{name: "an accented letter deleted whole", msgs: []tea.Msg{e, acute, x, home, del}, typed: "x", cursor: 0},
		{name: "a paste", msgs: []tea.Msg{tea.PasteMsg{Content: "api"}}, typed: "api", cursor: 3},
		{name: "a paste at the cursor", msgs: []tea.Msg{a, i, left, tea.PasteMsg{Content: "p"}}, typed: "api", cursor: 2},
		{name: "a paste's line break left out", msgs: []tea.Msg{tea.PasteMsg{Content: "ap\ni"}}, typed: "api", cursor: 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t, probedWithoutTheRouter())
			onTheLog(h, t.TempDir())
			h.start()
			h.typed("/")
			h.deliver(tt.msgs...)
			if f := h.model.log.page.Finding; !h.model.finding() || f.Typed != tt.typed || f.Cursor != tt.cursor {
				t.Errorf("the find open %t holds %q, its cursor at %d; want open, %q, at %d", h.model.finding(), f.Typed, f.Cursor, tt.typed, tt.cursor)
			}
		})
	}
}

func TestTheFindOpensEmptyHoweverItClosed(t *testing.T) {
	for _, tt := range []struct {
		name  string
		close tea.KeyPressMsg
	}{
		{name: "esc", close: escape},
		{name: "enter", close: enter},
	} {
		t.Run(tt.name, func(t *testing.T) {
			state := t.TempDir()
			writeLines(t, state, ranIn("0a000001", apiSession, "~/Code/api", -time.Minute))
			h := newHarness(t, probedWithoutTheRouter())
			onTheLog(h, state)
			h.start()
			h.typed("/", "a", "p", "i")
			h.keys(tea.KeyPressMsg{Code: tea.KeyLeft}, tt.close)
			if h.model.finding() {
				t.Fatalf("%s pressed, the find is open still", tt.name)
			}
			h.typed("/", "x")
			if f := h.model.log.page.Finding; f.Typed != "x" || f.Cursor != 1 {
				t.Errorf("closed with %s, reopened and x typed, the find holds %q, its cursor at %d; want x alone, at 1", tt.name, f.Typed, f.Cursor)
			}
		})
	}
}

func TestAPasteTypesInTheFindAloneWhileItsOpen(t *testing.T) {
	state := t.TempDir()
	writeLines(t, state, ranIn("0a000001", apiSession, "~/Code/api", -time.Minute), ranIn("0a000002", webSession, "~/Code/web", -time.Minute))
	h := newHarness(t, probedWithoutTheRouter())
	onTheLog(h, state)
	h.start()
	h.deliver(tea.PasteMsg{Content: "api"})
	if f := h.model.log.page.Finding; f.Open || f.Typed != "" {
		t.Errorf("a paste with the find closed left it open %t, holding %q; want it closed, nothing typed", f.Open, f.Typed)
	}
	h.typed("/")
	h.deliver(tea.PasteMsg{Content: "api"})
	if got := foundIDs(h); !slices.Equal(got, []string{apiSession + " ~/Code/api"}) {
		t.Errorf("api pasted in the find, it finds %v, want api alone", got)
	}
}

func TestTheFindsPickStaysAsTheCursorMovesAndGoesBackAsWhatsTypedChanges(t *testing.T) {
	state := t.TempDir()
	writeLines(t, state, ranIn("0a000001", docsSession, "~/Code/api-docs", -2*time.Minute), ranIn("0a000002", apiSession, "~/Code/api", -time.Minute))
	h := newHarness(t, probedWithoutTheRouter())
	onTheLog(h, state)
	h.start()
	h.typed("/", "a", "p")
	h.keys(tea.KeyPressMsg{Code: tea.KeyDown})
	second, _ := h.model.log.page.Finding.Pick()
	h.keys(tea.KeyPressMsg{Code: tea.KeyLeft}, tea.KeyPressMsg{Code: tea.KeyHome}, tea.KeyPressMsg{Code: tea.KeyEnd})
	if got, _ := h.model.log.page.Finding.Pick(); got.ID != second.ID || len(h.model.log.page.Finding.Found.Sessions) != 2 {
		t.Errorf("the cursor moved alone, the find picks %q of %v; want %q, picked before it moved, of two", got.ID, foundIDs(h), second.ID)
	}
	h.typed("i")
	first := h.model.log.page.Finding.Found.Sessions[0]
	if got, _ := h.model.log.page.Finding.Pick(); got.ID != first.ID || first.ID == second.ID {
		t.Errorf("i typed, the find picks %q; want the first found, %q", got.ID, first.ID)
	}
}

func TestTheFindsLineDrawsItsCursorMidText(t *testing.T) {
	state := t.TempDir()
	writeLines(t, state, ranIn("0a000001", apiSession, "~/Code/api", -time.Minute))
	h := newHarness(t, probedWithoutTheRouter())
	onTheLog(h, state)
	h.start()
	h.typed("/", "a", "p", "i")
	h.keys(tea.KeyPressMsg{Code: tea.KeyLeft})
	rows := strings.Split(h.view(), "\n")
	if got := strings.TrimSpace(rows[len(rows)-2]); !strings.HasPrefix(got, "/ ap▏i   a910 api  today") {
		t.Errorf("api typed then ←, the state line's row reads %q, want / ap▏i, the cursor before the i", got)
	}
}

func TestTheFindsViewHoldsStillAsItsCursorMovesWithinIt(t *testing.T) {
	h := newHarness(t, probedWithoutTheRouter())
	onTheLog(h, t.TempDir())
	h.deliver(h.update(tea.WindowSizeMsg{Width: 40, Height: 20})...)
	h.start()
	h.typed("/")
	h.deliver(tea.PasteMsg{Content: strings.Repeat("abcdefghij", 6)})
	at := h.model.log.page.Finding.From
	stateRow := func() string {
		rows := strings.Split(h.view(), "\n")
		return strings.TrimSpace(rows[len(rows)-2])
	}
	if at == 0 || !strings.HasPrefix(stateRow(), "/ …") || !strings.HasSuffix(stateRow(), "j▏") {
		t.Fatalf("60 glyphs pasted on a line 40 wide, the find shows from %d, its line reading %q; want it scrolled, the cursor at its end", at, stateRow())
	}
	for range 5 {
		h.keys(tea.KeyPressMsg{Code: tea.KeyLeft})
	}
	if got := h.model.log.page.Finding.From; got != at || !strings.Contains(stateRow(), "e▏fghij") {
		t.Errorf("← 5 times, the find shows from %d, its line reading %q; want from %d still, the cursor before the last 5", got, stateRow(), at)
	}
}

func TestAPasteLandsInTheFindAloneWhereItTakesTheKeys(t *testing.T) {
	t.Run("a card over it", func(t *testing.T) {
		state := t.TempDir()
		writeLines(t, state, ranIn("0a000001", apiSession, "~/Code/api", -time.Minute))
		h := newHarness(t, probedWithoutTheRouter())
		onTheLog(h, state)
		h.start()
		h.keys(tea.KeyPressMsg{Code: tea.KeyUp})
		h.typed("/", "a")
		h.clickWhere(func(on dashboard.Target) bool { return on.On == dashboard.OnRow && h.model.log.page.Lit(on.Row) })
		if h.model.open != logCardOpen || !h.model.finding() {
			t.Fatalf("the lit line clicked with the find open, the card open %t, the find %t; want both", h.model.open == logCardOpen, h.model.finding())
		}
		h.deliver(tea.PasteMsg{Content: "x"})
		if got := h.model.log.page.Finding.Typed; got != "a" {
			t.Errorf("x pasted with a card over the find, it holds %q, want a, as it was", got)
		}
	})
	t.Run("a session's page over it", func(t *testing.T) {
		state := t.TempDir()
		writeLines(t, state, arrived("0a000001", "work", -5*time.Minute))
		h := routedHarness(t, routerDocument(three()...))
		onTheLog(h, state)
		h.start()
		next, read := h.model.openSession(idD28C)
		h.model = next
		h.typed("/", "a")
		h.deliver(h.run(read)...)
		if h.model.session == nil || !h.model.log.page.Finding.Open {
			t.Fatal("the page's read landed over the find, want its page open, the find under it")
		}
		h.deliver(tea.PasteMsg{Content: "x"})
		if got := h.model.log.page.Finding.Typed; got != "a" {
			t.Errorf("x pasted with a session's page over the find, it holds %q, want a, as it was", got)
		}
	})
}
