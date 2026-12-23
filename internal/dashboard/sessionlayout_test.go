package dashboard

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/leeovery/switchboard/internal/dashboard/flex"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

func TestASessionsPageLaysOutItsRowsAtEachSize(t *testing.T) {
	tests := []struct {
		name                 string
		width, height, ranOn int
		open                 bool
		want                 sessionLayout
	}{
		{
			name: "160×37, one account: the frames", width: 160, height: 37, ranOn: 1,
			want: sessionLayout{wide: true, story: true, heading: 4, now: 6, storyAt: 9, body: 5, accountsAt: 19, accounts: 1,
				turnsHeading: 21, heads: 23, turnsAt: 24, turns: 11, moreTurns: 35},
		},
		{
			name: "160×37, ten accounts: the story's last column row given back, three turns", width: 160, height: 37, ranOn: 10,
			want: sessionLayout{wide: true, story: true, heading: 4, now: 6, storyAt: 9, body: 4, accountsAt: 18, accounts: 10,
				turnsHeading: 29, heads: 31, turnsAt: 32, turns: 3, moreTurns: 35},
		},
		{
			name: "160×34, one account: eight turns, the story whole", width: 160, height: 34, ranOn: 1,
			want: sessionLayout{wide: true, story: true, heading: 4, now: 6, storyAt: 9, body: 5, accountsAt: 19, accounts: 1,
				turnsHeading: 21, heads: 23, turnsAt: 24, turns: 8, moreTurns: 32},
		},
		{
			name: "160×33, one account: the story's last column row given back first", width: 160, height: 33, ranOn: 1,
			want: sessionLayout{wide: true, story: true, heading: 4, now: 6, storyAt: 9, body: 4, accountsAt: 18, accounts: 1,
				turnsHeading: 20, heads: 22, turnsAt: 23, turns: 8, moreTurns: 31},
		},
		{
			name: "160×28, one account: its story's least whole", width: 160, height: 28, ranOn: 1,
			want: sessionLayout{wide: true, story: true, heading: 4, now: 6, storyAt: 9, body: 4, accountsAt: 18, accounts: 1,
				turnsHeading: 20, heads: 22, turnsAt: 23, turns: 3, moreTurns: 26},
		},
		{
			name: "160×29, two accounts: the story whole before the accounts give way", width: 160, height: 29, ranOn: 2,
			want: sessionLayout{wide: true, story: true, heading: 4, now: 6, storyAt: 9, body: 4, accountsAt: 18, accounts: 2,
				turnsHeading: 21, heads: 23, turnsAt: 24, turns: 3, moreTurns: 27},
		},
		{
			name: "160×27, one account: the story folded", width: 160, height: 27, ranOn: 1,
			want: sessionLayout{wide: true, heading: 4, now: 6, storyAt: 9, accountsAt: 11, accounts: 1,
				turnsHeading: 13, heads: 15, turnsAt: 16, turns: 9, moreTurns: 25},
		},
		{
			name: "160×24, four accounts and three turns", width: 160, height: 24, ranOn: 4,
			want: sessionLayout{wide: true, heading: 4, now: 6, storyAt: 9, accountsAt: 11, accounts: 4,
				turnsHeading: 16, heads: 18, turnsAt: 19, turns: 3, moreTurns: 22},
		},
		{
			name: "160×24, ten accounts: three rows and seven more", width: 160, height: 24, ranOn: 10,
			want: sessionLayout{wide: true, heading: 4, now: 6, storyAt: 9, accountsAt: 11, accounts: 3, more: 7,
				turnsHeading: 16, heads: 18, turnsAt: 19, turns: 3, moreTurns: 22},
		},
		{
			name: "160×17, three accounts: the row of how many alone, three turns, the blank row under the heading alone kept", width: 160, height: 17, ranOn: 3,
			want: sessionLayout{wide: true, heading: 4, now: 6, storyAt: 8, accountsAt: 9, more: 3,
				turnsHeading: 10, heads: 11, turnsAt: 12, turns: 3, moreTurns: 15},
		},
		{
			name: "160×20, one account: three turns, the blank row under TURNS' heading given way", width: 160, height: 20, ranOn: 1,
			want: sessionLayout{wide: true, heading: 4, now: 6, storyAt: 9, accountsAt: 11, accounts: 1,
				turnsHeading: 13, heads: 14, turnsAt: 15, turns: 3, moreTurns: 18},
		},
		{
			name: "138×15, two accounts: every blank row given way, two turns", width: 138, height: 15, ranOn: 2,
			want: sessionLayout{wide: true, heading: 4, now: 5, storyAt: 7, accountsAt: 8, more: 2,
				turnsHeading: 9, heads: 10, turnsAt: 11, turns: 2, moreTurns: 13},
		},
		{
			name: "160×14: its least, with no blank row", width: 160, height: 14, ranOn: 1,
			want: sessionLayout{wide: true, heading: 4, now: 5, storyAt: 7, accountsAt: 8, accounts: 1,
				turnsHeading: 9, heads: 10, turnsAt: 11, turns: 1, moreTurns: 12},
		},
		{
			name: "160×13: the accounts' row given way", width: 160, height: 13, ranOn: 1,
			want: sessionLayout{wide: true, heading: 4, now: 5, storyAt: 7, accountsAt: 8,
				turnsHeading: 8, heads: 9, turnsAt: 10, turns: 1, moreTurns: 11},
		},
		{
			name: "160×12: the story's heading given way", width: 160, height: 12, ranOn: 1,
			want: sessionLayout{wide: true, storyLeft: true, heading: 4, now: 5, storyAt: 7, accountsAt: 7,
				turnsHeading: 7, heads: 8, turnsAt: 9, turns: 1, moreTurns: 10},
		},
		{
			name: "160×10: the now rows given way, its least", width: 160, height: 10, ranOn: 1,
			want: sessionLayout{wide: true, storyLeft: true, nowLeft: true, heading: 4, now: 5, storyAt: 5, accountsAt: 5,
				turnsHeading: 5, heads: 6, turnsAt: 7, turns: 1, moreTurns: 8},
		},
		{
			name: "160×9: the chrome alone", width: 160, height: 9, ranOn: 1,
			want: sessionLayout{wide: true, chrome: true},
		},
		{
			name: "138×17, a turn open: the accounts counted, the open turn at its least", width: 138, height: 17, ranOn: 2, open: true,
			want: sessionLayout{wide: true, heading: 4, now: 5, storyAt: 7, accountsAt: 8, more: 2,
				turnsHeading: 9, heads: 10, turnsAt: 11, turns: 4, moreTurns: 15},
		},
		{
			name: "138×15, a turn open: the accounts' row and the story's heading given way", width: 138, height: 15, ranOn: 2, open: true,
			want: sessionLayout{wide: true, storyLeft: true, heading: 4, now: 5, storyAt: 7, accountsAt: 7,
				turnsHeading: 7, heads: 8, turnsAt: 9, turns: 4, moreTurns: 13},
		},
		{
			name: "138×13, a turn open: the now rows given way, its least", width: 138, height: 13, ranOn: 2, open: true,
			want: sessionLayout{wide: true, storyLeft: true, nowLeft: true, heading: 4, now: 5, storyAt: 5, accountsAt: 5,
				turnsHeading: 5, heads: 6, turnsAt: 7, turns: 4, moreTurns: 11},
		},
		{
			name: "138×12, a turn open: the chrome alone", width: 138, height: 12, ranOn: 2, open: true,
			want: sessionLayout{wide: true, chrome: true},
		},
		{
			name: "100×24, one account: the wide chrome's least width, its story folded", width: 100, height: 24, ranOn: 1,
			want: sessionLayout{wide: true, heading: 4, now: 6, storyAt: 9, accountsAt: 11, accounts: 1,
				turnsHeading: 13, heads: 15, turnsAt: 16, turns: 6, moreTurns: 22},
		},
		{
			name: "52×33, two accounts: the phone's frame", width: 52, height: 33, ranOn: 2,
			want: sessionLayout{story: true, heading: 7, now: 9, storyAt: 12, body: 4, accountsAt: 20, accounts: 2,
				turnsHeading: 23, heads: 25, turnsAt: 26, turns: 5, moreTurns: 31},
		},
		{
			name: "73×37, two accounts: the phone's story whole", width: 73, height: 37, ranOn: 2,
			want: sessionLayout{story: true, heading: 6, now: 8, storyAt: 11, body: 5, accountsAt: 20, accounts: 2,
				turnsHeading: 23, heads: 25, turnsAt: 26, turns: 9, moreTurns: 35},
		},
		{
			name: "52×30, one account: a phone's story at its least", width: 52, height: 30, ranOn: 1,
			want: sessionLayout{story: true, heading: 7, now: 9, storyAt: 12, body: 4, accountsAt: 20, accounts: 1,
				turnsHeading: 22, heads: 24, turnsAt: 25, turns: 3, moreTurns: 28},
		},
		{
			name: "52×22, one account: its story left out with its blank row", width: 52, height: 22, ranOn: 1,
			want: sessionLayout{heading: 7, now: 9, storyAt: 12, accountsAt: 12, accounts: 1,
				turnsHeading: 14, heads: 16, turnsAt: 17, turns: 3, moreTurns: 20},
		},
		{
			name: "52×16: a phone's least, with no blank row", width: 52, height: 16, ranOn: 1,
			want: sessionLayout{heading: 7, now: 8, storyAt: 10, accountsAt: 10, accounts: 1,
				turnsHeading: 11, heads: 12, turnsAt: 13, turns: 1, moreTurns: 14},
		},
		{
			name: "52×15: the accounts' row given way", width: 52, height: 15, ranOn: 1,
			want: sessionLayout{heading: 7, now: 8, storyAt: 10, accountsAt: 10,
				turnsHeading: 10, heads: 11, turnsAt: 12, turns: 1, moreTurns: 13},
		},
		{
			name: "52×13: the now rows given way, a phone's least", width: 52, height: 13, ranOn: 1,
			want: sessionLayout{nowLeft: true, heading: 7, now: 8, storyAt: 8, accountsAt: 8,
				turnsHeading: 8, heads: 9, turnsAt: 10, turns: 1, moreTurns: 11},
		},
		{
			name: "52×12: the chrome alone", width: 52, height: 12, ranOn: 1,
			want: sessionLayout{chrome: true},
		},
		{
			name: "52×16, a turn open: a phone's least", width: 52, height: 16, ranOn: 2, open: true,
			want: sessionLayout{nowLeft: true, heading: 7, now: 8, storyAt: 8, accountsAt: 8,
				turnsHeading: 8, heads: 9, turnsAt: 10, turns: 4, moreTurns: 14},
		},
		{
			name: "52×15, a turn open: the chrome alone", width: 52, height: 15, ranOn: 2, open: true,
			want: sessionLayout{chrome: true},
		},
		{
			name: "99×28, one account: a phone's chrome, its story left out", width: 99, height: 28, ranOn: 1,
			want: sessionLayout{heading: 6, now: 8, storyAt: 11, accountsAt: 11, accounts: 1,
				turnsHeading: 13, heads: 15, turnsAt: 16, turns: 10, moreTurns: 26},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := Frame{Width: tt.width, Height: tt.height, View: Sessions}
			if got := f.sessionLayout(tt.ranOn, f.chromeWide(), tt.open); got != tt.want {
				t.Errorf("sessionLayout(%d) =\n%+v\nwant\n%+v", tt.ranOn, got, tt.want)
			}
		})
	}
}

