package dashboard

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/theme"
	"github.com/leeovery/switchboard/internal/views"
	"github.com/leeovery/switchboard/internal/views/viewstest"
)

const (
	id1F9A = "1f9a3b7c-5d2e-4f80-9a6b-c4d1e2f3a5b6"
	id6C2E = "6c2e8d4f-1a3b-4c5d-8e9f-0a1b2c3d4e5f"
	id0D4B = "0d4b7e2a-9c1f-4a3d-b5e6-7f8a9b0c1d2e"
	idB7E5 = "b7e51c3d-2f4a-4b6c-8d9e-0f1a2b3c4d5e"
	id93FA = "93fa4e6b-7c8d-4e9f-a0b1-c2d3e4f5a6b7"
	id4AE8 = "4ae80b1c-3d5e-4f6a-9b7c-8d9e0f1a2b3c"
	idC0D1 = "c0d1e2f3-4a5b-4c6d-8e7f-9a0b1c2d3e4f"
	idF3B1 = "f3b1a2c3-d4e5-4f6a-8b7c-9d0e1f2a3b4c"
)

// from is the account a move brought the call from, "" if none did.
func boardCall(session, account, dir string, a views.Activity, from string) views.Call {
	return views.Call{Account: account, Session: session, Family: "opus", Activity: a, Dir: dir, From: from}
}

func idleSince(at time.Time) views.Activity {
	return views.Activity{Since: at, LastSeen: at}
}

func inFlight(d views.Doing, sent time.Time, status int) views.Activity {
	return views.Activity{Doing: d, Since: sent, LastSeen: sent, Status: status}
}

func lastKnown(a views.Activity) views.Activity {
	a.Stale = true
	return a
}

type boardLook struct {
	calls []views.Call
	stubs map[string]int
}

func boardOf(looks ...boardLook) SessionsShown {
	var s SessionsShown
	for _, look := range looks {
		s.Patched = views.Patch(s.Patched, look.calls, look.stubs)
		s.Calls = look.calls
	}
	return s
}

func atClock(hour, minute, second int) time.Time {
	return time.Date(2026, 10, 1, hour, minute, second, 0, time.UTC)
}

func sceneCalls() []views.Call {
	return []views.Call{
		boardCall(id41E0, "personal", "~/Code/docs", idleSince(routedAt.Add(-34*time.Second)), ""),
		boardCall(id9C2E, "personal", "~/Code/website", idleSince(atClock(14, 33, 7)), ""),
		boardCall(idC61B, "side", "~/Code/mobile", inFlight(views.Answering, atClock(14, 41, 50), 0), ""),
		boardCall(idD28C, "side", "~/Code/switchboard", inFlight(views.Asking, atClock(14, 42, 5), 0), "work"),
		boardCall(id7F3A, "side", "~/Code/api", inFlight(views.Answering, atClock(14, 41, 58), 0), "work"),
		boardCall(idDB8A, "side", "~/Code/infra", idleSince(routedAt.Add(-50*time.Second)), "work"),
	}
}

func readAt(at time.Time) func(*status.Document) {
	return func(d *status.Document) {
		d.GeneratedAt = at
		for i := range d.Accounts {
			d.Accounts[i].FetchedAt = at.Add(-time.Minute)
		}
		rate := 0.34 / time.Date(2026, 10, 3, 6, 0, 30, 0, time.UTC).Sub(at).Hours()
		account("personal", func(a *status.Account) { a.Rates[0].Rate, a.Rates[0].Fast = rate, rate })(d)
		d.Demand = viewstest.DemandOf(d.Accounts)
	}
}

func personalAtItsLimit(reached, until time.Time, moved int) func(*status.Document) {
	return atItsLimit("personal", "side", reached, until, moved)
}

func atItsLimit(id, to string, reached, until time.Time, moved int) func(*status.Document) {
	return func(d *status.Document) {
		limit := 12 + len(d.Events)
		account(id, func(a *status.Account) {
			a.Windows[0] = quota.Window{Key: "5h", Label: "Session", Utilization: 1, Status: quota.StatusRejected, ResetsAt: until}
			a.Limit = status.Limit{ID: limit, Windows: []string{"5h"}, Until: until}
		})(d)
		d.Events = append(d.Events, status.Event{
			ID: 7 + len(d.Events), At: reached, Kind: status.EventLimit, Account: id, Windows: []string{"5h"}, To: to, Until: until, Count: moved, Limit: limit,
		})
	}
}

func sidesSession(used float64) func(*status.Document) {
	return account("side", func(a *status.Account) { a.Windows[0].Utilization = used })
}

func limitWorld(at time.Time, moved int) status.Document {
	return usageWorld(readAt(at), personalAtItsLimit(atClock(16, 5, 41), atClock(16, 30, 0), moved), sidesSession(0.31))
}

func at1605(doing41E0 views.Activity) []views.Call {
	return []views.Call{
		boardCall(id41E0, "personal", "~/Code/docs", doing41E0, ""),
		boardCall(id9C2E, "personal", "~/Code/website", idleSince(atClock(15, 52, 30)), ""),
		boardCall(idC61B, "side", "~/Code/mobile", inFlight(views.Answering, atClock(16, 5, 30), 0), ""),
		boardCall(idD28C, "side", "~/Code/switchboard", idleSince(atClock(16, 5, 36)), "work"),
		boardCall(idDB8A, "side", "~/Code/infra", idleSince(atClock(16, 4, 55)), "work"),
		boardCall(id7F3A, "side", "~/Code/api", idleSince(atClock(16, 3, 12)), "work"),
	}
}

