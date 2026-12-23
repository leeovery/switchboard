package views

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/status"
)

type shown struct {
	page  SessionPage
	story Story
	sent  []time.Time
	until time.Time
}

func shownBy(b BuiltPage) shown {
	story := b.Story
	story.Sent = SentTimes{}
	return shown{page: b.Page, story: story, sent: slices.Collect(b.Story.Sent.All()), until: b.Until}
}

func pointed(p SessionPage) bool {
	return slices.ContainsFunc(p.Accounts, func(a SessionAccount) bool { return len(a.Points) > 0 })
}

func (n nineDays) opened(l LedgerSessions, id string, s Stream) shown {
	built, _ := ReadPage(l, id, s, ledger.Pricing, 0, n.now).Build(PageLive{Unlisted: true, Stream: s, Now: n.now})
	return shownBy(built)
}

func (n nineDays) printed(l Ledger, given string, running []status.Session, s Stream) SessionPage {
	read := ReadSessions(l, running, n.now, given)
	id := NamedAmong(given, read.Named(running)).ID
	page, _ := SessionPageOf(id, PageSources{Routed: Routed(running, id), Unlisted: running == nil, Read: read, Stream: s, Prices: ledger.Pricing, Now: n.now})
	return page
}

func (n nineDays) stored(l LedgerSessions, id string, listing bool, s Stream) shown {
	want := SessionsWanted{Pins: pinsOf(s)}
	if listing {
		want = ListWanted(n.running, s)
	}
	want.Page = id
	store, _ := HoldSessions(ledger.Pricing).Fed(l, Taken{}, want, n.now)
	held, _ := HoldPage(id, SessionsRead{}, ledger.Pricing, 0, n.now).Held(store)
	built, _ := held.Build(PageLive{Unlisted: true, Stream: s, Now: n.now})
	return shownBy(built)
}

func (n nineDays) chains(ids ...string) map[string][]string {
	chains := make(map[string][]string, len(ids))
	for id, from := range n.follower(DigestVersion).SessionsOf(nil, ids, onPage, nil) {
		chains[id] = partDates(from)
	}
	return chains
}

func TestAPageOverDigestsReadsTodaysFileAloneOnItsChainOfParts(t *testing.T) {
	n := newNineDays(t, []string{"a", "b", "c"})
	yesterday := yesterdayOf(n.today)
	chains := n.chains("a")
	if chain := chains["a"]; len(chain) == 0 || chain[len(chain)-1] != yesterday {
		t.Fatalf("a rests on its page with the chain of the parts of %v; want a chain to the day before's, %s", chain, yesterday)
	}
	tests := []struct {
		name string
		read func(l Ledger) shown
	}{
		{name: "opened as the watch opens it", read: func(l Ledger) shown { return n.opened(l, "a", Stream{}) }},
		{name: "held by the store for the page alone", read: func(l Ledger) shown { return n.stored(l, "a", false, Stream{}) }},
		{name: "held by the store for the List too", read: func(l Ledger) shown { return n.stored(l, "a", true, Stream{}) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			based, raw := takingDates(n.follower(DigestVersion)), takingDates(n.follower(DigestVersion+1))

			got, want := tt.read(based), tt.read(raw)

			if dates := based.datesRead(); !slices.Equal(dates, []string{n.today.Date}) {
				t.Errorf("over digests, the page read the lines of %v, want those of %s alone", dates, n.today.Date)
			}
			if dates, every := raw.datesRead(), dayfile.Span(n.first.Start, n.today.Start); !slices.Equal(dates, every) {
				t.Errorf("read raw, the page read the lines of %v, want those of every day, %v", dates, every)
			}
			if !reflect.DeepEqual(based.parts, chains) {
				t.Errorf("over digests, the read gave the chains of parts %v, want a's alone, %v", based.parts, chains)
			}
			if !reflect.DeepEqual(got, want) || !pointed(want.page) {
				t.Errorf("over digests, the page shows\n%+v\nwant, as read raw, its points among it\n%+v", got, want)
			}
		})
	}
}