var (
	sweptWidths  = []int{52, 73, 108, 138, 173}
	sweptHeights = [2]int{8, 70}
)

type pageGiven struct {
	storyRow, story, counted      bool
	hidden                        int
	blanks                        [5]bool
	staysLeft, storyLeft, nowLeft bool
	lastBack                      int
}

func givenOf(l sessionLayout, accounts int) pageGiven {
	staysLeft := accounts > 0 && l.accounts+l.more == 0
	g := pageGiven{
		story: !l.story, storyRow: !l.story || l.body < storyColumnRows, counted: l.more > 0 || staysLeft,
		staysLeft: staysLeft, storyLeft: l.storyLeft, nowLeft: l.nowLeft,
	}
	if g.counted {
		g.hidden = accounts - l.accounts - 1
	}
	for _, back := range []struct {
		left bool
		rows int
	}{{g.staysLeft, 1}, {g.storyLeft, foldedStoryRows}, {g.nowLeft, 2}} {
		if back.left {
			g.lastBack += back.rows
		}
	}
	next := l.storyAt
	switch {
	case l.story:
		next += storyLeast(l.wide) + 1 - (storyColumnRows - l.body)
	case l.wide && !l.storyLeft:
		next += foldedStoryRows
	}
	accountsEnd := l.accountsAt + l.accounts + min(l.more, 1)
	g.blanks = [5]bool{
		l.heads-l.turnsHeading != 2,
		l.turnsHeading == accountsEnd,
		(l.story || l.wide) && l.accountsAt-next != 1,
		min(l.storyAt, l.accountsAt)-l.now != 3,
		l.now-l.heading != 2,
	}
	return g
}

func (g pageGiven) blanksGone() int {
	n := 0
	for _, gone := range g.blanks {
		if gone {
			n++
		}
	}
	return n
}

func (g pageGiven) blanksInOrder(wide bool) bool {
	gone := g.blanks[:]
	if g.story && !wide {
		gone = slices.Delete(slices.Clone(gone), 2, 3)
	}
	kept := slices.Index(gone, false)
	return kept < 0 || !slices.Contains(gone[kept:], true)
}

func storyBack(wide bool) int {
	if wide {
		return storyLeast(wide) - foldedStoryRows
	}
	return storyLeast(wide) + 1
}

func TestASessionsPageGivesWayInItsOrder(t *testing.T) {
	for _, width := range sweptWidths {
		for _, accounts := range []int{1, 2, 4, 10} {
			for _, open := range []bool{false, true} {
				var taller pageGiven
				for height := sweptHeights[1]; height >= sweptHeights[0]; height-- {
					f := Frame{Width: width, Height: height, View: Sessions}
					l := f.sessionLayout(accounts, f.chromeWide(), open)
					at := fmt.Sprintf("%d×%d, %d accounts, a turn open %t", width, height, accounts, open)
					floor, least := turnsFloors(open)
					if fits := height >= f.headingY()+1+2+least+1+1; l.chrome == fits {
						t.Errorf("at %s, the chrome alone is %t, want it only where its least doesn't fit", at, l.chrome)
					}
					if l.chrome {
						continue
					}
					if l.moreTurns != height-2 || l.turnsAt+l.turns != l.moreTurns || l.heads+1 != l.turnsAt {
						t.Errorf("at %s, the rows are laid %+v, want every row to the one over the key line laid", at, l)
					}
					g := givenOf(l, accounts)
					for _, broken := range orderBroken(l, g, taller, accounts, floor, least) {
						t.Errorf("at %s, %s: %+v", at, broken, l)
					}
					taller = g
				}
			}
		}
	}
}

func turnsFloors(open bool) (floor, least int) {
	if open {
		return turnsNatural, openRows
	}
	return leastTurns, 1
}

func orderBroken(l sessionLayout, g, taller pageGiven, accounts, floor, least int) []string {
	gone := g.blanksGone()
	back := g.hidden + gone + g.lastBack
	nowBack := 0
	if g.nowLeft {
		nowBack = 2
	}
	var broken []string
	for _, rule := range []struct {
		broken bool
		says   string
	}{
		{g.storyRow && l.story && l.turns > turnsNatural, "its story's last column row gave way with more than eight turns beside it"},
		{!g.storyRow && l.turns < turnsNatural, "its turns went under eight before its story's last column row gave way"},
		{g.story && l.turns-back-storyBack(l.wide) >= floor, "its story gave way where, whole, it would leave the turns their floor"},
		{g.counted && l.turns-back >= floor, "its accounts gave way where, listed, they would leave the turns their floor"},
		{g.counted && !g.story, "its accounts gave way before its story"},
		{gone > 0 && (l.turns-g.lastBack > floor || l.accounts+min(l.more, 1) > min(accounts, 1)), "a blank row gave way before the accounts and the turns were down to their floor"},
		{l.turns < floor && gone < blanksOf(l), "its turns went under their floor before every blank row gave way"},
		{!g.blanksInOrder(l.wide), "a blank row gave way out of its order"},
		{g.staysLeft && (gone < blanksOf(l) || l.turns-g.lastBack >= least), "its accounts' row gave way before the blank rows, or where, shown, it would leave the turns their least"},
		{g.storyLeft && (accounts > 0 && !g.staysLeft || l.turns-foldedStoryRows-nowBack >= least), "its story's heading gave way before the accounts' row, or where, shown, it would leave the turns their least"},
		{g.nowLeft && (accounts > 0 && !g.staysLeft || l.wide && !g.storyLeft || l.turns-nowBack >= least), "its now rows gave way before the accounts' row and the story's heading, or where, shown, they would leave the turns their least"},
		{taller.storyRow && !g.storyRow || taller.story && !g.story || taller.counted && !g.counted || taller.blanksGone() > gone, "a taller frame gave way what this one shows"},
		{taller.staysLeft && !g.staysLeft || taller.storyLeft && !g.storyLeft || taller.nowLeft && !g.nowLeft, "a taller frame gave way what this one shows, of the page's last to give way"},
	} {
		if rule.broken {
			broken = append(broken, rule.says)
		}
	}
	return broken
}

