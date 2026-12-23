package watch

import (
	"fmt"
	"reflect"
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
	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

// api ran on one day only, and the ledger keeps none before it.
const (
	refilterBack = 4
	refilterLine = "0b000004"
)

// web has 60 lines today, which fill the view, and 20 on each of the six days
// before, by turns on work and side. api has one line refilterBack days back. A
// pin of work's is filed on each day before today.
func refilterLog(t *testing.T, state string, beside []ledger.Held, filed ...events.Line) (*harness, *daysCounted) {
	t.Helper()
	return refilterLogKeeping(t, state, refilterBack*day, beside, filed...)
}

func refilterLogKeeping(t *testing.T, state string, keep time.Duration, beside []ledger.Held, filed ...events.Line) (*harness, *daysCounted) {
	t.Helper()
	writeRefilterWorld(t, state, beside, filed...)
	h := newHarness(t, probedWithoutTheRouter())
	return h, refilterLogOn(h, state, keep)
}

func refilterLogOn(h *harness, state string, keep time.Duration) *daysCounted {
	h.t.Helper()
	l := onTheLog(h, state)
	h.model.cfg.Events = events.NewReader(state, h.clock.Now, logs.For("watch"))
	h.model.cfg.LedgerKeep = keep
	h.start()
	return l
}

func writeRefilterWorld(t *testing.T, state string, beside []ledger.Held, filed ...events.Line) {
	t.Helper()
	var lines []ledger.Held
	for i := range 60 {
		lines = append(lines, ranIn(fmt.Sprintf("0c%06d", i), webSession, "~/Code/web", -time.Duration(70-i)*time.Minute))
	}
	for d := 1; d <= 6; d++ {
		for i := range 20 {
			l := ranIn(fmt.Sprintf("0d%02d%04d", d, i), webSession, "~/Code/web", -time.Duration(d)*day+time.Duration(i)*time.Minute)
			if i%2 == 1 {
				l.Account = "side"
			}
			lines = append(lines, l)
		}
		filed = append(filed, events.Line{ID: d, At: past(-time.Duration(d)*day + 30*time.Minute), Kind: status.EventPin, Accounts: []string{"work"}, Run: past(-40 * day)})
	}
	lines = append(lines, ranIn(refilterLine, apiSession, "~/Code/api", -refilterBack*day+time.Hour))
	writeLines(t, state, slices.Concat(lines, beside)...)
	writeEvents(t, state, filed...)
}

func refilterTwins(t *testing.T, state string, keep time.Duration, beside []ledger.Held, filed ...events.Line) (h, whole *harness, l *daysCounted) {
	t.Helper()
	h, l = refilterLogKeeping(t, state, keep, beside, filed...)
	return h, readWholeOn(newHarness(t, probedWithoutTheRouter()), state, keep), l
}

// The twin reads each past day whole. The same history is taken through both, so
// what a Log reading through its filters shows is held to what one read whole
// shows.
func readWholeOn(h *harness, state string, keep time.Duration) *harness {
	h.t.Helper()
	h.model.cfg.readsWhole = true
	refilterLogOn(h, state, keep)
	return h
}

func pickedAPI(t testing.TB, h *harness) {
	t.Helper()
	h.typed("/", "a", "p", "i")
	h.keys(enter)
	p, whole := h.model.log.page, h.model.log.read.Serves(views.LogFilter{})
	if row, _, chosen := p.Chosen(); !chosen || !p.Paused() || row.Request != refilterLine || whole != h.model.cfg.readsWhole {
		t.Fatalf("the find's pick of api is paused %t at %t a line, %s, its read serving every line %t; want it paused at api's, %s, its days back held through the find's filter, "+
			"or whole, read whole", p.Paused(), chosen, row.Request, whole, refilterLine)
	}
}

func applyingLog(h *harness, tick func(*views.LogFilter)) []tea.Msg {
	h.t.Helper()
	h.keyed("f")
	tick(&h.model.log.panel.Filter)
	return h.holdingReads(h.update(enter)...)
}

func landedOne(h *harness, held []tea.Msg) []tea.Msg {
	h.t.Helper()
	return append(held[1:], h.holdingReads(h.update(held[0])...)...)
}

// before is called with how many reads have landed, before each one lands. More
// than deliveringMost is a cycle.
func landedAll(h *harness, reads []tea.Msg, before func(n int)) {
	h.t.Helper()
	for n := 0; len(reads) > 0; n++ {
		if n >= deliveringMost {
			h.t.Fatalf("the Log's reads landed %d times without settling, a cycle", n)
		}
		before(n)
		reads = landedOne(h, reads)
	}
}

func daysBack(back ...int) []string {
	dates := make([]string, len(back))
	for i, d := range back {
		dates[i] = dayfile.DateOf(past(-time.Duration(d) * day))
	}
	return dates
}

func TestAFilterLetGoWhilePausedReadsEachDayAgainThenShowsEveryLineAtItsLine(t *testing.T) {
	h, whole, l := refilterTwins(t, t.TempDir(), 6*day, nil)
	pickedAPI(t, whole)
	whole.deliver(applyingLog(whole, func(f *views.LogFilter) { f.Sessions = nil })...)
	whole.keyed("f")
	pickedAPI(t, h)
	before := len(l.days)

	reads := applyingLog(h, func(f *views.LogFilter) { f.Sessions = nil })
	h.keyed("f")
	counted := h.model.log.panel.Lines
	landedAll(h, reads, func(n int) {
		if got := shownRequests(h); !slices.Equal(got, []string{refilterLine}) {
			t.Errorf("with %d days read again, the Requests show %v, want api's line alone till every day serves every line", n, got)
		}
		servedAsOneRead(t, h.model, l.Ledger, h.clock.now)
	})
	if got, want := l.days[before:], daysBack(1, 2, 3, 4); !slices.Equal(got, want) || h.model.log.from.Date != want[3] {
		t.Errorf("the filter let go, the Log read again the days %v, spanning from %s; want %v, a day a read, the newest first, from api's day", got,
			h.model.log.from.Date, want)
	}
	if got := h.model.log.panel.Lines; !reflect.DeepEqual(got, counted) {
		t.Errorf("as the days were read again, the panel counted today's lines %+v, want %+v, as it does once every day serves its filter", counted, got)
	}
	p := h.model.log.page
	if row, _, chosen := p.Chosen(); !p.Paused() || !chosen || row.Request != refilterLine || len(shownRequests(h)) == 1 {
		t.Errorf("every day read again, the Log is paused %t at %t a line, %s, showing %d lines; want it paused at api's, %s, showing every line",
			p.Paused(), chosen, row.Request, len(shownRequests(h)), refilterLine)
	}
	sameLogAsReadWhole(t, h.model, whole.model, l.Ledger, h.clock.now)
}

func TestADayReadAgainWhilePausedCountsNoneOfItsLinesAsComeSince(t *testing.T) {
	tests := []struct {
		name    string
		changed func(h *harness)
	}{
		{name: "the find's filter let go", changed: func(h *harness) {
			landedAll(h, applyingLog(h, func(f *views.LogFilter) { f.Sessions = nil }), func(int) {})
		}},
		{name: "the find's filter widened by web's", changed: func(h *harness) {
			landedAll(h, applyingLog(h, func(f *views.LogFilter) { f.Sessions = []string{apiSession, webSession} }), func(int) {})
		}},
		{name: "the Events shown and the Requests again", changed: func(h *harness) {
			h.deliver(h.press("]")...)
			h.deliver(h.press("[")...)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			state := t.TempDir()
			h, whole, l := refilterTwins(t, state, 6*day, nil)
			before := len(l.days)
			for _, h := range []*harness{whole, h} {
				pickedAPI(t, h)
				tt.changed(h)
			}
			if len(l.days) == before {
				t.Fatal("no day was read again, want each held through the find's filter read again")
			}
			comeSince(t, h, whole, 0)

			writeLines(t, state, ranIn("0b000005", apiSession, "~/Code/api", -30*time.Second))
			whole.read(probedWithoutTheRouter())
			h.read(probedWithoutTheRouter())
			comeSince(t, h, whole, 1)
			sameLogAsReadWhole(t, h.model, whole.model, l.Ledger, h.clock.now)
		})
	}
}

func comeSince(t *testing.T, h, whole *harness, want int) {
	t.Helper()
	said := fmt.Sprintf("▼ %d new", want)
	for _, h := range []*harness{h, whole} {
		p := h.model.log.page
		row, _, chosen := p.Chosen()
		if n, paused := p.RequestsNew(); !paused || n != want || !chosen || row.Request != refilterLine || want > 0 && !strings.Contains(h.view(), said) {
			t.Errorf("read whole %t, the Requests are paused %t at %s, %t, %d rows come since; want paused at api's line, %s, %d come since, %q said",
				h.model.cfg.readsWhole, paused, row.Request, chosen, n, refilterLine, want, said)
		}
	}
	if got, want := h.view(), whole.view(); got != want {
		t.Errorf("the Log draws\n%s\nwant\n%s\nas the same history read whole draws it", got, want)
	}
}

func TestTheRequestsAreBuiltThroughNoFilterTheirDaysDontServe(t *testing.T) {
	h, l := refilterLog(t, t.TempDir(), nil)
	api := views.LogFilter{Sessions: []string{apiSession}}
	back := views.ReadDay(l, daysBack(refilterBack)[0], api, views.PoolRead{})
	read, _ := views.ReadLog(ledger.Pricing).TakenBack(l, back, h.model.held, views.Stream{}, h.clock.now)
	tab := logTab{page: dashboard.LogPage{Filter: views.LogOpening()}, read: read}
	if f, ok := tab.requestsFilter(); ok {
		t.Errorf("never tabled, the Requests are built through %+v, which the day held through api's filter doesn't serve; want them built through none", f)
	}

	tab.lines = views.LogLinesOf(views.LogLines{}, views.LogSources{Read: read, Filter: api, Now: h.clock.now})
	tab.built.lines = &linesBasis{filter: api}
	if f, ok := tab.requestsFilter(); !ok || !f.Equal(api) {
		t.Errorf("tabled through api's filter, the Requests are built through %+v, %t; want api's, which every day serves", f, ok)
	}
}

// A request the stream tells of can hold the days back. A Log read whole keeps
// them all then, so this one reads each again rather than let it go.
func TestAFilterWidenedWhileFollowingLetsGoOfTheDaysThatDontServeIt(t *testing.T) {
	escEsc := func(h *harness) []tea.Msg {
		return append(h.holdingReads(h.update(escape)...), h.holdingReads(h.update(escape)...)...)
	}
	ended := func(sent router.StreamEvent) []router.StreamEvent {
		return []router.StreamEvent{sent, alter(sent, func(e *router.StreamEvent) { e.Kind, e.At, e.Status = router.StreamDone, past(0), 200 })}
	}
	sentBy := func(request string, at time.Time) router.StreamEvent {
		return alter(told(router.StreamSent, request, "work", 0), func(e *router.StreamEvent) { e.At, e.Session = at.UTC(), webSession })
	}
	midnight := onTheDay(0, 0, 0)
	filed := ranIn("0e000098", webSession, "~/Code/web", midnight.Add(-10*time.Second).Sub(start))
	filed = took(filed, start.Sub(filed.At))
	tests := []struct {
		name    string
		widened func(h *harness) []tea.Msg
		// before and after are what the stream tells before the find's pick and
		// after it.
		beside        []ledger.Held
		before, after []router.StreamEvent
		// In turn, by how many days back. from is how far back the Log spans once
		// they're read.
		read []int
		from int
	}{
		{name: "esc after the find's pick, following again, then clearing the filter", widened: escEsc},
		{
			name: "the panel letting api go, following",
			widened: func(h *harness) []tea.Msg {
				h.keys(escape)
				return applyingLog(h, func(f *views.LogFilter) { f.Sessions = nil })
			},
		},
		{
			name: "esc twice, the stream telling of a line yet to come the day before", widened: escEsc,
			after: ended(sentBy("0e000099", past(-day+25*time.Minute))), read: []int{1, 2, 3, 4}, from: refilterBack,
		},
		{
			name: "esc twice, the stream telling of a line sent just after midnight, filed on the day before", widened: escEsc,
			beside: []ledger.Held{filed}, before: ended(sentBy(filed.Request, midnight.Add(30*time.Second))), read: []int{2, 3, 4}, from: refilterBack,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			state := t.TempDir()
			writeRefilterWorld(t, state, tt.beside)
			opened := func() *harness {
				if len(tt.before)+len(tt.after) > 0 {
					return routedHarness(t, routerDocument(three()...))
				}
				return newHarness(t, probedWithoutTheRouter())
			}
			h, whole := opened(), readWholeOn(opened(), state, refilterBack*day)
			l := refilterLogOn(h, state, refilterBack*day)
			for _, h := range []*harness{whole, h} {
				if len(tt.before) > 0 {
					h.hear(tt.before...)
				}
				pickedAPI(t, h)
				if len(tt.after) > 0 {
					h.hear(tt.after...)
				}
			}
			whole.deliver(tt.widened(whole)...)
			before := len(l.days)

			reads := tt.widened(h)
			if was := daysBack(refilterBack)[0]; len(tt.read) > 0 && h.model.log.from.Date != was {
				t.Errorf("widened, a read under way, the Log spans from %s, want it holding every day, from %s, till each is read again", h.model.log.from.Date, was)
			}
			h.deliver(reads...)
			m := h.model
			opening := m.log.page.Filter.Equal(views.LogOpening())
			if got, want, from := l.days[before:], daysBack(tt.read...), daysBack(tt.from)[0]; !slices.Equal(got, want) || m.log.from.Date != from || m.log.page.Paused() || !opening {
				t.Errorf("widened, the Log read again the days %v, spanning from %s, paused %t, its Requests through every line %t; "+
					"want %v read again, from %s, following, through every line", got, m.log.from.Date, m.log.page.Paused(), opening, want, from)
			}
			sameLogAsReadWhole(t, m, whole.model, l.Ledger, h.clock.now)
		})
	}
}

