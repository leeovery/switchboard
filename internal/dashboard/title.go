package dashboard

import (
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/leeovery/switchboard/internal/dashboard/flex"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/theme"
)

const titleGap = 2

const poolGap = 1

var pill = line{{" SWITCHBOARD ", ink{token: theme.Canvas, on: hue{token: theme.AccentPrimary}, bold: true}}}

var (
	tabInk      = ink{token: theme.TextSubtle}
	shownTabInk = ink{token: theme.TextPrimary, on: hue{token: theme.BgSelection}, bold: true}
	// The date and time are kept bright behind a card, as the clock ticks on.
	dateInk = ink{token: theme.TextMuted, kept: true}
	timeInk = ink{token: theme.TextSecondary, bold: true, kept: true}
)

const (
	dateLeaves = iota + 1
	timeLeaves
)

type titlePiece struct {
	words line
	part  flex.Part
}

func fixedPiece(words line, turn int) titlePiece {
	return titlePiece{words: words, part: flex.Part{Least: words.width(), Natural: words.width(), Leaves: turn}}
}

func (f Frame) title(c *canvas, now time.Time) {
	c.line(0, 0, pill)
	c.line(pill.width()+poolGap, 0, f.poolName())
	end := f.tabs(c)
	if !f.Clock.IsZero() {
		now = f.Clock
	}
	clocked(c, f.Width, end, now)
}

// TickSlack sets a tick past the boundary it waits for: the clock can run a
// little behind the timer, and mustn't read the old second.
const TickSlack = 50 * time.Millisecond

func TickDelay(now time.Time) time.Duration {
	return now.Truncate(time.Second).Add(time.Second).Sub(now) + TickSlack
}

func clocked(c *canvas, width, end int, now time.Time) bool {
	pieces := []titlePiece{
		{part: flex.Part{Least: end, Natural: end}},
		{part: flex.Part{Least: titleGap, Grows: true}},
		fixedPiece(line{{prose.Day(now) + "  ", dateInk}}, dateLeaves),
		fixedPiece(line{{prose.ToTheSecond(now, now), timeInk}}, timeLeaves),
	}
	parts := make([]flex.Part, len(pieces))
	for i, p := range pieces {
		parts[i] = p.part
	}
	spans, fits := flex.Lay(width, parts...)
	for i, p := range pieces {
		if p.words != nil && !spans[i].Left {
			c.line(spans[i].At, 0, p.words)
		}
	}
	return fits
}

func (f Frame) titleRows() int {
	tabs := f.tabsAt()
	return tabs[len(tabs)-1].y + 1
}

type tabAt struct {
	view View
	x, y int
}

const phoneTabsY = 2

func (f Frame) tabsAt() []tabAt {
	if f.phone() {
		return f.tabsAlong(0, phoneTabsY, 0, tabRows(f.tabWidths(), f.Width))
	}
	return f.tabsAlong(f.tabsFrom(), 0, 1, []int{len(Views())})
}

func (f Frame) tabsFrom() int {
	return f.leadEnd() + titleGap
}

// poolName writes this one space either side, and poolNameCells counts it.
const poolPad = 1

func (f Frame) poolName() line {
	named := f.Pool.Named()
	if named == "" {
		return nil
	}
	in := poolInk(f.Pool.Turn)
	label := line{{prose.Clean(named), in}}.fit(f.poolNameRoom())
	return slices.Concat(line{{" ", in}}, label, line{{" ", in}})
}

func poolInk(turn float64) ink {
	return ink{token: theme.Canvas, on: hue{token: theme.AccentPrimary, turn: turn}, bold: true}
}

// It must agree with poolName's width. It doesn't draw it, and clones the label:
// it runs at every layout, and prose.Clean keeps what it's given, which would send
// the frame's contents to the heap each time.
func (f Frame) poolNameCells() int {
	named := f.Pool.Named()
	if named == "" {
		return 0
	}
	return min(ansi.StringWidth(prose.Clean(strings.Clone(named))), f.poolNameRoom()) + 2*poolPad
}

func (f Frame) poolNameRoom() int {
	room := f.Width - pill.width() - poolGap - 2*poolPad
	if !f.phone() {
		room -= titleGap + f.tabsWidth()
	}
	return max(room, 1)
}

func (f Frame) leadEnd() int {
	if cells := f.poolNameCells(); cells > 0 {
		return pill.width() + poolGap + cells
	}
	return pill.width()
}

func (f Frame) tabsWidth() int {
	widths := f.tabWidths()
	total := len(widths) - 1
	for _, w := range widths {
		total += w
	}
	return total
}

func (f Frame) tabsAlong(x, y, gap int, counts []int) []tabAt {
	views := Views()
	tabs := make([]tabAt, 0, len(views))
	for row, count := range counts {
		at := x
		for _, v := range views[len(tabs) : len(tabs)+count] {
			tabs = append(tabs, tabAt{view: v, x: at, y: y + row})
			at += f.tab(v).width() + gap
		}
	}
	return tabs
}

func (f Frame) tabWidths() []int {
	views := Views()
	widths := make([]int, len(views))
	for i, v := range views {
		widths[i] = f.tab(v).width()
	}
	return widths
}

// The split depends only on the count of rows, so a tab changes row only when that
// does.
func tabRows(widths []int, room int) []int {
	if len(widths) == 0 {
		return nil
	}
	widestTab, total := slices.Max(widths), 0
	for _, w := range widths {
		total += w
	}
	rows := len(filled(widths, max(room, widestTab)))
	for widest := max(widestTab, (total+rows-1)/rows); ; widest++ {
		if split := filled(widths, widest); len(split) <= rows {
			return split
		}
	}
}

// No tab may be wider than room.
func filled(widths []int, room int) []int {
	counts := []int{0}
	taken := 0
	for _, w := range widths {
		if taken+w > room {
			counts, taken = append(counts, 0), 0
		}
		counts[len(counts)-1]++
		taken += w
	}
	return counts
}

func (f Frame) tabs(c *canvas) int {
	end := f.leadEnd()
	for _, t := range f.tabsAt() {
		if x := c.line(t.x, t.y, f.tab(t.view)); t.y == 0 {
			end = x
		}
	}
	return end
}

func (f Frame) tab(v View) line {
	if v == f.View {
		return line{{" " + v.Title() + " ", shownTabInk}}
	}
	return line{{" " + v.Title() + " ", tabInk}}
}
