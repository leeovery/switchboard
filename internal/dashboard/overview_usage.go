package dashboard

import (
	"slices"
	"sync"
	"time"

	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
)

const (
	besideWidth = 150
	besideBar   = 50
	besideCells = 4
	// The name column besideBar is worked out for: a wider one takes its cells from the bar.
	matrixNames = 14
)

func (f Frame) usageSection(doc status.Document, now time.Time) section {
	views := f.overviewBlock(doc, now).views()
	beside := f.besideUsage(doc, now)
	s := section{
		Section: SectionUsage, least: sectionHead + views.all, most: sectionHead + views.big,
		leaner:      views.leanerRows(),
		accounts:    func(given giving, rows int) int { return views.given(given).accountsIn(rows) },
		description: oneForm(func() line { return f.roomLeft(doc, now) }),
		keyed:       true,
	}
	if beside != nil {
		s.aside = views.block.besideAt()
	}
	s.leaned = func(given giving) section { return f.usageIn(s, views.given(given), beside) }
	return f.usageIn(s, views, beside)
}

func (f Frame) usageIn(s section, form usageViews, beside func(*canvas, blocksBeside)) section {
	s.heads = form.block.headed()
	s.scrolling = form.scrolling
	s.scrollForm = form.scrollForm
	own := func(body bounds) int { return form.shown(body.rows, f.Scroll).block.nameAt() }
	return s.namedFrom(own, func(c *canvas, body bounds, at int) {
		shown := form.shown(body.rows, f.Scroll)
		shown.block.namesFrom = at
		shown.draw(c, body)
		if beside != nil {
			beside(c.within(shown.rowsIn(body)), shown.beside(s.aside, body))
		}
	})
}

func (f Frame) overviewBlock(doc status.Document, now time.Time) usageBlock {
	m := f.Moment(doc, now)
	names := namesOf(m)
	b := blockOf(m, f.Width, f.Look, f.By, f.overviewWindows(doc, now), names)
	b.marks, b.markable = keyMarks(names), markable(names)
	if f.By == ByAccount && f.Width >= besideWidth {
		b.accountBar = besideBar - (b.names - matrixNames)
	}
	for i, row := range b.rows {
		out := i < len(names) && names[i].out
		for j, g := range row.gauges {
			row.gauges[j] = f.overviewGauge(g, out)
		}
	}
	return b
}

func (f Frame) overviewWindows(doc status.Document, now time.Time) []shownWindow {
	return f.listedWindows(f.Moment(doc, now))
}

func (f Frame) listedWindows(m status.Moment) []shownWindow {
	return usageWindows(m.Listed(), f.windowNamer(m))
}

func (f Frame) windowNamer(m status.Moment) func(key string) string {
	if f.WindowName != nil {
		return f.WindowName
	}
	return func(key string) string { return windowNamed(m, key).Name }
}

func overviewNamed(m status.Moment, names []accountName, id string, k ink) span {
	if i := place(m, id); i > 0 {
		return span{names[i-1].label, names[i-1].inked(k)}
	}
	return span{prose.Clean(id), k}
}

func (f Frame) overviewGauge(g gauge, out bool) gauge {
	if out {
		g.bar.out, g.words = true, g.words.faint()
	}
	if used, ok := f.Eased[g.of]; ok {
		g.bar.eased = &used
	}
	if fade, ok := f.TurnedOut[g.of]; ok && g.runsOut {
		g.cue = &fade
	}
	return g
}

func keyMarks(names []accountName) [][]line {
	return marksNamed(slices.ContainsFunc(names, isPrimary), slices.ContainsFunc(names, func(n accountName) bool { return n.best }))
}

func markable(names []accountName) [][]line {
	return marksNamed(slices.ContainsFunc(names, isPrimary), true)
}

func isPrimary(n accountName) bool {
	return n.primary
}

func marksNamed(primary, best bool) [][]line {
	forms := make([][]line, len(bestWords))
	for i, goes := range bestWords {
		if primary {
			forms[i] = append(forms[i], line{{"◆", primaryInk}, {" primary", mutedInk}})
		}
		if best {
			forms[i] = append(forms[i], line{{"▲", accentInk}, {goes, mutedInk}})
		}
	}
	return forms
}

var bestWords = []string{" new sessions go here", " new"}

// The blank span before each · after the first parts the items, so they give way whole.
func (f Frame) roomLeft(doc status.Document, now time.Time) line {
	m := f.Moment(doc, now)
	if len(m.Accounts) != 1 {
		return nil
	}
	a := m.Accounts[0]
	type room struct {
		window status.WindowNow
		word   string
	}
	var rooms []room
	if session, ok := a.Window(m.Policy().Started); ok {
		rooms = append(rooms, room{session, "5h"})
	}
	if week, ok := sharedWeek(a); ok {
		rooms = append(rooms, room{week, "week"})
	}
	slices.SortFunc(rooms, func(a, b room) int { return m.CompareWindows(a.window.Key, b.window.Key) })
	var parts []line
	for i, r := range rooms {
		left := span{prose.Tenths(r.window.Room), strongInk}.numbered(Number{Kind: NumberRoom, Account: a.ID, Of: r.window.Key})
		part := line{{r.word + " ", dimInk}, left, {" of 1", dimInk}}
		if i > 0 {
			part = slices.Concat(line{{"·  ", faintInk}}, part)
		}
		parts = append(parts, part)
	}
	if parts == nil {
		return nil
	}
	return slices.Concat(line{{"room left  ", faintInk}}, joined(span{"  ", faintInk}, parts...))
}