func blanksOf(l sessionLayout) int {
	if !l.story && !l.wide {
		return 4
	}
	return 5
}

func TestATallerPageNeverShowsLess(t *testing.T) {
	t.Parallel()
	type shows struct {
		l        sessionLayout
		requests int
	}
	for _, width := range append(slices.Clone(sweptWidths), 160) {
		for _, accounts := range []int{1, 2, 4, 10} {
			for _, open := range []int{0, 13, 7, 1} {
				var shorter shows
				for height := sweptHeights[0]; height <= sweptHeights[1]; height++ {
					shown := ranOn(turnOpened(), accounts)
					shown.Turn, shown.Open = cmp.Or(open, 13), open
					f := pageFrame(t, shown, width, height)
					is := shows{l: f.pageLayout(), requests: f.RequestsScrolling().Page}
					l, was, g := is.l, givenOf(shorter.l, accounts), givenOf(is.l, accounts)
					same := !shorter.l.chrome && !l.chrome && height > sweptHeights[0] &&
						was.story == g.story && was.counted == g.counted && was.blanks == g.blanks &&
						was.staysLeft == g.staysLeft && was.storyLeft == g.storyLeft && was.nowLeft == g.nowLeft
					if same && (l.turns < shorter.l.turns || l.accounts < shorter.l.accounts || l.body < shorter.l.body || is.requests < shorter.requests) {
						t.Errorf("at %d×%d, %d accounts, turn %d open, the page shows %d turns, %d accounts, %d story rows and %d requests, fewer than a row shorter, %+v",
							width, height, accounts, open, l.turns, l.accounts, l.body, is.requests, shorter)
					}
					shorter = is
				}
			}
		}
	}
}

func TestATallerPageNeverShowsATurnOpenFewerRequests(t *testing.T) {
	t.Parallel()
	for _, turns := range []int{1, 3, 13} {
		for _, width := range append(slices.Clone(sweptWidths), 160) {
			for _, accounts := range []int{1, 2, 4} {
				var shorter sessionLayout
				fewer := 0
				for height := sweptHeights[0]; height <= sweptHeights[1]; height++ {
					shown := ranOn(turnOpened(), accounts)
					from := min(1, len(shown.Page.Turns)-turns)
					shown.Page.Turns = shown.Page.Turns[from : from+turns]
					f := pageFrame(t, shown, width, height)
					l, requests := f.pageLayout(), f.RequestsScrolling().Page
					at := fmt.Sprintf("%d×%d, %d turns, %d accounts", width, height, turns, accounts)
					if broken := fewerBroken(shorter, l, accounts, fewer-requests, requests); broken != "" && requests < fewer {
						t.Errorf("at %s, the turn open shows %d requests at a time, %d a row shorter, %s: %+v", at, requests, fewer, broken, l)
					}
					if requests < requestsNatural && (l.story || l.accounts > 0 && l.more == 0 && accounts > 1) {
						t.Errorf("at %s, the turn open shows %d requests at a time, its story or its accounts whole: %+v", at, requests, l)
					}
					shorter, fewer = l, requests
				}
			}
		}
	}
}

func fewerBroken(shorter, l sessionLayout, accounts, fewer, requests int) string {
	was, is := givenOf(shorter, accounts), givenOf(l, accounts)
	switch {
	case shorter.chrome:
		return ""
	case was.story && !is.story:
		if requests != requestsNatural {
			return "its story come back, want five"
		}
	case was.nowLeft && !is.nowLeft:
		if fewer != 1 || was.story != is.story || was.counted != is.counted || was.blanks != is.blanks {
			return "its now rows come back, want one fewer, all else as it was"
		}
	default:
		return "want no fewer"
	}
	return ""
}

func TestNoRowsLieBlankUnderASessionsFold(t *testing.T) {
	for _, open := range []bool{false, true} {
		for _, width := range sweptWidths {
			for height := sweptHeights[0]; height <= sweptHeights[1]; height++ {
				shown := moved()
				if open {
					shown = turnOpened()
				}
				shown.Story = movedStory()
				f := pageFrame(t, shown, width, height)
				keptInView(f)
				l := f.pageLayout()
				if g := givenOf(l, len(shown.Page.Accounts)); l.chrome || !g.storyRow && !g.counted && g.blanksGone() == 0 {
					continue
				}
				rows := pageText(f)
				for y := l.turnsAt; y <= height-2; y++ {
					if rows[y] == "" {
						t.Errorf("at %d×%d, a turn open %t, row %d lies blank under a fold:\n%s", width, height, open, y, strings.Join(rows, "\n"))
						break
					}
				}
			}
		}
	}
}

func TestASessionsPageHeadsItselfAsTheChromeDoes(t *testing.T) {
	for width := 20; width <= 230; width++ {
		f := Frame{Width: width, Height: 40, View: Sessions}
		if got, want := f.layoutOf(1).wide, f.titleRows() == 1; got != want {
			t.Errorf("at %d columns, the page heads itself wide %t, want %t, as the chrome's title takes %d rows", width, got, want, f.titleRows())
		}
	}
}

func (f Frame) layoutOf(accounts int) sessionLayout {
	return f.sessionLayout(accounts, f.chromeWide(), f.Session != nil && f.Session.Open != 0)
}

func drawnRows(d sessionDrawn) []string {
	c := newCanvas(d.Width, d.Height)
	d.draw(c)
	rows := make([]string, d.Height)
	for y := range rows {
		rows[y] = rowOf(c, y)
	}
	return rows
}

func TestTheChromeDecidesNothingButTheHeadings(t *testing.T) {
	t.Parallel()
	shown := moved()
	shown.Story = movedStory()
	for width := 40; width <= 220; width++ {
		f := pageFrame(t, shown, width, 60)
		d := pageLaid(f, pageDoc())
		wide := d
		wide.l = f.sessionLayout(len(shown.Page.Accounts), true, false)
		rows, wideRows := drawnRows(d), drawnRows(wide)
		same := func(what string, from, wideFrom, n int) {
			for i := range n {
				if rows[from+i] != wideRows[wideFrom+i] {
					t.Errorf("at %d columns, headed wide, %s's row %d reads\n%q\nwant it as under the chrome's own\n%q", width, what, i+1, wideRows[wideFrom+i], rows[from+i])
				}
			}
		}
		same("now", d.l.now, wide.l.now, 2)
		story := d.l.storyAt
		if d.l.wide {
			story++
		}
		same("the story", story, wide.l.storyAt+1, phoneStoryRows+d.l.body)
		same("the accounts and TURNS", d.l.accountsAt, wide.l.accountsAt, d.l.turnsAt-d.l.accountsAt)
		same("the turns", d.l.turnsAt, wide.l.turnsAt, min(d.l.turns, wide.l.turns))
	}
}

func TestASessionsContentFormsSwitchOnceWhereTheyFit(t *testing.T) {
	t.Parallel()
	shown := moved()
	shown.Story = movedStory()
	for _, world := range pageWorlds {
		var nowSwitched, labelSwitched []int
		wasNow, wasLabel := false, false
		for width := 40; width <= 220; width++ {
			f := pageFrame(t, shown, width, 60)
			d := pageLaid(f, world.doc())
			rows := drawnRows(d)
			label := strings.Contains(strings.Join(rows, "\n"), "cached again")
			if d.nowWide != wasNow {
				nowSwitched = append(nowSwitched, width)
			}
			if label != wasLabel {
				labelSwitched = append(labelSwitched, width)
			}
			wasNow, wasLabel = d.nowWide, label
		}
		if len(nowSwitched) != 1 || len(labelSwitched) != 1 {
			t.Errorf("%s, the now rows take their wide form from %v and the move's label from %v, want each to switch once", world.name, nowSwitched, labelSwitched)
		}
		for _, at := range slices.Concat(nowSwitched, labelSwitched) {
			if at == phoneUnder {
				t.Errorf("%s, a form switches at %d, the chrome's breakpoint", world.name, at)
			}
		}
	}
}

