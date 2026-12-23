package watch

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

func graphsHarness(t *testing.T, width, height int) (*harness, *fakePrefs) {
	t.Helper()
	h := routedHarness(t, routerDocument(three()...))
	prefs := &fakePrefs{}
	h.model.cfg.Prefs, h.model.view = prefs, dashboard.Graphs
	h.update(tea.WindowSizeMsg{Width: width, Height: height})
	h.start()
	return h, prefs
}

func TestGraphsKeysShowOrHideItsSectionsAndKeepThem(t *testing.T) {
	h, prefs := graphsHarness(t, 160, 37)
	for _, step := range []struct {
		key        string
		want       []string
		wantShown  string
		wantHidden string
	}{
		{key: "o", want: []string{"week", "pool"}, wantShown: "POOL"},
		{key: "w", want: []string{"pool"}, wantHidden: "WEEK"},
		{key: "h", want: []string{"pool", "when"}, wantShown: "WHEN YOU WORK"},
		{key: "g", want: []string{"pool", "glance", "when"}, wantShown: "GLANCE"},
		{key: "f", want: []string{"pool", "glance", "when"}, wantHidden: "5-HOUR"},
		{key: "o", want: []string{"glance", "when"}, wantHidden: "POOL"},
		{key: "g", want: []string{"when"}, wantHidden: "GLANCE"},
		{key: "h", want: []string{}, wantShown: "every section is hidden:"},
	} {
		h.typed(step.key)
		if got := h.model.graphs.Names(); !slices.Equal(got, step.want) || prefs.kept.GraphsTab.Sections == nil || !slices.Equal(prefs.kept.GraphsTab.Sections, step.want) {
			t.Errorf("after %s, showing %q, kept %#v; want %q shown and kept", step.key, got, prefs.kept.GraphsTab.Sections, step.want)
		}
		if shown := h.view(); step.wantShown != "" && !strings.Contains(shown, step.wantShown) || step.wantHidden != "" && strings.Contains(shown, step.wantHidden+" ") {
			t.Errorf("after %s, the screen is\n%s\nwant %q on it, and no %q", step.key, shown, step.wantShown, step.wantHidden)
		}
	}
	if h.model.sections != (dashboard.Sections{}) || prefs.kept.Sections != nil {
		t.Errorf("Graphs' keys left the Overview showing %q, kept %#v; want them as they were", h.model.sections.Names(), prefs.kept.Sections)
	}
}

func TestGraphsKeysLeaveItsSectionsAsTheyWereOnAnotherTab(t *testing.T) {
	for _, view := range []dashboard.View{dashboard.Overview, dashboard.Runway, dashboard.Log} {
		t.Run(string(view), func(t *testing.T) {
			h := routedHarness(t, routerDocument(three()...))
			h.model.view = view
			h.start()
			h.typed("o", "h")
			if h.model.graphs != (dashboard.GraphsSections{}) {
				t.Errorf("on %s, o and h left Graphs showing %q, want them as they were", view, h.model.graphs.Names())
			}
		})
	}
}

func TestTheWatchOpensGraphsShowingTheSectionsThePreferencesKept(t *testing.T) {
	h := routedHarness(t, routerDocument(three()...))
	cfg := h.config(Size{Width: 160, Height: 37})
	cfg.View, cfg.Graphs = dashboard.Graphs, dashboard.GraphsSectionsNamed([]string{"glance"})
	h.model = New(t.Context(), cfg)
	h.start()
	if got := h.model.frame(h.clock.now).Graphs.Sections.Names(); !slices.Equal(got, []string{"glance"}) {
		t.Errorf("the watch opens Graphs showing %q, want glance, as kept", got)
	}
	if shown := h.view(); !strings.Contains(shown, "\nGLANCE ") || strings.Contains(shown, "\nWEEK ") {
		t.Errorf("the screen is\n%s\nwant GLANCE's heading alone", shown)
	}
}