func pinnedWorld() status.Document {
	return usageWorld(usagePinned("personal", "side"), func(d *status.Document) { d.Best = "side" },
		personalAtItsLimit(atClock(14, 12, 0), atClock(15, 54, 0), 2))
}

func pinnedCalls() []views.Call {
	calls := sceneCalls()
	for i := range calls {
		calls[i].Account = "side"
	}
	calls[0].From, calls[1].From, calls[4].From = "personal", "personal", ""
	return calls
}

func pacedAccount(id string, used float64, cell int, weekUsed float64, weekCell int) status.Account {
	const tenBar = 22
	resets := func(cell int, length time.Duration) time.Time {
		return routedAt.Add(time.Duration((1 - float64(cell)/tenBar) * float64(length)))
	}
	return usageAccount(id, used, resets(cell, 5*time.Hour), weekUsed, 0, resets(weekCell, 7*24*time.Hour))
}

func boardOfTen() status.Document {
	runsOut, since := atClock(16, 5, 0), routedAt.Add(-30*time.Minute)
	lab := pacedAccount("lab", 0.71, 14, 0.58, 11)
	rate := (1 - 0.71) / runsOut.Sub(routedAt).Hours()
	lab.Rates = []status.Rate{{Window: "5h", Rate: rate, Since: since}}
	lab.Pressure = status.Pressure{Window: "5h", Rate: rate, Recent: true, Since: since, RunsOut: runsOut, Under: true}
	team := pacedAccount("team", 1, 15, 0.83, 13)
	team.Windows[0] = quota.Window{Key: "5h", Label: "Session", Utilization: 1, Status: quota.StatusRejected, ResetsAt: atClock(15, 30, 0)}
	team.Limit = status.Limit{Windows: []string{"5h"}, Until: atClock(15, 30, 0)}
	more := []status.Account{
		pacedAccount("client", 0.52, 9, 0.47, 13), pacedAccount("spare", 0.04, 1, 0.05, 7), lab, team,
		pacedAccount("extra", 0.22, 8, 0.12, 4), pacedAccount("ops", 0.06, 3, 0.29, 10), pacedAccount("studio", 0.33, 12, 0.41, 8),
	}
	return usageWorld(func(d *status.Document) { d.Accounts = append(d.Accounts, more...) })
}

func tenCalls() []views.Call {
	idle := func(id, account, dir string, ago time.Duration) views.Call {
		return boardCall(id, account, dir, idleSince(routedAt.Add(-ago)), "")
	}
	return append(sceneCalls(),
		idle(id1F9A, "client", "~/Code/billing", 2*time.Minute), idle(id6C2E, "client", "~/Code/ios-app", 14*time.Minute),
		idle(id0D4B, "client", "~/Code/scraper", 41*time.Second), idle(idB7E5, "lab", "~/Code/notebooks", 6*time.Minute),
		idle(id93FA, "lab", "~/Code/evals", time.Minute), idle(id4AE8, "extra", "~/Code/blog", 22*time.Minute),
		idle(idC0D1, "studio", "~/Code/design", 3*time.Minute), idle(idF3B1, "studio", "~/Code/site-v2", 8*time.Second),
	)
}

var streamingOn = Call{Doing: Streaming, Shimmer: 2}

func askingOn(head, last int) Call {
	return Call{Doing: Asking, Pulsing: true, Pulse: Pulse{Along: float64(head) / float64(last)}}
}

func sceneTraffic() Traffic {
	return Traffic{Calls: map[Plug]Call{
		{Session: idC61B, Account: "side"}: streamingOn,
		{Session: id7F3A, Account: "side"}: streamingOn,
		{Session: idD28C, Account: "side"}: askingOn(24, 49),
	}}
}

func boardFrame(width, height int, look Look, board SessionsShown, traffic Traffic) Frame {
	return Frame{Width: width, Height: height, Look: look, View: Sessions, Policy: claudeLike, SessionsTab: board, Traffic: traffic}
}

func sceneFrame(width, height int, look Look) Frame {
	return boardFrame(width, height, look, boardOf(boardLook{calls: sceneCalls()}), sceneTraffic())
}

func textFrom(c *canvas, x, end, y int) string {
	var b strings.Builder
	for i := x; i < end; i++ {
		b.WriteString(c.at(i, y).glyph)
	}
	return b.String()
}

func TestTheSwitchboardOfNoAccountsDrawsNoKey(t *testing.T) {
	doc := routerDoc("", 0)
	for _, width := range []int{160, 120} {
		f := boardFrame(width, 37, Look{}, boardOf(boardLook{}), Traffic{})
		rows := textOf(f.Draw(doc, routedAt))
		if slices.ContainsFunc(rows, func(row string) bool { return strings.Contains(row, "even pace") }) {
			t.Errorf("at %d columns, the Switchboard of no accounts reads\n%s\nwant no key", width, strings.Join(rows, "\n"))
		}
	}
}

