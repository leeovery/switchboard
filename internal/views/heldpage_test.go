package views_test

import (
	"reflect"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
	"github.com/leeovery/switchboard/internal/views/viewstest"
)

const kept90 = 90 * 24 * time.Hour

func TestAHeldPageSaysWhetherAReadChangedIt(t *testing.T) {
	fiveHour := local(15, 0, 0)
	ours := limited(filedAs("p1", serving(p1, ledger.ClassMain, line(paged, opus, "work", "sticky", local(11, 0, 0), hourUsage))), "5h", "0.10", fiveHour)
	noon := local(12, 0, 0)
	l := fakeLedger{now: noon, lines: []ledger.Line{ours}}
	held := views.HoldPage(paged, views.ReadSessions(l, nil, noon, paged), ledger.Pricing, kept90, noon)
	tests := []struct {
		name, date string
		gained     []ledger.Line
		late       []ledger.Line
		want       bool
	}{
		{name: "nothing new", date: "2026-10-07"},
		{name: "a line held already", date: "2026-10-07", gained: []ledger.Line{ours}},
		{name: "a line of its own", date: "2026-10-07", want: true,
			gained: []ledger.Line{limited(filedAs("p2", serving(p1, ledger.ClassMain, line(paged, opus, "work", "sticky", local(12, 10, 0), hourUsage))), "5h", "0.15", fiveHour)}},
		{name: "another's on an account it ran on", date: "2026-10-07", want: true,
			gained: []ledger.Line{limited(filedAs("o1", line(other, opus, "work", "sticky", local(12, 5, 0), hourUsage)), "5h", "0.20", fiveHour)}},
		{name: "another's on an account it never ran on", date: "2026-10-07", want: true,
			gained: []ledger.Line{limited(filedAs("o2", line(other, opus, "side", "sticky", local(12, 5, 0), hourUsage)), "5h", "0.20", fiveHour)}},
		{name: "another's on a day before yesterday it made no request on", date: "2026-10-07",
			late: []ledger.Line{limited(filedAs("o3", line(other, opus, "work", "sticky", october(5, 12, 0), hourUsage)), "5h", "0.20", fiveHour)}},
		{name: "nothing new on the day after", date: "2026-10-08", want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := views.HoldSessions(ledger.Pricing).With(held.Found())
			h := held.Joined(store)
			var days map[string][]ledger.Held
			if len(tt.late) > 0 {
				days = map[string][]ledger.Held{"2026-10-05": heldOf(tt.late...)}
			}
			store, _ = store.Fed(l, views.Took(heldOf(tt.gained...), days), views.SessionsWanted{}.Paging(h, views.Stream{}), noon)
			h, rolled := h.On(tt.date)
			if _, fed := h.Held(store); (rolled || fed) != tt.want {
				t.Errorf("reading %d lines on %s, the page rolled on %t, took its session afresh %t; want it changed %t", len(tt.gained)+len(tt.late), tt.date, rolled, fed, tt.want)
			}
		})
	}
}

func TestWhatAPageIsBuiltOfIsTheSameAsItListsAndTellsTheSameRows(t *testing.T) {
	answering := toldOf("r1", p1, ledger.ClassMain, opus, "side", now.Add(-10*time.Second))
	answering.First = now.Add(-5 * time.Second)
	was := views.PageLive{Routed: runningOn("side"), Stream: heard(answering), Now: now}
	changed := func(change func(l *views.PageLive)) views.PageLive {
		l := was.Kept()
		change(&l)
		return l
	}
	tests := []struct {
		name string
		is   views.PageLive
		same bool
	}{
		{name: "listed alike, a listing of its own", is: views.PageLive{Routed: runningOn("side"), Stream: heard(answering), Now: now.Add(time.Second)}, same: true},
		{name: "its answer streaming on", same: true, is: changed(func(l *views.PageLive) {
			streamed := answering
			streamed.Chars, streamed.Heard = 4000, now
			l.Stream = heard(streamed)
		})},
		{name: "a model moved", is: changed(func(l *views.PageLive) { l.Routed.Assignments[0].Account = "work" })},
		{name: "seen later", is: changed(func(l *views.PageLive) { l.Routed.Assignments[0].LastSeen = now.Add(time.Second) })},
		{name: "pinned", is: changed(func(l *views.PageLive) { l.Routed.Pin = "side" })},
		{name: "listed no longer", is: changed(func(l *views.PageLive) { l.Routed = nil })},
		{name: "no router listing the sessions", is: changed(func(l *views.PageLive) { l.Unlisted = true })},
		{name: "its request's row moving on", is: changed(func(l *views.PageLive) { l.Stream = heard(endedAt(now, answering)) })},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := was.Same(tt.is); got != tt.same {
				t.Errorf("the page built of it is the same %t, want %t", got, tt.same)
			}
		})
	}
	listing := runningOn("side")
	kept := views.PageLive{Routed: listing}.Kept()
	listing.Assignments[0].Account = "work"
	if !kept.Same(views.PageLive{Routed: runningOn("side")}) {
		t.Errorf("kept, the listing it was read from moved in place, and what's kept moved with it")
	}
}