func TestGraphsKeyLineIsTheDesigns(t *testing.T) {
	toggles := "tab views     w week  o pool  g glance  h when  y year  m months  d models     "
	phone := "tab views   ? keys and toggles   q quit"
	tests := []struct {
		name   string
		doc    status.Document
		width  int
		typed  []string
		want   string
		hidden []string
	}{
		{name: "three accounts", doc: routerDocument(three()...), width: 160, want: toggles + "p pin  ? help  q quit", hidden: []string{"pool", "glance", "when", "year", "months", "models"}},
		{name: "WEEK hidden, POOL and WHEN YOU WORK shown", doc: routerDocument(three()...), width: 160, typed: []string{"w", "o", "h"}, want: toggles + "p pin  ? help  q quit", hidden: []string{"week", "glance", "year", "months", "models"}},
		{name: "one account, with none other to pin to", doc: routerDocument(three()[0]), width: 160, want: toggles + "? help  q quit", hidden: []string{"pool", "glance", "when", "year", "months", "models"}},
		{name: "the wide chrome's narrowest", doc: routerDocument(three()...), width: 100, want: toggles + "p pin  ? help  q quit", hidden: []string{"pool", "glance", "when", "year", "months", "models"}},
		{name: "a phone", doc: routerDocument(three()...), width: 52, want: phone},
		{name: "YEAR shown, v and its split in a group of its own", doc: routerDocument(three()...), width: 173, typed: []string{"y"}, want: toggles + "v split: all     p pin  ? help  q quit", hidden: []string{"pool", "glance", "when", "months", "models"}},
		{name: "BY MONTH shown, v as YEAR's", doc: routerDocument(three()...), width: 173, typed: []string{"m"}, want: toggles + "v split: all     p pin  ? help  q quit", hidden: []string{"pool", "glance", "when", "year", "models"}},
		{name: "YEAR shown, v left to a wider line where the line doesn't fit", doc: routerDocument(three()...), width: 108, typed: []string{"y"}, want: toggles + "p pin  ? help  q quit", hidden: []string{"pool", "glance", "when", "months", "models"}},
		{name: "YEAR shown on a phone", doc: routerDocument(three()...), width: 73, typed: []string{"y"}, want: phone},
		{name: "every account verified Ultra", doc: routerDocument(verifiedUltra()...), width: 160, want: toggles + "p pin  ? help  q quit", hidden: []string{"pool", "glance", "when", "year", "months", "models"}},
		{name: "after f", doc: routerDocument(three()...), width: 160, typed: []string{"f"}, want: toggles + "p pin  ? help  q quit", hidden: []string{"pool", "glance", "when", "year", "months", "models"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := routedHarness(t, tt.doc)
			h.model.view = dashboard.Graphs
			for _, a := range tt.doc.Accounts {
				h.model.cfg.Accounts = append(h.model.cfg.Accounts, config.Account{ID: a.ID})
			}
			h.update(tea.WindowSizeMsg{Width: tt.width, Height: 40})
			h.start()
			h.typed(tt.typed...)

			rows := strings.Split(h.view(), "\n")
			if got := strings.TrimRight(rows[len(rows)-1], " "); got != tt.want {
				t.Errorf("at %d columns, the key line reads\n%q\nwant\n%q", tt.width, got, tt.want)
			}
			var hidden []string
			for _, k := range h.model.live(h.clock.now).KeyLine.Groups[1] {
				if k.Hidden {
					hidden = append(hidden, k.Does)
				}
			}
			if tt.width >= 100 && !slices.Equal(hidden, tt.hidden) {
				t.Errorf("the toggles hidden are %q, want %q", hidden, tt.hidden)
			}
		})
	}
}

