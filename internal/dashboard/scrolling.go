package dashboard

import (
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
)

// Scrolling is how far a view scrolls, in rows, or in things where ScrollsRows
// is false. Most is zero where it fits, and Back zero means a page up goes as
// far as Page.
type Scrolling struct {
	Most, Page, Back int
}

func byRows(content, rows int) Scrolling {
	return Scrolling{Most: max(content-rows, 0), Page: rows}
}

func (s Scrolling) Paged(at, pages int) int {
	page := s.Page
	if pages < 0 && s.Back > 0 {
		page = s.Back
	}
	return s.clamped(s.clamped(at) + pages*page)
}

// ScrolledTo clamps at first: Most may be less than when it was last scrolled.
func (s Scrolling) ScrolledTo(at, rows, pages int) int {
	at = min(at, s.Most)
	if pages != 0 {
		return s.Paged(at, pages)
	}
	return s.clamped(at + rows)
}

const WheelRows = 3

func ScrollKey(key string) (rows, pages int, ok bool) {
	switch key {
	case "j":
		return 1, 0, true
	case "k":
		return -1, 0, true
	case "pgdown":
		return 0, 1, true
	case "pgup":
		return 0, -1, true
	}
	return 0, 0, false
}

func (s Scrolling) clamped(offset int) int {
	return min(max(offset, 0), s.Most)
}

// leastPaged keeps a row of the view and the row saying what's out of view.
const leastPaged = 2

type headed struct {
	at, first int
}

type keptHeading struct {
	at, end int
}

// rowsPaged pages content rows in rows rows. A heading in heads is never left
// at a page's foot without its first row. A heading in kept stays on the first
// row while scrolled into its rows, in place of the row there, or over it,
// hiding none, if inserts is set.
type rowsPaged struct {
	rows, foot, content int
	heads               []headed
	kept                []keptHeading
	says, inserts       bool
}

func (p rowsPaged) page() int {
	page := max(p.rows-p.foot-min(p.foot, 1), 0)
	if p.says && p.foot == 0 && p.content > page && page > 1 {
		page--
	}
	return page
}

func (p rowsPaged) most() int {
	return p.offsetOf(p.lastFrom())
}

func (p rowsPaged) lastFrom() int {
	from := max(p.content-p.page(), 0)
	if _, ok := p.insertedOver(from); ok && from > 0 {
		from++
	}
	return from
}

// With inserts, offsets skip the kept headings' rows: a page starting on a
// heading draws like the one with it inserted, so no offset repeats a page.
func (p rowsPaged) rowAt(offset int) int {
	if !p.inserts {
		return offset
	}
	r := offset
	for _, k := range p.kept {
		if k.at <= r {
			r++
		}
	}
	return r
}

func (p rowsPaged) offsetOf(r int) int {
	if !p.inserts {
		return r
	}
	offset := r
	for _, k := range p.kept {
		if k.at < r {
			offset--
		}
	}
	return offset
}

func (p rowsPaged) shown(offset int) (from, to int) {
	return p.shownFrom(p.rowAt(min(max(offset, 0), p.most())))
}

func (p rowsPaged) shownFrom(from int) (int, int) {
	rows := p.page()
	if _, ok := p.insertedOver(from); ok {
		rows--
	}
	return from, p.end(from, rows)
}

func (p rowsPaged) end(from, rows int) int {
	to := min(from+rows, p.content)
	for _, h := range slices.Backward(p.heads) {
		if from < h.at && h.at < to && h.first >= to && h.first < p.content {
			to = h.at
		}
	}
	return to
}

func (p rowsPaged) keeps(from, to int) (int, bool) {
	if p.inserts {
		return p.insertedOver(from)
	}
	if to-from < 3 {
		return 0, false
	}
	for _, k := range p.kept {
		if k.at < from && from+1 < k.end {
			return k.at, true
		}
	}
	return 0, false
}

func (p rowsPaged) insertedOver(from int) (int, bool) {
	if !p.inserts || p.page() < 2 {
		return 0, false
	}
	for _, k := range p.kept {
		if k.at < from && from < k.end {
			return k.at, true
		}
	}
	return 0, false
}

func (p rowsPaged) top(from, to int) int {
	if _, ok := p.keeps(from, to); ok && !p.inserts {
		return from + 1
	}
	return from
}

func (p rowsPaged) rowOf(from, to, r int) int {
	if _, ok := p.keeps(from, to); ok && p.inserts {
		return r - from + 1
	}
	return r - from
}

func pagedWhole(c *canvas, rows int) rowsPaged {
	return rowsPaged{rows: rows, content: c.height(), heads: c.headings()}
}