func TestACallSaysItsSessionWhatItsDoingAndWhereItCameFrom(t *testing.T) {
	sent := routedAt.Add(-2 * time.Second)
	tests := []struct {
		name          string
		call          views.Call
		session, said string
		from          string
		id, doing     ink
	}{
		{
			name: "asking, moved from work", call: boardCall(idD28C, "side", "~/Code/switchboard", inFlight(views.Asking, sent, 0), "work"),
			session: "d28c switchboard", said: "↑ asking", from: "▸ from work", id: titleInk, doing: keyInk,
		},
		{
			name: "answering", call: boardCall(idC61B, "side", "~/Code/mobile", inFlight(views.Answering, sent, 0), ""),
			session: "c61b mobile", said: "↓ answering", id: titleInk, doing: keyInk,
		},
		{
			name: "refused, a 403, its id still bold", call: boardCall(idC61B, "side", "~/Code/mobile", inFlight(views.Refused, sent, 403), ""),
			session: "c61b mobile", said: "✕ 403", id: titleInk, doing: exhaustedInk,
		},
		{
			name: "throttled, sent again on its account, its id bold", call: boardCall(idC61B, "side", "~/Code/mobile", inFlight(views.Throttled, sent, 429), ""),
			session: "c61b mobile", said: "… 429", id: titleInk, doing: dimInk,
		},
		{
			name:    "answering as last known, the router not answering: as it was, in text.subtle, its id at rest",
			call:    boardCall(idC61B, "side", "~/Code/mobile", lastKnown(inFlight(views.Answering, sent, 0)), ""),
			session: "c61b mobile", said: "↓ answering", id: mutedInk, doing: dimInk,
		},
		{
			name:    "asking as last known: as it was, in text.subtle, its id at rest",
			call:    boardCall(idC61B, "side", "~/Code/mobile", lastKnown(inFlight(views.Asking, sent, 0)), ""),
			session: "c61b mobile", said: "↑ asking", id: mutedInk, doing: dimInk,
		},
		{
			name:    "throttled as last known: as it was, in text.subtle, its id at rest",
			call:    boardCall(idC61B, "side", "~/Code/mobile", lastKnown(inFlight(views.Throttled, sent, 429)), ""),
			session: "c61b mobile", said: "… 429", id: mutedInk, doing: dimInk,
		},
		{
			name:    "refused as last known: as it was, in text.subtle, its id at rest",
			call:    boardCall(idC61B, "side", "~/Code/mobile", lastKnown(inFlight(views.Refused, sent, 429)), ""),
			session: "c61b mobile", said: "✕ 429", id: mutedInk, doing: dimInk,
		},
		{
			name: "idle, as the dashboard writes spans", call: boardCall(id9C2E, "side", "~/Code/website", idleSince(routedAt.Add(-65*time.Second)), ""),
			session: "9c2e website", said: "idle 1m", id: mutedInk, doing: faintInk,
		},
		{
			name: "idle under a minute, in seconds", call: boardCall(id9C2E, "side", "~/Code/website", idleSince(routedAt.Add(-34*time.Second)), ""),
			session: "9c2e website", said: "idle 34s", id: mutedInk, doing: faintInk,
		},
		{
			name: "no directory: the id alone", call: boardCall(id9C2E, "side", "", idleSince(routedAt.Add(-34*time.Second)), ""),
			session: "9c2e", said: "idle 34s", id: mutedInk, doing: faintInk,
		},
		{
			name: "a long directory and account, each cut with …", call: boardCall(id9C2E, "side", "~/Code/notebooks-archive-of-the-lab", idleSince(routedAt.Add(-34*time.Second)), "personal-2"),
			session: "9c2e notebooks-archive-of-th…", said: "idle 34s", from: "▸ from persona…", id: mutedInk, doing: faintInk,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := boardFrame(160, 37, Look{}, boardOf(boardLook{calls: []views.Call{tt.call}}), Traffic{})
			doc := usageWorld()
			k := f.switchboardLaid(doc, routedAt).columns
			c := f.page(doc, routedAt)
			for _, part := range []struct {
				what      string
				from, end int
				want      string
			}{
				{"its session", k.id, k.doing, tt.session},
				{"what it's doing", k.doing, k.from, tt.said},
				{"where it came from", k.from, k.plug, tt.from},
			} {
				if got := strings.TrimRight(textFrom(c, part.from, part.end, 6), " "); got != part.want {
					t.Errorf("%s, from %d, reads %q, want %q", part.what, part.from, got, part.want)
				}
			}
			if got := c.at(k.plug, 6).glyph; got != plugGlyph {
				t.Errorf("its plug, at %d, is %q, want %s", k.plug, got, plugGlyph)
			}
			if got, want := c.at(k.plug+1, 6).ink, cordInk(tt.id == titleInk); got != want {
				t.Errorf("its cord is in %+v, want %+v, lit while its id is bold, else at rest", got, want)
			}
			for _, at := range []struct {
				what string
				x    int
				want ink
			}{{"its id", k.id, tt.id}, {"what it's doing", k.doing, tt.doing}} {
				if got := c.at(at.x, 6).ink; got != at.want {
					t.Errorf("%s, at %d, is in %+v, want %+v", at.what, at.x, got, at.want)
				}
			}
			if dir := c.at(5, 6); dir.glyph != " " && dir.ink != mutedInk {
				t.Errorf("its directory, at 5, is in %+v, want text.muted", dir.ink)
			}
			if tt.from == "" {
				return
			}
			for x, want := range map[int]ink{k.from: keyMarkInk, k.from + 2: mutedInk, k.from + 7: secondaryInk} {
				if got := c.at(x, 6).ink; got != want {
					t.Errorf("where it came from, at %d, is in %+v, want %+v", x, got, want)
				}
			}
		})
	}
}