func TestAClickOnGraphsHeadingOrAToggleActsAsItsKey(t *testing.T) {
	tests := []struct {
		name string
		at   func(h *harness) (x, y int)
		want []string
	}{
		{name: "WEEK's heading", at: func(h *harness) (int, int) { return h.drawnAt("WEEK ") }, want: []string{}},
		{name: "WEEK's key", at: func(h *harness) (int, int) {
			_, y := h.drawnAt("WEEK ")
			return h.model.size.Width - 1, y
		}, want: []string{}},
		{name: "the key line's o pool", at: func(h *harness) (int, int) {
			x, y := h.drawnAt("o pool")
			return x + ansi.StringWidth("o pool") - 1, y
		}, want: []string{"week", "pool"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, prefs := graphsHarness(t, 160, 37)
			x, y := tt.at(h)
			if h.click(x, y) || !slices.Equal(h.model.graphs.Names(), tt.want) || !slices.Equal(prefs.kept.GraphsTab.Sections, tt.want) {
				t.Errorf("a click at %d,%d left Graphs showing %q, kept %q; want %q", x, y, h.model.graphs.Names(), prefs.kept.GraphsTab.Sections, tt.want)
			}
		})
	}
}

func TestGraphsHelpListsItsTogglesThenTheSharedKeys(t *testing.T) {
	h, _ := graphsHarness(t, 160, 37)
	h.typed("o")
	want := []dashboard.Key{
		{Key: "tab", Does: "views"},
		{Key: "w", Does: "week"}, {Key: "o", Does: "pool"},
		{Key: "g", Does: "glance", Hidden: true}, {Key: "h", Does: "when", Hidden: true},
		{Key: "y", Does: "year", Hidden: true}, {Key: "m", Does: "months", Hidden: true}, {Key: "d", Does: "models", Hidden: true},
		{Key: "j k", Does: "scroll"}, {Key: "PgUp PgDn", Does: "page"}, {Key: "wheel", Does: "scroll"},
		{Key: "p", Does: "pin"}, {Key: "R", Does: "refresh"}, {Key: "?", Does: "help"}, {Key: "q", Does: "quit"},
	}
	if got := helpOver(h.model); !slices.Equal(got, want) {
		t.Errorf("help lists\n%+v\nwant\n%+v", got, want)
	}
}

func TestGraphsScrollsARowAtATimeByTheKeysAndTheWheel(t *testing.T) {
	h := routedHarness(t, routerDocument(three()...))
	h.model.view, h.model.cfg.Accounts = dashboard.Graphs, config.Accounts{{ID: "work"}, {ID: "personal"}}
	h.model.graphs = dashboard.GraphsSectionsNamed([]string{"week", "pool", "glance"})
	h.update(tea.WindowSizeMsg{Width: 73, Height: 41})
	h.start()
	s := h.model.scrolling()
	if s.Most != 12 {
		t.Fatalf("Graphs scrolls %+v at 73x41, want 12 rows", s)
	}
	steps := []struct {
		name   string
		scroll func()
		want   int
	}{
		{name: "j, a row down", scroll: func() { h.keyed("j") }, want: 1},
		{name: "k, a row up", scroll: func() { h.keyed("k") }, want: 0},
		{name: "k at the top, nowhere", scroll: func() { h.keyed("k") }, want: 0},
		{name: "PgDn, a page, no further than the last row", scroll: func() { h.keys(tea.KeyPressMsg{Code: tea.KeyPgDown}) }, want: 12},
		{name: "j at the last row, nowhere", scroll: func() { h.keyed("j") }, want: 12},
		{name: "PgUp, a page", scroll: func() { h.keys(tea.KeyPressMsg{Code: tea.KeyPgUp}) }, want: 0},
		{name: "a turn of the wheel down, three rows", scroll: func() { h.wheel(tea.MouseWheelDown, 10, 20) }, want: 3},
		{name: "a turn of the wheel over the legend, nowhere", scroll: func() { h.wheel(tea.MouseWheelDown, 10, 38) }, want: 3},
		{name: "a turn up", scroll: func() { h.wheel(tea.MouseWheelUp, 10, 20) }, want: 0},
	}
	for _, step := range steps {
		step.scroll()
		if h.model.scroll != step.want {
			t.Errorf("%s: Graphs scrolled %d rows, want %d", step.name, h.model.scroll, step.want)
		}
	}
	h.keyed("j")
	if lines := strings.Split(h.view(), "\n"); strings.TrimSpace(lines[39]) != "▲ 1 more above · ▼ 12 more below" {
		t.Errorf("scrolled a row, the row over the key line reads %q, want ▲ 1 more above · ▼ 12 more below", lines[39])
	}
}

