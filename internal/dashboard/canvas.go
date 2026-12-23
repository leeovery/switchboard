package dashboard

import (
	"slices"
	"strings"
	"unique"

	"github.com/leeovery/switchboard/internal/dashboard/graphemes"
)

// canvas is a frame as a grid of cells. What's drawn off it or outside its clip
// is dropped, but one that grows takes in rows past its foot.
type canvas struct {
	width int
	cells [][]cell
	grows bool
	// held, where set, are the only rows given cells: drawing on any other is
	// dropped.
	held *rowsHeld
	clip *bounds
	// traces holds traces to paint at a shared scale once all are drawn. nil paints
	// each as it's drawn.
	traces *[]tracing
	heads  *[]headed
}

// A glyph two cells wide is followed by a cell whose glyph is "".
type cell struct {
	glyph string
	ink   ink
	mark  unique.Handle[mark]
}

type mark struct {
	number Number
	bar    Ref
	cued   bool
	cord   Plug
	loose  bool
}

var blank = cell{glyph: " "}

func newCanvas(width, height int) *canvas {
	c := &canvas{width: max(width, 0), heads: new([]headed)}
	c.grow(height)
	return c
}

func growing(width int) *canvas {
	c := newCanvas(width, 0)
	c.grows = true
	return c
}

func growingHeld(width, first, rows int) *canvas {
	c := growing(width)
	c.held = &rowsHeld{first: first, rows: rows}
	return c
}

type rowsHeld struct {
	first, rows int
}

func (r rowsHeld) holds(y int) bool {
	return y >= r.first && y < r.first+r.rows
}

func (r rowsHeld) meets(top, foot int) bool {
	return r.rows > 0 && foot >= r.first && top < r.first+r.rows
}

func (c *canvas) holds(y int) bool {
	return c.held == nil || c.held.holds(y)
}

func (c *canvas) heading(at, first int) {
	*c.heads = append(*c.heads, headed{at: at, first: first})
}

func (c *canvas) headings() []headed {
	return slices.SortedFunc(slices.Values(*c.heads), func(a, b headed) int { return a.at - b.at })
}

func (c *canvas) height() int {
	return len(c.cells)
}

func (c *canvas) grow(height int) {
	for len(c.cells) < height {
		if c.held != nil && !c.held.holds(len(c.cells)) {
			c.cells = append(c.cells, nil)
			continue
		}
		row := make([]cell, c.width)
		for i := range row {
			row[i] = blank
		}
		c.cells = append(c.cells, row)
	}
}

// within is only for a canvas that doesn't grow: the copy wouldn't keep rows
// grown through it.
func (c *canvas) within(b bounds) *canvas {
	in := *c
	if c.clip != nil {
		b = b.and(*c.clip)
	}
	in.clip = &b
	return &in
}

func (c *canvas) at(x, y int) *cell {
	if c.grows && x >= 0 && x < c.width {
		c.grow(y + 1)
	}
	if x < 0 || x >= c.width || y < 0 || y >= len(c.cells) || c.cells[y] == nil || c.clip != nil && !c.clip.holds(x, y) {
		return nil
	}
	return &c.cells[y][x]
}

func (c *canvas) emboldened(x, y, width int) {
	for i := range width {
		if here := c.at(x+i, y); here != nil {
			here.ink.bold = true
		}
	}
}

func (c *canvas) text(x, y int, text string, k ink) int {
	for g, cells := range graphemes.In(text) {
		if cells > 0 {
			c.put(x, y, grapheme{text: g, cells: cells}, k)
			x += cells
		}
	}
	return x
}

type grapheme struct {
	text  string
	cells int
}

func (g grapheme) width() int {
	return g.cells
}

func (g grapheme) wide() bool {
	return g.width() == 2
}