// Today alone fills none of these views but every line's. A filter with a reach
// lets the days go and reads back; the failed have none, so their days are each
// read again.
func TestALogLettingGoOfItsDaysFillsItsViewAsOneReadWhole(t *testing.T) {
	web := func(f *views.LogFilter) { f.Sessions = []string{webSession} }
	failedAlone := func(f *views.LogFilter) { f.Sessions, f.Failed = nil, true }
	failed := func(at time.Duration, request string) ledger.Held {
		l := ranIn(request, webSession, "~/Code/web", at)
		l.Status = 500
		return l
	}
	tests := []struct {
		name    string
		changed func(h *harness)
	}{
		{
			name: "api's pick widened by docs', following",
			changed: func(h *harness) {
				pickedAPI(h.t, h)
				h.keys(escape)
				appliedLog(h, func(f *views.LogFilter) { f.Sessions = []string{apiSession, docsSession} })
			},
		},
		{
			name: "api's pick crossed by side's, following",
			changed: func(h *harness) {
				pickedAPI(h.t, h)
				h.keys(escape)
				appliedLog(h, func(f *views.LogFilter) { f.Sessions, f.Accounts = nil, []string{"side"} })
			},
		},
		{
			name: "api's pick let go while paused, following again as the days are read again",
			changed: func(h *harness) {
				pickedAPI(h.t, h)
				reads := applyingLog(h, func(f *views.LogFilter) { f.Sessions = nil })
				h.keys(escape)
				h.deliver(reads...)
			},
		},
		{
			name: "web's crossed by side's while paused at their top, following again as the day is read again",
			changed: func(h *harness) {
				appliedLog(h, web)
				h.keys(tea.KeyPressMsg{Code: tea.KeyPgUp})
				reads := applyingLog(h, func(f *views.LogFilter) { f.Sessions, f.Accounts = nil, []string{"side"} })
				h.keys(escape)
				h.deliver(reads...)
			},
		},
		{
			name: "web's paged back six days, the failed alone while paused, following again as the days are read again",
			changed: func(h *harness) {
				appliedLog(h, web)
				for range 8 {
					h.keys(tea.KeyPressMsg{Code: tea.KeyPgUp})
				}
				if from := daysBack(6)[0]; h.model.log.from.Date != from {
					h.t.Fatalf("paged back, the Log spans from %s, want from %s, every day it keeps", h.model.log.from.Date, from)
				}
				reads := applyingLog(h, failedAlone)
				h.keys(escape)
				h.deliver(reads...)
			},
		},
		{
			name: "api's pick let go for the failed alone, following",
			changed: func(h *harness) {
				pickedAPI(h.t, h)
				h.keys(escape)
				appliedLog(h, failedAlone)
			},
		},
		{
			name: "api's failed widened to the failed alone, following",
			changed: func(h *harness) {
				pickedAPI(h.t, h)
				h.keys(escape)
				appliedLog(h, func(f *views.LogFilter) { f.Failed = true })
				appliedLog(h, func(f *views.LogFilter) { f.Sessions = nil })
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			beside := []ledger.Held{ranIn("0f000002", docsSession, "~/Code/docs", -2*day+3*time.Hour), failed(-3*day+5*time.Hour, "0e000500"),
				failed(-6*day+5*time.Hour, "0e000600")}
			h, whole, l := refilterTwins(t, t.TempDir(), 6*day, beside)
			tt.changed(whole)

			tt.changed(h)
			m := h.model
			if got, want := shownRequests(h), shownRequests(whole); !slices.Equal(got, want) || m.log.page.Paused() {
				t.Errorf("the Log shows %v, paused %t; want %v, as the same history read whole shows, following", got, m.log.page.Paused(), want)
			}
			sameLogAsReadWhole(t, m, whole.model, l.Ledger, h.clock.now)
		})
	}
}

