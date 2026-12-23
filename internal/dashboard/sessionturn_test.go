package dashboard

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

type turnRequest struct {
	hour, minute, second int
	model, account       string
	first, took          int
	read, written, out   int
	stop, tool           string
}

func (r turnRequest) line() views.LogLine {
	tenths := func(n int) *time.Duration {
		d := time.Duration(n) * time.Second / 10
		return &d
	}
	return views.LogLine{Row: views.RequestRow{
		Request: fmt.Sprintf("%02d%02d%02d", r.hour, r.minute, r.second),
		At:      time.Date(2026, 10, 1, r.hour, r.minute, r.second, 0, sessionNow.Location()),
		Session: moved().Page.Session, Model: r.model, Account: r.account, Status: 200,
		First: tenths(r.first), Took: tenths(r.took), Read: r.read, Written: r.written, Out: r.out, Metered: true,
		Stop: r.stop, Tool: r.tool, Mark: views.NoMark,
	}}
}

func turnOpened() *SessionShown {
	shown := moved()
	shown.Turn, shown.Open = 12, 12
	rows := []turnRequest{
		{14, 29, 4, opus, "work", 8, 112, 176_000, 2100, 1300, "tool_use", "Bash"},
		{14, 30, 42, opus, "work", 9, 124, 181_000, 2400, 1100, "tool_use", "Bash"},
		{14, 31, 13, opus, "side", 29, 146, 0, 182_000, 1200, "tool_use", "Bash"},
		{14, 31, 44, haiku, "side", 3, 6, 0, 0, 40, "end_turn", ""},
		{14, 31, 58, opus, "side", 11, 98, 182_000, 2600, 900, "tool_use", "Edit"},
	}
	for i := range 32 {
		rows = append(rows, turnRequest{14, 32 + i/6, i % 6 * 10, opus, "side", 10, 90, 183_000, 2000, 1000, "tool_use", "Read"})
	}
	for _, r := range rows {
		shown.Requests = append(shown.Requests, r.line())
	}
	move := &shown.Requests[2].Row
	move.Rewrote = true
	move.Routing = views.RoutingSaid{
		Words: status.RoutingWords(status.ReasonMovedOff+"work "+status.WhyReserve, status.Facts{From: "work", To: "side"}),
		From:  "work", Cost: worthOf(182).Amount,
	}
	return shown
}

func TestATurnOpenedLaysItsRowsOutUnderItsOwn(t *testing.T) {
	turn := func(i int) turnsRow { return turnsRow{kind: aTurn, index: i} }
	request := func(i int) turnsRow { return turnsRow{kind: openRequest, index: i} }
	heads, foot := turnsRow{kind: openHeads}, turnsRow{kind: openFoot}
	tests := []struct {
		name   string
		open   func(*SessionShown)
		height int
		want   []turnsRow
	}{
		{name: "none open", open: func(s *SessionShown) { s.Open = 0 }, height: 37, want: []turnsRow{turn(0), turn(1), turn(2)}},
		{name: "the second open, five shown of 37, as the rows under the three turns hold", height: 37, want: []turnsRow{
			turn(0), turn(1), heads, request(0), request(1), request(2), request(3), request(4), foot, turn(2),
		}},
		{name: "scrolled through to its last", open: func(s *SessionShown) { s.RequestsScroll = 40 }, height: 37, want: []turnsRow{
			turn(0), turn(1), heads, request(32), request(33), request(34), request(35), request(36), foot, turn(2),
		}},
		{name: "two of its requests, both shown", open: func(s *SessionShown) { s.Requests = s.Requests[:2] }, height: 37, want: []turnsRow{
			turn(0), turn(1), heads, request(0), request(1), foot, turn(2),
		}},
		{name: "at 29 rows, five shown, the story folded for them", height: 29, want: []turnsRow{
			turn(0), turn(1), heads, request(0), request(1), request(2), request(3), request(4), foot, turn(2),
		}},
		{name: "at 16 rows, one shown", height: 16, want: []turnsRow{turn(0), turn(1), heads, request(0), foot, turn(2)}},
		{name: "the newest open", open: func(s *SessionShown) { s.Open = s.Page.Turns[0].Turn }, height: 37, want: []turnsRow{
			turn(0), heads, request(0), request(1), request(2), request(3), request(4), foot, turn(1), turn(2),
		}},
		{name: "the oldest open", open: func(s *SessionShown) { s.Open = s.Page.Turns[2].Turn }, height: 37, want: []turnsRow{
			turn(0), turn(1), turn(2), heads, request(0), request(1), request(2), request(3), request(4), foot,
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			shown := turnOpened()
			shown.Page.Turns = shown.Page.Turns[:3]
			if tt.open != nil {
				tt.open(shown)
			}
			laid := shown.turnsLaid(pageFrame(t, shown, 160, tt.height).layoutOf(1))
			if got := laidRows(laid); !slices.Equal(got, tt.want) {
				t.Errorf("the turns' rows are\n%v\nwant\n%v", got, tt.want)
			}
			for i := range len(tt.want) + 1 {
				want := len(slices.DeleteFunc(slices.Clone(tt.want[:i]), func(r turnsRow) bool { return r.kind != aTurn }))
				if got := laid.turnsBefore(i); got != want {
					t.Errorf("before row %d, %d turns' own rows, want %d", i, got, want)
				}
			}
		})
	}
}

