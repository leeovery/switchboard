package watch

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/views"
)

// Guards that an open page reads its session once, as it opens, resting on its state
// at the end of the day before, and its open turn once. It holds its session as the
// store does, no lines but its open turn's, and points of today and yesterday alone.
func TestThePageHoldsOnlyItsTurns(t *testing.T) {
	t.Parallel()
	midnight := dayfile.DayStart(guardStart, 1)
	begins, ends := midnight.Add(-time.Minute), midnight.Add(guardLateFor+time.Minute)
	closes := ends.Add(-30 * time.Second)
	g := &pageGuard{t: t, checks: []time.Time{midnight.Add(30 * time.Second), midnight.Add(guardLateFor), closes.Add(-2 * lookEvery)}}
	s := newSoak(t, soakSetup{start: begins, days: guardDays, pace: guardPace, guard: g})
	g.id = s.w.longest()
	s.show("session")
	if m := s.h.model; m.session == nil || m.session.shown.Loading || g.wholes != 1 || g.rested != 1 {
		t.Fatalf("the long session's page is open %t, its session read %d times, %d of them resting on its state at the end of the day before; want it "+
			"open, read once, resting on it", m.session != nil, g.wholes, g.rested)
	}
	s.schedule = append(s.schedule,
		soakAction{at: midnight.Add(-30 * time.Second), do: func() { s.keyed(tea.KeyPressMsg{Code: tea.KeyEnter}) }},
		soakAction{at: closes, do: func() { s.keyed(tea.KeyPressMsg{Code: tea.KeyEscape}) }},
	)
	s.runUntil(ends)
	g.judged()
	m := s.h.model
	switch {
	case m.session == nil:
		t.Fatal("the page closed, want it open to the end")
	case len(g.checks) > 0:
		t.Errorf("no read of the tail landed after %v to compare the page at", g.checks)
	case g.wholes != 1 || g.turns != 1 || g.fed == 0 || g.late == 0 || !g.opened || g.answers == 0:
		t.Errorf("the page's session was read %d times, a turn's lines %d, the store fed %d times, the day before read again %d, a turn compared open %t, "+
			"its points holding answers at %d reads; want the session read once, a turn's lines once, the store fed at each read of the tail, the day before "+
			"read again as the day turned, a turn compared, answers held", g.wholes, g.turns, g.fed, g.late, g.opened, g.answers)
	}
	if turn := reflect.ValueOf(m.session.held).FieldByName("turn"); m.session.shown.Open != 0 || !turn.IsNil() {
		t.Errorf("its turn closed, the page has turn %d open, holding its lines %t; want none open, none held", m.session.shown.Open, !turn.IsNil())
	}
}

// unjudged are the reads since one last landed. want is what the read of the tail
// under way wants of the store. rested counts the reads of the session alone that gave
// it resting on the day before's state.
type pageGuard struct {
	t        *testing.T
	s        *soak
	id       string
	unjudged []ledgerRead
	want     views.SessionsWanted
	checks   []time.Time
	wholes   int
	turns    int
	rested   int
	fed      int
	late     int
	opened   bool
	answers  int
}

func (g *pageGuard) reads(s *soak, l views.Ledger) views.Ledger {
	g.s = s
	return &countingLedger{Ledger: l, read: g.counted}
}

func (g *pageGuard) counted(r ledgerRead) {
	m := g.s.h.model
	switch r.method {
	case "Today":
		if f := m.heldFold(m.now()); f != nil {
			g.want = f.want
		}
	case "SessionsOf", "Sessions":
		if slices.Equal(r.asked, []string{g.id}) {
			g.wholes++
			if r.rests[g.id] == dayfile.DateOf(dayfile.DayStart(m.now(), -1)) {
				g.rested++
			}
		}
	case "Session":
		g.turns++
	}
	g.unjudged = append(g.unjudged, r)
}

func (g *pageGuard) took(msg tea.Msg, _ Model) {
	if msg, ok := msg.(tailedMsg); ok {
		g.tailed(msg)
	}
}

func (g *pageGuard) tailed(msg tailedMsg) {
	g.t.Helper()
	g.judged()
	if msg.held == nil || g.s.h.model.session == nil {
		return
	}
	g.fed++
	now := g.s.h.model.now()
	g.holds(now)
	if len(g.checks) > 0 && !now.Before(g.checks[0]) {
		g.sameAsOneRead(now)
		g.checks = g.checks[1:]
	}
}