func TestABuiltPageStandsUntilTheClockWouldChangeIt(t *testing.T) {
	soon := now.Add(20 * time.Second)
	long := []ledger.Line{filedAs("r1", mainOn(p1, local(11, 0, 0), "end_turn"))}
	listedAt := func(seen time.Time) *status.Session {
		s := runningOn("side")
		s.Assignments[0].LastSeen = seen
		return s
	}
	fiveMinutes := filedAs("r2", stopped("end_turn", took(time.Minute, serving(p1, ledger.ClassMain, line(paged, opus, "side", "sticky", soon.Add(-6*time.Minute), fiveMinuteUsage)))))
	told := heard(endedAt(soon.Add(-views.IdleHour), toldOf("r3", p1, ledger.ClassMain, opus, "side", soon.Add(-views.IdleHour-time.Minute))))
	tests := []struct {
		name  string
		lines []ledger.Line
		live  views.PageLive
		want  time.Time
	}{
		{name: "nothing changing it sooner", lines: long, live: views.PageLive{Routed: listedAt(now)}, want: local(13, 13, 0)},
		{name: "its model stopping running", lines: long, live: views.PageLive{Routed: listedAt(soon.Add(-views.IdleHour))}, want: soon.Add(time.Nanosecond)},
		{name: "no router listing it, its last request lapsing", lines: []ledger.Line{filedAs("r1", mainOn(p1, soon.Add(-views.IdleHour), "end_turn"))},
			live: views.PageLive{Unlisted: true}, want: soon.Add(time.Nanosecond)},
		{name: "the stream's sight of it lapsing", lines: long, live: views.PageLive{Stream: told}, want: soon.Add(time.Nanosecond)},
		{name: "its cache running out", lines: append(slices.Clone(long), fiveMinutes), live: views.PageLive{Routed: listedAt(now)}, want: soon.Add(time.Nanosecond)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			held := views.HoldPage(paged, views.ReadSessions(summarisedLedger(tt.lines), nil, now, paged), ledger.Pricing, kept90, now)
			at := func(when time.Time) views.SessionPage {
				live := tt.live
				live.Now = when
				page, ok := held.Page(live)
				if !ok {
					t.Fatalf("at %s, the page held built no page", when)
				}
				return page
			}
			live := tt.live
			live.Now = now
			built, ok := held.Build(live)
			if !ok || !built.Until.Equal(tt.want) {
				t.Fatalf("built at %s, the page stands until %s, want %s", now, built.Until, tt.want)
			}
			if before := at(tt.want.Add(-time.Nanosecond)); !reflect.DeepEqual(before, built.Page) {
				t.Errorf("built just before %s, the page is\n%+v\nwant it as built at %s\n%+v", tt.want, before, now, built.Page)
			}
			if tt.want.Second() != 0 && reflect.DeepEqual(at(tt.want), built.Page) {
				t.Errorf("built at %s, the page is as built at %s, want it changed", tt.want, now)
			}
		})
	}
}

func TestAPageCountsItsAnswerOnAsItsDrawn(t *testing.T) {
	answering := toldOf("r2", p1, ledger.ClassMain, opus, "side", now.Add(-10*time.Second))
	answering.First, answering.Chars = now.Add(-5*time.Second), 400
	lines := []ledger.Line{filedAs("r1", mainOn(p1, local(11, 0, 0), "end_turn"))}
	held := views.HoldPage(paged, views.ReadSessions(summarisedLedger(lines), nil, now, paged), ledger.Pricing, kept90, now)
	was := heard(answering)
	built, ok := held.Build(views.PageLive{Routed: runningOn("side"), Stream: was, Now: now})
	if !ok || built.Page.Activity.Doing != views.Answering || built.Page.Activity.Tokens() != 100 {
		t.Fatalf("built as it answers, the page is doing %+v, want answering, ~100 tokens", built.Page.Activity)
	}
	answering.Chars, answering.Heard = 4000, now
	is := heard(answering)
	if !is.SameRows(was) {
		t.Errorf("an answer streaming on tells other rows, want the same")
	}
	if got := built.Page.Live(is).Activity; got.Doing != views.Answering || got.Tokens() != 1000 {
		t.Errorf("drawn as the stream stands, the page is doing %+v, want answering, ~1000 tokens", got)
	}
}

func TestAPageHeldThenFedWhatItsDayGainedIsThePageBuiltWhole(t *testing.T) {
	fiveHour := local(15, 0, 0)
	ours := func(id, account, reason, prompt string, at time.Time, use string) ledger.Line {
		return limited(filedAs(id, serving(prompt, ledger.ClassMain, line(paged, opus, account, reason, at, hourUsage))), "5h", use, fiveHour)
	}
	theirs := func(id string, at time.Time, use string) ledger.Line {
		return limited(filedAs(id, line(other, opus, "work", "sticky", at, hourUsage)), "5h", use, fiveHour)
	}
	early := []ledger.Line{
		ours("p1", "work", "new", p1, local(11, 0, 0), "0.10"),
		theirs("o1", local(11, 5, 0), "0.12"),
		ours("p2", "work", "sticky", p1, local(11, 30, 0), "0.15"),
	}
	gained := []ledger.Line{
		movedFrom("work", ours("p3", "side", "moved: work hit its limit", p2, local(12, 10, 0), "0.05")),
		theirs("o2", local(12, 20, 0), "0.30"),
		ours("p4", "side", "sticky", p2, local(12, 30, 0), "0.08"),
	}
	noon := local(12, 0, 0)
	read := views.ReadSessions(fakeLedger{now: noon, lines: early}, nil, noon, paged)
	held := fedWith(views.HoldPage(paged, read, ledger.Pricing, kept90, noon), fakeLedger{now: now, lines: slices.Concat(early, gained)}, "2026-10-07",
		heldOf(append(gained, early[2])...), now)
	got, ok := held.Page(views.PageLive{Now: now})
	if want := pageOf(t, slices.Concat(early, gained), nil); !ok || !reflect.DeepEqual(got, want) {
		t.Errorf("the page held, then fed its gain, is\n%+v\nwant it as built whole\n%+v", got, want)
	}
}

