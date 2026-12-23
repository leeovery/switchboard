package dashboard

import (
	"strings"

	"github.com/leeovery/switchboard/internal/dashboard/flex"
	"github.com/leeovery/switchboard/internal/dashboard/graphemes"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/theme"
)

// Field is a text field as it's drawn. Cursor and From are in glyphs, not bytes,
// From being the first its box shows. Hidden draws each glyph as a dot.
type Field struct {
	Value  string
	Cursor int
	From   int
	Typing bool
	Hidden bool
}

var hiddenGlyph = grapheme{text: "•", cells: 1}

type textField struct {
	name, hint, wrong string
	field             Field
}

const (
	fieldNameCells = 9
	fieldBoxCells  = 24
	fieldHintGap   = 3
)

const (
	fieldName = iota
	fieldBox
	fieldHint
)

var (
	typingInk = ink{token: theme.TextPrimary, bold: true, on: hue{token: theme.BgSubtle}}
	caretInk  = ink{token: theme.BgSubtle, bold: true, on: hue{token: theme.TextPrimary}}
)

func fieldParts(width int) []flex.Span {
	spans, _ := flex.Lay(width, []flex.Part{
		fieldName: {Least: fieldNameCells, Natural: fieldNameCells},
		fieldBox:  {Least: fieldBoxCells, Natural: fieldBoxCells},
		fieldHint: {Least: 1, Grows: true, Leaves: 1, Gap: fieldHintGap},
	}...)
	return spans
}

func (f textField) draw(c *canvas, x, y, width int) int {
	spans := fieldParts(width)
	name, box, hint := spans[fieldName], spans[fieldBox], spans[fieldHint]
	c.line(x+name.At, y, line{{f.name, dimInk}}.fit(name.Size))
	at, room := x+box.At+1, box.Size-1
	if f.field.Typing {
		c.surface(x+box.At, y, box.Size, typingInk.on)
		c.line(at, y, f.field.typed(room))
	} else {
		c.line(at, y, line{{spelt(f.field.glyphs()), secondaryInk}}.fit(room))
	}
	if !hint.Left {
		c.line(x+hint.At, y, line{{f.hint, faintInk}}.fit(hint.Size))
	}
	next := y + 1
	for _, l := range f.wrongLines(width) {
		c.line(at, next, l)
		next++
	}
	return next
}

func (f textField) wrongLines(width int) []line {
	if f.wrong == "" {
		return nil
	}
	return line{{f.wrong, errorInk}}.wrap(width - valueAt(width))
}

func valueAt(width int) int {
	return fieldParts(width)[fieldBox].At + 1
}

const fieldRoom = fieldBoxCells - 1

// InView is f with From moved as little as brings the cursor into view, and back
// so no room is left blank that the value could fill.
func (f Field) InView() Field {
	f.From = f.typedView().first(fieldRoom)
	return f
}

func (f Field) typedView() fieldView {
	gs := f.glyphs()
	cursor := min(max(f.Cursor, 0), len(gs))
	return fieldView{glyphs: gs, cursor: cursor, from: min(max(f.From, 0), cursor)}
}

func (f Field) glyphs() []grapheme {
	var gs []grapheme
	for g, cells := range graphemes.In(f.Value) {
		if f.Hidden {
			gs = append(gs, hiddenGlyph)
			continue
		}
		gs = append(gs, grapheme{text: g, cells: cells})
	}
	return gs
}

// between draws the cursor in a cell of its own between glyphs, as the Log's find
// does, not on the glyph it's at.
type fieldView struct {
	glyphs       []grapheme
	cursor, from int
	between      bool
}

// A glyph that takes no cell, as a stray combining mark, gets a blank, so the
// cursor shows.
func (v fieldView) caret() grapheme {
	if v.cursor < len(v.glyphs) && v.glyphs[v.cursor].width() > 0 {
		return v.glyphs[v.cursor]
	}
	return grapheme{text: " ", cells: 1}
}

func (v fieldView) caretCells() int {
	if v.between {
		return 1
	}
	return v.caret().width()
}

func (v fieldView) after() int {
	if v.between {
		return v.cursor
	}
	return min(v.cursor+1, len(v.glyphs))
}

func (v fieldView) cells(i, j int) int {
	n := 0
	for k := i; k < j; k++ {
		if k == v.cursor && !v.between {
			n += v.caret().width()
		} else {
			n += v.glyphs[k].width()
		}
	}
	return n
}

func cutBefore(from int) int {
	return min(from, 1)
}

func (v fieldView) shows(from, room int) bool {
	used := cutBefore(from) + v.cells(from, v.cursor) + v.caretCells()
	rest := v.cells(v.after(), len(v.glyphs))
	return used+rest <= room || used+1 <= room
}

func (v fieldView) fits(from, room int) bool {
	return cutBefore(from)+v.cells(from, len(v.glyphs))+1 <= room
}

func (v fieldView) first(room int) int {
	from := v.from
	for from < v.cursor && !v.shows(from, room) {
		from++
	}
	for from > 0 && v.fits(from-1, room) {
		from--
	}
	return from
}

func (v fieldView) shown(room int) (from, to int) {
	from, to = v.first(room), v.after()
	used := cutBefore(from) + v.cells(from, v.cursor) + v.caretCells()
	if used+v.cells(to, len(v.glyphs)) <= room {
		return from, len(v.glyphs)
	}
	for to < len(v.glyphs) && used+v.glyphs[to].width()+1 <= room {
		used += v.glyphs[to].width()
		to++
	}
	return from, to
}

func (f Field) typed(room int) line {
	v := f.typedView()
	from, to := v.shown(room)
	var l line
	if from > 0 {
		l = line{{prose.Ellipsis, typingInk}}
	}
	l = append(l, span{spelt(v.glyphs[from:v.cursor]), typingInk}, span{v.caret().text, caretInk}, span{spelt(v.glyphs[v.after():to]), typingInk})
	if to < len(v.glyphs) {
		l = append(l, span{prose.Ellipsis, typingInk})
	}
	return l
}

func spelt(gs []grapheme) string {
	var b strings.Builder
	for _, g := range gs {
		b.WriteString(g.text)
	}
	return b.String()
}