func nowStates() []struct {
	name  string
	shown *SessionShown
} {
	pinned := func(reason, from, to string) *SessionShown {
		shown := moved()
		shown.Page.Account = to
		shown.Page.Moves = []views.SessionMove{{At: at(14, 31), Model: opus, From: from, To: to, Reason: reason}}
		return shown
	}
	overnight := resumed()
	overnight.Page.Resumed = yesterdayAt(22, 10)
	overnight.Page.Moves[0].At = yesterdayAt(22, 10)
	movedLater := ended()
	movedLater.Page.Started = yesterdayAt(13, 20).AddDate(0, 0, -1)
	manyModels := ended()
	for _, model := range []string{"claude-sonnet-5-5", "claude-fable-1", "claude-opus-4-1", "claude-sonnet-4-5", "claude-haiku-3-5", "claude-opus-4-5", "claude-sonnet-4", "claude-opus-4", "claude-sonnet-3-7", "claude-fable-2", "claude-haiku-3"} {
		manyModels.Page.Goes = append(manyModels.Page.Goes, views.SessionModel{Model: model, Account: "side"})
	}
	return []struct {
		name  string
		shown *SessionShown
	}{
		{name: "moved", shown: moved()},
		{name: "quiet", shown: quiet()},
		{name: "ended", shown: ended()},
		{name: "pinned here", shown: pinned(status.ReasonPinned, "work", "side")},
		{name: "its pin yielding", shown: pinned(status.ReasonPinYields+"side has no room", "side", "work")},
		{name: "resumed", shown: resumed()},
		{name: "resumed the day before", shown: overnight},
		{name: "ended, moved on a day after its start's", shown: movedLater},
		{name: "ended, many models", shown: manyModels},
	}
}

func TestTheNowRowsWideFormCutsNothing(t *testing.T) {
	t.Parallel()
	for _, world := range pageWorlds {
		for _, state := range nowStates() {
			t.Run(world.name+", "+state.name, func(t *testing.T) {
				t.Parallel()
				var switched []int
				was, fuller := true, 0
				for width := 220; width >= 40; width-- {
					d, drawn := pageDrawn(pageFrame(t, state.shown, width, 37), world.doc())
					if d.nowWide != was {
						switched = append(switched, width)
					}
					was = d.nowWide
					if !d.nowWide {
						continue
					}
					row6, row7 := strings.TrimRight(string(drawn[d.l.now]), " "), strings.TrimRight(string(drawn[d.l.now+1]), " ")
					where := d.page.Where(d.now)
					said := slices.Concat(d.doing(), line{spaces(sessionApart)}, d.onSince(where.OnSince), d.words(where.Why, mutedInk)).plain()
					form := slices.IndexFunc(d.startedForms(), func(l line) bool {
						return strings.HasSuffix(row6, strings.Repeat(" ", sessionApart)+l.plain())
					})
					if !strings.HasPrefix(row6, said) || form < fuller {
						t.Errorf("%s, %s, at %d columns, row 6 reads\n%q\nwant it to say\n%q\nand end in a form of when it started, no fuller than at %d", world.name, state.name, width, row6, said, width+1)
					}
					fuller = max(fuller, form)
					right := d.windows()
					if !d.page.Runs() {
						right = d.endedModels()
					}
					if !strings.HasSuffix(row7, right.plain()) {
						t.Errorf("%s, %s, at %d columns, row 7 reads\n%q\nwant it to end\n%q", world.name, state.name, width, row7, right.plain())
					}
				}
				if len(switched) != 1 {
					t.Errorf("%s, %s, the now rows switch form at %v, want once", world.name, state.name, switched)
				}
			})
		}
	}
}

func TestTheNowRowsSwitchWhereTheSessionsWordsSay(t *testing.T) {
	t.Parallel()
	wideFrom := map[string][2]int{
		"moved":                  {96, 154},
		"quiet":                  {64, 80},
		"ended":                  {93, 151},
		"pinned here":            {70, 88},
		"its pin yielding":       {99, 155},
		"resumed":                {133, 165},
		"resumed the day before": {133, 165},
		"ended, moved on a day after its start's": {103, 161},
		"ended, many models":                      {168, 168},
	}
	for w, world := range pageWorlds {
		for s, state := range nowStates() {
			for _, best := range []string{"", "work", "personal", "side"} {
				t.Run(fmt.Sprintf("%s, %s, ▲ on %q", world.name, state.name, best), func(t *testing.T) {
					t.Parallel()
					shown := nowStates()[s].shown
					for _, primary := range []string{"work", "personal", "side"} {
						for _, later := range []int{0, 1, 7, 365} {
							doc := world.doc()
							doc.Best = best
							for i := range doc.Accounts {
								doc.Accounts[i].Primary = doc.Accounts[i].ID == primary
							}
							now := sessionNow.AddDate(0, 0, later)
							wideAt := func(width int) bool {
								return pageFrame(t, shown, width, 37).At(doc, now).sessionDrawn(doc, now).nowWide
							}
							want := wideFrom[state.name][w]
							// Each world, state and ▲ is swept once; the other ◆s and days are only held
							// to switching at the same width.
							switched := want
							if primary == "work" && later == 0 || wideAt(want-1) || !wideAt(want) {
								switched = firstWide(wideAt)
							}
							if switched != want {
								t.Errorf("%s, %s, ▲ on %q, ◆ on %s, %d days on, the now rows are wide from %d columns, want %d",
									world.name, state.name, best, primary, later, switched, want)
							}
						}
					}
				})
			}
		}
	}
}

func firstWide(wideAt func(width int) bool) int {
	for width := 40; width <= 220; width++ {
		if wideAt(width) {
			return width
		}
	}
	return 0
}

func TestRow6sRightIsAsFullAsTheWordsSaidNowLeaveRoomFor(t *testing.T) {
	t.Parallel()
	d, drawn := pageDrawn(pageFrame(t, resumed(), 140, 37), pageDoc())
	if row := strings.TrimRight(string(drawn[d.l.now]), " "); !d.nowWide || !strings.HasSuffix(row, "   started yesterday 16:40 · resumed 09:12") {
		t.Errorf("at 140 columns, row 6 reads\n%q\nwant it wide, ending in when it started and resumed", row)
	}
	doings := []views.Activity{
		{Doing: views.Asking}, {Doing: views.Answering}, {Doing: views.Throttled, Status: 429},
		{Doing: views.Refused, Status: 403}, {Doing: views.Idle, Since: sessionNow.Add(-59 * time.Minute)},
	}
	for _, state := range nowStates() {
		if !state.shown.Page.Runs() {
			continue
		}
		t.Run(state.name, func(t *testing.T) {
			t.Parallel()
			for width := 40; width <= 220; width++ {
				var forms []string
				for _, doing := range doings {
					shown := *state.shown
					shown.Page.Activity = doing
					d := pageLaid(pageFrame(t, &shown, width, 37), pageDoc())
					forms = append(forms, d.startedFit().plain())
				}
				if slices.ContainsFunc(forms, func(form string) bool { return form != forms[0] }) {
					t.Errorf("%s, at %d columns, row 6's right reads %q as the session's doing changes, want one form", state.name, width, forms)
				}
			}
		})
	}
}

func TestRow6sRightCountsTheMarksItsNameCarries(t *testing.T) {
	d, drawn := pageDrawn(pageFrame(t, resumed(), 138, 30), pageDoc())
	if row := strings.TrimRight(string(drawn[d.l.now]), " "); !d.nowWide || !strings.HasSuffix(row, "the most room    started yesterday 16:40 · resumed 09:12") {
		t.Errorf("at 138 columns, row 6 reads\n%q\nwant both its parts whole", row)
	}
	doc := pageDoc()
	doc.Best = "personal"
	switchedAt := func(doc status.Document) int {
		for width := 40; width <= 220; width++ {
			if d := pageLaid(pageFrame(t, resumed(), width, 30), doc); d.nowWide {
				return width
			}
		}
		return 0
	}
	if at, was := switchedAt(doc), switchedAt(pageDoc()); at != was {
		t.Errorf("with ▲ on its account, the now rows are wide from %d columns, want %d, as without it", at, was)
	}
	for width := 40; width <= 220; width++ {
		d, drawn := pageDrawn(pageFrame(t, resumed(), width, 30), doc)
		if row := strings.TrimRight(string(drawn[d.l.now]), " "); !strings.Contains(row, "▲") || ansi.StringWidth(row) > width {
			t.Errorf("at %d columns, with ▲ on its account, row 6 reads %q, want ▲ shown and the row within the frame", width, row)
		}
	}
}

func TestRow7IsWholeWhereItDecidesTheSwitch(t *testing.T) {
	plain := quiet()
	plain.Page.Goes, plain.Page.Started = nil, time.Time{}
	many := ended()
	for _, model := range []string{"claude-sonnet-5-5", "claude-fable-1", "claude-opus-4-1", "claude-sonnet-4-5", "claude-haiku-3-5", "claude-opus-4-5"} {
		many.Page.Goes = append(many.Page.Goes, views.SessionModel{Model: model, Account: "side"})
	}
	tests := []struct {
		name  string
		shown *SessionShown
		doc   status.Document
	}{
		{name: "running, little on row 6", shown: plain, doc: pageWorlds[1].doc()},
		{name: "ended, many models", shown: many, doc: pageDoc()},
	}
	for _, tt := range tests {
		decided := false
		for width := 40; width <= 220; width++ {
			d, drawn := pageDrawn(pageFrame(t, tt.shown, width, 37), tt.doc)
			_, row6 := flex.Lay(width, flex.Part{Least: d.saidCells(d.page.WhereSaidWidest(d.now)) + d.marksSpare(d.page.WhereSaidWidest(d.now))}, flex.Part{Least: d.ranWidest(), Gap: sessionApart})
			decided = decided || row6 && !d.nowWide
			if !d.nowWide {
				continue
			}
			right := d.windows()
			if !d.page.Runs() {
				right = d.endedModels()
			}
			if row7 := strings.TrimRight(string(drawn[d.l.now+1]), " "); !strings.HasSuffix(row7, right.plain()) || ansi.StringWidth(row7) > width {
				t.Errorf("%s, at %d columns, row 7 reads %q, want it to end %q whole", tt.name, width, row7, right.plain())
			}
		}
		if !decided {
			t.Errorf("%s, row 7 never decides the switch, want it the longer row", tt.name)
		}
	}
}