func TestTheSessionsVerbOverDigestsShowsASessionAsReadRaw(t *testing.T) {
	t.Parallel()
	ids := []string{"alpha", "bravo", "charlie"}
	n := newNineDays(t, ids, "bravo")
	yesterday := yesterdayOf(n.today)
	chains := n.chains(ids...)
	for _, id := range ids {
		want := yesterday
		if id == "bravo" {
			want = yesterdayOf(dayOf(yesterday))
		}
		if chain := chains[id]; len(chain) == 0 || chain[len(chain)-1] != want {
			t.Fatalf("%s rests on its page with the chain of the parts of %v, want a chain to %s's", id, chain, want)
		}
	}
	tests := []struct {
		name    string
		running []status.Session
	}{
		{name: "the router listing the sessions", running: n.running},
		{name: "none listing them"},
	}
	for _, tt := range tests {
		for _, id := range ids {
			for _, given := range []string{id, id[:2]} {
				t.Run(fmt.Sprintf("%s, %s named as %s", tt.name, id, given), func(t *testing.T) {
					l := takingDates(n.follower(DigestVersion))

					got := n.printed(l, given, tt.running, Stream{})

					if dates, want := l.datesRead(), []string{yesterday, n.today.Date}; !slices.Equal(dates, want) {
						t.Errorf("the verb read the lines of %v, want those of %v", dates, want)
					}
					if want := map[string][]string{id: chains[id]}; !reflect.DeepEqual(l.parts, want) {
						t.Errorf("the verb's read gave the chains of parts %v, want %s's alone, %v", l.parts, id, want)
					}
					if want := n.printed(n.follower(DigestVersion+1), given, tt.running, Stream{}); want.Session != id || !reflect.DeepEqual(got, want) || !pointed(want) {
						t.Errorf("over digests, the verb shows\n%+v\nwant, as read raw, %s's, its points among it\n%+v", got, id, want)
					}
				})
			}
		}
	}
}

func TestAPageReadWholeAfterARefusedRestoreTakesEveryDaysAnswers(t *testing.T) {
	n := newNineDays(t, []string{"a", "b", "c"})
	var last ledger.Line
	for _, l := range n.chain.lines {
		if l.Session == "a" && l.At.Before(n.today.Start) && l.At.After(last.At) {
			last = l
		}
	}
	sent := last.At.Add(-time.Minute)
	if n.now.Sub(sent) > pinnedFor {
		t.Fatalf("a's last request of the day before arrived at %v, too long before %v for one sent before it to pin it", last.At, n.now)
	}
	pinned := Told{
		Request: "pinned", Session: "a", Model: last.Model, Account: last.Account, Class: ledger.ClassMain, Prompt: "pinned",
		Sent: sent, Ended: sent.Add(time.Second), Heard: sent.Add(time.Second),
	}
	s := Stream{Requests: map[string]Told{pinned.Request: pinned}}
	tests := []struct {
		name string
		read func(l Ledger) shown
	}{
		{name: "the store's", read: func(l Ledger) shown { return n.stored(l, "a", false, s) }},
		{name: "as the watch opens it", read: func(l Ledger) shown { return n.opened(l, "a", s) }},
		{name: "the sessions verb's", read: func(l Ledger) shown { return shown{page: n.printed(l, "a", nil, s)} }},
		{name: "as HoldPage holds it", read: func(l Ledger) shown {
			page, _ := HoldPage("a", ReadSessions(l, nil, n.now, "a"), ledger.Pricing, 0, n.now).Page(PageLive{Unlisted: true, Stream: s, Now: n.now})
			return shown{page: page}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := takingDates(n.follower(DigestVersion))

			got := tt.read(l)

			if dates, every := l.datesRead(), dayfile.Span(n.first.Start, n.today.Start); !slices.Equal(dates, every) {
				t.Errorf("the page read the lines of %v, want those of every day, %v, as it's read again whole", dates, every)
			}
			if want := tt.read(n.follower(DigestVersion + 1)); !reflect.DeepEqual(got, want) || !pointed(want.page) {
				t.Errorf("over digests, the page shows\n%+v\nwant, as read raw, its points among it\n%+v", got, want)
			}
		})
	}
}

