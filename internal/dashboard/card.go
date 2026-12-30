package dashboard

import (
	"slices"
	"strings"

	"github.com/leeovery/switchboard/internal/dashboard/flex"
	"github.com/leeovery/switchboard/internal/theme"
)

const helpWidth = 128

const cardInset = 3

type Opened interface {
	card(f Frame) Card
}

type Card struct {
	title  string
	titled line
	width  int
	body   []line
	keys   []Key
	scroll cardScroll
	lit    bodyRows
	of     *ofLine
	// In the blank row over the keys, so it moves nothing.
	note line
	// live leaves the page behind unfaded, and low stands the card just over the key line.
	live, low bool
}

type ofLine struct {
	row    int
	top    int
	placed bool
}

func (k Card) kept() []int {
	if k.of == nil {
		return nil
	}
	return []int{k.of.row}
}

// cells 0 lights from a cell before the content to a cell after it.
type bodyRows struct {
	first, n int
	x, cells int
}

type cardScroll struct {
	above, below int
}

var cardMargin = flex.Part{Least: 1, Natural: 1}

func (f Frame) cardWidth(natural int) int {
	width, _ := f.cardOn(natural)
	return width
}

func (f Frame) cardOn(natural int) (width int, whole bool) {
	return cardAcross(f.Width, natural)
}

func cardAcross(width, natural int) (int, bool) {
	card := flex.Part{Least: natural, Natural: natural}
	if s, fits := flex.Lay(width, cardMargin, card, cardMargin); fits {
		return s[1].Size, true
	}
	card.Least = 0
	s, _ := flex.Lay(width, cardMargin, card, cardMargin)
	return s[1].Size, false
}

func (f Frame) bodyRoom(spare int, keys bool) int {
	return f.Height - spare - chrome(keys)
}

func chrome(keys bool) int {
	if keys {
		return 5
	}
	return 4
}

func (f Frame) CardScrolling() Scrolling {
	if f.Card == nil {
		return Scrolling{}
	}
	card := f.Card.card(f)
	return Scrolling{Most: card.scroll.above + card.scroll.below, Page: len(card.shown(f.Height))}
}

func (k Card) box(width, height int) (x, y, w, h int) {
	h = len(k.shown(height)) + chrome(len(k.keys) > 0)
	y = max((height-h)/2, 0)
	switch {
	case k.of != nil && k.of.placed:
		y = k.of.top
	case k.low:
		y = max(height-1-h, 0)
	}
	return (width - k.width) / 2, y, k.width, h
}

func (k Card) shown(height int) []line {
	return k.body[:min(len(k.body), max(height-chrome(len(k.keys) > 0), 0))]
}

func (k Card) draw(c *canvas) {
	keys := len(k.keys) > 0
	x, y, _, height := k.box(c.width, c.height())
	inside, content := max(k.width-2, 0), max(k.width-2*cardInset, 0)
	title := k.titled
	if title == nil {
		title = line{{k.title, headingInk}}
	}
	title = slices.Concat(line{{"─ ", dimInk}}, title, line{{" ", dimInk}}).fit(inside)
	c.text(x, y, "╭", dimInk)
	c.text(c.line(x+1, y, title), y, rule(inside-title.width())+"╮", dimInk)
	for row := 1; row < height-1; row++ {
		c.text(x, y+row, "│"+strings.Repeat(" ", inside)+"│", dimInk)
	}
	shown := k.shown(c.height())
	for i, l := range shown {
		c.line(x+cardInset, y+2+i, l.fit(content))
	}
	from, cells := k.lit.x, k.lit.cells
	if cells == 0 {
		from, cells = 0, content+2
	}
	for row := k.lit.first; row < min(k.lit.first+k.lit.n, len(shown)); row++ {
		c.surface(x+cardInset-1+from, y+2+row, cells, hue{token: theme.BgSelection})
	}
	if keys {
		c.line(x+cardInset, y+height-3, k.note.fit(content))
		c.right(x+k.width-cardInset, y+height-2, keyRow(k.keys).fit(content))
	}
	c.text(x, y+height-1, "╰"+rule(inside)+"╯", dimInk)
}

func keyRow(keys []Key) line {
	var l line
	for i, k := range keys {
		if i > 0 {
			l = append(l, spaces(keysApart))
		}
		l = append(l, k.words()...)
	}
	return l
}