// Read whole, the Log keeps these days for the hidden Requests. Its Events fill
// their view alike, so the two are held to each other only once the Requests show
// again.
func TestTheEventsShownLetGoOfTheDaysHeldThroughTheRequestsFilterWhereItHasReach(t *testing.T) {
	var pins []events.Line
	for i := range 60 {
		pins = append(pins, events.Line{ID: 100 + i, At: past(-time.Duration(70-i) * time.Minute), Kind: status.EventPin, Accounts: []string{"work"}, Run: past(-40 * day)})
	}
	failed := func(at time.Duration, request string) ledger.Held {
		l := ranIn(request, webSession, "~/Code/web", at)
		l.Status = 500
		return l
	}
	tests := []struct {
		name     string
		filtered func(h *harness)
		// In turn, by how many days back. from is how far back the Log spans once
		// they're read.
		read []int
		from int
	}{
		{
			name:     "api's, which has reach",
			filtered: func(h *harness) { appliedLog(h, func(f *views.LogFilter) { f.Sessions = []string{apiSession} }) },
		},
		{
			name: "the failed alone, which have none, paged back",
			filtered: func(h *harness) {
				appliedLog(h, func(f *views.LogFilter) { f.Failed = true })
				oldest := daysBack(6)[0]
				for range 8 {
					if h.model.log.from.Date == oldest {
						break
					}
					h.keys(tea.KeyPressMsg{Code: tea.KeyPgUp})
				}
				h.keys(tea.KeyPressMsg{Code: tea.KeyEnd})
			},
			read: []int{1, 2, 3, 4, 5, 6},
			from: 6,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			beside := []ledger.Held{failed(-3*day+5*time.Hour, "0e000500"), failed(-6*day+5*time.Hour, "0e000600"), failed(-9*time.Minute, "0e000001"),
				failed(-8*time.Minute, "0e000002"), failed(-7*time.Minute, "0e000003")}
			h, whole, l := refilterTwins(t, t.TempDir(), 6*day, beside, pins...)
			tt.filtered(whole)
			whole.deliver(whole.press("]")...)
			tt.filtered(h)
			if unserved := h.model.log.read.Unserved(views.LogFilter{}); len(unserved) == 0 || h.model.log.page.Paused() {
				t.Fatalf("filtered, the Log holds through the filter the days %v, paused %t; want it following, the days back held through the filter",
					datesOf(unserved), h.model.log.page.Paused())
			}
			before := len(l.days)

			h.deliver(h.press("]")...)
			m := h.model
			if got, want, from := l.days[before:], daysBack(tt.read...), daysBack(tt.from)[0]; !slices.Equal(got, want) || m.log.from.Date != from ||
				!m.log.read.Serves(views.LogFilter{}) {
				t.Errorf("the Events shown, the Log read again the days %v, spanning from %s, serving every line %t; want %v read again, from %s, every day held whole",
					got, m.log.from.Date, m.log.read.Serves(views.LogFilter{}), want, from)
			}
			sameLogAsReadWhole(t, m, whole.model, l.Ledger, h.clock.now)

			whole.deliver(whole.press("[")...)
			h.deliver(h.press("[")...)
			if got, want := shownRequests(h), shownRequests(whole); !slices.Equal(got, want) {
				t.Errorf("the Requests shown again, they show %v; want %v, as the same history read whole shows", got, want)
			}
			sameLogAsReadWhole(t, h.model, whole.model, l.Ledger, h.clock.now)
		})
	}
}