func (p rowsPaged) scrolling(offset int) Scrolling {
	from, to := p.shown(offset)
	return pagedFrom(p.most(), p.offsetOf(from), p.offsetOf(p.down(from, to)), p.offsetOf(p.up(from, to)))
}

func pagedFrom(most, from, down, up int) Scrolling {
	s := Scrolling{Most: most, Page: down - from}
	if up != max(from-s.Page, 0) {
		s.Back = from - up
	}
	return s
}

func pageDown(from, next int, shows func(at, r int) bool) int {
	for at := next; at > from; at-- {
		if shows(at, next) {
			return at
		}
	}
	return next
}

func pageUp(least, from, above int, shows func(at, r int) bool) int {
	for at := max(least, 0); at < from; at++ {
		if shows(at, above) {
			return at
		}
	}
	return max(from-1, 0)
}

// Rows are paged where a thing doesn't fit the view, as paging by things would
// cut it short, and in taller views too while paging by things would show less
// than rows do in a view a row shorter: a taller view never shows less.
func pagesByRows(rows int, fits func(rows int) bool, whole func(rows int) int, paged func(rows int) rowsPaged) bool {
	for r := rows; r > 0 && fits(r); r-- {
		if from, to := paged(r - 1).shown(0); whole(r) >= to-from {
			return false
		}
	}
	return true
}

// pageDown and pageUp make paging either way pass over nothing.
func thingsPaged(most, offset int, shown func(at int) int) Scrolling {
	from := min(max(offset, 0), most)
	shows := func(at, i int) bool {
		at = min(at, most)
		return at <= i && i < at+shown(at)
	}
	return pagedFrom(most, from, pageDown(from, from+shown(from), shows), pageUp(0, from, from-1, shows))
}

func (p rowsPaged) shows(offset, r int) bool {
	return p.showsFrom(p.rowAt(min(max(offset, 0), p.most())), r)
}

func (p rowsPaged) showsFrom(from, r int) bool {
	from, to := p.shownFrom(min(max(from, 0), p.lastFrom()))
	return p.top(from, to) <= r && r < to
}

func (p rowsPaged) revealing(at, r int) int {
	from, _ := p.shown(at)
	switch {
	case p.showsFrom(from, r):
	case r <= from:
		for row := r; row >= 0; row-- {
			if p.showsFrom(row, r) {
				return p.offsetOf(row)
			}
		}
	default:
		for row := max(r-p.page()+1, from); row <= p.lastFrom(); row++ {
			if p.showsFrom(row, r) {
				return p.offsetOf(row)
			}
		}
	}
	return p.offsetOf(from)
}

func (p rowsPaged) down(from, to int) int {
	if to >= p.content {
		return from + p.page()
	}
	return pageDown(from, to, p.showsFrom)
}

func (p rowsPaged) up(from, to int) int {
	above := p.top(from, to) - 1
	if k, ok := p.insertedOver(from); ok && above == k {
		above--
	}
	return pageUp(above-p.page()+1, from, above, p.showsFrom)
}

func (p rowsPaged) paste(c, whole *canvas, y, offset, width int, forms ...outForm) {
	from, to := p.shown(offset)
	c.paste(whole, from, y, to-from)
	p.said(c, y, from, to, width, forms...)
}

func (p rowsPaged) said(c *canvas, y, from, to, width int, forms ...outForm) {
	if at, ok := p.saysOn(); ok {
		c.line(0, y+at, outOfView(from, p.content-to, width, forms...))
	}
}

func (p rowsPaged) saysOn() (int, bool) {
	page := p.page()
	return page, p.says && page > 0 && page < p.rows-p.foot
}

func (f Frame) ScrollsRows(doc status.Document, now time.Time) bool {
	switch f.Shown() {
	case Runway:
		return false
	case Sessions:
		return f.SessionsTab.Shown == SessionsList || f.sessionsForm(doc, now).byRows
	}
	return true
}

// With a foot, saysOn is its blank row, reported even with none out of view.
func (s Scrolling) revealing(at, i int) int {
	return s.Keeping(at, i, 0)
}

func (s Scrolling) Keeping(at, i, under int) int {
	at = s.clamped(at)
	switch {
	case i < 0 || s.Page <= 0:
		return at
	case i < at:
		return i
	case i+under >= at+s.Page:
		return s.clamped(min(i+under-s.Page+1, i))
	}
	return at
}

func (f Frame) Scrolling(doc status.Document, now time.Time) Scrolling {
	return f.At(doc, now).scrollingAt(doc, now)(f.Scroll)
}

func (f Frame) KeysScroll(doc status.Document, now time.Time) bool {
	if f.Shown() == SessionPage && f.Session.Open != 0 {
		return f.RequestsScrolling().Most > 0
	}
	return f.Scrolling(doc, now).Most > 0
}