func TestAPageItsStoryAndItsTurnsRequestsAreBuiltTogetherOfOneWorking(t *testing.T) {
	main := func(id, prompt, account string, at time.Time) ledger.Line {
		return filedAs(id, took(10*time.Second, serving(prompt, ledger.ClassMain, line(paged, opus, account, "sticky", at, hourUsage))))
	}
	lines := []ledger.Line{
		main("r1", p1, "work", local(12, 29, 4)),
		main("r2", p1, "work", local(12, 30, 42)),
		filedAs("o1", line(other, opus, "work", "sticky", local(12, 31, 0), hourUsage)),
		main("r3", p2, "side", local(12, 32, 0)),
	}
	held := views.HoldPage(paged, views.ReadSessions(summarisedLedger(lines), nil, now, paged), ledger.Pricing, kept90, now)
	stream := heard(toldOf("r4", p2, ledger.ClassMain, opus, "side", local(13, 10, 0)), views.Told{Request: "o2", Session: other, Model: opus, Account: "work", Sent: local(13, 11, 0)})
	stream.Moves = []views.Moved{{Request: "o2", Session: other, Model: opus, From: "work", To: "side", Reason: "moved: work hit its limit", At: local(13, 11, 0)}}
	live := views.PageLive{Now: now, Stream: stream}
	held = turnOpened(held, 2, summarisedLedger(lines), live)
	page, ok := held.Page(live)
	if !ok {
		t.Fatal("the page held built no page")
	}
	want := views.BuiltPage{Page: page, Story: held.Story(page, live), Open: 2, Requests: held.TurnRequests(2, live), Until: now.Truncate(time.Minute).Add(time.Minute)}
	if len(want.Requests) != 2 {
		t.Fatalf("turn 2 has %d requests, want r3 and r4", len(want.Requests))
	}
	for name, live := range map[string]views.PageLive{"whole": live, "of the session alone": {Now: now, Stream: stream.Of(paged)}} {
		if got, ok := held.Build(live); !ok || !reflect.DeepEqual(got, want) {
			t.Errorf("built together, of the stream %s, the page is\n%+v\nwant each as built alone\n%+v", name, got, want)
		}
	}
	alone := testing.AllocsPerRun(10, func() {
		page, _ := held.Page(live)
		held.Story(page, live)
		held.TurnRequests(2, live)
	})
	if together := testing.AllocsPerRun(10, func() { held.Build(live) }); together >= alone {
		t.Errorf("built together, the page, its story and its turn's requests allocate %.0f times, want fewer than the %.0f built alone", together, alone)
	}
}

func fedWith(h views.HeldPage, l views.LedgerSessions, date string, gained []ledger.Held, now time.Time) views.HeldPage {
	store, _ := h.Found().Fed(l, views.Took(gained, nil), views.SessionsWanted{}.Paging(h, views.Stream{}), now)
	h, _ = rolledTo(h, date).Held(store)
	return h
}

func rolledTo(h views.HeldPage, date string) views.HeldPage {
	h, _ = h.On(date)
	return h
}

func turnOpened(h views.HeldPage, n int, l views.LedgerSession, live views.PageLive) views.HeldPage {
	h = h.Opening(n, live)
	return h.Turned(h.ReadTurn(l, live))
}

func TestAHeldPageReadsTheLedgerOnceHoweverOftenItsLookedAt(t *testing.T) {
	counts := &readCounts{}
	l := countedLedger{counts: counts, fakeLedger: summarisedLedger([]ledger.Line{filedAs("p1", mainOn(p1, local(12, 0, 0), "tool_use"))})}
	held := views.HoldPage(paged, views.ReadSessions(l, nil, now, paged), ledger.Pricing, kept90, now)
	for i := range 5 {
		held = fedWith(held, l, "2026-10-07", heldOf(filedAs("p"+string(rune('2'+i)), mainOn(p1, local(12, 20+i, 0), "tool_use"))), now)
		if page, ok := held.Page(views.PageLive{Now: now.Add(time.Duration(i) * time.Second)}); !ok || page.Totals.Requests != 2+i {
			t.Fatalf("look %d gave %+v, %v; want the page, of its %d requests", i, page.Totals, ok, 2+i)
		}
		held.TurnRequests(1, views.PageLive{Now: now})
	}
	if want := (readCounts{sessionsRead: 1}); *counts != want {
		t.Errorf("the held page read the ledger %+v, want it read once, as it was held", *counts)
	}
}

func TestAHeldPagePricesAfreshAsTheDayTurns(t *testing.T) {
	lines := []ledger.Line{filedAs("p1", mainOn(p1, local(12, 0, 0), "end_turn"))}
	tomorrow := now.AddDate(0, 0, 1)
	held := views.HoldPage(paged, views.ReadSessions(summarisedLedger(lines), nil, now, paged), ledger.Pricing, kept90, now)
	read := views.ReadSessions(fakeLedger{now: tomorrow, lines: lines, summaries: summarisedLedger(lines).summaries}, nil, tomorrow, paged)
	want, _ := views.SessionPageOf(paged, views.PageSources{Read: read, Prices: ledger.Pricing, Keep: kept90, Now: tomorrow})
	for name, h := range map[string]views.HeldPage{"looked at": held, "rolled on": rolledTo(held, views.Today(tomorrow).Date)} {
		if got, _ := h.Page(views.PageLive{Now: tomorrow}); !reflect.DeepEqual(got, want) {
			t.Errorf("the page held a day, %s, is\n%+v\nwant it as built that day\n%+v", name, got, want)
		}
	}
}