func TestWithNoSessionRunningTheLinesStandAlone(t *testing.T) {
	c := boardFrame(160, 37, Look{}, SessionsShown{}, Traffic{}).page(usageWorld(), routedAt)
	if got := rowOf(c, 6); !strings.HasPrefix(got, noSessionsRunning+strings.Repeat(" ", 65)+freeJack+" work") {
		t.Errorf("the view's first row reads %q, want %q, then work's line", got, noSessionsRunning)
	}
	if got := c.at(0, 6).ink; got != faintInk {
		t.Errorf("it's in %+v, want text.faint", got)
	}
	for row := 6; row < 28; row++ {
		if got := c.at(84, row).glyph; got != freeJack && got != " " {
			t.Errorf("row %d's jack is %q, want every jack free", row+1, got)
		}
	}
}

const (
	restingRow = 6
	workingRow = 9
	restingEnd = 15
)

func TestACordsColourSaysWhatsHappeningNeverWhichAccount(t *testing.T) {
	tests := []struct {
		name           string
		slug           string
		look           Look
		resting, works string
		turn           string
	}{
		{name: "a look that blends: the idle cord dimmed", slug: "nord", resting: "●━━━", works: "●━━━", turn: "┓"},
		{name: "a light theme: dimmed against its own canvas", slug: "tokyo-night-day", resting: "●━━━", works: "●━━━", turn: "┓"},
		{name: "the terminal's colours: the idle cord light", slug: theme.Terminal, resting: "●───", works: "●━━━", turn: "┐"},
		{name: "no colour: the idle cord light", resting: "●───", works: "●━━━", turn: "┐"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			look := NoColour()
			if tt.slug != "" {
				look = Screen(builtin(t, tt.slug))
			}
			f := boardFrame(160, 37, look, boardOf(boardLook{calls: sceneCalls()}), Traffic{})
			k := f.switchboardLaid(usageWorld(), routedAt).columns
			plug := k.plug
			c := f.page(usageWorld(), routedAt)
			for row, want := range map[int]string{restingRow: tt.resting, workingRow: tt.works} {
				if got := textFrom(c, plug, plug+4, row); got != want {
					t.Errorf("the cord on row %d reads %q, want %q", row+1, got, want)
				}
			}
			if got := textFrom(c, k.jacks-bendClear, k.jacks-bendClear+1, restingRow); got != tt.turn {
				t.Errorf("the idle cord turns down as %q, want %q", got, tt.turn)
			}
			for row, want := range map[int]ink{restingRow: cordInk(false), workingRow: cordInk(true)} {
				if got := c.at(plug+4, row).ink; got != want {
					t.Errorf("the cord on row %d is in %+v, want %+v", row+1, got, want)
				}
			}
			if got := c.at(k.jacks, restingEnd); got.glyph != pluggedJack || got.ink != cordInk(false) {
				t.Errorf("the idle cord's jack is %q in %+v, want %s in its cord's ink", got.glyph, got.ink, pluggedJack)
			}
			if tt.slug == "" || !look.blends() {
				return
			}
			dimmed, _ := look.Blend(builtin(t, tt.slug).Colour(theme.AccentKey), restingCord)
			if got := screenOf(t, c.rows(look))[restingRow][plug+4].fg; !got.near(shadeOf(dimmed)) {
				t.Errorf("the idle cord is %s, want accent.key %.2f of the way to the look's canvas, %s", got, restingCord, shadeOf(dimmed))
			}
		})
	}
}

func stubsOn(moved int) (Frame, status.Document) {
	doc := usageWorld(personalAtItsLimit(atClock(14, 12, 0), atClock(15, 54, 0), moved))
	board := boardOf(boardLook{stubs: map[string]int{"personal": moved}})
	return boardFrame(160, 37, Look{}, board, Traffic{}), doc
}

func TestStubsHangForEachSessionTheLimitMoved(t *testing.T) {
	for _, moved := range []int{1, 3, 8} {
		t.Run(strconv.Itoa(moved), func(t *testing.T) {
			f, doc := stubsOn(moved)
			c := f.page(doc, routedAt)
			personal, _ := f.switchboardLaid(doc, routedAt).line("personal")
			top := f.top() + personal.top
			for jack := range moved {
				want := "     " + strings.Repeat(hangingGlyph, stubCells) + freeJack
				if got := textFrom(c, 77, 85, top+jack); got != want {
					t.Errorf("jack %d reads %q, want %q", jack, got, want)
				}
				if got := c.at(83, top+jack).ink; got != errorInk {
					t.Errorf("stub %d is in %+v, want state.destructive", jack, got)
				}
			}
			if got := textFrom(c, 77, 85, top+max(moved, 6)); strings.TrimSpace(got) != "" {
				t.Errorf("the row under personal's line reads %q, want nothing hanging", got)
			}
		})
	}
}

func TestNoCordCrossesALimitsStub(t *testing.T) {
	t.Parallel()
	accounts := []string{"work", "personal", "side"}
	for i, limited := range accounts {
		others := slices.Delete(slices.Clone(accounts), i, i+1)
		for moved := 1; moved <= 6; moved++ {
			stubsClear(t, others, map[string]int{limited: moved})
		}
	}
	for i, open := range accounts {
		limited := slices.Delete(slices.Clone(accounts), i, i+1)
		for moved := 1; moved <= 3; moved++ {
			stubsClear(t, []string{open}, map[string]int{limited[0]: moved, limited[1]: 4 - moved})
		}
	}
}