func TestAFilterNarrowedOrOfOtherKindsIsShownAtOnceReadingNoDay(t *testing.T) {
	tests := []struct {
		name string
		tick func(*views.LogFilter)
	}{
		{name: "an account of api's", tick: func(f *views.LogFilter) { f.Accounts = []string{"work"} }},
		{name: "api's failed alone", tick: func(f *views.LogFilter) { f.Failed = true }},
		{name: "every kind", tick: func(f *views.LogFilter) { f.Kinds = views.RowKinds() }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, whole, l := refilterTwins(t, t.TempDir(), refilterBack*day, nil)
			pickedAPI(t, whole)
			whole.deliver(applyingLog(whole, tt.tick)...)
			pickedAPI(t, h)
			before := len(l.days)

			reads := applyingLog(h, tt.tick)
			m := h.model
			if tabled := m.log.lines.Filter(); len(reads) > 0 || len(l.days) > before || !tabled.Equal(m.log.page.Filter) {
				t.Errorf("narrowed, the Log asked %d reads, reading the days %v, its Requests tabled through %+v; want none, through %+v at once",
					len(reads), l.days[before:], tabled, m.log.page.Filter)
			}
			sameLogAsReadWhole(t, m, whole.model, l.Ledger, h.clock.now)
		})
	}
}