func (f Frame) TurnsScrolling() Scrolling {
	if f.Session == nil {
		return Scrolling{}
	}
	return f.Session.turnsScrolling(f.pageLayout())
}

// revealing looks from r's place, never offset by offset from where it is.
func (s *SessionShown) turnsScrolling(l sessionLayout) Scrolling {
	if l.chrome {
		return Scrolling{}
	}
	return byRows(s.turnsLaid(l).len(), l.turns)
}

func (f Frame) scrollingAt(doc status.Document, now time.Time) func(offset int) Scrolling {
	shown := f.Shown()
	if shown == SessionPage {
		s := f.TurnsScrolling()
		return func(int) Scrolling { return s }
	}
	m := f.Moment(doc, now)
	var s Scrolling
	switch {
	case f.cramped():
	case shown == Projects:
		return f.projectsLaying(doc, now).scrolling
	case shown == Sessions:
		return f.sessionsScrolling(doc, now)
	case shown == Graphs:
		return f.graphsScrolling()
	case len(m.Accounts) == 0:
	case shown == Overview:
		return f.overviewScrolling(doc, now)
	case shown == Accounts:
		return f.accountsScrolling(doc, now)
	case shown == Runway:
		return f.runwayScrolling(doc, now)
	}
	return func(int) Scrolling { return s }
}

// Keeping keeps rows i to i+under in view, row i if they don't all fit. An i
// under 0 leaves it where it is.
type outForm struct {
	lead            string
	noun            string
	above, below    string
	gap, keys, does string
	inks            outInks
}

type outInks struct{ mark, space, count, gap, keys, does ink }

var (
	keyedOut  = outInks{mark: keyMarkInk, space: mutedInk, count: mutedInk, gap: faintInk, keys: keyInk, does: mutedInk}
	subtleOut = outInks{mark: dimInk, space: dimInk, count: dimInk, gap: dimInk, keys: dimInk, does: dimInk}
)

// With a session's turn open, the keys scroll its requests in its turns' place.
var rowsOutOfView = []outForm{
	{above: " above", below: " below", gap: "   ·   ", keys: "j/k", does: " to scroll", inks: keyedOut},
	{above: " above", below: " below", gap: " · ", keys: "j/k", inks: keyedOut},
}

// A single count is the one below where any are, as that is what a cut loses. A
// count is drawn whole or left to its mark, as one cut short would say fewer.
func outOfView(above, below, width int, forms ...outForm) line {
	if above+below == 0 {
		return nil
	}
	alone := [2]int{0, below}
	if below == 0 {
		alone = [2]int{above, 0}
	}
	tried := slices.Clip(forms)
	for _, form := range forms {
		tried = append(tried, form.keyless())
	}
	for _, n := range [][2]int{{above, below}, alone} {
		for _, form := range tried {
			if said := form.said(n[0], n[1]); said.width() <= width {
				return said
			}
		}
	}
	one := tried[len(tried)-1].parts(alone[0], alone[1])
	if mark := one[0].said[0]; partsWidth(one[:2]) > width {
		return line{mark}.fit(width)
	}
	return fitParts(width, one...)
}

func (o outForm) keyless() outForm {
	o.keys, o.does = "", ""
	return o
}

func (o outForm) said(above, below int) line {
	var said line
	for _, p := range o.parts(above, below) {
		said = append(said, p.drawn()...)
	}
	return said.inked()
}

func (o outForm) parts(above, below int) []part {
	return joinedParts(span{o.gap, o.inks.gap}, o.counted("▲", above, o.above), o.counted("▼", below, o.below), o.scrolled())
}

// Projects, Sessions, Graphs and a session's page scroll with no accounts in
// the document.
func (o outForm) counted(mark string, n int, where string) []part {
	if n == 0 {
		return nil
	}
	k := o.inks
	lead := line{{mark, k.mark}, {" ", k.space}}
	if o.lead != "" {
		lead = line{{o.lead, k.mark}}
	}
	counted := slices.Concat([]part{wordsPart(lead)}, moreParts(n, o.noun, k.count))
	if where != "" {
		counted = append(counted, wordsIn(where, k.count))
	}
	return counted
}

func (o outForm) scrolled() []part {
	if o.keys == "" {
		return nil
	}
	scrolled := []part{wordsIn(o.keys, o.inks.keys)}
	if o.does != "" {
		scrolled = append(scrolled, wordsIn(o.does, o.inks.does))
	}
	return scrolled
}

func moreParts(n int, noun string, k ink) []part {
	if noun == "" {
		return []part{figureIn(prose.Grouped(n), k), wordsIn(" more", k)}
	}
	return countedParts(n, "more "+noun, k)
}