func stubsClear(t *testing.T, open []string, stubs map[string]int) {
	t.Helper()
	t.Run(fmt.Sprintf("%v moved", stubs), func(t *testing.T) {
		t.Parallel()
		idle := idleSince(routedAt.Add(-time.Minute))
		var before, after []views.Call
		for j, to := range open {
			own := boardCall(fmt.Sprintf("%04x0000-5e55-4000-8000-000000000000", 0xa0+j), to, "~/Code/own", idle, "")
			before, after = append(before, own), append(after, own)
		}
		var limits []func(*status.Document)
		n := 0
		for _, limited := range slices.Sorted(maps.Keys(stubs)) {
			for range stubs[limited] {
				n++
				id := fmt.Sprintf("%04x0000-5e55-4000-8000-000000000000", n)
				before = append(before, boardCall(id, limited, "~/Code/moved", idle, ""))
				after = append(after, boardCall(id, open[n%len(open)], "~/Code/moved", idle, limited))
			}
			limits = append(limits, atItsLimit(limited, open[0], atClock(14, 12, 0), atClock(15, 54, 0), stubs[limited]))
		}
		doc := usageWorld(limits...)
		board := boardOf(boardLook{calls: before}, boardLook{calls: after, stubs: stubs})
		for _, height := range []int{60, 24} {
			for width := 100; width <= 220; width++ {
				f := boardFrame(width, height, Look{}, board, Traffic{})
				laid := f.switchboardLaid(doc, routedAt)
				if laid.lanes {
					continue
				}
				c := f.page(doc, routedAt)
				for limited, moved := range stubs {
					ln, _ := laid.line(limited)
					if len(ln.stubs) != moved {
						t.Fatalf("%v moved, at %d×%d: %s has %d stubs, want %d", stubs, width, height, limited, len(ln.stubs), moved)
					}
					for _, s := range ln.stubs {
						y, x := f.top()+s.row, laid.columns.jacks-stubCells
						hangs := y < height && c.at(x-1, y).glyph != hangingGlyph
						for k := range stubCells {
							hangs = hangs && c.at(x+k, y).glyph == hangingGlyph && c.at(x+k, y).ink == errorInk
						}
						if !hangs {
							t.Fatalf("%v moved, at %d×%d: %s's stub on row %d reads %q, want %d red cells of %s, clear of every cord", stubs, width, height, limited, y+1, textFrom(c, x-3, x+stubCells+1, y), stubCells, hangingGlyph)
						}
					}
				}
			}
		}
	})
}

// 7f3a keeps work's first jack, so d28c's cord crosses no row of work's but its
// own.
func letGo(look Look, traffic Traffic) Frame {
	stays := boardCall(id7F3A, "work", "~/Code/web", idleSince(routedAt.Add(-time.Minute)), "")
	before := []views.Call{stays, boardCall(idD28C, "work", "~/Code/api", idleSince(routedAt.Add(-time.Minute)), "")}
	after := []views.Call{stays, boardCall(idD28C, "side", "~/Code/api", inFlight(views.Asking, routedAt, 0), "work")}
	return boardFrame(160, 37, look, boardOf(boardLook{calls: before}, boardLook{calls: after}), traffic)
}

func TestALooseCordHangsFromTheJackItsSessionLeftFading(t *testing.T) {
	tests := []struct {
		name  string
		look  Look
		fade  float64
		hangs bool
	}{
		{name: "just let go", look: Screen(builtin(t, "nord")), fade: 0, hangs: true},
		{name: "fading", look: Screen(builtin(t, "nord")), fade: 0.6, hangs: true},
		{name: "faded", look: Screen(builtin(t, "nord")), fade: 1},
		{name: "no colour, before halfway", look: NoColour(), fade: 0.4, hangs: true},
		{name: "no colour, from halfway", look: NoColour(), fade: 0.5},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			loose := Loose{Session: idD28C, From: "work", Fade: tt.fade}
			c := letGo(tt.look, Traffic{Loose: []Loose{loose}}).page(usageWorld(), routedAt)
			want := strings.Repeat(" ", looseCells) + freeJack
			if tt.hangs {
				want = strings.Repeat(hangingGlyph, looseCells) + freeJack
			}
			if got := textFrom(c, 84-looseCells, 85, 7); got != want {
				t.Fatalf("work's second jack reads %q, want %q", got, want)
			}
			if !tt.hangs {
				return
			}
			k := dimInk
			k.fade = tt.fade
			if here := c.at(84-looseCells, 7); here.ink != k || !here.mark.Value().loose {
				t.Errorf("the loose cord is in %+v, marked %+v, want text.subtle faded %.1f, marked loose", here.ink, here.mark.Value(), tt.fade)
			}
		})
	}
}

func TestABentCordIsDrawnOverALooseCordItCrosses(t *testing.T) {
	idle := idleSince(routedAt.Add(-time.Minute))
	before := []views.Call{boardCall(id7F3A, "work", "~/Code/web", idle, ""), boardCall(idD28C, "work", "~/Code/api", idle, "")}
	after := []views.Call{boardCall(id7F3A, "personal", "~/Code/web", idle, "work"), boardCall(idD28C, "side", "~/Code/api", idle, "work")}
	loose := []Loose{{Session: id7F3A, From: "work", Fade: 0.3}, {Session: idD28C, From: "work", Fade: 0.3}}
	f := boardFrame(160, 37, Look{}, boardOf(boardLook{calls: before}, boardLook{calls: after}), Traffic{Loose: loose})
	jacks := f.switchboardLaid(usageWorld(), routedAt).columns.jacks
	c := f.page(usageWorld(), routedAt)
	for row, want := range map[int]string{6: "──────┐╌╌○", 7: "╌╌╌╌╌╌│╌╌○"} {
		if got := textFrom(c, jacks-looseCells, jacks+1, row); got != want {
			t.Errorf("work's jack on row %d reads %q, want %q", row+1, got, want)
		}
		if !c.at(jacks-1, row).mark.Value().loose {
			t.Errorf("row %d's loose cord past the bend isn't marked loose", row+1)
		}
	}
}