func laidRows(laid turnsLaid) []turnsRow {
	rows := make([]turnsRow, laid.len())
	for i := range rows {
		rows[i] = laid.row(i)
	}
	return rows
}

func TestATurnOpensRequestsFitTheRowsThereAre(t *testing.T) {
	tests := []struct {
		name          string
		width, height int
		turns         int
		want          int
	}{
		{name: "thirteen turns at 73×62: the rows under them all", width: 73, height: 62, turns: 13, want: 19},
		{name: "thirteen turns at 173×53", width: 173, height: 53, turns: 13, want: 11},
		{name: "three turns at 160×37", width: 160, height: 37, turns: 3, want: 5},
		{name: "thirteen turns at 160×37: five, as they don't all fit", width: 160, height: 37, turns: 13, want: 5},
		{name: "thirteen turns at 160×17, the least: one", width: 160, height: 17, turns: 13, want: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			shown := turnOpened()
			shown.Page.Turns = shown.Page.Turns[:tt.turns]
			if got := pageFrame(t, shown, tt.width, tt.height).RequestsFit(); got != tt.want {
				t.Errorf("%d of its requests fit at a time, want %d", got, tt.want)
			}
		})
	}
}

func keptInView(f Frame) {
	s := f.Session
	s.RequestsScroll = f.RequestsScrolling().Keeping(s.RequestsScroll, s.Request, 0)
	i := slices.IndexFunc(s.Page.Turns, func(t views.Turn) bool { return t.Turn == s.Turn })
	s.Scroll = f.TurnsScrolling().Keeping(s.Scroll, i, f.PageScrolling().Kept)
}

func openShownWhole(f Frame) string {
	l := f.pageLayout()
	laid, from, to := f.Session.turnsInView(l)
	seen := map[turnsRowKind]bool{}
	for _, r := range laidRows(laid)[from:to] {
		if r.kind != aTurn || f.Session.Page.Turns[r.index].Turn == f.Session.Open {
			seen[r.kind] = true
		}
	}
	_, lit := f.turnLitRow()
	switch {
	case !seen[aTurn] || !seen[openHeads] || !seen[openFoot]:
		return "its row, its heads or its foot is out of view"
	case !lit:
		return "its request chosen is out of view"
	}
	return ""
}

func TestATurnOpenHoldsItsRequestsAsTurnsCome(t *testing.T) {
	for _, size := range [][2]int{{73, 61}, {160, 37}, {173, 53}} {
		shown := turnOpened()
		f := pageFrame(t, shown, size[0], size[1])
		shown.Request = min(10, shown.RequestsRows-1)
		keptInView(f)
		opened := f.RequestsScrolling().Page
		shown.Page.Turns = slices.Insert(shown.Page.Turns, 0, views.Turn{Turn: 14, Started: sessionNow})
		keptInView(f)
		if got := f.RequestsScrolling().Page; got != opened {
			t.Errorf("at %d×%d, a turn came and the turn open shows %d requests at a time, want the %d it opened with", size[0], size[1], got, opened)
		}
		if why := openShownWhole(f); why != "" {
			t.Errorf("at %d×%d, a turn came and %s", size[0], size[1], why)
		}
	}
}

func TestATurnOpenShowsWholeOrThePageIsTheChromeAlone(t *testing.T) {
	for _, width := range sweptWidths {
		for height := sweptHeights[0]; height <= sweptHeights[1]; height++ {
			shown := turnOpened()
			f := pageFrame(t, shown, width, height)
			keptInView(f)
			l := f.pageLayout()
			if l.chrome {
				continue
			}
			if l.turns < openRows {
				t.Errorf("at %d×%d, the turns take %d rows, short of a turn open's %d", width, height, l.turns, openRows)
			}
			if why := openShownWhole(f); why != "" {
				t.Errorf("at %d×%d, %s", width, height, why)
			}
		}
	}
}