func TestFiltersAppliedWhileADayIsReadAgainAreJudgedAsItLands(t *testing.T) {
	api := func(f *views.LogFilter) { f.Sessions = []string{apiSession} }
	web := func(f *views.LogFilter) { f.Sessions = []string{webSession} }
	tests := []struct {
		name   string
		during []func(*views.LogFilter)
		read   []int
	}{
		{name: "web's, then api's again", during: []func(*views.LogFilter){web, api}, read: []int{1}},
		{name: "api's again, then web's", during: []func(*views.LogFilter){api, web}, read: []int{1, 2, 3, 4}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, whole, l := refilterTwins(t, t.TempDir(), refilterBack*day, nil)
			pickedAPI(t, whole)
			held := applyingLog(whole, func(f *views.LogFilter) { f.Sessions = nil })
			for _, tick := range tt.during {
				held = append(held, applyingLog(whole, tick)...)
			}
			whole.deliver(held...)
			pickedAPI(t, h)
			before := len(l.days)

			reads := applyingLog(h, func(f *views.LogFilter) { f.Sessions = nil })
			for _, tick := range tt.during {
				if more := applyingLog(h, tick); len(more) > 0 {
					t.Errorf("a filter applied while a day is read again asked %d reads more, want none till it lands", len(more))
				}
				servedAsOneRead(t, h.model, l.Ledger, h.clock.now)
			}
			landedAll(h, reads, func(int) { servedAsOneRead(t, h.model, l.Ledger, h.clock.now) })
			if got, want := l.days[before:], daysBack(tt.read...); !slices.Equal(got, want) {
				t.Errorf("the Log read again the days %v, want %v", got, want)
			}
			sameLogAsReadWhole(t, h.model, whole.model, l.Ledger, h.clock.now)
		})
	}
}