func TestTheCallChosenIsPickedOutOverItsOwnColumnsAlone(t *testing.T) {
	selection := hue{token: theme.BgSelection}
	for _, width := range []int{100, 129, 160, 200} {
		for _, chosen := range []Plug{{Session: idD28C, Account: "side"}, {Session: id7F3A, Account: "side"}} {
			f := sceneFrame(width, 37, Look{})
			f.SessionsTab.Chosen = chosen
			c := f.page(usageWorld(), routedAt)
			unchosen := sceneFrame(width, 37, Look{}).page(usageWorld(), routedAt)
			laid := f.switchboardLaid(usageWorld(), routedAt)
			i := slices.IndexFunc(laid.calls, func(lc laidCall) bool { return lc.session == chosen.Session })
			row, plug := f.top()+laid.calls[i].cord.from, laid.columns.plug
			for y := f.top(); y < f.top()+24; y++ {
				for x := range width {
					got, was := c.at(x, y), unchosen.at(x, y)
					if y == row && x < plug {
						was.ink.on = selection
					}
					if got.glyph != was.glyph || got.ink != was.ink {
						t.Fatalf("at %d, %s chosen, row %d, column %d is %q in %+v, want %q in %+v", width, status.ShownID(chosen.Session), y+1, x+1, got.glyph, got.ink, was.glyph, was.ink)
					}
				}
			}
		}
	}
}

func TestTheSwitchboardsCallsAreItsTargets(t *testing.T) {
	f := sceneFrame(160, 37, Look{})
	plug := f.switchboardLaid(usageWorld(), routedAt).columns.plug
	var got []Target
	for _, target := range f.Targets(usageWorld(), routedAt) {
		if target.On == OnSession {
			got = append(got, target)
		}
	}
	at := func(row int, session, account string) Target {
		return Target{Y: row, Width: plug + 1, On: OnSession, Session: session, Account: account}
	}
	want := []Target{
		at(6, id41E0, "personal"), at(7, id9C2E, "personal"),
		at(9, idC61B, "side"), at(10, idD28C, "side"), at(11, id7F3A, "side"), at(12, idDB8A, "side"),
	}
	if !slices.Equal(got, want) {
		t.Errorf("the calls' targets are\n%+v\nwant\n%+v", got, want)
	}
}

func TestWhatTravelsTheCordsDrawnMovesFrames(t *testing.T) {
	d28c, c61b := Plug{Session: idD28C, Account: "side"}, Plug{Session: idC61B, Account: "side"}
	tests := []struct {
		name    string
		traffic Traffic
		want    Motion
	}{
		{name: "nothing travelling", want: Motion{}},
		{name: "a pulse", traffic: Traffic{Calls: map[Plug]Call{d28c: askingOn(24, 49)}}, want: Motion{Smooth: true}},
		{name: "a shimmer", traffic: Traffic{Calls: map[Plug]Call{c61b: streamingOn}}, want: Motion{Shimmer: true}},
		{name: "a session the board doesn't draw", traffic: Traffic{Calls: map[Plug]Call{{Session: "gone", Account: "side"}: askingOn(1, 2)}}, want: Motion{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := boardFrame(160, 37, Look{}, boardOf(boardLook{calls: sceneCalls()}), tt.traffic)
			if got := f.Motion(usageWorld(), routedAt); got != tt.want {
				t.Errorf("Motion() = %+v, want %+v", got, tt.want)
			}
		})
	}
	t.Run("a cord let go, fading", func(t *testing.T) {
		f := letGo(Look{}, Traffic{Loose: []Loose{{Session: idD28C, From: "work", Fade: 0.3}}})
		if got := f.Motion(usageWorld(), routedAt); got != (Motion{Smooth: true}) {
			t.Errorf("Motion() = %+v, want it smooth", got)
		}
	})
}

func TestTheKeySitsOverTheKeyLineFromColumnZero(t *testing.T) {
	const pace = "┃ even pace: where you would be now, used evenly"
	const marks = "◆ primary    ▲ new sessions go here"
	for _, width := range []int{100, 110, 140, 160, 200} {
		for _, height := range []int{37, 24, 18} {
			t.Run(fmt.Sprintf("%dx%d", width, height), func(t *testing.T) {
				f := sceneFrame(width, height, Look{})
				laid := f.switchboardLaid(usageWorld(), routedAt)
				c := f.page(usageWorld(), routedAt)
				for i, want := range []string{pace, marks} {
					if got := rowOf(c, height-3+i); got != want {
						t.Errorf("row %d reads %q, want the key's %q", height-2+i, got, want)
					}
				}
				if f.top()+laid.keyAt != height-3 || laid.keyAt < laid.rows+boardKeyGap {
					t.Errorf("the key from row %d of the view, the lines' %d rows over it, want it from %d, two blank rows at the least over it", laid.keyAt, laid.rows, height-3-f.top())
				}
			})
		}
	}
}

func TestTheSwitchboardsBarsNeverDrawTheCap(t *testing.T) {
	for width := 52; width <= 220; width++ {
		for _, height := range []int{37, 18} {
			c := sceneFrame(width, height, Look{}).page(usageWorld(), routedAt)
			for y := range height {
				if row := rowOf(c, y); strings.Contains(row, capMark) {
					t.Fatalf("at %dx%d, row %d draws the cap's mark: %q", width, height, y+1, row)
				}
			}
		}
	}
}