// The first request's row is chosen as the turn opens, which the frame doesn't
// light, so it's held by its text.
func TestATurnOpenedLightsItsRequestChosenAndSaysWhatsOutOfView(t *testing.T) {
	tests := []struct {
		name            string
		request, scroll int
		lit             int
		foot            string
	}{
		{name: "the first", lit: 28, foot: "  └  ▼ 32 more of its requests   ·   j/k through them"},
		{name: "the third", request: 2, lit: 30, foot: "  └  ▼ 32 more of its requests   ·   j/k through them"},
		{name: "scrolled", request: 4, scroll: 3, lit: 29, foot: "  └  ▲ 3 more of its requests   ·   ▼ 29 more of its requests   ·   j/k through them"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			shown := turnOpened()
			shown.Request, shown.RequestsScroll = tt.request, tt.scroll
			f := pageFrame(t, shown, 160, 37)
			c := pageCanvas(f)
			for y := 25; y < 35; y++ {
				if lit := c.cells[y][150].ink.on == litInk; lit != (y == tt.lit) {
					t.Errorf("row %d is lit across the width %t, want %t", y+1, lit, y == tt.lit)
				}
			}
			if !c.cells[26][100].ink.bold || c.cells[26][0].ink.on != chosenTurn {
				t.Error("the turn open isn't lit as it's chosen")
			}
			rows := pageText(f)
			if got := rows[33]; got != tt.foot {
				t.Errorf("its foot reads %q, want %q", got, tt.foot)
			}
			if y, ok := f.turnLitRow(); !ok || y != tt.lit {
				t.Errorf("the request chosen is drawn on row %d, %t; want row %d", y+1, ok, tt.lit+1)
			}
		})
	}
}

func TestATurnOpenedsRequestsAreTheLogsRowsInThePagesColumns(t *testing.T) {
	tests := []struct {
		width int
		heads string
		move  string
	}{
		{width: 160,
			heads: "     at        model      on        status  first    took    read  written    out  stopped                      routing",
			move:  "  │  14:31:13  opus-5-5   side      200      2.9s   14.6s       —     182k   1.2k  tool_use · Bash              from work, at its cap  $1.82"},
		{width: 136,
			heads: "     at        model      on        status  first    took    read  written    out  stopped                      routing",
			move:  "  │  14:31:13  opus-5-5   side      200      2.9s   14.6s       —     182k   1.2k  tool_use · Bash              from work, at it…  $1.82"},
		{width: 135,
			heads: "     at        model      on        status  first    took    read  written    out  stopped",
			move:  "  │  14:31:13  opus-5-5   side      200      2.9s   14.6s       —     182k   1.2k  from work, at its cap  $1.82"},
		{width: 200,
			heads: "     at        model      on        status  first    took    read  written    out  stopped                                          routing",
			move:  "  │  14:31:13  opus-5-5   side      200      2.9s   14.6s       —     182k   1.2k  tool_use · Bash                                  from work, at its cap  $1.82"},
		{width: 121,
			heads: "     at        model      on        status  first    took    read  written    out  stopped",
			move:  "  │  14:31:13  opus-5-5   side      200      2.9s   14.6s       —     182k   1.2k  from work, at its cap  $1.82"},
		{width: 52, heads: "     at        on        status    took  stopped", move: "  │  14:31:13  side      200      14.6s  from work"},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprint(tt.width), func(t *testing.T) {
			shown := turnOpened()
			shown.Request = 0
			f := pageFrame(t, shown, tt.width, 37)
			l := f.layoutOf(2)
			heads, move := l.turnsAt+2, l.turnsAt+5
			rows := pageText(f)
			if rows[heads] != tt.heads || rows[move] != tt.move {
				t.Errorf("at %d, the heads and the move read\n%q\n%q\nwant\n%q\n%q", tt.width, rows[heads], rows[move], tt.heads, tt.move)
			}
			c := pageCanvas(f)
			if k := c.cells[heads][5].ink; k != faintInk {
				t.Errorf("the heads are in %+v, want text.faint", k)
			}
			if k := c.cells[move][2].ink; k != borderInk {
				t.Errorf("the tree is in %+v, want border", k)
			}
		})
	}
}