func TestAHeldPageAwaitsTheLineOfARequestThatEndedAcrossMidnight(t *testing.T) {
	night := local(23, 59, 50)
	morning := night.Add(10 * time.Minute)
	lined := filedAs("r2", took(22*time.Second, serving(p1, ledger.ClassMain, line(paged, opus, "side", "sticky", night, hourUsage))))
	sent := toldOf("r2", p1, ledger.ClassMain, opus, "side", night.Add(100*time.Millisecond))
	tests := []struct {
		name   string
		told   views.Told
		taken  bool
		awaits []string
	}{
		{name: "ended after midnight, its line to come", told: endedAt(night.Add(22*time.Second), sent), awaits: []string{"2026-10-07"}},
		{name: "ended, its line taken", told: endedAt(night.Add(22*time.Second), sent), taken: true},
		{name: "in flight", told: sent},
		{name: "lost", told: lostAt(night.Add(time.Minute), sent)},
		{name: "sent today", told: endedAt(morning.Add(time.Second), toldOf("r3", p1, ledger.ClassMain, opus, "side", morning))},
		{name: "sent as today began, arrived the day before", told: endedAt(night.Add(40*time.Second), toldOf("r4", p1, ledger.ClassMain, opus, "side", night.Add(20*time.Second))),
			awaits: []string{"2026-10-07"}},
		{name: "ended, never told sent", told: endedAt(morning.Add(-time.Second), toldOf("r9", p1, ledger.ClassMain, opus, "side", time.Time{}))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			first := []ledger.Line{filedAs("r1", mainOn(p1, local(23, 0, 0), "tool_use"))}
			held := views.HoldPage(paged, views.ReadSessions(summarisedLedger(first), nil, night, paged), ledger.Pricing, kept90, night)
			if tt.taken {
				held = fedWith(held, summarisedLedger(append(first, lined)), "2026-10-07", heldOf(lined), morning)
			}
			if got := held.Awaited(views.PageLive{Stream: heard(tt.told), Now: morning}); !slices.Equal(got, tt.awaits) {
				t.Errorf("the page awaits lines on %v, want %v", got, tt.awaits)
			}
		})
	}
}

func TestAHeldPageReadsAgainTheDaysMissedFromTheDayItsHeldAt(t *testing.T) {
	night := local(23, 59, 50)
	first := []ledger.Line{filedAs("r1", mainOn(p1, local(23, 0, 0), "tool_use"))}
	held := views.HoldPage(paged, views.ReadSessions(summarisedLedger(first), nil, night, paged), ledger.Pricing, kept90, night)
	missed := []string{"2026-10-05", "2026-10-06", "2026-10-07", "2026-10-08"}
	tests := []struct {
		name   string
		held   views.HeldPage
		unread []string
	}{
		{name: "held the day before last", held: held, unread: []string{"2026-10-07", "2026-10-08"}},
		{name: "rolled on to the day before", held: rolledTo(held, "2026-10-08"), unread: []string{"2026-10-08"}},
		{name: "rolled on past them", held: rolledTo(held, "2026-10-09")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.held.Unread(missed); !slices.Equal(got, tt.unread) {
				t.Errorf("the page reads again whole the days %v of %v, want %v", got, missed, tt.unread)
			}
		})
	}
}

type turnRow struct {
	at                 time.Time
	model, account     string
	status             int
	first, took        time.Duration
	read, written, out int
	stop, tool         string
}

func requested(id, model, account string, at time.Time, first, end time.Duration, read, written, out int, stop string, tools ...string) ledger.Line {
	usage := `{"input_tokens":3,"cache_creation_input_tokens":` + strconv.Itoa(written) + `,"cache_read_input_tokens":` + strconv.Itoa(read) +
		`,"cache_creation":{"ephemeral_5m_input_tokens":0,"ephemeral_1h_input_tokens":` + strconv.Itoa(written) + `},"output_tokens":` + strconv.Itoa(out) + `}`
	class := ledger.ClassMain
	if model == haiku {
		class = "auxiliary"
	}
	return filedAs(id, stopped(stop, headersAfter(first, took(end, serving(p1, class, line(paged, model, account, "sticky", at, usage)))), tools...))
}

func TestATurnOpenedIsTheFramesRowsOfItsRequests(t *testing.T) {
	sec := func(tenths int) time.Duration { return time.Duration(tenths) * time.Second / 10 }
	moved := requested("t3", opus, "side", local(14, 31, 13), sec(29), sec(146), 0, 182_000, 1200, "tool_use", "Bash")
	moved.From, moved.Reason = "work", "moved: work is at its reserve"
	lines := []ledger.Line{
		requested("t1", opus, "work", local(14, 29, 4), sec(8), sec(112), 176_000, 2100, 1300, "tool_use", "Bash"),
		requested("t2", opus, "work", local(14, 30, 42), sec(9), sec(124), 181_000, 2400, 1100, "tool_use", "Bash"),
		moved,
		requested("t4", haiku, "side", local(14, 31, 44), sec(3), sec(6), 0, 0, 40, "end_turn"),
		requested("t5", opus, "side", local(14, 31, 58), sec(11), sec(98), 182_000, 2600, 900, "tool_use", "Edit"),
	}
	at := local(14, 42, 7)
	l := summarisedLedger(lines)
	l.now = at
	live := views.PageLive{Unlisted: true, Now: at}
	rows := turnRowsOf(turnOpened(views.HoldPage(paged, views.ReadSessions(l, nil, at, paged), ledger.Pricing, kept90, at), 1, l, live).TurnRequests(1, live))
	want := []turnRow{
		{local(14, 29, 4), opus, "work", 200, sec(8), sec(112), 176_000, 2100, 1300, "tool_use", "Bash"},
		{local(14, 30, 42), opus, "work", 200, sec(9), sec(124), 181_000, 2400, 1100, "tool_use", "Bash"},
		{local(14, 31, 13), opus, "side", 200, sec(29), sec(146), 0, 182_000, 1200, "tool_use", "Bash"},
		{local(14, 31, 44), haiku, "side", 200, sec(3), sec(6), 0, 0, 40, "end_turn", ""},
		{local(14, 31, 58), opus, "side", 200, sec(11), sec(98), 182_000, 2600, 900, "tool_use", "Edit"},
	}
	got := make([]turnRow, len(rows))
	for i, r := range rows {
		got[i] = turnRow{r.At.Local(), r.Model, r.Account, r.Status, *r.First, *r.Took, r.Read, r.Written, r.Out, r.Stop, r.Tool}
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("turn 12's rows are\n%+v\nwant the frame's\n%+v", got, want)
	}
	if r := rows[2]; !r.Rewrote || wordsSaid(r.Routing.Words) != "from [work], at its cap" || r.Routing.Cost == nil || *r.Routing.Cost != micro(182_000*8) {
		t.Errorf("the move's row wrote again %t, routed %q, costing %v; want it written again, from work, at its cap, costing 182k written for an hour",
			r.Rewrote, wordsSaid(r.Routing.Words), r.Routing.Cost)
	}
}