func longNamed(d *status.Document) {
	long := map[string]string{"work": "work-team-plan", "personal": "personal-research", "side": "side-hustle-consulting"}
	for i := range d.Accounts {
		d.Accounts[i].Label = long[d.Accounts[i].ID]
	}
}

// 41e0's directory is 23 cells, d28c's 25, one over views.SessionDirMost, and
// 7f3a's 21. No call is on side.
func longCalls() []views.Call {
	idle := idleSince(routedAt.Add(-34 * time.Second))
	return []views.Call{
		boardCall(id41E0, "personal", "~/Code/infra-terraform-modules", idle, ""),
		boardCall(idD28C, "work", "~/Code/docs-site-getting-started", idle, "side"),
		boardCall(id7F3A, "work", "~/Code/api-gateway-limits", idle, "personal"),
	}
}

func TestACallsNamesAreWholeWhereTheyFit(t *testing.T) {
	tests := []struct {
		width int
		want  map[string]string
	}{
		{width: 220, want: map[string]string{
			"41e0": "41e0 infra-terraform-modules  idle 34s",
			"d28c": "d28c docs-site-getting-start… idle 34s     ▸ from side-hustle-consulting  ●",
			"7f3a": "7f3a api-gateway-limits       idle 34s     ▸ from personal-research       ●",
		}},
		{width: 160, want: map[string]string{
			"d28c": "d28c docs-site-getting-start… idle 34s     ▸ from side-hustle-consulting  ●",
			"7f3a": "7f3a api-gateway-limits       idle 34s     ▸ from personal-research       ●",
		}},
		{width: 138, want: map[string]string{
			"41e0": "41e0 infra-terraform-modules  idle 34s",
			"d28c": "d28c docs-site-getting-start… idle 34s     ▸ side-hustle-consulting  ●",
		}},
		{width: 108, want: map[string]string{
			"41e0": "41e0 infra-terrafo… idle 34s",
			"d28c": "d28c docs-site-get… idle 34s     ▸ side-…  ●",
			"7f3a": "7f3a api-gateway-l… idle 34s     ▸ perso…  ●",
		}},
		{width: 73, want: map[string]string{
			"41e0": "  41e0 infra-terraform-modules   idle 34s",
			"d28c": "  d28c docs-site-getting-start…  idle 34s     ▸ side-hustle-consulting",
			"7f3a": "  7f3a api-gateway-limits        idle 34s     ▸ personal-research",
		}},
		{width: 52, want: map[string]string{
			"41e0": "  41e0 infra-terraform-modul…  idle 34s",
			"d28c": "  d28c docs-site-getting-sta…  idle 34s     ▸ side-…",
		}},
	}
	doc := usageWorld(longNamed)
	for _, tt := range tests {
		t.Run(strconv.Itoa(tt.width), func(t *testing.T) {
			f := boardFrame(tt.width, 44, Look{}, boardOf(boardLook{calls: longCalls()}), Traffic{})
			rows := textOf(f.Draw(doc, routedAt))
			for id, want := range tt.want {
				i := slices.IndexFunc(rows, func(r string) bool { return strings.Contains(r, id+" ") })
				if i < 0 || !strings.HasPrefix(rows[i], want) {
					t.Errorf("%s's row reads\n%q\nwant it to start\n%q", id, rows[max(i, 0)], want)
				}
			}
		})
	}
}

func namedOf(cells int) func(*status.Document) {
	long := map[string]string{
		"work": "work-team-plan-ledger-ops", "personal": "personal-research-notes", "side": "side-hustle-consulting-co",
	}
	return func(d *status.Document) {
		for i := range d.Accounts {
			d.Accounts[i].Label = long[d.Accounts[i].ID][:cells]
		}
	}
}

func TestTheLinesNamesAndStateLeadsAreWholeWhereTheyFit(t *testing.T) {
	t.Parallel()
	const namesLeast = 14
	leads := []string{"● at its cap", "■ limit reached", "● open"}
	seen := map[string]bool{}
	for _, cells := range []int{8, 14, 22} {
		doc := usageWorld(namedOf(cells), personalAtItsLimit(atClock(14, 12, 0), atClock(15, 54, 0), 0))
		named := map[string]int{"work": cells + 4, "personal": cells + 6, "side": cells + 4}
		for width := 100; width <= 220; width++ {
			for _, height := range []int{44, 24, 15, 14} {
				f := boardFrame(width, height, Look{}, boardOf(boardLook{calls: longCalls()}), Traffic{})
				laid := f.switchboardLaid(doc, routedAt)
				row := width - laid.columns.lines
				if laid.step >= oneRowStep {
					row -= oneRowBar + afterBar
				}
				rows := textOf(f.Draw(doc, routedAt))
				text := strings.Join(rows, "\n")
				column := max(namesLeast, row-leastStanding)
				for _, a := range doc.Accounts {
					whole := named[a.ID] <= column
					seen[fmt.Sprintf("names whole %t", whole)] = true
					if namedWhole(rows, laid.columns.lines, a.Label) != whole {
						t.Fatalf("at %dx%d, step %d, names of %d, %d cells for name and words: %q whole %t, want %t", width, height, laid.step, cells, row, a.Label, !whole, whole)
					}
				}
				if row < namesLeast+leastStanding {
					continue
				}
				seen["leads whole"] = true
				for _, lead := range leads {
					if !strings.Contains(text, lead) {
						t.Fatalf("at %dx%d, step %d, names of %d, %d cells for name and words: %q cut, want it whole", width, height, laid.step, cells, row, lead)
					}
				}
			}
		}
	}
	if len(seen) != 3 {
		t.Errorf("the lines drawn %v, want names whole and cut, and leads whole", seen)
	}
}