// The two filters joined keep every line here, as the session's ticks no account
// and the account's no session.
func TestACrossingFilterReadsEachDayAgainThroughBothJoined(t *testing.T) {
	side := func(f *views.LogFilter) { f.Sessions, f.Accounts = nil, []string{"side"} }
	api := func(f *views.LogFilter) { f.Sessions, f.Accounts = []string{apiSession}, nil }
	h, whole, l := refilterTwins(t, t.TempDir(), refilterBack*day, nil)
	pickedAPI(t, whole)
	whole.deliver(applyingLog(whole, side)...)
	pickedAPI(t, h)
	before := len(l.days)

	landedAll(h, applyingLog(h, side), func(int) { servedAsOneRead(t, h.model, l.Ledger, h.clock.now) })
	if got, want := l.days[before:], daysBack(1, 2, 3, 4); !slices.Equal(got, want) || !h.model.log.read.Serves(views.LogFilter{}) {
		t.Errorf("crossed by side's filter, the Log read again the days %v, serving every line %t; want %v, each held whole, api's and side's joined",
			got, h.model.log.read.Serves(views.LogFilter{}), want)
	}
	sameLogAsReadWhole(t, h.model, whole.model, l.Ledger, h.clock.now)

	appliedLog(whole, api)
	again := len(l.days)
	if reads := appliedLog(h, api); reads > 0 || len(l.days) > again {
		t.Errorf("api's filter applied again, the Log made %d reads, reading the days %v; want none, its days served", reads, l.days[again:])
	}
	sameLogAsReadWhole(t, h.model, whole.model, l.Ledger, h.clock.now)
}

func TestPickingAgainLetsGoOfThePreviousPicksDaysFirst(t *testing.T) {
	docs := ranIn("0f000002", docsSession, "~/Code/docs", -2*day+3*time.Hour)
	tests := []struct {
		name  string
		typed []string
		// at is the line the pick pauses at, "" if it follows.
		reads int
		read  []int
		from  int
		at    string
	}{
		{name: "web, running today", typed: []string{"w", "e", "b"}},
		{name: "docs, ended two days back", typed: []string{"d", "o", "c", "s"}, reads: 1, read: []int{1, 2}, from: 2, at: docs.Request},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, whole, l := refilterTwins(t, t.TempDir(), refilterBack*day, []ledger.Held{docs})
			pickedAPI(t, whole)
			whole.typed(append([]string{"/"}, tt.typed...)...)
			whole.keys(enter)
			pickedAPI(t, h)
			before := len(l.days)
			h.typed(append([]string{"/"}, tt.typed...)...)

			reads := deliveredOf[logReadMsg](h, h.update(enter)...)
			if got, want := l.days[before:], daysBack(tt.read...); reads != tt.reads || !slices.Equal(got, want) || h.model.log.from.Date != daysBack(tt.from)[0] {
				t.Errorf("picked, the Log made %d reads, reading the days %v, spanning from %s; want %d, reading %v, from %s", reads, got, h.model.log.from.Date,
					tt.reads, want, daysBack(tt.from)[0])
			}
			p := h.model.log.page
			if row, _, _ := p.Chosen(); p.Paused() != (tt.at != "") || row.Request != tt.at {
				t.Errorf("picked, the Log is paused %t at %q; want it at %q", p.Paused(), row.Request, tt.at)
			}
			sameLogAsReadWhole(t, h.model, whole.model, l.Ledger, h.clock.now)
		})
	}
}

// Spanning from a later day than the Log read whole is right only as the pick
// lands.
func TestAPickLandingLaterIsTheGuardsOwnOnlyAsItLands(t *testing.T) {
	h, whole, _ := refilterTwins(t, t.TempDir(), refilterBack*day, []ledger.Held{ranIn("0f000002", docsSession, "~/Code/docs", -2*day+3*time.Hour)})
	for _, h := range []*harness{whole, h} {
		pickedAPI(t, h)
		h.typed("/", "d", "o", "c", "s")
		h.keys(enter)
	}
	if m, w := h.model, whole.model; m.log.from.Date == w.log.from.Date || !pickLandedLater(m, w) {
		t.Errorf("docs picked again, the Log spans from %s, read whole from %s, the guard's own %t; want it later, the guard's own",
			m.log.from.Date, w.log.from.Date, pickLandedLater(m, w))
	}

	for _, h := range []*harness{whole, h} {
		h.deliver(applyingLog(h, func(f *views.LogFilter) { f.Sessions = nil })...)
	}
	if m, w := h.model, whole.model; m.log.from.Date == w.log.from.Date || !m.log.page.Paused() || pickLandedLater(m, w) {
		t.Errorf("docs' filter let go, paused %t, the Log spans from %s, read whole from %s, the guard's own %t; want it paused, later, the guard's own no longer",
			m.log.page.Paused(), m.log.from.Date, w.log.from.Date, pickLandedLater(m, w))
	}
}

