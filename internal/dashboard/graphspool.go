package dashboard

import (
	"time"

	"github.com/leeovery/switchboard/internal/theme"
	"github.com/leeovery/switchboard/internal/views"
)

const accountHues = 4

const aheadFade = 0.5

const poolKeyApart = 4

const (
	poolHeadingMeans = " faint: heading, as forecast"
	poolTotalMeans   = " the pool's room; its accounts by colour alone"
	poolNowMeans     = " now"
	poolMark         = "█"
)

var poolNowInk = ink{token: theme.TextPrimary}

type poolStacked struct {
	stack views.PoolStack
	look  Look
}

type stackPart struct {
	from, to int
	hue      hue
}

func accountHue(i int) hue {
	h := hue{token: theme.VizAccount1 + theme.Token(i%accountHues)}
	if i >= accountHues {
		h.fade = theme.OlderFade
	}
	return h
}

func (h hue) fadedBy(more float64) hue {
	h.fade = 1 - (1-h.fade)*(1-more)
	return h
}

func (p poolStacked) keyRows(width int) int {
	return len(p.key(width))
}

func (p poolStacked) rows(width, h int) int {
	return h + runwayAxisRows + p.keyRows(width)
}

func (p poolStacked) draw(c *canvas, x, y, width, h int) {
	tl := p.stack.Timeline
	if tl.Columns <= 0 || width < 1 || h < 1 {
		return
	}
	in := c.within(bounds{x: x, y: y, width: width, rows: p.rows(width, h)})
	floor, now := y+h-1, tl.NowColumn()
	for col := range tl.Columns {
		if col != now {
			p.column(in, x+col, floor, h, p.parts(col, h, col > now && now >= 0))
		}
	}
	if now >= 0 && now < tl.Columns {
		for r := range h {
			in.text(x+now, floor-r, nowLine, poolNowInk)
		}
	}
	timeAxis(in, tl, x, floor+1)
	for i, l := range p.key(width) {
		in.line(x, floor+1+runwayAxisRows+i, l)
	}
}

func (p poolStacked) parts(col, h int, ahead bool) []stackPart {
	n, top := len(p.stack.Accounts), 8*h
	var parts []stackPart
	at := 0
	for i, a := range p.stack.Accounts {
		e := min(stackEighths(a.Rooms[col], h, n), top-at)
		if e <= 0 {
			continue
		}
		hu := accountHue(i)
		if ahead {
			hu = hu.fadedBy(aheadFade)
		}
		parts = append(parts, stackPart{from: at, to: at + e, hue: hu})
		at += e
	}
	if !p.look.coloured && at > 0 {
		return []stackPart{{to: at}}
	}
	return parts
}

func stackEighths(r views.AccountRoom, h, n int) int {
	if !r.Known || n < 1 {
		return 0
	}
	return halfEven(settled(min(max(r.Room, 0), 1) * float64(8*h) / float64(n)))
}

func (p poolStacked) column(c *canvas, x, floor, h int, parts []stackPart) {
	for r := range h {
		if glyph, k, ok := stackCell(p.look, parts, 8*r); ok {
			c.text(x, floor-r, glyph, k)
		}
	}
}

// Where parts meet in a cell, the stack's height stays exact: under its top the
// lowest is drawn on the highest as ground. At the top, or in a look that paints
// no ground, the cell takes the hue of the widest.
func stackCell(look Look, parts []stackPart, lo int) (string, ink, bool) {
	var inside []stackPart
	for _, s := range parts {
		if s.from < lo+8 && s.to > lo {
			inside = append(inside, stackPart{from: max(s.from, lo), to: min(s.to, lo+8), hue: s.hue})
		}
	}
	if len(inside) == 0 {
		return "", ink{}, false
	}
	first, last := inside[0], inside[len(inside)-1]
	top := last.to - lo
	switch {
	case len(inside) == 1:
		glyph, k := filledCell(look, top, first.hue.ink())
		return glyph, k, true
	case top < 8 || !look.blends():
		return levels[top], widest(inside).hue.ink(), true
	}
	k := first.hue.ink()
	k.on = last.hue
	return levels[first.to-lo], k, true
}

func widest(parts []stackPart) stackPart {
	most := parts[0]
	for _, s := range parts[1:] {
		if s.to-s.from > most.to-most.from {
			most = s
		}
	}
	return most
}

func (p poolStacked) key(width int) []line {
	return wrapped(spaces(poolKeyApart), width, p.keyItems())
}

func (p poolStacked) keyItems() []line {
	now := line{{nowLine, poolNowInk}, {poolNowMeans, mutedInk}}
	if !p.look.coloured {
		return []line{{{poolMark, ink{}}, {poolTotalMeans, mutedInk}}, now}
	}
	var items []line
	for i, a := range p.stack.Accounts {
		items = append(items, line{{poolMark, accountHue(i).ink()}, {" " + labelled(a.Label, a.ID), mutedInk}})
	}
	if n := len(p.stack.Accounts); n > 0 {
		items = append(items, line{{poolMark, accountHue(n - 1).fadedBy(aheadFade).ink()}, {poolHeadingMeans, mutedInk}})
	}
	return append(items, now)
}

func (f Frame) poolDrawn(c *canvas, now time.Time, laid graphsLaid, placed graphsPlaced) {
	columns := GraphsPoolColumns(laid.width)
	p := poolStacked{stack: f.Graphs.Pool, look: f.Look}
	if len(p.stack.Accounts) == 0 || p.stack.Timeline.Columns != columns {
		p = laid.pool.unstacked(now, columns)
	}
	body := placed.body(columns)
	p.draw(c.within(body), body.x, body.y, body.width, laid.chart)
}

func (p poolStacked) unstacked(now time.Time, columns int) poolStacked {
	p.stack.Timeline = views.LiveTimeline(now, columns)
	accounts := make([]views.PoolStackAccount, len(p.stack.Accounts))
	for i, a := range p.stack.Accounts {
		a.Rooms = make([]views.AccountRoom, columns)
		accounts[i] = a
	}
	p.stack.Accounts = accounts
	return p
}