func TestATurnOpensRequestInFlightIsDrawnAsItStands(t *testing.T) {
	sent := sessionNow.Add(-20 * time.Second)
	answering := views.Told{
		Request: "0a000001", Session: moved().Page.Session, Model: opus, Account: "side",
		Sent: sent, First: sent.Add(time.Second), Chars: 1000, Heard: sent,
	}
	streamed := func(chars int) views.Stream {
		told := answering
		told.Chars = chars
		return views.Stream{Live: true, Requests: map[string]views.Told{told.Request: told}}
	}
	shown := turnOpened()
	shown.Requests[0] = views.LogRows(views.LogSources{From: sent, Now: sessionNow, Stream: streamed(1000)}).Line(0)
	for _, tt := range []struct {
		at    time.Duration
		chars int
	}{{at: 20 * time.Second, chars: 1000}, {at: 21500 * time.Millisecond, chars: 5100}, {at: 75 * time.Second, chars: 9900}} {
		f := pageFrame(t, shown, 160, 37)
		f.Stream = streamed(tt.chars)
		rows := textOf(f.Draw(pageDoc(), sent.Add(tt.at)))
		row := rows[f.layoutOf(2).turnsAt+3]
		for _, want := range []string{prose.Seconds(tt.at), "answering · " + prose.Characters(tt.chars) + " characters"} {
			if !strings.Contains(row, want) {
				t.Errorf("drawn %s after it was sent, %d characters streamed, the turn open's row in flight doesn't read %q:\n%s", tt.at, tt.chars, want, row)
			}
		}
	}
}

func TestATurnOpenedsRequestsShownAreTargets(t *testing.T) {
	shown := turnOpened()
	shown.RequestsScroll = 3
	f := pageFrame(t, shown, 160, 37)
	var got []string
	for _, target := range f.Targets(pageDoc(), sessionNow) {
		if target.Y >= 25 && target.Y < 35 {
			got = append(got, fmt.Sprintf("%d %v %d %d", target.Y, target.On, target.Turn, target.Row))
		}
	}
	want := []string{
		fmt.Sprintf("25 %v 13 0", OnTurn), fmt.Sprintf("26 %v 12 0", OnTurn),
		fmt.Sprintf("28 %v 0 3", OnRequest), fmt.Sprintf("29 %v 0 4", OnRequest), fmt.Sprintf("30 %v 0 5", OnRequest),
		fmt.Sprintf("31 %v 0 6", OnRequest), fmt.Sprintf("32 %v 0 7", OnRequest),
		fmt.Sprintf("34 %v 11 0", OnTurn),
	}
	if !slices.Equal(got, want) {
		t.Errorf("the turns' targets are\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestATurnOpenedScrollsWithTheTurns(t *testing.T) {
	shown := turnOpened()
	shown.Scroll = 3
	f := pageFrame(t, shown, 160, 37)
	if got, want := f.Scrolling(pageDoc(), sessionNow), (Scrolling{Most: 10, Page: 10}); got != want {
		t.Errorf("the turns scroll %+v, want %+v: thirteen turns and seven rows of the one open, in ten", got, want)
	}
	if got, want := f.RequestsScrolling(), (Scrolling{Most: 32, Page: 5}); got != want {
		t.Errorf("its requests scroll %+v, want %+v", got, want)
	}
	if got, want := pageText(f)[35], "▲ 2 more turns   ·   ▼ 7 more turns   ·   j/k to scroll"; got != want {
		t.Errorf("under the turns, %q; want %q", got, want)
	}
}

func TestTheLogsCardOverASessionsPageIsPlacedByItsRequestChosen(t *testing.T) {
	tests := []struct {
		name            string
		request, scroll int
		width, height   int
		placed          bool
		line            int
	}{
		{name: "over its line", request: 2, width: 160, height: 37, placed: true, line: 30},
		{name: "too short for it", scroll: 1, width: 160, height: 24, line: 16},
		{name: "a tall phone, its card stacked", width: 52, height: 65, line: 30},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			shown := turnOpened()
			shown.Request, shown.Scroll = tt.request, tt.scroll
			f := pageFrame(t, shown, tt.width, tt.height)
			details, _ := shown.Requests[tt.request].Details()
			page, c := f.LogFitted(LogCard{Request: &details})
			if !reflect.DeepEqual(page, f.Log) {
				t.Error("the card over the page lifted the Log under it, want it as it stands")
			}
			f.Card = c
			card := c.card(f.At(pageDoc(), sessionNow))
			if card.of == nil || card.of.row != tt.line || card.of.placed != tt.placed {
				t.Fatalf("the card is of %+v, want of row %d, placed %t", card.of, tt.line+1, tt.placed)
			}
			if tt.placed && card.of.top+len(card.body)+chrome(true) != tt.line-1 {
				t.Errorf("the card ends on row %d, want it over its line, a row between, on row %d", card.of.top+len(card.body)+chrome(true), tt.line-1)
			}
			if keys := keyRow(card.keys).plain(); keys != "↑↓ previous/next request   esc close" {
				t.Errorf("its keys read %q, want no s", keys)
			}
		})
	}
}
