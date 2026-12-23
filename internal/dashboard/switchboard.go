package dashboard

import (
	"slices"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/theme"
	"github.com/leeovery/switchboard/internal/views"
)

type boardDrawn struct {
	f     Frame
	lines linesDrawn
	laid  boardLayout
	calls map[Plug]views.Call
}

func (f Frame) switchboardForm(doc status.Document, now time.Time, laid boardLayout) sessionsForm {
	d := f.boardDrawn(f.Moment(doc, now), laid)
	return sessionsForm{draw: d.draw, scrolling: d.scrolling, targets: d.targets, filled: d.filled, byRows: d.byRows()}
}

func (f Frame) boardDrawn(m status.Moment, laid boardLayout) boardDrawn {
	calls := make(map[Plug]views.Call, len(f.SessionsTab.Calls))
	for _, c := range f.SessionsTab.Calls {
		calls[Plug{Session: c.Session, Account: c.Account}] = c
	}
	return boardDrawn{f: f, lines: f.linesDrawn(m, laid), laid: laid, calls: calls}
}

func (d boardDrawn) draw(c *canvas, top int) {
	s := d.shownAt(d.f.Scroll)
	c.right(d.f.Width, top, s.over)
	c.paste(d.board(s.first, s.rows), s.first, top+s.lead, s.rows)
	c.right(d.f.Width, d.f.Height-underView, s.under)
	d.key(c, top)
}

// Only rows rows from first are drawn. A call with none of its rows among them
// isn't drawn: with thousands of sessions, drawing every one costs each frame far
// more than what shows.
func (d boardDrawn) board(first, rows int) *canvas {
	c := growingHeld(d.f.Width, first, rows)
	d.lines.draw(c)
	for _, ln := range d.laid.lines {
		d.jacks(c, ln)
	}
	if len(d.laid.calls) == 0 {
		c.line(0, 0, line{{noSessionsRunning, faintInk}})
	}
	for _, call := range d.laid.calls {
		if c.held.meets(min(call.cord.from, call.cord.to), max(call.cord.from, call.cord.to)) {
			d.call(c, call)
		}
	}
	d.chosen(c)
	return c
}

func (d boardDrawn) jacks(c *canvas, ln laidLine) {
	x := d.laid.columns.jacks
	for row := ln.top; row < ln.top+ln.rows; row++ {
		c.text(x, row, freeJack, faintInk)
	}
	for _, s := range ln.stubs {
		c.text(x-stubCells, s.row, strings.Repeat(hangingGlyph, stubCells), errorInk)
	}
	for _, l := range d.f.Traffic.Loose {
		d.loose(c, ln, l)
	}
}

func (d boardDrawn) loose(c *canvas, ln laidLine, l Loose) {
	i := slices.IndexFunc(ln.patched.Left, func(p views.Plugged) bool { return p.Session == l.Session })
	if l.From != ln.account || i < 0 || d.gone(l.Fade) {
		return
	}
	jacks, row := d.laid.columns.jacks, ln.top+ln.patched.Left[i].Jack
	k := dimInk
	k.fade = l.Fade
	c.text(jacks-looseCells, row, strings.Repeat(hangingGlyph, looseCells), k)
	c.hung(rowCells(jacks-looseCells, jacks, row), l)
}

func (d boardDrawn) gone(fade float64) bool {
	return fade >= 1 || fade >= 0.5 && !d.f.Look.blends()
}

func (d boardDrawn) call(c *canvas, lc laidCall) {
	call := d.calls[Plug{Session: lc.session, Account: lc.account}]
	drawCall(c, lc.cord.from, call, d.laid.columns.callColumns, d.lines.m, d.lines.m.Now)
	d.cord(c, lc, call.Activity.Works())
}

func (d boardDrawn) cord(c *canvas, lc laidCall, works bool) {
	path := lc.cord.path(d.laid.columns.jacks)
	glyphs, k := d.f.Look.cordDrawn(works), cordInk(works)
	last := len(path) - 1
	for i, p := range path {
		c.text(p.x, p.y, lc.cord.glyph(p, i, last, glyphs), k)
	}
	plug := Plug{Session: lc.session, Account: lc.account}
	c.corded(path, plug)
	travel(c, path, theme.AccentKey, d.f.Traffic.On(plug.Session, plug.Account))
}