func turnRowsOf(lines []views.LogLine) []views.RequestRow {
	rows := make([]views.RequestRow, len(lines))
	for i, l := range lines {
		rows[i] = l.Row
	}
	return rows
}

func TestATurnsRequestsAreTheLogsRowsOfThemOldestFirstWithNoMark(t *testing.T) {
	main := func(id, account string, at time.Time) ledger.Line {
		return filedAs(id, took(10*time.Second, serving(p1, ledger.ClassMain, line(paged, opus, account, "sticky", at, hourUsage))))
	}
	moved := main("r3", "side", local(12, 31, 13))
	moved.From, moved.Reason = "work", "moved: work is at its reserve"
	tried := main("r6", "side", local(12, 33, 0))
	tried.Tried = []ledger.Tried{{Account: "work", Why: status.WhyLimit}}
	refused := main("r7", "side", local(12, 34, 0))
	refused.Status = 429
	lines := []ledger.Line{
		main("r1", "work", local(12, 29, 4)),
		main("r2", "work", local(12, 30, 42)),
		moved,
		filedAs("r4", took(time.Second, serving(p1, "auxiliary", line(paged, haiku, "side", "sticky", local(12, 31, 44), smallUsage)))),
		filedAs("r5", serving(p2, ledger.ClassMain, line(paged, opus, "side", "sticky", local(12, 32, 0), hourUsage))),
		tried,
		refused,
	}
	l := summarisedLedger(lines)
	held := views.HoldPage(paged, views.ReadSessions(l, nil, now, paged), ledger.Pricing, kept90, now)
	stream := heard(toldOf("r8", p1, ledger.ClassMain, opus, "side", local(13, 10, 0)))
	live := views.PageLive{Now: now, Stream: stream}
	turn := turnOpened(held, 1, l, live).TurnRequests(1, live)
	table := views.LogRows(views.LogSources{
		From: now, Read: viewstest.ReadingLog(ledger.Pricing).Took(l, heldOf(lines...), true, stream, now).Read, Stream: stream, Now: now,
	})
	logged := logRowsByID(table)
	var ids []string
	for _, line := range turn {
		r := line.Row
		ids = append(ids, r.Request)
		if r.Mark != views.NoMark {
			t.Errorf("%s has mark %q, want none", r.Request, r.Mark)
		}
		want := logged[r.Request]
		want.Mark = views.NoMark
		if !reflect.DeepEqual(r, want) {
			t.Errorf("%s's row is\n%+v\nwant the Log's, but for its mark,\n%+v", r.Request, r, want)
		}
		got, _ := line.Details()
		details := logDetailsOf(t, table, r.Request)
		details.Row.Mark = views.NoMark
		if !reflect.DeepEqual(got, details) {
			t.Errorf("%s's details are\n%+v\nwant the Log's, but for its mark,\n%+v", r.Request, got, details)
		}
	}
	rows := turnRowsOf(turn)
	if want := []string{"r1", "r2", "r3", "r4", "r6", "r7", "r8"}; !slices.Equal(ids, want) {
		t.Fatalf("turn 1's requests are %v, want %v, oldest first, turn 2's none of them", ids, want)
	}
	if r := rows[2]; !r.Rewrote || wordsSaid(r.Routing.Words) != "from [work], at its cap" || r.Routing.Cost == nil || *r.Routing.Cost != micro(hourWrite) {
		t.Errorf("the move's row wrote again %t, routed %q, costing %v; want it written again, from work, at its cap, costing its write",
			r.Rewrote, wordsSaid(r.Routing.Words), r.Routing.Cost)
	}
	if r := rows[4]; wordsSaid(r.Routing.Words) != "after [work]'s limit" {
		t.Errorf("the row sent again is routed %q, want after work's limit", wordsSaid(r.Routing.Words))
	}
	if r := rows[5]; !r.Failed || r.Status != 429 {
		t.Errorf("the 429 every account refused is failed %t, status %d; want failed, 429", r.Failed, r.Status)
	}
	if r := rows[6]; r.Stage != views.RowAsking {
		t.Errorf("the request in flight is at stage %v, want asking, as the stream tells it", r.Stage)
	}
	if got := held.TurnRequests(3, views.PageLive{Now: now}); got != nil {
		t.Errorf("TurnRequests(3) = %+v, want none, the session having two turns", got)
	}
}