// The page asked for waits on the tail and is read first, so the days aren't let
// go or read again before the pick could land.
func TestThePickLandsOnlyOnceEveryDayServesIt(t *testing.T) {
	h, _ := refilterLog(t, t.TempDir(), []ledger.Held{ranIn("0f000002", docsSession, "~/Code/docs", -2*day+3*time.Hour)})
	pickedAPI(t, h)
	tail := holdingBack[tailedMsg](h, h.press("R")...)
	h.typed("/", "d", "o", "c", "s")
	h.keys(enter, upKey)
	h.typed("s")
	if len(tail) != 1 || h.model.pending == "" || h.model.log.read.Serves(h.model.log.page.Filter) {
		t.Fatalf("docs picked as the tail is read, a page asked of the line chosen, %d reads of the tail are under way, the page asked %q, the days serving docs' %t; "+
			"want one, the page waiting on it, the days held through api's", len(tail), h.model.pending, h.model.log.read.Serves(h.model.log.page.Filter))
	}

	page := holdingBack[sessionReadMsg](h, h.update(tail[0])...)
	if m := h.model; len(page) != 1 || m.log.reading || m.log.find.landing == nil {
		t.Errorf("the tail's read landed, %d reads of the page are under way, the Log reading %t, docs' pick landed %t; want the page's read alone, "+
			"docs' pick yet to land, the days not serving its filter", len(page), m.log.reading, m.log.find.landing == nil)
	}
}

// The watch never changes the read while one for the Log is under way, so each
// case holds a message back by hand to do it.
func TestADayReadAgainIsDroppedWhereTheLogsReadChangedMeanwhile(t *testing.T) {
	late := ranIn("0e000001", webSession, "~/Code/web", -time.Minute)
	tests := []struct {
		name string
		// Returns the held read, or another to land in its place.
		meanwhile func(t *testing.T, h *harness, state string, held tea.Msg) tea.Msg
		holds     func(m Model) bool
	}{
		{
			name: "a line taken in by a read of the tail",
			meanwhile: func(t *testing.T, h *harness, state string, held tea.Msg) tea.Msg {
				writeLines(t, state, late)
				taking := views.LogTaking{Held: h.model.held, Now: h.clock.now}
				h.model.log.read = h.model.log.read.Taken(views.RecordsOf([]ledger.Held{late}), false, taking)
				return held
			},
			holds: func(m Model) bool { return slices.Contains(shownRequestsOf(m), late.Request) },
		},
		{
			name: "the day let go of",
			meanwhile: func(_ *testing.T, h *harness, _ string, held tea.Msg) tea.Msg {
				h.model.log = h.model.log.spanningFrom(views.Today(past(0)))
				return held
			},
			holds: func(m Model) bool {
				return m.log.from.Date == dayfile.DateOf(past(0)) && len(daysHeld(m.log, m.log.from.Date)) == 0
			},
		},
		{
			name: "a day the read doesn't hold",
			meanwhile: func(_ *testing.T, h *harness, _ string, _ tea.Msg) tea.Msg {
				r := logRefilter{readers: h.model.logReaders(), read: h.model.log.read, held: h.model.held, now: h.clock.now}
				return r.of(daysBack(refilterBack + 1)[0])
			},
			holds: func(m Model) bool { return m.log.from.Date == daysBack(refilterBack)[0] },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			state := t.TempDir()
			h, l := refilterLog(t, state, nil)
			pickedAPI(t, h)
			held := applyingLog(h, func(f *views.LogFilter) { f.Sessions = nil })
			if len(held) != 1 {
				t.Fatalf("the filter let go while paused, the Log asked %d reads, want the newest day read again alone", len(held))
			}

			msg := tt.meanwhile(t, h, state, held[0])
			was := h.model.log.read
			next := h.update(msg)
			if !h.model.log.read.Same(was) {
				t.Error("the day read again was taken in, though the Log's read changed after it was asked")
			}
			h.deliver(next...)
			if m := h.model; !tt.holds(m) || m.log.reading || !m.log.read.Serves(views.LogFilter{}) {
				t.Errorf("read again of its read held, the Log holds what changed it %t, is reading %t, serving every line %t; want it held, every day served, no read under way",
					tt.holds(m), m.log.reading, m.log.read.Serves(views.LogFilter{}))
			}
			servedAsOneRead(t, h.model, l.Ledger, h.clock.now)
		})
	}
}