// A day before today is read only as the day turns.
func (g *pageGuard) judged() {
	g.t.Helper()
	now := g.s.h.model.now()
	for _, r := range g.unjudged {
		switch r.method {
		case "Day":
			g.late++
			if r.asked[0] != dayfile.DateOf(dayfile.DayStart(now, -1)) || now.Sub(dayfile.DayStart(now, 0)) >= guardLateFor {
				g.t.Errorf("at %s the day %s was read again, want only the day before today, in the first %s of the day", now.Format(time.DateTime), r.asked[0],
					guardLateFor)
			}
		case "Sessions", "SessionsOf":
			readNoneBehind(g.t, r, now)
		}
	}
	g.unjudged = nil
}

func (g *pageGuard) holds(now time.Time) {
	g.t.Helper()
	m := g.s.h.model
	held := reflect.ValueOf(m.session.held)
	store := reflect.ValueOf(m.held).FieldByName("sessions").MapIndex(reflect.ValueOf(g.id))
	if !store.IsValid() || held.FieldByName("record").Pointer() != store.Pointer() {
		g.t.Errorf("at %s the page holds its session apart from the store's", now.Format(time.DateTime))
	}
	horizon := (&storeGuard{want: g.want}).horizonOf(g.id, now)
	past := 0
	for _, r := range g.s.w.filedFrom(horizon) {
		if busySession(r.g) == g.id {
			past++
		}
	}
	if open := held.FieldByName("record").Elem().FieldByName("open").Len(); open > past {
		g.t.Errorf("at %s the page holds %d of its requests open, more than the %d the world filed at or past %s", now.Format(time.DateTime), open, past,
			horizon.Format(time.DateTime))
	}
	if turn := held.FieldByName("turn"); m.session.shown.Open == 0 && !turn.IsNil() {
		g.t.Errorf("at %s the page holds the lines of a turn, none open", now.Format(time.DateTime))
	}
	dates, lines := pageHolds(m.session.held)
	if m.session.shown.Open == 0 && lines > 0 {
		g.t.Errorf("at %s the page holds %d lines of requests, no turn open", now.Format(time.DateTime), lines)
	}
	today, yesterday := views.Today(now).Date, dayfile.DateOf(dayfile.DayStart(now, -1))
	for date, n := range dates {
		if date != today && date != yesterday {
			g.t.Errorf("at %s the page's points hold %d answers of %s, want those of today and yesterday alone", now.Format(time.DateTime), n, date)
		}
	}
	if len(dates) > 0 {
		g.answers++
	}
}

// Answers are by the date they arrived on.
func pageHolds(h views.HeldPage) (map[string]int, int) {
	answers, lines := make(map[string]int), 0
	walked(h, func(v reflect.Value) bool {
		switch t := v.Type(); {
		case t == reflect.TypeFor[ledger.Line]():
			lines++
			return false
		case t.PkgPath() == viewsPkg && t.Name() == "answered":
			answers[dayfile.DateOf(time.Unix(v.FieldByName("flight").FieldByName("at").FieldByName("sec").Int(), 0))]++
		}
		return true
	})
	return answers, lines
}

func (g *pageGuard) sameAsOneRead(now time.Time) {
	g.t.Helper()
	m := g.s.h.model
	heldRaw(g.t, m, now)
	live := m.pageLive(g.id, now)
	live.Stream = live.Stream.Of(g.id)
	whole := views.ReadPage(g.s.follower, g.id, live.Stream, m.cfg.Prices, m.cfg.LedgerKeep, now)
	open := m.session.shown.Open
	if open != 0 {
		whole = whole.Opening(open, live)
		whole = whole.Turned(whole.ReadTurn(g.s.follower, live))
		g.opened = true
	}
	got, _ := m.session.held.Build(live)
	want, _ := whole.Build(live)
	got.Story.Sent, want.Story.Sent = views.SentAt(slices.Collect(got.Story.Sent.All())...), views.SentAt(slices.Collect(want.Story.Sent.All())...)
	if !reflect.DeepEqual(got, want) {
		gotJSON, _ := json.MarshalIndent(got, "", "  ")
		wantJSON, _ := json.MarshalIndent(want, "", "  ")
		g.t.Errorf("at %s the page fed read by read is\n%s\nwant the page read whole\n%s", now.Format(time.DateTime), gotJSON, wantJSON)
	}
}
