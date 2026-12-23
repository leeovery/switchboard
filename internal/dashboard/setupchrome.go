package dashboard

import (
	"slices"
	"strconv"

	"github.com/leeovery/switchboard/internal/dashboard/flex"
	"github.com/leeovery/switchboard/internal/setup"
)

const setupTabsAfter = 4

const (
	setupIndent  = 2
	factLabelAt  = 5
	factDetailAt = 26
)

var (
	setupName  = line{{"setup", titleInk}}
	setupApart = span{"  ·  ", faintInk}
)

func (s Setup) title(c *canvas, width int) bool {
	c.line(0, 0, pill)
	x := c.line(pill.width()+titleGap, 0, setupName) + setupTabsAfter
	for i, step := range SetupSteps() {
		if i > 0 {
			x++
		}
		x = c.line(x, 0, s.tab(step))
	}
	return clocked(c, width, x, s.Now)
}

func (s Setup) tab(step SetupStep) line {
	k := tabInk
	switch {
	case step == s.At:
		k = shownTabInk
	case s.passed(step):
		k = mutedInk
	}
	if !stepNumbered(step) {
		return line{{" " + step.Title() + " ", k}}
	}
	number := span{strconv.Itoa(int(step) + 1), k}
	if s.passed(step) {
		tick := boldPositiveInk
		tick.on = k.on
		number = span{"✓", tick}
	}
	return line{{" ", k}, number, {" " + step.Title() + " ", k}}
}

func (s Setup) statusLine(c *canvas, y, width int) {
	parts := make([]line, len(s.Status))
	for i, p := range s.Status {
		parts[i] = partLine(p)
	}
	c.line(0, y, joined(setupApart, parts...).fit(width))
}

func partLine(p setup.Part) line {
	switch p.Standing {
	case setup.PartUp:
		return line{{"● ", positiveInk}, {p.Words, secondaryInk}}
	case setup.PartWarning:
		return line{{"● ", warningInk}, {p.Words, secondaryInk}}
	case setup.PartDown:
		return line{{"○ ", dimInk}, {p.Words, secondaryInk}}
	}
	return line{{p.Words, mutedInk}}
}

type setupPage struct {
	name, tail   string
	purpose      []line
	facts        []setup.Said
	underWay     line
	byHand       []handPart
	fields       []textField
	table        *reviewTable
	notes        []line
	steps        []setup.StepLine
	next         []command
	keys, onward []Key
}

const underHeading = 2

func (p setupPage) draw(c *canvas, top, rows, width, scroll int) Scrolling {
	h := heading{name: p.name}
	if p.tail != "" {
		h.right = line{{p.tail, mutedInk}}
	}
	h.draw(c, top, width)
	laid := p.content(width)
	paged := laid.paged(rows - underHeading)
	paged.paste(c, laid.whole, top+underHeading, scroll, width, p.rowsOut()...)
	if at, ok := paged.keeps(paged.shown(scroll)); ok {
		c.paste(laid.whole, at, top+underHeading, 1)
	}
	return paged.scrolling(scroll)
}

func (p setupPage) revealing(rows, width, scroll int) int {
	laid := p.content(width)
	if laid.chosen < 0 {
		return scroll
	}
	return laid.paged(rows-underHeading).revealing(scroll, laid.chosen)
}

// Without its keys while a field is typed in or there's a table: j and k type
// there, or choose the table's rows.
func (p setupPage) rowsOut() []outForm {
	if !p.typing() && p.table == nil {
		return rowsOutOfView
	}
	forms := make([]outForm, len(rowsOutOfView))
	for i, form := range rowsOutOfView {
		forms[i] = form.keyless()
	}
	return forms
}

func (p setupPage) typing() bool {
	return slices.ContainsFunc(p.fields, func(f textField) bool { return f.field.Typing })
}

type laidPage struct {
	whole  *canvas
	kept   []keptHeading
	chosen int
}

func (l laidPage) paged(rows int) rowsPaged {
	p := pagedWhole(l.whole, rows)
	p.kept, p.says = l.kept, true
	return p
}

func (p setupPage) content(width int) laidPage {
	c := growing(width)
	laid := laidPage{whole: c, chosen: -1}
	y := 0
	for _, said := range p.purpose {
		for _, l := range said.wrap(width - setupIndent) {
			c.line(setupIndent, y, l)
			y++
		}
	}
	if p.purpose != nil {
		y++
	}
	for _, said := range p.facts {
		y = fact(c, y, width, said) + 1
	}
	if p.underWay != nil {
		c.line(setupIndent, y, p.underWay.fit(width-setupIndent))
		y += 2
	}
	if p.byHand != nil {
		y++
	}
	for _, part := range p.byHand {
		y = part.draw(c, y, width) + 1
	}
	for _, f := range p.fields {
		y = f.draw(c, setupIndent, y, width-setupIndent) + 1
	}
	if p.table != nil {
		y, laid.kept, laid.chosen = p.table.draw(c, y, width)
	}
	for _, note := range p.notes {
		for _, l := range note.wrap(width - setupIndent) {
			c.line(setupIndent, y, l)
			y++
		}
	}
	for _, l := range p.steps {
		y = stepLine(c, y, width, l) + 1
	}
	if p.next != nil {
		heading{name: nextHeading}.draw(c, y+1, width)
		y += 1 + underHeading
		for _, cmd := range p.next {
			y = cmd.draw(c, y, width) + 1
		}
	}
	return laid
}

func (h heading) draw(c *canvas, y, width int) {
	for _, piece := range h.pieces(y, width, false) {
		c.line(piece.x, piece.y, piece.line)
	}
}

const (
	factIndent = iota
	factMark
	factLabel
	factDetail
)

func factParts(width int) []flex.Span {
	label := factDetailAt - factLabelAt - 1
	spans, _ := flex.Lay(width, []flex.Part{
		factIndent: {Least: setupIndent, Natural: setupIndent},
		factMark:   {Least: 1, Natural: 1},
		factLabel:  {Least: label, Natural: label, Gap: factLabelAt - setupIndent - 1},
		factDetail: {Least: 1, Grows: true, Gap: 1},
	}...)
	return spans
}

func fact(c *canvas, y, width int, said setup.Said) int {
	spans := factParts(width)
	c.line(spans[factMark].At, y, line{markOf(said.Mark)})
	label, detail := spans[factLabel], spans[factDetail]
	c.line(label.At, y, line{{said.Label, secondaryInk}}.fit(label.Size))
	return wrapAlong(c, detail, y, line{{said.Detail, mutedInk}})
}

func wrapAlong(c *canvas, along flex.Span, y int, l line) int {
	next := y + 1
	for i, part := range l.wrap(along.Size) {
		c.line(along.At, y+i, part)
		next = y + i + 1
	}
	return next
}

func markOf(m setup.Mark) span {
	switch m {
	case setup.Warning:
		return span{"!", alertInk}
	case setup.Failed:
		return span{"✗", exhaustedInk}
	}
	return span{"✓", boldPositiveInk}
}

func onward(does string) []Key {
	return []Key{{Key: "enter", Does: does}, Quit}
}

func (p setupPage) keyLine(c *canvas, y, width int) {
	room := width
	if right := keyRow(p.onward); right != nil {
		room = c.right(width, y, right) - keysApart
	}
	x := 0
	for i, k := range p.keys {
		gap := 0
		if i > 0 {
			gap = keysApart
		}
		words := k.words()
		if x+gap+words.width() > room {
			return
		}
		x = c.line(x+gap, y, words)
	}
}