func TestAPagesPointsTakeInNoAnswerOfTheDaysThroughTheirBase(t *testing.T) {
	lines := daily(foldSonnet, foldSonnet, foldSonnet)
	base := dayOf(dateOn(1))
	end := endOfDay(base)
	folded := arrivedBefore(lines, end.time())
	f, err := foldedAsOf("s", ledger.SessionFrom{Lines: folded}, answersTaken(linesByDate(folded)), base)
	if err != nil {
		t.Fatal(err)
	}
	from := ledger.SessionFrom{Base: baseOf(base.Date, f.State), Parts: []ledger.SessionPart{{Date: base.Date, Part: f.Part, Times: f.Times}}}
	next := Today(end.time())
	restored, err := restoredFrom(from, ledger.Pricing, next, pageWhole)
	if err != nil {
		t.Fatal(err)
	}
	want, err := heldAsOf("s", from, nil, ledger.Pricing, next, end, true)
	if err != nil {
		t.Fatal(err)
	}
	for i, date := range []string{dateOn(0), dateOn(1)} {
		t.Run(date, func(t *testing.T) {
			again := lines[i]
			again.Request, again.At = "again", again.At.Add(time.Minute)
			if _, ok := restored.page.points.took(date, []answered{answeredOf(&lines[i], "s"), answeredOf(&again, "s")}, true, next); ok {
				t.Fatalf("the points take in %s's answers and one more of the session's own, want them refused", date)
			}

			got, err := heldAsOf("s", from, answersTaken(map[string][]ledger.Line{date: {lines[i], again}}), ledger.Pricing, next, end, true)

			if err != nil {
				t.Fatalf("resting on the state of %s, given %s's answers, held with error %v; want it held as on none", base.Date, date, err)
			}
			if !samePage(got.page, want.page) {
				t.Errorf("resting on the state of %s, given %s's answers, its page is\n%s\nwant it held as on none\n%s", base.Date, date, pageSaid(got.page), pageSaid(want.page))
			}
		})
	}
}

type heldOver struct {
	l     LedgerSessions
	page  HeldPage
	store HeldSessions
}

func heldOn(l LedgerSessions, id string, now time.Time) *heldOver {
	page := ReadPage(l, id, Stream{}, ledger.Pricing, 0, now)
	store := HoldSessions(ledger.Pricing).With(page.Found())
	return &heldOver{l: l, page: page.Joined(store), store: store}
}

func (h *heldOver) fed(t Taken, now time.Time) shown {
	h.store, _ = h.store.Fed(h.l, t, SessionsWanted{}.Paging(h.page, Stream{}), now)
	h.page, _ = h.page.On(Today(now).Date)
	h.page, _ = h.page.Held(h.store)
	built, _ := h.page.Build(PageLive{Unlisted: true, Now: now})
	return shownBy(built)
}

type ledgerTail struct {
	l    Ledger
	mark ledger.Mark
	day  string
	read PoolRead
}

func (t *ledgerTail) at(now time.Time) Taken {
	gained, mark, _ := t.l.Today(t.mark)
	today := Today(now).Date
	days := make(map[string][]ledger.Held)
	for date := t.day; date < today; date = nextDate(date) {
		days[date] = t.l.Day(date)
	}
	t.mark, t.day = mark, today
	return t.read.Took(gained, days)
}

func TestAPageHeldAcrossFeedsOverDigestsIsThePageHeldRaw(t *testing.T) {
	n := newNineDays(t, []string{"a", "b", "c"})
	at := n.now
	clock := func() time.Time { return at }
	raw := ledger.NewFollower(n.chain.state, clock, ledger.CapsOf(nil, nil), DigestVersion+1, quiet)
	based := heldOn(ledger.NewFollower(n.chain.state, clock, ledger.CapsOf(nil, nil), DigestVersion, quiet), "a", at)
	held := heldOn(raw, "a", at)
	tail := &ledgerTail{l: raw, day: n.today.Date}
	asked := n.chain.lines[slices.IndexFunc(n.chain.lines, func(l ledger.Line) bool { return l.Session == "a" })]
	r := rand.New(rand.NewPCG(9, 10))
	tomorrow := dayfile.DayStart(n.today.Start, 1)
	moments := []time.Time{
		n.now.Add(30 * time.Minute), n.today.Start.Add(12 * time.Hour), tomorrow.Add(-time.Minute), tomorrow.Add(time.Minute),
		tomorrow.Add(59 * time.Minute), tomorrow.Add(90 * time.Minute),
	}
	for i, moment := range moments {
		l := asked
		l.Request, l.At, l.TotalMS = fmt.Sprintf("held-%d", i), moment.Add(-2*time.Minute), 3000
		limitedOf(&l, r, time.Time{})
		n.chain.file(dayfile.DateOf(l.At), l)
		at, n.chain.at = moment, moment
		n.chain.ledger.SummariseEnded(at)
		n.chain.ledger.DigestEnded(t.Context(), at)
		taken := tail.at(at)

		got, want := based.fed(taken, at), held.fed(taken, at)

		if !reflect.DeepEqual(got, want) || !pointed(want.page) {
			t.Errorf("at %v, over digests, the page held shows\n%+v\nwant, as held raw, its points among it\n%+v", at, got, want)
		}
	}
	if _, built := n.chain.digests.handed[n.today.Date]; !built {
		t.Errorf("%s isn't digested by %v", n.today.Date, at)
	}
}