func (d boardDrawn) key(c *canvas, top int) {
	if d.laid.keyAt < 0 || len(d.laid.lines) == 0 {
		return
	}
	d.lines.drawKey(c, top+d.laid.keyAt)
}

func (d boardDrawn) chosen(c *canvas) {
	for _, lc := range d.laid.calls {
		if (Plug{Session: lc.session, Account: lc.account}) == d.f.SessionsTab.Chosen {
			c.surface(0, lc.cord.from, lc.cord.plug, hue{token: theme.BgSelection})
		}
	}
}

type boardShown struct {
	first, lead, rows int
	over, under       line
}

func (d boardDrawn) shownAt(offset int) boardShown {
	switch {
	case d.laid.step < compactedStep || len(d.laid.lines) == 0:
		return boardShown{rows: d.f.viewRows()}
	case d.byRows():
		return d.rowsShown(offset)
	}
	return d.accountsShown(offset)
}

// An account at a time would cut the calls of one taller than the view.
func (d boardDrawn) byRows() bool {
	if d.laid.step < compactedStep || len(d.laid.lines) == 0 {
		return false
	}
	return pagesByRows(d.f.viewRows(), d.eachFits, d.wholeRows, d.pagedIn)
}

func (d boardDrawn) eachFits(rows int) bool {
	for i, ln := range d.laid.lines {
		if ln.tall()+min(i, 1) > rows {
			return false
		}
	}
	return true
}

func (d boardDrawn) wholeRows(rows int) int {
	first := d.laid.lines[0].first
	return d.laid.lines[d.wholeFrom(0, rows)-1].end() - first
}

var boardOut = outForm{noun: "account", inks: subtleOut}

// Only accounts that show whole are shown, so no call is ever cut.
func (d boardDrawn) accountsShown(offset int) boardShown {
	o := min(max(offset, 0), d.mostScrolled())
	from := d.laid.lines[o]
	s := boardShown{first: from.first, lead: min(o, 1)}
	n := d.wholeAt(o)
	s.rows = d.laid.lines[o+n-1].end() - s.first
	s.over = outOfView(o, 0, d.f.Width, boardOut)
	s.under = outOfView(0, len(d.laid.lines)-o-n, d.f.Width, boardOut)
	return s
}

func (d boardDrawn) rowsShown(offset int) boardShown {
	paged := d.paged()
	from, to := paged.shown(offset)
	return boardShown{first: from, rows: to - from, under: outOfView(from, paged.content-to, d.f.Width, usageRowsOut)}
}

func (d boardDrawn) paged() rowsPaged {
	return d.pagedIn(d.f.viewRows())
}

func (d boardDrawn) pagedIn(rows int) rowsPaged {
	return rowsPaged{rows: rows, content: d.laid.rows}
}

func (d boardDrawn) wholeFrom(o, rows int) int {
	first, n := d.laid.lines[o].first, 0
	for _, ln := range d.laid.lines[o:] {
		if ln.end()-first > rows {
			break
		}
		n++
	}
	return n
}

func (d boardDrawn) wholeAt(o int) int {
	return d.wholeFrom(o, d.f.viewRows()-min(o, 1))
}

func (d boardDrawn) mostScrolled() int {
	n := len(d.laid.lines)
	for o := range n {
		if d.wholeAt(o) == n-o {
			return o
		}
	}
	return n - 1
}

func (d boardDrawn) scrolling(offset int) Scrolling {
	switch {
	case d.laid.step < compactedStep || len(d.laid.lines) == 0:
		return Scrolling{}
	case d.byRows():
		return d.paged().scrolling(offset)
	}
	return thingsPaged(d.mostScrolled(), offset, d.wholeAt)
}

func (d boardDrawn) targets() []Target {
	s, top := d.shownAt(d.f.Scroll), d.f.top()
	var targets []Target
	for _, lc := range d.laid.calls {
		if row := lc.cord.from - s.first; row >= 0 && row < s.rows {
			targets = append(targets, Target{
				Y: top + s.lead + row, Width: d.laid.columns.plug + 1, On: OnSession, Session: lc.session, Account: lc.account,
			})
		}
	}
	return targets
}

func (d boardDrawn) filled() map[Ref]float64 {
	drawn := d.lines.windowsDrawn()
	return windowsFilled(d.lines.m, func(w status.WindowNow) bool {
		return slices.Contains(drawn, w.Key) && !drawsEmpty(w)
	})
}