func TestATurnsRequestsArrivingTogetherAreInTheOneOrder(t *testing.T) {
	at := local(12, 30, 0)
	main := func(id string, d time.Duration) ledger.Line {
		return filedAs(id, took(d, serving(p1, ledger.ClassMain, line(paged, opus, "work", "sticky", at, hourUsage))))
	}
	l := summarisedLedger([]ledger.Line{main("q2", 9*time.Second), main("q3", 5*time.Second), main("q1", 5*time.Second)})
	live := views.PageLive{Now: now}
	held := views.HoldPage(paged, views.ReadSessions(l, nil, now, paged), ledger.Pricing, kept90, now)
	var ids []string
	for _, line := range turnOpened(held, 1, l, live).TurnRequests(1, live) {
		ids = append(ids, line.Row.Request)
	}
	if want := []string{"q1", "q3", "q2"}; !slices.Equal(ids, want) {
		t.Errorf("turn 1's requests are %v, want %v, the first ended first, then by id", ids, want)
	}
}

func TestAPageOpenAcrossMidnightIsNeverReadWhole(t *testing.T) {
	fiveHour := october(7, 3, 0)
	ours := func(id string, at time.Time, use string) ledger.Line {
		return limited(filedAs(id, took(10*time.Second, serving(p1, ledger.ClassMain, line(paged, opus, "work", "sticky", at, hourUsage)))), "5h", use, fiveHour)
	}
	crossing := limited(filedAs("o1", took(40*time.Second, headersAfter(2*time.Second, line(other, opus, "work", "sticky", october(6, 23, 59).Add(50*time.Second), hourUsage)))),
		"5h", "0.30", fiveHour)
	lines := []ledger.Line{ours("p1", october(6, 23, 30), "0.10"), ours("p2", october(6, 23, 50), "0.20"), crossing, ours("p3", october(7, 0, 10), "0.40")}
	filedBy := func(at time.Time) fakeLedger {
		l := summarisedLedger(slices.DeleteFunc(slices.Clone(lines), func(l ledger.Line) bool { return writtenAt(l).After(at) }))
		l.now = at
		return l
	}
	opened := october(6, 23, 59).Add(55 * time.Second)
	held := views.ReadPage(filedBy(opened), paged, views.Stream{}, ledger.Pricing, kept90, opened)
	store := held.Found()
	was := opened
	for _, at := range []time.Time{october(7, 0, 0).Add(35 * time.Second), october(7, 0, 10).Add(30 * time.Second), october(7, 1, 0).Add(30 * time.Second), october(7, 1, 5)} {
		l, today := filedBy(at), views.Today(at)
		var gained []ledger.Held
		days := make(map[string][]ledger.Held)
		for _, line := range lines {
			switch filed := writtenAt(line); {
			case filed.After(at) || !filed.After(was):
			case views.Today(line.At).Date == today.Date:
				gained = append(gained, ledger.Held{Line: line})
			default:
				days[views.Today(line.At).Date] = l.Day(views.Today(line.At).Date)
			}
		}
		store, _ = store.Fed(l, views.Took(gained, days), views.SessionsWanted{}.Paging(held, views.Stream{}), at)
		held, _ = rolledTo(held, today.Date).Held(store)
		if read := store.Holding().Read; read > 0 {
			t.Errorf("at %s the store read %d requests whole, want none, the page held as fed", at.Format(time.TimeOnly), read)
		}
		live := views.PageLive{Unlisted: true, Now: at}
		got, _ := held.Page(live)
		want, _ := views.ReadPage(l, paged, views.Stream{}, ledger.Pricing, kept90, at).Page(live)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("at %s the page fed across midnight is\n%+v\nwant it read whole\n%+v", at.Format(time.TimeOnly), got, want)
		}
		if len(got.Accounts) != 1 || len(got.Accounts[0].Points) == 0 {
			t.Errorf("at %s the page's accounts are %+v, want work's, its five-hour window's points taken", at.Format(time.TimeOnly), got.Accounts)
		}
		was = at
	}
}

func logDetailsOf(t *testing.T, table views.LogTable, id string) views.RequestDetails {
	t.Helper()
	for _, l := range table.Lines() {
		if l.IsRow() && l.Row.Request == id {
			d, _ := l.Details()
			return d
		}
	}
	t.Fatalf("the Log holds no line of %s", id)
	return views.RequestDetails{}
}

func logRowsByID(table views.LogTable) map[string]views.RequestRow {
	rows := make(map[string]views.RequestRow)
	for _, l := range table.Lines() {
		if l.IsRow() {
			rows[l.Row.Request] = l.Row
		}
	}
	return rows
}

// While no router answers, the page reads the last listing, so it's running
// though its last line is over an hour old.
func TestAPageReadsTheLastListingWhileNoRouterAnswers(t *testing.T) {
	lines := []ledger.Line{filedAs("p1", mainOn(p1, local(11, 50, 0), "end_turn"))}
	held := views.HoldPage(paged, views.ReadSessions(summarisedLedger(lines), nil, now, paged), ledger.Pricing, kept90, now)
	list := listHeld(summarisedLedger(lines), nil, now)
	last := runningOn("side")
	last.Pin, last.Assignments[0].Auto = "side", "work"
	tests := []struct {
		name    string
		live    views.PageLive
		running bool
		pin     string
	}{
		{name: "no router answering, its last listing running it", live: views.PageLive{Routed: last, Unlisted: true, Now: now}, running: true, pin: "side"},
		{name: "no router answering, nor one ever having listed it", live: views.PageLive{Unlisted: true, Now: now}},
		{name: "the router answering, listing it no more", live: views.PageLive{Now: now}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := held.Page(tt.live)
			if !ok || got.Running != tt.running || got.Runs() != tt.running || got.Pin != tt.pin || got.Auto != "" {
				t.Fatalf("the page runs %t (%t by its activity), its own pin %q, auto naming %q; want running %t, pin %q, auto naming none",
					got.Running, got.Runs(), got.Pin, got.Auto, tt.running, tt.pin)
			}
			var routed []status.Session
			if tt.live.Routed != nil {
				routed = []status.Session{*tt.live.Routed}
			}
			listed := list.List(views.ListLive{Running: routed, Unlisted: tt.live.Unlisted, Now: now}).Sessions
			if len(listed) != 1 || listed[0].Running != got.Running || listed[0].Activity != got.Activity {
				t.Errorf("the List has it %+v, want it as its page has it, running %t, %+v", listed, got.Running, got.Activity)
			}
		})
	}
}