func givenTwiceRun(again int) []ledger.Line {
	reset := strconv.FormatInt(time.Date(2026, 10, 12, 10, 0, 0, 0, time.Local).Unix(), 10)
	line := func(request, session string, at time.Time, usage int, used string) ledger.Line {
		l := ledger.Line{
			Request: request, At: at.UTC(), Kind: ledger.KindMessage, Session: session, Model: foldOpus, Account: "work", Reason: "sticky",
			Status: 200, Attempts: 1, TotalMS: 3000, Class: ledger.ClassMain, Prompt: "p", Usage: json.RawMessage(foldUsages[usage]),
		}
		if used != "" {
			l.Limits = map[string]string{"7d-utilization": used, "7d-reset": reset}
		}
		return l
	}
	first, second := time.Date(2026, 10, 7, 12, 0, 0, 0, time.Local), time.Date(2026, 10, 8, 12, 0, 0, 0, time.Local)
	idless := line("", "s", second, 4, "")
	twice := func(usage int) ledger.Line { return line("r1", "s", second.Add(10*time.Minute), usage, "") }
	return []ledger.Line{
		line("o0", "o", first.Add(-time.Hour), 7, ""), line("r0", "s", first, 7, "0.05"),
		idless, idless, twice(5), twice(again), line("o1", "o", second.Add(20*time.Minute), 5, "0.95"),
	}
}

var givenTwiceCopies = []struct {
	name  string
	usage int
}{
	{name: "its copies alike", usage: 5},
	{name: "its second copy saying other tokens", usage: 2},
}

func (c *digestChain) followerOf(version int) *ledger.Follower {
	return ledger.NewFollower(c.state, func() time.Time { return c.at }, ledger.CapsOf(nil, nil), version, quiet)
}

func TestAPageOverDigestsCountsLinesGivenTwiceAsReadRaw(t *testing.T) {
	third := dayOf(dateOn(2)).Start
	moments := []struct {
		name  string
		now   time.Time
		chain []string
	}{
		{name: "resting on the first day's state", now: third.Add(-time.Minute), chain: []string{dateOn(0)}},
		{name: "resting on the second day's state", now: third.Add(90 * time.Minute), chain: []string{dateOn(0), dateOn(1)}},
	}
	for _, copies := range givenTwiceCopies {
		c := newDigestChain(t, "lines given twice, "+copies.name, 0, givenTwiceRun(copies.usage))
		for _, m := range moments {
			c.by(m.now)
			for id, points := range map[string]int{"s": 58, "o": 32} {
				t.Run(fmt.Sprintf("%s, %s's page, %s", copies.name, id, m.name), func(t *testing.T) {
					c.checkGivenTwice(t, id, m.chain, points)
				})
			}
		}
	}
}

func (c *digestChain) checkGivenTwice(t *testing.T, id string, chain []string, points int) {
	t.Helper()
	based := takingDates(c.followerOf(DigestVersion))
	opened := func(l LedgerSessions) shown {
		built, _ := ReadPage(l, id, Stream{}, ledger.Pricing, 0, c.at).Build(PageLive{Unlisted: true, Now: c.at})
		return shownBy(built)
	}

	got, want := opened(based), opened(c.followerOf(DigestVersion+1))

	if rested := based.parts[id]; !slices.Equal(rested, chain) || slices.Contains(based.datesRead(), dateOn(0)) {
		t.Fatalf("over digests, the page rested on the chain of parts %v, reading the lines of %v; want it resting on %v, reading none of %s's",
			rested, based.datesRead(), chain, dateOn(0))
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("over digests, the page shows\n%+v\nwant, as read raw\n%+v", got, want)
	}
	if accounts := want.page.Accounts; len(accounts) != 1 || accounts[0].Points["7d"] != points {
		t.Errorf("read raw, the page's accounts are %+v; want work's alone, %d points of its week", accounts, points)
	}
}
