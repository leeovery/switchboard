package dashboard

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/status/statustest"
	"github.com/leeovery/switchboard/internal/views"
)

func TestROUTINGTheCardAndCOMINGUPAgreeWithTheMomentAtEachHardMoment(t *testing.T) {
	for _, hm := range statustest.HardMoments(claudeLike) {
		t.Run(hm.Name, func(t *testing.T) {
			f := frameOf(160, 40)
			m := f.Moment(hm.Doc, hm.Now)
			checkROUTINGAgrees(t, m, f.routingTableOf(hm.Doc, hm.Now))
			checkCardAgrees(t, m, RoutingRows(m, nil, views.Stream{}))
			checkCOMINGUPAgrees(t, m, f.upcoming(hm.Doc, hm.Now))
			if said := f.quiet(m) != nil; said != (m.Routed || m.Probed) {
				t.Errorf("LATELY says why it's quiet: %v; want %v, as the document was read from the router or by probing", said, !said)
			}
		})
	}
}

var heldFromEvery = []status.RoutingKind{status.RoutingTokenless, status.RoutingLimited, status.RoutingLapsed, status.RoutingRefused}

func checkROUTINGAgrees(t *testing.T, m status.Moment, table routingTable) {
	t.Helper()
	if len(table.accounts) != len(m.Accounts) {
		t.Fatalf("ROUTING has %d accounts, want %d", len(table.accounts), len(m.Accounts))
	}
	pooled := slices.DeleteFunc(slices.Clone(m.Accounts), func(a status.AccountNow) bool { return !a.InPool })
	if want := status.CountStates(pooled); !slices.Equal(table.states, want) {
		t.Errorf("ROUTING counts the pool's states as %+v, want its accounts', %+v", table.states, want)
	}
	for i, a := range m.Accounts {
		r := table.accounts[i]
		if !reflect.DeepEqual(r.standing, a.Routing) {
			t.Errorf("%s: ROUTING says %q, want the moment's %q", a.ID, r.standing, a.Routing)
		}
		words := standingWords(r.standing, false, 200)
		red, wantRed := words[0].ink == errorInk, !a.TokenSet || limited(a) || a.TokenRefused || a.RefusedRead != 0 || !a.Read && a.Error != ""
		if red != wantRed {
			t.Errorf("%s: ROUTING says %q in red: %v; want %v", a.ID, words.plain(), red, wantRed)
		}
		comesHere := strings.Contains(words.plain(), "new sessions come here")
		open := r.standing.Kind == status.RoutingOpen || r.standing.Kind == status.RoutingNext
		if comesHere && !a.Next || a.Next && open && len(m.Accounts) > 1 && !comesHere {
			t.Errorf("%s: ROUTING says new sessions come here: %v; ▲ marks it: %v", a.ID, comesHere, a.Next)
		}
		if r.pinned != a.Pinned || r.faded != a.OutOfPool {
			t.Errorf("%s: ROUTING has it pinned %v, faded %v; want %v, %v", a.ID, r.pinned, r.faded, a.Pinned, a.OutOfPool)
		}
	}
	sessions, sent := 0, 0
	for i, a := range m.Accounts {
		if a.InPool {
			sessions, sent = sessions+table.accounts[i].sessions, sent+len(table.accounts[i].trace.Sent)
		}
	}
	if table.poolSessions != sessions || len(table.poolTrace.Sent) != sent {
		t.Errorf("ROUTING's pool has %d sessions and %d requests, want its accounts' %d and %d", table.poolSessions, len(table.poolTrace.Sent), sessions, sent)
	}
}

func checkCardAgrees(t *testing.T, m status.Moment, rows []RoutingRow) {
	t.Helper()
	if len(rows) != len(m.Accounts)+1 {
		t.Fatalf("the card has %d rows, want auto's and %d accounts'", len(rows), len(m.Accounts))
	}
	for i, a := range m.Accounts {
		row, kind := rows[i+1], a.Routing.Kind
		held := slices.Contains(heldFromEvery, kind)
		if closedRed := !row.Open && !row.Capped; closedRed != held || row.Pickable == held {
			t.Errorf("%s: the card closes it in red: %v, picks it: %v; ROUTING says it's %q", a.ID, closedRed, row.Pickable, a.Routing)
		}
		if row.Capped != (kind == status.RoutingCapped) {
			t.Errorf("%s: the card closes it by its cap: %v; ROUTING says it's %q", a.ID, row.Capped, a.Routing)
		}
		session, _ := a.Window(claudeLike.Started)
		want := Figure{Used: session.Used, Read: true, Stale: session.Kind == status.WindowStale}
		if session.Kind == status.WindowTokenless || session.Kind == status.WindowUnread || session.Without() {
			want = Figure{None: session.Without()}
		}
		if got, _ := cardFigure(row, claudeLike.Started); got != want {
			t.Errorf("%s: the card's 5-hour figure is %+v, want %+v", a.ID, got, want)
		}
	}
}

func checkCOMINGUPAgrees(t *testing.T, m status.Moment, things []happening) {
	t.Helper()
	if len(things) != len(m.ComingUp) {
		t.Fatalf("COMING UP says %d things, want the moment's %d", len(things), len(m.ComingUp))
	}
	for i, u := range m.ComingUp {
		if h := things[i]; !h.at.Equal(u.At) || !h.at.After(m.Now) || h.runsOut != (u.Kind == status.UpcomingRunsOut) {
			t.Errorf("COMING UP's %d is at %v, running out %v; want %v, after %v, running out %v", i, h.at, h.runsOut, u.At, m.Now, u.Kind == status.UpcomingRunsOut)
		}
	}
}