func TestASessionResumedTheDayBeforeIsWideAt160(t *testing.T) {
	overnight := nowStates()[6].shown
	d, drawn := pageDrawn(pageFrame(t, overnight, 160, 37), pageDoc())
	if row := strings.TrimRight(string(drawn[d.l.now]), " "); !d.nowWide || !strings.HasSuffix(row, "   started yesterday 16:40 · resumed yesterday 22:10") {
		t.Errorf("at 160 columns, row 6 reads\n%q\nwant it wide, ending in when it started and resumed", row)
	}
	d, drawn = pageDrawn(pageFrame(t, overnight, 140, 37), pageDoc())
	if row := strings.TrimRight(string(drawn[d.l.now]), " "); !d.nowWide || !strings.HasSuffix(row, "   resumed yesterday 22:10") || strings.Contains(row, "started") {
		t.Errorf("at 140 columns, row 6 reads\n%q\nwant it wide, ending in when it resumed alone", row)
	}
}

func TestTheNowRowsNameAnAccountAtALabelsMost(t *testing.T) {
	long := strings.Repeat("s", 60)
	doc := pageLabelled("work", "personal", long)
	d, drawn := pageDrawn(pageFrame(t, moved(), 100, 37), doc)
	if d.nowWide {
		t.Fatal("at 100 columns, the now rows are wide, want them short")
	}
	cut := prose.Cut(long, labelMost)
	if row := strings.TrimRight(string(drawn[d.l.now]), " "); !strings.Contains(row, "on "+cut+" ▲ since 14:31") {
		t.Errorf("row 6 reads %q, want side named %q, its ▲ kept", row, cut)
	}
	wide, drawn := pageDrawn(pageFrame(t, moved(), 220, 37), doc)
	if !wide.nowWide {
		t.Fatal("at 220 columns, the now rows are short, want them wide")
	}
	for _, y := range []int{wide.l.now, wide.l.now + 1} {
		if row := string(drawn[y]); !strings.Contains(row, cut) || strings.Contains(row, strings.Repeat("s", labelMost)) {
			t.Errorf("row %d reads %q, want side named %q", y+1, strings.TrimRight(row, " "), cut)
		}
	}
	if row := string(drawn[wide.l.now]); !strings.Contains(row, cut+" ▲ since 14:31") {
		t.Errorf("row 6 reads %q, want side's ▲ kept", strings.TrimRight(row, " "))
	}
}

func (d sessionDrawn) turnColumnOf(p turnPart) (turnColumn, bool) {
	i := slices.IndexFunc(d.turnColumns, func(col turnColumn) bool { return col.part == p })
	if i < 0 {
		return turnColumn{}, false
	}
	return d.turnColumns[i], true
}

func turnText(row []rune, d sessionDrawn, p turnPart) string {
	col, ok := d.turnColumnOf(p)
	if !ok {
		return ""
	}
	return strings.TrimSpace(string(row[col.x:col.end()]))
}

func stayText(row []rune, d sessionDrawn, p stayPart) string {
	i := slices.IndexFunc(d.stayColumns, func(col stayColumn) bool { return col.part == p })
	if i < 0 {
		return ""
	}
	col := d.stayColumns[i]
	return strings.TrimSpace(string(row[col.x : col.x+col.width]))
}

func pageLaid(f Frame, doc status.Document) sessionDrawn {
	return f.At(doc, sessionNow).sessionDrawn(doc, sessionNow)
}

func pageDrawn(f Frame, doc status.Document) (sessionDrawn, [][]rune) {
	at := f.At(doc, sessionNow)
	c := at.page(doc, sessionNow)
	rows := make([][]rune, f.Height)
	for y := range rows {
		rows[y] = []rune(rowOf(c, y) + strings.Repeat(" ", f.Width))
	}
	return at.sessionDrawn(doc, sessionNow), rows
}

func pageLabelled(labels ...string) status.Document {
	doc := pageDoc()
	for i := range doc.Accounts {
		doc.Accounts[i].Label = labels[min(i, len(labels)-1)]
	}
	return doc
}

var pageWorlds = []struct {
	name string
	doc  func() status.Document
}{
	{name: "short names", doc: pageDoc},
	{name: "long names", doc: func() status.Document {
		return pageLabelled("work-team-plan-for-the-org", "personal-research-writing", "side-hustle-consulting")
	}},
}

func TestATurnsColumnsLeaveInTheirOrder(t *testing.T) {
	kept := []turnPart{turnNumber, turnStarted, turnTook, turnRequests, turnWorth, turnOn}
	leaving := []turnPart{turnTools, turnAsking, turnRead, turnWritten, turnOut}
	for _, world := range pageWorlds {
		for width := 40; width <= 220; width++ {
			d := pageLaid(pageFrame(t, moved(), width, 37), world.doc())
			for _, p := range kept {
				if _, ok := d.turnColumnOf(p); !ok {
					t.Errorf("%s, at %d columns, column %d doesn't show, want it kept", world.name, width, p)
				}
			}
			for i, p := range leaving {
				_, shown := d.turnColumnOf(p)
				for _, later := range leaving[i+1:] {
					if _, ok := d.turnColumnOf(later); shown && !ok {
						t.Errorf("%s, at %d columns, column %d shows without column %d, which leaves after it", world.name, width, p, later)
					}
				}
			}
			last := d.turnColumns[len(d.turnColumns)-1]
			if last.end() > width {
				t.Errorf("%s, at %d columns, the turns' row runs to %d, past the frame", world.name, width, last.end())
			}
			tools, ok := d.turnColumnOf(turnTools)
			switch {
			case ok && tools.width > toolsMost:
				t.Errorf("%s, at %d columns, tools is %d cells wide, past its most, %d", world.name, width, tools.width, toolsMost)
			case ok && tools.width < toolsMost && last.end() != width:
				t.Errorf("%s, at %d columns, tools is short of its most and the row ends at %d, want it at the last column", world.name, width, last.end())
			}
		}
	}
}

func TestATurnsRowNeverSaysLessAsTheFrameWidens(t *testing.T) {
	shown := moved()
	shown.Page.Turns[3].Tools = nil
	for _, world := range pageWorlds {
		var before sessionDrawn
		var beforeRows [][]rune
		for width := 40; width <= 220; width++ {
			f := pageFrame(t, shown, width, 37)
			d, rows := pageDrawn(f, world.doc())
			if width > 40 {
				for _, was := range before.turnColumns {
					now, ok := d.turnColumnOf(was.part)
					if !ok || now.width < was.width {
						t.Errorf("%s, at %d columns, column %d is %d cells wide, shown %t, want at least the %d it had a column narrower", world.name, width, was.part, now.width, ok, was.width)
					}
				}
				for i := range min(d.l.turns, before.l.turns) {
					on, was := turnText(rows[d.l.turnsAt+i], d, turnOn), turnText(beforeRows[before.l.turnsAt+i], before, turnOn)
					if namesShrank(namesShown(was), namesShown(on)) {
						t.Errorf("%s, at %d columns, a turn's accounts read %q, want each name shown no shorter than in %q a column narrower", world.name, width, on, was)
					}
				}
			}
			for i, turn := range shown.Page.Turns[:min(len(shown.Page.Turns), d.l.turns)] {
				row := rows[d.l.turnsAt+i]
				took := turn.TookSaid(sessionNow)
				figures := map[turnPart]string{
					turnNumber: strconv.Itoa(turn.Turn), turnStarted: prose.TimeOfDay(sessionNow, turn.Started), turnTook: took,
					turnRequests: prose.Grouped(turn.Requests), turnWorth: turn.Cents(),
				}
				for p, want := range figures {
					if got := turnText(row, d, p); got != want {
						t.Errorf("%s, at %d columns, turn %d's column %d reads %q, want %q whole", world.name, width, turn.Turn, p, got, want)
					}
				}
			}
			before, beforeRows = d, rows
		}
	}
}