func (b usageBlock) besideAt() int {
	return b.names + windowLabelCells + b.accountBar + afterBar + fullCells + besideCells
}

func (b usageBlock) enlarged() usageBlock {
	b.big = b.enlarges()
	return b
}

func (b usageBlock) enlarges() bool {
	return b.sideBySide()
}

type usageViews struct {
	block    usageBlock
	big, all int
	laid     laid
	whole    func() *canvas
	leaner   []usageViews
}

func (b usageBlock) views() usageViews {
	v := b.viewsAsLaid()
	for given := givenApart; given <= givenKey; given++ {
		lean := b
		lean.given = given
		v.leaner = append(v.leaner, lean.viewsAsLaid())
	}
	return v
}

func (b usageBlock) viewsAsLaid() usageViews {
	l := b.layout(0)
	all := b.heightLaid(l)
	big := all
	if b.enlarges() {
		big = b.enlarged().height()
	}
	return usageViews{
		block: b, big: big, all: all, laid: l,
		whole: sync.OnceValue(func() *canvas {
			c := growing(b.width)
			b.draw(c, 0)
			return c
		}),
	}
}

func (v usageViews) given(given giving) usageViews {
	if given == givenNone {
		return v
	}
	return v.leaner[given-1]
}

func (b usageBlock) headed() int {
	if b.given >= givenHeads {
		return 1
	}
	return sectionHead
}

func (v usageViews) accountsIn(rows int) int {
	body := rows - v.block.headed()
	if body <= 0 {
		return 0
	}
	ids := v.shown(body, 0).accounts()
	slices.Sort(ids)
	return len(slices.Compact(ids))
}

func (v usageViews) leanerRows() []int {
	rows := make([]int, len(v.leaner))
	for i, lean := range v.leaner {
		rows[i] = lean.block.headed() + lean.all
	}
	return rows
}

func (v usageViews) paged(rows int) rowsPaged {
	return rowsPaged{rows: rows, content: v.all, heads: v.laid.heads, kept: v.laid.kept, says: true}
}

type usageShown struct {
	block    usageBlock
	whole    func() *canvas
	paged    rowsPaged
	from, to int
}

// over leaves out the key line's rows, which a read can change without moving what an offset into
// the rows above shows. The zero value is a block that fits.
type usageForm struct {
	by            By
	given         giving
	matrix, above bool
	over          int
}

func (v usageViews) scrollForm(rows int) usageForm {
	if v.all <= rows {
		return usageForm{}
	}
	_, _, above := v.block.labels()
	return usageForm{by: v.block.by, given: v.block.given, matrix: v.block.matrixed(), above: above, over: v.laid.end}
}

func (v usageViews) shown(rows, offset int) usageShown {
	if v.all <= rows {
		return usageShown{block: v.fitted(rows), to: rows}
	}
	p := v.paged(rows)
	from, to := p.shown(offset)
	return usageShown{block: v.block, whole: v.whole, paged: p, from: from, to: to}
}

// Only the rows given choose the form, never what the block holds.
func (v usageViews) fitted(rows int) usageBlock {
	if v.all <= v.big && v.big <= rows {
		return v.block.enlarged()
	}
	return v.block
}

func (v usageViews) scrolling(rows, offset int) Scrolling {
	if v.all <= rows {
		return Scrolling{}
	}
	return v.paged(rows).scrolling(offset)
}

var usageRowsOut = outForm{above: " above", below: " below", gap: " · ", inks: subtleOut}

func (s usageShown) draw(c *canvas, body bounds) {
	in := c.within(s.rowsIn(body))
	end := s.block.draw(in, body.y-s.from)
	s.block.key(in, end+1)
	if at, ok := s.paged.keeps(s.from, s.to); ok {
		c.within(bounds{x: body.x, y: body.y, width: body.width, rows: 1}).paste(s.whole(), at, body.y, 1)
	}
	s.paged.said(c, body.y, s.from, s.to, s.block.width, usageRowsOut)
}

func (s usageShown) rowsIn(body bounds) bounds {
	top := s.paged.top(s.from, s.to)
	body.y += top - s.from
	body.rows = s.to - top
	return body
}

func (b usageBlock) placed() []rowAt {
	return b.layout(0).placed
}

func (s usageShown) beside(x int, body bounds) blocksBeside {
	at := blocksBeside{x: x}
	for _, p := range s.block.placed() {
		p.y += body.y - s.from
		at.blocks = append(at.blocks, p)
	}
	return at
}

func (s usageShown) accounts() []string {
	var ids []string
	top := s.paged.top(s.from, s.to)
	for _, p := range s.block.placed() {
		if p.id != "" && max(p.y, top) < min(p.y+p.rows, s.to) {
			ids = append(ids, p.id)
		}
	}
	return ids
}