// The limit's cause, a 429 the day before it, is on a day held through the filter,
// so its card can't tell of it till that day is read again.
func TestTheEventsShowTheDaysHeldWholeAloneTillEachIsReadAgain(t *testing.T) {
	state := t.TempDir()
	answered := ranIn("0e000429", webSession, "~/Code/web", -2*day+2*time.Hour)
	answered.Status = 429
	limit := events.Line{ID: 9, At: past(-day - time.Hour), Kind: status.EventLimit, Account: "work", Run: past(-40 * day)}
	h, l := refilterLog(t, state, []ledger.Held{answered}, limit)
	h.keys(tea.KeyPressMsg{Code: tea.KeyPgUp})
	appliedLog(h, func(f *views.LogFilter) { f.Failed = true })
	if from, unserved := h.model.log.from.Date, h.model.log.read.Unserved(views.LogFilter{}); from != daysBack(4)[0] || !slices.Equal(datesOf(unserved), daysBack(2, 3, 4)) {
		t.Fatalf("paused, through the failed alone, the Log spans from %s, holding through it %v; want from %s, holding the day before whole, %v through it",
			from, datesOf(unserved), daysBack(4)[0], daysBack(2, 3, 4))
	}
	before := len(l.days)

	reads := h.holdingReads(h.press("]")...)
	h.keys(upKey, upKey)
	reads = append(reads, h.holdingReads(h.update(enter)...)...)
	steps := []struct {
		pins  []int
		known string
	}{
		{pins: []int{1}},
		{pins: []int{2, 1}, known: answered.Request},
		{pins: []int{3, 2, 1}, known: answered.Request},
		{pins: []int{4, 3, 2, 1}, known: answered.Request},
	}
	for i, step := range steps {
		m := h.model
		var pins []int
		for _, e := range m.log.page.Events.Rows {
			if e.Kind == status.EventPin {
				pins = append(pins, e.Key.ID)
			}
		}
		on, known := 0, ""
		if card := m.log.card.event; card != nil {
			on = card.Row.Key.ID
			if card.KnownFrom != nil {
				known = card.KnownFrom.Request
			}
		}
		if !slices.Equal(pins, step.pins) || on != limit.ID || known != step.known {
			t.Errorf("with %d days read again, the Events show the pins %v, the card open on the event %d, known from %q; want the pins %v, the card open on the limit, %d, known from %q",
				i, pins, on, known, step.pins, limit.ID, step.known)
		}
		if i < len(steps)-1 {
			if len(reads) == 0 {
				t.Fatalf("with %d days read again, no read is under way, want the next day read again", i)
			}
			reads = landedOne(h, reads)
		}
	}
	if len(reads) > 0 {
		t.Errorf("every day held through the filter read again, %d reads more are under way, want none", len(reads))
	}
	if got, want := l.days[before:], daysBack(2, 3, 4); !slices.Equal(got, want) {
		t.Errorf("the Events shown, the Log read again the days %v, want %v", got, want)
	}
	m := h.model
	src := m.logEventSources(m.log.page.Shows, m.moment(h.clock.now).HeldByRead, h.clock.now)
	src.Read = views.LogRead{}
	if whole := views.LogEvents(src); !reflect.DeepEqual(m.log.page.Events.Lines, whole.Lines) {
		t.Errorf("every day read again, the Events show %d lines, want the %d of every day held whole", len(m.log.page.Events.Lines), len(whole.Lines))
	}
	if m.log.page.Shown != dashboard.LogEvents || !m.log.page.Stands[dashboard.LogRequests].Paused() {
		t.Errorf("the Events shown %t, the Requests paused %t; want the Events shown over the Requests paused", m.log.page.Shown == dashboard.LogEvents,
			m.log.page.Stands[dashboard.LogRequests].Paused())
	}
}

func TestADayReadAgainIsReadWholeWhereTheStreamTellsOfALineFiledOnIt(t *testing.T) {
	state := t.TempDir()
	ran := took(ranIn("0e000001", webSession, "~/Code/web", -day+25*time.Minute), day-25*time.Minute)
	writeRefilterWorld(t, state, []ledger.Held{ran})
	h, whole := routedHarness(t, routerDocument(three()...)), readWholeOn(routedHarness(t, routerDocument(three()...)), state, refilterBack*day)
	l := refilterLogOn(h, state, refilterBack*day)
	sent := alter(told(router.StreamSent, ran.Request, "work", 0), func(e *router.StreamEvent) { e.At, e.Session = ran.At.Add(time.Second).UTC(), webSession })
	widened := func(f *views.LogFilter) { f.Sessions = []string{apiSession, webSession} }
	for _, h := range []*harness{whole, h} {
		pickedAPI(t, h)
		h.hear(sent, alter(sent, func(e *router.StreamEvent) { e.Kind, e.At, e.Status = router.StreamDone, past(0), 200 }))
	}
	whole.deliver(applyingLog(whole, widened)...)
	yesterday := daysBack(1)[0]
	if unserved := datesOf(h.model.log.read.Unserved(views.LogFilter{})); !slices.Contains(unserved, yesterday) {
		t.Fatalf("the stream told of web's request, the Log holds through api's filter the days %v; want the day before, %s, among them", unserved, yesterday)
	}

	h.deliver(applyingLog(h, widened)...)
	if unserved := datesOf(h.model.log.read.Unserved(views.LogFilter{})); slices.Contains(unserved, yesterday) {
		t.Errorf("widened by web's, the Log holds through a filter the days %v; want the day before, %s, held whole", unserved, yesterday)
	}
	var rows []views.RequestRow
	for _, line := range h.model.log.page.Requests.All() {
		if line.IsRow() && line.Row.Request == ran.Request {
			rows = append(rows, line.Row)
		}
	}
	if len(rows) != 1 || !rows[0].At.Equal(ran.At) {
		t.Errorf("widened by web's, the Requests show %d rows of web's request, %+v; want one, told of its line, arrived at %s", len(rows), rows, ran.At)
	}
	servedAsOneRead(t, h.model, l.Ledger, h.clock.now)
	sameLogAsReadWhole(t, h.model, whole.model, l.Ledger, h.clock.now)
}

func datesOf(days []views.LedgerDay) []string {
	dates := make([]string, len(days))
	for i, d := range days {
		dates[i] = d.Date
	}
	return dates
}