func TestAnAccountsRowGivesWayInItsOrder(t *testing.T) {
	t.Parallel()
	for _, world := range pageWorlds {
		var before sessionDrawn
		var beforeRows [][]rune
		var steps, want []int
		for width := 220; width >= 40; width-- {
			d := pageLaid(pageFrame(t, moved(), width, 37), world.doc())
			step := stayStep(t, world.name, width, d)
			if len(steps) == 0 || step != steps[len(steps)-1] {
				steps = append(steps, step)
			}
			if width == 40 {
				names, bounds := stayNameCells(d.names), d.windowsCells
				room := []bool{
					0:                 true,
					stayWordsNarrow:   bounds.wide > bounds.short,
					stayNameNarrows:   names.natural > names.least,
					stayRequestsLeave: true,
					stayTimeLeaves:    true,
					stayWindowsNarrow: bounds.short > bounds.one,
				}
				for s, has := range room {
					if has {
						want = append(want, s)
					}
				}
			}
		}
		if !slices.Equal(steps, want) {
			t.Errorf("%s, narrowing, an account's row gives way in the steps %v, want %v", world.name, steps, want)
		}
		for width := 40; width <= 220; width++ {
			d, rows := pageDrawn(pageFrame(t, moved(), width, 37), world.doc())
			shown := map[stayPart]stayColumn{}
			for _, col := range d.stayColumns {
				shown[col.part] = col
			}
			if width > 40 {
				returned := len(shown) > len(before.stayColumns)
				for _, was := range before.stayColumns {
					now, ok := shown[was.part]
					if !ok || now.width < was.width && !returned {
						t.Errorf("%s, at %d columns, part %d is %d cells wide, shown %t, want at least the %d it had a column narrower", world.name, width, was.part, now.width, ok, was.width)
					}
				}
				for i := range d.l.accounts {
					name, was := stayText(rows[d.l.accountsAt+i], d, stayName), stayText(beforeRows[before.l.accountsAt+i], before, stayName)
					if len([]rune(name)) < len([]rune(was)) && !returned {
						t.Errorf("%s, at %d columns, an account's name reads %q, want no shorter than %q a column narrower", world.name, width, name, was)
					}
				}
			}
			before, beforeRows = d, rows
		}
	}
}

func stayStep(t *testing.T, world string, width int, d sessionDrawn) int {
	t.Helper()
	shown := map[stayPart]stayColumn{}
	used := 0
	for _, col := range d.stayColumns {
		shown[col.part] = col
		used += col.width + stayGap
	}
	if col, ok := shown[stayWorth]; !ok || col.width != stayWorthCells {
		t.Errorf("%s, at %d columns, an account's worth is %+v, shown %t, want it kept, %d cells", world, width, col, ok, stayWorthCells)
	}
	name, nameOK := shown[stayName]
	points, pointsOK := shown[stayPoints]
	if !nameOK || !pointsOK {
		t.Fatalf("%s, at %d columns, an account's name shows %t and its points %t, want both kept", world, width, nameOK, pointsOK)
	}
	_, requests := shown[stayRequests]
	_, time := shown[stayTime]
	names, bounds := stayNameCells(d.names), d.windowsCells
	given := []bool{
		stayWordsNarrow:   points.width < bounds.wide,
		stayNameNarrows:   name.width < names.natural,
		stayRequestsLeave: !requests,
		stayTimeLeaves:    !time,
		stayWindowsNarrow: points.width < bounds.short,
	}
	step := 0
	for s, way := range given {
		if way {
			step = s
		}
	}
	switch {
	case given[stayNameNarrows] && points.width > bounds.short:
		t.Errorf("%s, at %d columns, an account's name narrows with its points' words still wide", world, width)
	case given[stayWindowsNarrow] && (requests || time || name.width != names.least):
		t.Errorf("%s, at %d columns, its points' windows leave with its requests shown %t, its time %t and its name %d cells, over its least", world, width, requests, time, name.width)
	case requests && !time:
		t.Errorf("%s, at %d columns, its requests show without its time there, which leaves after them", world, width)
	}
	least := names.least + bounds.short + stayWorthCells + 2*stayGap
	switch {
	case !requests && least+stayTimeCells+stayRequestsCells+2*stayGap <= width:
		t.Errorf("%s, at %d columns, its requests left where they'd fit beside its name at its least and every window short", world, width)
	case !time && least+stayTimeCells+stayGap <= width:
		t.Errorf("%s, at %d columns, its time there left where it'd fit beside its name at its least and every window short", world, width)
	}
	if narrowed := given[stayWordsNarrow] || given[stayNameNarrows]; narrowed && used-stayGap < width {
		t.Errorf("%s, at %d columns, an account's row narrows a part with %d cells spare", world, width, width-used+stayGap)
	}
	return step
}

func TestAnAccountsRowHoldsStillAsItsFiguresChange(t *testing.T) {
	t.Parallel()
	docs := map[string]status.Document{"short names": pageDoc(), "a 26-cell name": pageLabelled("work-team-plan-for-the-org", "personal", "side")}
	cents := func(n int64) *ledger.Picodollars {
		p := ledger.Picodollars(n) * ledger.Picodollars(10_000_000_000)
		return &p
	}
	type figure struct {
		set  func(*views.SessionAccount)
		took bool
	}
	var figures []figure
	for _, points := range []int{0, 1, 9, 10, 100, 999, 1000, 1234} {
		figures = append(figures, figure{set: func(a *views.SessionAccount) {
			for key := range a.Points {
				a.Points[key] = points
			}
		}, took: points > 0})
	}
	for _, amount := range []int64{1, 999, 1000, 14_106, 999_999} {
		figures = append(figures, figure{set: func(a *views.SessionAccount) { a.Amount = cents(amount) }, took: true})
	}
	figures = append(figures, figure{set: func(a *views.SessionAccount) { a.Points = nil }})
	for world, doc := range docs {
		for width := 40; width <= 220; width++ {
			t.Run(fmt.Sprintf("%s at %d", world, width), func(t *testing.T) {
				t.Parallel()
				d, drawn := pageDrawn(pageFrame(t, moved(), width, 37), doc)
				want, wantShown := d.stayColumns, windowsShown(d, drawn)
				for i, s := range d.page.Stays(d.now)[:d.l.accounts] {
					for j, o := range d.page.Stays(d.now)[:i] {
						if len(s.PointsKeys()) == len(o.PointsKeys()) && wantShown[i] != wantShown[j] {
							t.Errorf("%s, at %d columns, rows of %d windows show %d and %d of them", world, width, len(s.PointsKeys()), wantShown[j], wantShown[i])
						}
					}
				}
				for i, figure := range figures {
					shown := moved()
					for a := range shown.Page.Accounts {
						figure.set(&shown.Page.Accounts[a])
					}
					d, drawn := pageDrawn(pageFrame(t, shown, width, 37), doc)
					if !slices.Equal(d.stayColumns, want) {
						t.Errorf("%s, at %d columns, with figures %d, an account's row is laid out %+v, want %+v as with the frames'", world, width, i, d.stayColumns, want)
					}
					if got := windowsShown(d, drawn); figure.took && !slices.Equal(got, wantShown) {
						t.Errorf("%s, at %d columns, with figures %d, the accounts' rows show %v windows, want %v as with the frames'", world, width, i, got, wantShown)
					}
				}
			})
		}
	}
}

func windowsShown(d sessionDrawn, drawn [][]rune) []int {
	shown := make([]int, d.l.accounts)
	for i := range shown {
		if points := stayText(drawn[d.l.accountsAt+i], d, stayPoints); points != "" {
			shown[i] = strings.Count(points, " · ") + 1
		}
	}
	return shown
}

func TestAnAccountsRowMeasuresTheWindowsTheSessionUsed(t *testing.T) {
	used := resumed()
	used.Page.Accounts[1].Points = map[string]int{"5h": 9, "7d": 1, "7d_oi": 2}
	unlisted := pageDocChanged(fableUnused)
	for width := 40; width <= 220; width++ {
		f := pageFrame(t, used, width, 37)
		d, drawn := pageDrawn(f, unlisted)
		points, _ := d.stayColumnOf(stayPoints)
		got := stayText(drawn[d.l.accountsAt+1], d, stayPoints)
		if fits := points.width >= d.windowsCells.short; fits != strings.Contains(got, " · 2 of") {
			t.Errorf("at %d columns, with %d cells to every window's %d, the row's points read %q, want Fable week's said where they fit", width, points.width, d.windowsCells.short, got)
		}
		alone := pageFrame(t, resumed(), width, 37)
		listed := alone.At(unlisted, sessionNow).sessionDrawn(unlisted, sessionNow)
		if listed.windowsCells != pointsCells(measuredKeys(listed.listedWindows(listed.m), nil)) {
			t.Errorf("at %d columns, with no model's own window used, the points are measured %+v, want by the windows listed alone", width, listed.windowsCells)
		}
	}
}