func TestASessionKeptWhereItStartedSaysSoWhetherTheRouterAnswersOrNot(t *testing.T) {
	asked := func(id, account, reason string, at time.Time) ledger.Line {
		return filedAs(id, stopped("end_turn", took(time.Minute, serving(p1, ledger.ClassMain, line(paged, opus, account, reason, at, hourUsage)))))
	}
	first := asked("p1", "side", status.ReasonNew, local(12, 20, 0))
	listing := func(account, reason string) *status.Session {
		return &status.Session{ID: paged, Assignments: []status.Assignment{{Model: opus, Account: account, Reason: reason, AssignedAt: local(12, 20, 0), LastSeen: local(12, 40, 0)}}}
	}
	pressed := status.PassingOver(status.ReasonNew, "personal")
	strayed := filedAs("p3", line(paged, opus, "", status.ReasonTokenLeftPool, local(12, 45, 0), ""))
	strayed.Status = 400
	tests := []struct {
		name   string
		lines  []ledger.Line
		routed *status.Session
		said   string
		short  string
	}{
		{name: "kept while its cache was warm", lines: []ledger.Line{first, asked("p2", "side", status.ReasonSticky, local(12, 40, 0))},
			routed: listing("side", status.ReasonNew), said: "on [side] since it started: sticky", short: "sticky"},
		{name: "kept for its thinking once its cache went cold", lines: []ledger.Line{first, asked("p2", "side", status.ReasonBound, local(12, 40, 0))},
			routed: listing("side", status.ReasonNew),
			said:   "on [side] since it started: kept for its thinking", short: "kept for its thinking"},
		{name: "started passing an account over for pressure, then kept",
			lines:  []ledger.Line{asked("p1", "side", pressed, local(12, 20, 0)), asked("p2", "side", status.ReasonSticky, local(12, 40, 0))},
			routed: listing("side", pressed), said: "on [side] since it started: sticky", short: "sticky"},
		{name: "rescored where it ran, then kept, as it was rescored",
			lines: []ledger.Line{asked("p1", "side", status.ReasonNew, local(10, 0, 0)), asked("p2", "side", "rescored after 2h idle", local(12, 20, 0)),
				asked("p3", "side", status.ReasonSticky, local(12, 40, 0))},
			routed: listing("side", "rescored after 2h idle"),
			said:   "on [side] since 12:20, rescored after 2h idle: [side] had the most room", short: "rescored after 2h idle"},
		{name: "kept, then a request switchboard refused itself, of no account",
			lines:  []ledger.Line{first, asked("p2", "side", status.ReasonSticky, local(12, 40, 0)), strayed},
			routed: listing("side", status.ReasonNew), said: "on [side] since it started: sticky", short: "sticky"},
		{name: "its first request alone", lines: []ledger.Line{first},
			routed: listing("side", status.ReasonNew), said: "on [side] since it started"},
		{name: "listed new on another account than a request kept it on",
			lines:  []ledger.Line{asked("p1", "work", status.ReasonNew, local(12, 20, 0)), asked("p2", "work", status.ReasonSticky, local(12, 40, 0))},
			routed: listing("side", status.ReasonNew), said: "on [side] since it started"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			held := views.HoldPage(paged, views.ReadSessions(summarisedLedger(tt.lines), []status.Session{*tt.routed}, now, paged), ledger.Pricing, kept90, now)
			for _, c := range []struct {
				live views.PageLive
				want string
			}{
				{live: views.PageLive{Routed: tt.routed, Now: now}, want: tt.said},
				{live: views.PageLive{Routed: tt.routed, Unlisted: true, Now: now}, want: tt.said},
			} {
				page, ok := held.Page(c.live)
				if !ok {
					t.Fatalf("no page, the router answering %v", !c.live.Unlisted)
				}
				where := page.Where(now)
				if got := wordsSaid(where.Words()); got != c.want {
					t.Errorf("row 6, the router answering %v, says %q, want %q", !c.live.Unlisted, got, c.want)
				}
				if got := wordsSaid(where.Short); got != tt.short {
					t.Errorf("a phone's row 8, the router answering %v, says %q, want %q", !c.live.Unlisted, got, tt.short)
				}
			}
		})
	}
}

func TestASessionUnlistedSaysWhyItsModelGoesWhereItDoesFromItsLinesOfAnAccount(t *testing.T) {
	moved := status.ReasonMovedOff + "work " + status.WhyNoRoom
	asked := filedAs("p1", stopped("end_turn", took(time.Minute, serving(p1, ledger.ClassMain, line(paged, opus, "side", moved, local(12, 20, 0), hourUsage)))))
	strayed := filedAs("p2", line(paged, opus, "", status.ReasonTokenLeftPool, local(12, 45, 0), ""))
	strayed.Status = 400
	held := views.HoldPage(paged, views.ReadSessions(summarisedLedger([]ledger.Line{asked, strayed}), nil, now, paged), ledger.Pricing, kept90, now)
	page, ok := held.Page(views.PageLive{Now: now})
	if !ok {
		t.Fatal("no page")
	}
	want := []views.SessionModel{{Model: opus, Account: "side", Reason: moved}}
	if !slices.Equal(page.Goes, want) {
		t.Errorf("the page's model goes %+v, want %+v", page.Goes, want)
	}
}