func TestASessionsPageOverGraphsLeavesWToGraphs(t *testing.T) {
	h := sessionPaged(t, "")
	h.model.view = dashboard.Graphs
	h.typed("w")
	if h.model.graphs != (dashboard.GraphsSections{}) {
		t.Errorf("w on a session's page over Graphs left Graphs showing %q; want it as it was", h.model.graphs.Names())
	}
}

func whenHarness(t *testing.T, sections ...string) (*harness, *daysLedger) {
	t.Helper()
	h, l := pastHarness(t, dashboard.Graphs)
	h.model.graphs = dashboard.GraphsSectionsNamed(append([]string{}, sections...))
	l.days["2026-09-21"] = hourly("2026-09-21", 9, 8)
	return h, l
}

func hourly(date string, hour, n int) ledger.Summary {
	d := requested(date, n)
	var hours [24]int
	hours[hour] = n
	d.Accounts[0].Models[0].Hours = &hours
	return d
}

func TestGraphsReadsTheLedgersDaysWhileWhenYouWorkShows(t *testing.T) {
	h, l := whenHarness(t, "week")
	h.start()
	h.tickUntilAsked()
	if len(l.reads) != 0 || h.model.frame(h.clock.now).Graphs.Hours != nil {
		t.Fatalf("WHEN YOU WORK hidden, the ledger was read from %v, want it unread, and no page", l.reads)
	}

	h.typed("h")
	hours := h.model.frame(h.clock.now).Graphs.Hours
	if !slices.EqualFunc(l.reads, []time.Time{yearFrom}, time.Time.Equal) || hours == nil {
		t.Fatalf("h shown, the ledger was read from %v, its page %v; want the last 12 months read, from %s, and a page", l.reads, hours, yearFrom)
	}
	if mon := hours.Days[0]; hours.Description != "the 4 weeks to Sun 27 Sep" || mon.Name != "Mon" || mon.Hours[9].Requests != 2 || mon.Hours[9].Level == 0 {
		t.Errorf("the page says %q, Monday %+v; want the 4 weeks to Sun 27 Sep, Monday's 09:00 at 2 requests, shaded", hours.Description, mon)
	}
	if !strings.Contains(h.view(), "WHEN YOU WORK   the 4 weeks to Sun 27 Sep") {
		t.Errorf("the screen is\n%s\nwant WHEN YOU WORK's heading saying its weeks", h.view())
	}
	h.tickUntilAsked()
	if want := []time.Time{yearFrom, todayStart}; !slices.EqualFunc(l.reads, want, time.Time.Equal) {
		t.Errorf("at a look, the ledger was read from %v, want %v: today alone", l.reads, want)
	}

	h.typed("h")
	h.tickUntilAsked()
	if len(l.reads) != 2 || h.model.frame(h.clock.now).Graphs.Hours != nil {
		t.Errorf("h hidden again, at a look the ledger was read from %v, want no more reads, and no page", l.reads)
	}
}

func TestWhenYouWorksPageIsOfTheLast12MonthsNeverACalendarYear(t *testing.T) {
	h, l := whenHarness(t, "when")
	h.start()
	back := h.model.past.last
	back.past = views.NewPast(views.HistoryInput{From: yearFrom, Now: h.clock.now, WeekStarts: time.Monday}, l.Days(yearFrom)[:1])
	h.model.past.back = back
	h.redraw()
	got, want := h.model.frame(h.clock.now).Graphs.Hours, h.model.past.last.past.Hours()
	if got == nil || !reflect.DeepEqual(*got, want) || reflect.DeepEqual(want, back.past.Hours()) {
		t.Errorf("WHEN YOU WORK's page is %+v, want the last 12 months' %+v, unlike the year back's", got, want)
	}
}