func TestAnAccountsPartsKeepToTheirColumns(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name            string
		requests, cents int
		said            [2]string
	}{
		{name: "at their most", requests: 99_999, cents: 999_999, said: [2]string{"99,999 requests", "$9999.99"}},
		{name: "past it", requests: 100_000, cents: 10_000_000, said: [2]string{"99,999+ requests", "$9999.99+"}},
	} {
		most := moved()
		for i := range most.Page.Accounts {
			most.Page.Accounts[i].Points = map[string]int{"5h": 1234, "7d": 1234, "7d_oi": 1234}
			most.Page.Accounts[i].Requests = tt.requests
			most.Page.Accounts[i].Worth = worthOf(tt.cents)
		}
		most.Page.Accounts[0].Points = map[string]int{"7d_oi": 1234}
		for _, world := range pageWorlds {
			for width := 40; width <= 220; width++ {
				d, drawn := pageDrawn(pageFrame(t, most, width, 37), world.doc())
				for i := range d.page.Stays(d.now)[:d.l.accounts] {
					row := drawn[d.l.accountsAt+i]
					said := strings.TrimRight(string(row), " ")
					if want := strings.Repeat(" ", stayGap) + tt.said[1]; !strings.HasSuffix(said, want) || strings.Contains(strings.TrimSuffix(said, tt.said[1]), "$") {
						t.Errorf("%s, %s, at %d columns, an account's row reads %q, want it to end %q", tt.name, world.name, width, said, want)
					}
					if got := stayText(row, d, stayRequests); got != "" && got != tt.said[0] {
						t.Errorf("%s, %s, at %d columns, an account's requests read %q, want %q", tt.name, world.name, width, got, tt.said[0])
					}
					for c, col := range d.stayColumns[:len(d.stayColumns)-1] {
						from := col.x + col.width
						if col.part == stayName && strings.ContainsRune("◆▲", row[from]) {
							from++
						}
						if gap := string(row[from:d.stayColumns[c+1].x]); strings.TrimSpace(gap) != "" {
							t.Errorf("%s, %s, at %d columns, an account's row reads %q, part %d running past its column into %q", tt.name, world.name, width, said, col.part, gap)
						}
					}
				}
			}
		}
	}
}

func pointsSessions() map[string]*SessionShown {
	return map[string]*SessionShown{"moved": moved(), "quiet": quiet(), "ended": ended(), "resumed": resumed()}
}

func TestAnAccountsWindowsComeBeforeItsRequests(t *testing.T) {
	t.Parallel()
	docs := map[string]status.Document{"short names": pageDoc(), "a 26-cell name": pageLabelled("work-team-plan-for-the-org", "personal", "side")}
	for world, doc := range docs {
		for name, shown := range pointsSessions() {
			for width := 58; width <= 170; width++ {
				d, drawn := pageDrawn(pageFrame(t, shown, width, 37), doc)
				for i, s := range d.page.Stays(d.now)[:d.l.accounts] {
					row := drawn[d.l.accountsAt+i]
					points := stayText(row, d, stayPoints)
					if strings.Contains(points, prose.Ellipsis) || strings.Count(points, " · ") != len(s.PointsKeys())-1 {
						t.Errorf("%s, %s, at %d columns, an account's points read %q, want its %d windows whole", world, name, width, points, len(s.PointsKeys()))
					}
					if got := stayText(row, d, stayRequests); width >= 129 && got != s.RequestsSaid() {
						t.Errorf("%s, %s, at %d columns, an account's requests read %q, want %q", world, name, width, got, s.RequestsSaid())
					}
				}
			}
		}
	}
}

func TestNoAccountsNameIsCutBesideBlankCells(t *testing.T) {
	t.Parallel()
	for _, world := range pageWorlds {
		names := stayNameCells(namesOf(world.doc().At(sessionNow, claudeLike)))
		for name, shown := range pointsSessions() {
			for width := 40; width <= 220; width++ {
				d, drawn := pageDrawn(pageFrame(t, shown, width, 37), world.doc())
				col, _ := d.stayColumnOf(stayName)
				if col.width >= names.natural {
					continue
				}
				points, _ := d.stayColumnOf(stayPoints)
				if end := points.x + points.width + stayGap; end < width-stayWorthCells {
					t.Errorf("%s, %s, at %d columns, the names are cut to %d of %d with the points ending at %d, want them to run to the worth at %d", world.name, name, width, col.width, names.natural, end, width-stayWorthCells)
				}
				least, listed := width, len(d.listedWindows(d.m))
				for i, s := range d.page.Stays(d.now)[:d.l.accounts] {
					if len(s.PointsKeys()) < listed {
						continue
					}
					drawnPoints := ansi.StringWidth(strings.TrimRight(string(drawn[d.l.accountsAt+i][points.x:points.x+points.width]), " "))
					least = min(least, points.width-drawnPoints)
				}
				if least < width && least >= d.windowsCells.one {
					t.Errorf("%s, %s, at %d columns, the names are cut to %d of %d with %d cells blank in every row's points, want fewer than a window's %d", world.name, name, width, col.width, names.natural, least, d.windowsCells.one)
				}
			}
		}
	}
}

func (d sessionDrawn) stayColumnOf(p stayPart) (stayColumn, bool) {
	i := slices.IndexFunc(d.stayColumns, func(col stayColumn) bool { return col.part == p })
	if i < 0 {
		return stayColumn{}, false
	}
	return d.stayColumns[i], true
}

func TestTheShortNowRowsGiveTheirNamesOneWidth(t *testing.T) {
	t.Parallel()
	doings := []views.Activity{
		{Doing: views.Asking}, {Doing: views.Answering}, {Doing: views.Throttled, Status: 429},
		{Doing: views.Refused, Status: 403}, {Doing: views.Idle, Since: sessionNow.Add(-9 * time.Minute)},
	}
	runs := []time.Duration{59 * time.Minute, 61 * time.Minute, 10 * time.Hour}
	long := pageLabelled("work-team-plan-for-the-org", "personal-research-writing", "side-hustle-consulting")
	cases := map[string]struct {
		reason string
		doc    status.Document
	}{
		"its own move, row 8 the longer":     {doc: pageLabelled("work-team-plan-for-the-org", "personal", "side")},
		"the global pin's, row 7 the longer": {reason: status.ReasonMovedByPin, doc: long},
	}
	for case_, c := range cases {
		reason, doc := c.reason, c.doc
		between := false
		for width := 40; width <= 60; width++ {
			widths := map[int]bool{}
			for _, doing := range doings {
				for _, run := range runs {
					shown := moved()
					shown.Page.Activity, shown.Page.Started = doing, sessionNow.Add(-run)
					if reason != "" {
						shown.Page.Moves[0].Reason = reason
					}
					d, drawn := pageDrawn(pageFrame(t, shown, width, 37), doc)
					where := d.page.Where(d.now)
					cells := d.shortNamesCells(where)
					widths[cells], between = true, between || cells > labelLeast && cells < labelMost
					row7, row8 := string(drawn[d.l.now]), strings.TrimRight(string(drawn[d.l.now+1]), " ")
					if a, b := sideNamed(row7), sideNamed(row8); a != "" && b != "" && a != b {
						t.Errorf("%s, at %d columns, rows 7 and 8 read %q and %q, want side named alike", case_, width, strings.TrimRight(row7, " "), row8)
					}
					atLeast := d.wordsAt(where.Short, mutedInk, labelCutAt(labelLeast)).width() + sessionShortApart + ansi.StringWidth(d.page.RanSaidWidest(d.now))
					if why := d.wordsAt(where.Short, mutedInk, labelCutAt(cells)).plain(); atLeast <= width && !strings.HasPrefix(row8, why) {
						t.Errorf("%s, at %d columns, row 8 reads %q, want %q whole, as its names at their least let it", case_, width, row8, why)
					}
				}
			}
			if len(widths) != 1 {
				t.Errorf("%s, at %d columns, the short rows' names take %v cells as the session works, want one", case_, width, slices.Collect(maps.Keys(widths)))
			}
		}
		if !between {
			t.Errorf("%s, from 40 to 60 columns, the names are never between a label's least and its most, want them narrowing a cell at a time", case_)
		}
	}
}

func sideNamed(row string) string {
	for word := range strings.FieldsSeq(row) {
		if strings.HasPrefix(word, "side-") {
			return word
		}
	}
	return ""
}