// The mark is kept on the cell, not in its ink: it changes nothing of how the
// cell is drawn.
func (c *canvas) put(x, y int, g grapheme, k ink) {
	for i := range g.width() {
		c.clear(x+i, y)
	}
	first, last := c.at(x, y), c.at(x+g.width()-1, y)
	if first == nil || last == nil {
		return
	}
	marked := k.mark
	k.mark = unique.Handle[mark]{}
	*first = cell{glyph: g.text, ink: k, mark: marked}
	if g.wide() {
		*last = cell{ink: k, mark: marked}
	}
}

func (c *canvas) clear(x, y int) {
	here := c.at(x, y)
	if here == nil {
		return
	}
	if here.glyph == "" {
		if before := c.at(x-1, y); before != nil {
			*before = blank
		}
	} else if after := c.at(x+1, y); after != nil && after.glyph == "" {
		*after = blank
	}
	*here = blank
}

func (c *canvas) line(x, y int, l line) int {
	for _, s := range l {
		x = c.text(x, y, s.text, s.ink)
	}
	return x
}

func (c *canvas) right(end, y int, l line) int {
	start := end - l.width()
	c.line(start, y, l)
	return start
}

func (c *canvas) rightFit(end, edge, y int, parts ...part) int {
	fitted := fitParts(edge-(end-partsWidth(parts)), parts...)
	return c.right(min(end, edge), y, fitted)
}

func (c *canvas) surface(x, y, width int, on hue) {
	for i := range width {
		if here := c.at(x+i, y); here != nil {
			here.ink.on = on
		}
	}
}

func (c *canvas) surfaceUnder(x, y, width int, on hue) {
	for i := range width {
		if here := c.at(x+i, y); here != nil && here.ink.on == (hue{}) {
			here.ink.on = on
		}
	}
}

func (c *canvas) barred(x, y, n int, ref Ref) {
	bar := unique.Make(mark{bar: ref})
	for i := range n {
		if here := c.at(x+i, y); here != nil {
			here.mark = bar
		}
	}
}

func (c *canvas) marked(cells []point, m mark) {
	handle := unique.Make(m)
	for _, p := range cells {
		if here := c.at(p.x, p.y); here != nil {
			here.mark = handle
		}
	}
}

func (c *canvas) cued(x, y, n int) {
	plain := unique.Make(mark{cued: true})
	for i := range n {
		switch here := c.at(x+i, y); {
		case here == nil:
		case here.mark == (unique.Handle[mark]{}):
			here.mark = plain
		default:
			m := here.mark.Value()
			m.cued = true
			here.mark = unique.Make(m)
		}
	}
}

func (c *canvas) paste(from *canvas, first, y, rows int) {
	for i := range rows {
		if first+i < 0 || first+i >= from.height() {
			continue
		}
		for x, here := range from.cells[first+i] {
			if there := c.at(x, y+i); there != nil {
				*there = here
			}
		}
	}
}

func (c *canvas) fade(kept ...int) {
	for y, row := range c.cells {
		if slices.Contains(kept, y) {
			continue
		}
		for x := range row {
			if !row[x].ink.kept {
				row[x].ink.behind, row[x].ink.bold = true, false
			}
		}
	}
}

func (c *canvas) rows(look Look) []string {
	rows := make([]string, len(c.cells))
	for y := range rows {
		rows[y] = c.row(y, look)
	}
	return rows
}

// A blank shows only its surface, and its fade behind a card, so it runs on in
// the ink before it on the same surface.
func (c *canvas) row(y int, look Look) string {
	cells := c.cells[y]
	end := len(cells)
	for !look.paints && end > 0 && cells[end-1].glyph == " " && cells[end-1].ink.on == (hue{}) {
		end--
	}
	var b, run strings.Builder
	var pen ink
	for _, here := range cells[:end] {
		k := here.ink
		switch {
		case here.glyph == "":
			continue
		case here.glyph == " " && k.on == pen.on:
			k = pen
		case here.glyph == " ":
			k = ink{on: k.on, behind: k.behind}
		}
		if k != pen {
			b.WriteString(look.render(run.String(), pen))
			run.Reset()
			pen = k
		}
		run.WriteString(here.glyph)
	}
	b.WriteString(look.render(run.String(), pen))
	return b.String()
}