func namedWhole(rows []string, x int, label string) bool {
	return slices.ContainsFunc(rows, func(r string) bool {
		cells := []rune(r)
		return len(cells) > x && strings.HasPrefix(string(cells[x:])+" ", label+" ")
	})
}

func columnsDrawn(f Frame, doc status.Document) boardColumns {
	laid := f.switchboardLaid(doc, routedAt)
	if laid.lanes {
		return boardColumns{callColumns: f.lanesOf(doc, routedAt, laid).calls}
	}
	return laid.columns
}

func TestTheSwitchboardsColumnsHoldStillAsCallsComeGoAndMove(t *testing.T) {
	doc := usageWorld(longNamed)
	arrives := boardCall(id9C2E, "personal", "~/Code/a-directory-named-at-great-length", idleSince(routedAt), "")
	side := boardCall(idC61B, "side", "~/Code/mobile", idleSince(routedAt), "")
	moves := longCalls()
	moves[0].From = "side"
	for _, width := range []int{52, 73, 108, 160, 220} {
		t.Run(strconv.Itoa(width), func(t *testing.T) {
			still := columnsDrawn(boardFrame(width, 44, Look{}, boardOf(boardLook{calls: longCalls()}), Traffic{}), doc)
			for what, calls := range map[string][]views.Call{
				"a call with a longer directory arrived": append(longCalls(), arrives),
				"a call arrived on side":                 append(longCalls(), side),
				"41e0 moved from side":                   moves,
				"7f3a gone":                              longCalls()[:2],
			} {
				f := boardFrame(width, 44, Look{}, boardOf(boardLook{calls: longCalls()}, boardLook{calls: calls}), Traffic{})
				if got := columnsDrawn(f, doc); got != still {
					t.Errorf("with %s, the columns are\n%+v\nwant\n%+v", what, got, still)
				}
			}
		})
	}
}

func TestTheFromColumnIsTheWidestNameWhereACallHasMovedElseNone(t *testing.T) {
	doc := usageWorld(longNamed)
	m := frameOf(160, 44).Moment(doc, routedAt)
	for _, tt := range []struct {
		what  string
		calls []views.Call
		want  int
	}{
		{what: "none moved", calls: longCalls()[:1], want: 0},
		{what: "d28c moved from side", calls: longCalls()[:2], want: 22},
		{what: "7f3a moved from personal", calls: longCalls()[2:], want: 22},
	} {
		f := boardFrame(160, 44, Look{}, boardOf(boardLook{calls: tt.calls}), Traffic{})
		if got := f.fromCells(m); got != tt.want {
			t.Errorf("with %s, the from column's natural is %d, want %d", tt.what, got, tt.want)
		}
		k := f.switchboardLaid(doc, routedAt).columns
		if plug := k.doing + callDoing + plugGap; tt.want == 0 && (k.account != 0 || k.plug != plug) {
			t.Errorf("with %s, the account takes %d cells and the plugs are at %d, want none and %d", tt.what, k.account, k.plug, plug)
		}
	}
}

func stripped(calls []views.Call) []views.Call {
	calls = slices.Clone(calls)
	for i := range calls {
		calls[i].From = ""
	}
	return calls
}

func onSide(n int) []views.Call {
	calls := make([]views.Call, n)
	for i := range calls {
		calls[i] = boardCall(fmt.Sprintf("s%03d-session", i), "side", "~/Code/api", idleSince(routedAt), "")
	}
	calls[0].From = "work"
	return calls
}

func TestTheBoardsBentCordsNeverTurnItToLanesOnAMove(t *testing.T) {
	worlds := []struct {
		name  string
		doc   status.Document
		calls []views.Call
	}{
		{name: "ten accounts", doc: boardOfTen(), calls: tenCalls()},
		{name: "names of 22 cells", doc: usageWorld(longNamed), calls: onSide(20)},
	}
	for _, w := range worlds {
		for _, width := range []int{120, 138, 140, 145, 160, 180} {
			still := boardFrame(width, 60, Look{}, boardOf(boardLook{calls: stripped(w.calls)}), Traffic{})
			moved := boardFrame(width, 60, Look{}, boardOf(boardLook{calls: w.calls}), Traffic{})
			if a, b := still.switchboardLaid(w.doc, routedAt).lanes, moved.switchboardLaid(w.doc, routedAt).lanes; a != b {
				t.Errorf("%s at %d: lanes %t with no call moved, %t with calls moved; want the same form", w.name, width, a, b)
			}
		}
	}
}

func TestTheBoardsFormNeverHangsOnAMove(t *testing.T) {
	doc := usageWorld(longNamed)
	moved, still := longCalls(), stripped(longCalls())
	for _, width := range []int{99, 100} {
		for what, calls := range map[string][]views.Call{"no call moved": still, "calls moved": moved} {
			f := boardFrame(width, 44, Look{}, boardOf(boardLook{calls: calls}), Traffic{})
			if lanes := f.switchboardLaid(doc, routedAt).lanes; lanes != (width < 100) {
				t.Errorf("at %d with %s, lanes %t, want %t", width, what, lanes, width < 100)
			}
		}
	}
}