func TestOnlyASessionThatCanAskKeepsAskingsCells(t *testing.T) {
	t.Parallel()
	over := moved()
	over.Page.Activity = views.Activity{Doing: views.Ended, Since: at(14, 0)}
	quiet := moved()
	quiet.Page.Activity = views.Activity{Since: sessionNow.Add(-9 * time.Minute)}
	for width := 40; width <= 220; width++ {
		running := pageLaid(pageFrame(t, moved(), width, 37), pageDoc())
		between := pageLaid(pageFrame(t, quiet, width, 37), pageDoc())
		ended := pageLaid(pageFrame(t, over, width, 37), pageDoc())
		if !slices.Equal(running.turnColumns, between.turnColumns) {
			t.Errorf("at %d columns, a quiet session's turns are laid out\n%+v\nwant them as a running one's\n%+v", width, between.turnColumns, running.turnColumns)
		}
		if _, ok := ended.turnColumnOf(turnAsking); ok {
			t.Errorf("at %d columns, an ended session's turns keep ↑ asking's cells", width)
		}
		tools, ok := running.turnColumnOf(turnTools)
		endedTools, _ := ended.turnColumnOf(turnTools)
		if ok && tools.width < toolsMost && endedTools.width <= tools.width {
			t.Errorf("at %d columns, an ended session's tools is %d cells wide, want more than a running one's %d", width, endedTools.width, tools.width)
		}
	}
}

func TestTheNowRowsNeverCutATime(t *testing.T) {
	t.Parallel()
	for _, world := range pageWorlds {
		for _, state := range nowStates() {
			for width := 40; width <= 220; width++ {
				d, drawn := pageDrawn(pageFrame(t, state.shown, width, 37), world.doc())
				where := d.page.Where(d.now)
				rows := string(drawn[d.l.now]) + "\n" + string(drawn[d.l.now+1])
				for _, p := range slices.Concat(where.OnSince, where.Why, where.Short) {
					if p.Kind != status.PartTime {
						continue
					}
					for cut := 1; cut < len([]rune(p.Text)); cut++ {
						if part := string([]rune(p.Text)[:cut]) + prose.Ellipsis; strings.Contains(rows, part) {
							t.Errorf("%s, %s, at %d columns, the now rows read\n%s\nwant %q whole or gone", world.name, state.name, width, rows, p.Text)
						}
					}
				}
			}
		}
	}
}

func TestTheShortNowRowsNarrowTheirNamesFirst(t *testing.T) {
	states := nowStates()
	tests := []struct {
		shown *SessionShown
		row   int
		whole string
	}{
		{shown: states[2].shown, row: 1, whole: " from 16:02: its cap"},
		{shown: states[4].shown, row: 1, whole: " has no room"},
		{shown: states[1].shown, row: 0, whole: " ◆ since it started"},
	}
	for _, tt := range tests {
		d, drawn := pageDrawn(pageFrame(t, tt.shown, 73, 37), pageWorlds[1].doc())
		row := strings.TrimRight(string(drawn[d.l.now+tt.row]), " ")
		if d.nowWide || !strings.Contains(row, tt.whole) {
			t.Errorf("at 73 columns, row %d reads %q, want it short, saying %q whole", d.l.now+tt.row+1, row, tt.whole)
		}
		for word := range strings.FieldsSeq(row) {
			if cut := strings.TrimSuffix(word, ","); strings.HasSuffix(cut, prose.Ellipsis) && ansi.StringWidth(cut) < labelLeast {
				t.Errorf("at 73 columns, row %d reads %q, a name cut under a label's least", d.l.now+tt.row+1, row)
			}
		}
	}
}

func TestATurnsWorthIsWholeToItsBound(t *testing.T) {
	shown := moved()
	plus := worthOf(11411)
	plus.Unpriced = []string{"claude-fable-1"}
	worths := []views.Worth{{Unpriced: []string{"claude-fable-1"}}, plus, worthOf(99_999), worthOf(1_000_000)}
	said := []string{"unpriced", "$114.11+", "$999.99", "$999.99+"}
	for i, w := range worths {
		shown.Page.Turns[i].Worth = w
	}
	for _, world := range pageWorlds {
		for width := 40; width <= 220; width++ {
			d, rows := pageDrawn(pageFrame(t, shown, width, 37), world.doc())
			for i, want := range said {
				if got := turnText(rows[d.l.turnsAt+i], d, turnWorth); got != want {
					t.Errorf("%s, at %d columns, turn %d's worth reads %q, want %q whole", world.name, width, shown.Page.Turns[i].Turn, got, want)
				}
			}
		}
	}
}

func TestANarrowTurnsRowKeepsItsFiguresAndMovesWhole(t *testing.T) {
	sessions := []*SessionShown{moved(), quiet(), ended(), resumed()}
	for width := 40; width <= 52; width++ {
		for _, shown := range sessions {
			d, rows := pageDrawn(pageFrame(t, shown, width, 44), pageDoc())
			shownTurns, _, _ := d.turnsShown()
			for i := range shownTurns {
				row := rows[d.l.turnsAt+i]
				for _, p := range []turnPart{turnStarted, turnRequests, turnWorth, turnOn} {
					if text := turnText(row, d, p); strings.Contains(text, prose.Ellipsis) {
						t.Errorf("at %d columns, turn row %q cuts %q", width, strings.TrimRight(string(row), " "), text)
					}
				}
			}
			gaps := slices.Collect(func(yield func(int) bool) {
				for i := 1; i < len(d.turnColumns); i++ {
					if !yield(d.turnColumns[i].x - d.turnColumns[i-1].end()) {
						return
					}
				}
			})
			if want := turnGap - min(1, max(0, 50-width)); slices.ContainsFunc(gaps, func(g int) bool { return g != want }) {
				t.Errorf("at %d columns, the turns' gaps are %v, want each %d", width, gaps, want)
			}
		}
	}
}

func TestATurnsToolsLeaveWhole(t *testing.T) {
	shown := moved()
	shown.Page.Turns[0].Tools = []views.ToolCalls{{Tool: "mcp__server__a_tool_named_long", Times: 3}, {Tool: "Read", Times: 2}}
	for width := 40; width <= 220; width++ {
		d, rows := pageDrawn(pageFrame(t, shown, width, 37), pageDoc())
		col, ok := d.turnColumnOf(turnTools)
		if !ok {
			continue
		}
		for i, turn := range shown.Page.Turns[:d.l.turns] {
			got, each := turnText(rows[d.l.turnsAt+i], d, turnTools), turn.ToolsEach()
			whole := len(each) == 0 && got == ""
			for n := 1; n <= len(each); n++ {
				whole = whole || got == turn.ToolsSaidFirst(n)
			}
			if !whole && got != prose.Cut(each[0], col.width) {
				t.Errorf("at %d columns, turn %d's tools read %q, want whole tools, or the first alone cut", width, turn.Turn, got)
			}
		}
	}
}

func TestNoRowReadsADoubledEllipsis(t *testing.T) {
	t.Parallel()
	for _, world := range pageWorlds {
		for _, state := range nowStates() {
			for width := 40; width <= 220; width++ {
				_, drawn := pageDrawn(pageFrame(t, state.shown, width, 37), world.doc())
				for y, row := range drawn {
					if strings.Contains(string(row), prose.Ellipsis+prose.Ellipsis) {
						t.Errorf("%s, %s, at %d columns, row %d reads %q", world.name, state.name, width, y+1, strings.TrimRight(string(row), " "))
					}
				}
			}
		}
	}
}

func namesShrank(then, now []int) bool {
	if len(then) != len(now) {
		return true
	}
	for i := range now {
		if now[i] < then[i] {
			return true
		}
	}
	return false
}

func namesShown(on string) []int {
	names := strings.Split(strings.ReplaceAll(on, moveArrow, moveArrowTight), moveArrowTight)
	shown := make([]int, 0, 2)
	for _, name := range []string{names[0], names[len(names)-1]}[:min(2, len(names))] {
		shown = append(shown, ansi.StringWidth(strings.TrimSuffix(name, prose.Ellipsis)))
	}
	return shown
}

func TestAMovesSecondNameGivesWayBeforeTheDetails(t *testing.T) {
	doc := pageLabelled("work-team-plan", "personal-research", "side-hustle-consulting")
	cut := 0
	for width := 40; width <= 220; width++ {
		d, rows := pageDrawn(pageFrame(t, moved(), width, 37), doc)
		_, read := d.turnColumnOf(turnRead)
		move, one := turnText(rows[d.l.turnsAt+1], d, turnOn), turnText(rows[d.l.turnsAt+2], d, turnOn)
		if !read {
			continue
		}
		if spaced := move == "work-team-plan → side-hustle-consulting"; !spaced && !strings.HasPrefix(move, "work-team-plan→si") || one != "work-team-plan" {
			t.Errorf("at %d columns, read shows beside a move named %q and one account %q, want the first whole, si… at the least, and the one whole", width, move, one)
		}
		if strings.HasSuffix(move, prose.Ellipsis) {
			cut++
		}
	}
	if cut == 0 {
		t.Error("no width shows read beside a move cut, want its second name to give way first")
	}
}