func TestAPageTakesItsSessionFromTheStoreFedAfterTheClockIsSetBack(t *testing.T) {
	first := filedAs("p1", mainOn(p1, local(12, 0, 0), "tool_use"))
	page := views.ReadPage(summarisedLedger([]ledger.Line{first}), paged, views.Stream{}, ledger.Pricing, kept90, now)
	store := views.HoldSessions(ledger.Pricing).With(page.Found())
	page = page.Joined(store)
	gained := filedAs("p2", mainOn(p1, local(12, 10, 0), "tool_use"))
	back := now.Add(-30 * time.Minute)
	l := summarisedLedger([]ledger.Line{first, gained})
	store, _ = store.Fed(l, views.Took(heldOf(gained), nil), views.SessionsWanted{}.Paging(page, views.Stream{}), back)
	page, took := rolledTo(page, "2026-10-07").Held(store)
	if built, ok := page.Page(views.PageLive{Now: back}); !took || !ok || built.Totals.Requests != 2 {
		t.Errorf("fed with the clock set back, the page took the store's session %t, counting %d requests; want it taken, of both", took, built.Totals.Requests)
	}
}

func TestATurnOpenRenumberedStaysOpenByItsPrompt(t *testing.T) {
	const p3 = "prompt-3"
	r1 := filedAs("r1", mainOn(p1, local(12, 0, 0), "end_turn"))
	r2 := filedAs("r2", mainOn(p2, local(13, 5, 0), "end_turn"))
	live := views.PageLive{Now: now, Stream: heard(toldOf("r3", p3, ledger.ClassMain, opus, "side", local(13, 10, 0)))}
	l := summarisedLedger([]ledger.Line{r1})
	held := turnOpened(views.HoldPage(paged, views.ReadSessions(l, nil, now, paged), ledger.Pricing, kept90, now), 2, l, live)
	if built, _ := held.Build(live); built.Open != 2 || len(built.Requests) != 1 || built.Requests[0].Row.Request != "r3" {
		t.Fatalf("turn 2 opened, the page has %d open, of %d requests; want turn 2, r3's", built.Open, len(built.Requests))
	}
	held = fedWith(held, summarisedLedger([]ledger.Line{r1, r2}), "2026-10-07", heldOf(r2), now)
	built, _ := held.Build(live)
	if built.Open != 3 || len(built.Requests) != 1 || built.Requests[0].Row.Request != "r3" || built.RequestsLoading {
		t.Errorf("r2's line came, sent before r3, the page has turn %d open, of %d requests, loading %t; want turn 3, r3's, read", built.Open, len(built.Requests), built.RequestsLoading)
	}
	if got := held.TurnRequests(2, live); got != nil {
		t.Errorf("the turn numbered 2 now, open no longer, has %d requests, want none", len(got))
	}
}

func TestATurnOpenShowsALineWithoutAnIDAsOftenAsTheLedgerHoldsIt(t *testing.T) {
	r1 := filedAs("r1", mainOn(p1, local(12, 0, 0), "tool_use"))
	idless := mainOn(p1, local(12, 5, 0), "end_turn")
	for name, gained := range map[string][]ledger.Line{"once": {idless}, "twice": {idless, idless}} {
		t.Run(name, func(t *testing.T) {
			live := views.PageLive{Now: now}
			l := summarisedLedger(append([]ledger.Line{r1}, gained...))
			held := views.HoldPage(paged, views.ReadSessions(summarisedLedger([]ledger.Line{r1}), nil, now, paged), ledger.Pricing, kept90, now).Opening(1, live)
			held = held.TurnOf(held, heldOf(idless))
			held = held.Turned(held.ReadTurn(l, live))
			whole := turnOpened(views.HoldPage(paged, views.ReadSessions(l, nil, now, paged), ledger.Pricing, kept90, now), 1, l, live)
			if got, want := len(held.TurnRequests(1, live)), len(whole.TurnRequests(1, live)); got != want || want != 1+len(gained) {
				t.Errorf("the turn shows %d requests, want %d, as the page read whole shows them", got, 1+len(gained))
			}
		})
	}
}

func TestATurnOpenedBetweenFeedsShowsARequestFiledSinceOnce(t *testing.T) {
	r1 := filedAs("r1", mainOn(p1, local(12, 0, 0), "tool_use"))
	r2 := filedAs("r2", mainOn(p1, local(13, 0, 0), "end_turn"))
	told := toldOf("r2", p1, ledger.ClassMain, opus, "side", local(13, 0, 0).Add(100*time.Millisecond))
	told.Ended, told.Status = local(13, 1, 0), 200
	live := views.PageLive{Now: now, Stream: heard(told)}
	l := summarisedLedger([]ledger.Line{r1, r2})
	held := turnOpened(views.HoldPage(paged, views.ReadSessions(summarisedLedger([]ledger.Line{r1}), nil, now, paged), ledger.Pricing, kept90, now), 1, l, live)
	whole := turnOpened(views.HoldPage(paged, views.ReadSessions(l, nil, now, paged), ledger.Pricing, kept90, now), 1, l, live)
	ids := func(lines []views.LogLine) []string {
		var ids []string
		for _, r := range lines {
			ids = append(ids, r.Row.Request)
		}
		return ids
	}
	if got, want := ids(held.TurnRequests(1, live)), ids(whole.TurnRequests(1, live)); !slices.Equal(got, want) {
		t.Errorf("the turn shows the requests %v, want %v, as the page read whole shows them", got, want)
	}
}