func TestWhenYouWorksWeeksMoveOnAtMidnightBeforeTheLook(t *testing.T) {
	h, l := whenHarness(t, "when")
	l.days["2026-09-28"] = hourly("2026-09-28", 10, 4)
	h.start()
	hours := func() *views.HoursPage { return h.model.frame(h.clock.now).Graphs.Hours }
	if got := hours(); got == nil || got.Description != "the 4 weeks to Sun 27 Sep" {
		t.Fatalf("on 28 September, the page is %+v, want the 4 weeks to Sun 27 Sep", got)
	}
	reads := len(l.reads)

	midnight := dayfile.DayStart(start.Local(), 1)
	h.clock.now = midnight.Add(time.Minute)
	h.redraw()
	// The four Mondays run from 7 September. The 28th's 10:00 holds 4 requests,
	// read before midnight, and the 21st's 09:00 holds 8.
	if got := hours(); len(l.reads) != reads || got == nil || got.Description != "the 4 weeks to Mon 28 Sep" || got.Days[0].Hours[10].Requests != 1 || got.Days[0].Hours[9].Requests != 2 {
		t.Fatalf("a message after midnight, the ledger read %d more times, the page %+v; want none, the 4 weeks to Mon 28 Sep, Monday's 10:00 at 1 and 09:00 at 2",
			len(l.reads)-reads, got)
	}

	l.days["2026-09-28"] = hourly("2026-09-28", 10, 8)
	h.lookAt(midnight.Add(2 * time.Minute))
	if got := hours(); len(l.reads) == reads || got == nil || got.Description != "the 4 weeks to Mon 28 Sep" || got.Days[0].Hours[10].Requests != 2 {
		t.Errorf("the look's read landed, the ledger read %d more times, the page %+v; want a read, the 4 weeks to Mon 28 Sep, Monday's 10:00 at 2", len(l.reads)-reads, got)
	}
}

func TestGraphsSaysItsLoadingWhileWhenYouWorksReadTakesAWhile(t *testing.T) {
	h, _ := whenHarness(t, "pool", "when")
	unread := holdingBack[pastReadMsg](h, h.init()...)
	loading, ok := h.pending(loadingMsg{})
	if len(unread) == 0 || !ok {
		t.Fatalf("the ledger's read held back %d, its loading armed %t; want the read held, its loading armed", len(unread), ok)
	}
	h.fire(loading)
	if !strings.Contains(h.view(), "POOL   "+loadingSaid) {
		t.Errorf("%s on, the days unread, the screen is\n%s\nwant POOL's heading saying loading…", LoadingAfter, h.view())
	}
	h.deliver(unread...)
	if shown := h.view(); strings.Contains(shown, loadingSaid) || !strings.Contains(shown, "WHEN YOU WORK   the 4 weeks to Sun 27 Sep") {
		t.Errorf("the days read, the screen is\n%s\nwant nothing of loading, and WHEN YOU WORK's weeks", shown)
	}

	h, _ = whenHarness(t)
	if unread := holdingBack[pastReadMsg](h, h.init()...); len(unread) != 0 {
		t.Errorf("WHEN YOU WORK hidden, %d reads of the ledger's days were asked for, want none", len(unread))
	}
	if _, ok := h.pending(loadingMsg{}); ok {
		t.Error("WHEN YOU WORK hidden, loading was armed, want nothing waiting")
	}
}

func TestGraphsReadsNoDaysOffItsTab(t *testing.T) {
	tests := []struct {
		name string
		away func(h *harness)
	}{
		{name: "on the Overview", away: func(h *harness) { h.model.view = dashboard.Overview }},
		{name: "under a session's page over Graphs", away: func(h *harness) {
			h.source.sessions = []status.Session{sessionOn(idD28C, opus, "work", 0)}
			h.tickUntilAsked()
			h.openPage(idD28C)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, l := whenHarness(t)
			h.start()
			tt.away(h)
			h.model.graphs = dashboard.GraphsSectionsNamed([]string{"when"})
			h.tickUntilAsked()
			if _, loading := h.pending(loadingMsg{}); len(l.reads) != 0 || loading || h.model.past.reading || h.model.frame(h.clock.now).Graphs.Hours != nil {
				t.Errorf("WHEN YOU WORK kept shown, the ledger was read from %v, loading armed %t, a page %v; want no read, nothing loading, no page",
					l.reads, loading, h.model.frame(h.clock.now).Graphs.Hours)
			}
		})
	}
}
