package dashboard

import (
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/dashboard/flex"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

const (
	sparkCells     = 16
	glanceKeyApart = 4
	sparkTile      = "▆"
)

// glanceLaid is of the configured accounts, whatever the reads say, so GLANCE
// holds still as they come.
type glanceLaid struct {
	accounts config.Accounts
	column   int
	spark    int
	words    int
	width    int
	key      []line
}

func layGlance(accounts config.Accounts, width int) glanceLaid {
	l := glanceLaid{accounts: accounts, width: max(width, 0)}
	l.column, l.spark, l.words = glanceRowOf(configuredNames(accounts)).lay(width)
	l.key = wrapped(spaces(glanceKeyApart), l.width, glanceKey())
	return l
}

func glancePart(accounts config.Accounts) flex.Part {
	row := glanceRowOf(configuredNames(accounts))
	return flex.Part{Least: row.least(), Natural: row.natural(), Grows: true}
}

func configuredNames(accounts config.Accounts) []accountName {
	names := make([]accountName, len(accounts))
	for i, a := range accounts {
		names[i] = accountName{label: labelled(a.Label, a.ID), primary: a.Primary}
	}
	return names
}

type glanceRow struct {
	column, spark, kept, words flex.Part
}

func glanceRowOf(names []accountName) glanceRow {
	column := namesPart(names)
	column.Narrows = usageNamesTurn
	return glanceRow{
		column: column,
		spark:  flex.Part{Least: sparkCells, Natural: sparkCells, Grows: true},
		kept:   flex.Part{Least: afterBar, Natural: afterBar},
		words:  flex.Part{Least: shortCells, Natural: fullWidest(), Narrows: usageWordsTurn},
	}
}

func (r glanceRow) lay(width int) (column, spark, words int) {
	s, ok := flex.Lay(width, r.column, r.spark, r.kept, r.words)
	words = s[3].Size
	if !ok {
		words = max(width-s[3].At, 0)
	}
	return s[0].Size, s[1].Size, words
}

func (r glanceRow) least() int {
	return r.column.Least + r.spark.Least + r.kept.Least + r.words.Least
}

func (r glanceRow) natural() int {
	return r.column.Natural + r.spark.Natural + r.kept.Natural + r.words.Natural
}

func (l glanceLaid) bodyRows() int {
	rows := 1 + 2*len(l.accounts)
	if pooled(l.accounts) {
		rows += 2
	}
	return rows
}

func (l glanceLaid) rows() int {
	return l.bodyRows() + 1 + len(l.key)
}

type glance struct {
	m      status.Moment
	trails Trails
	lanes  map[views.RunwayWindow]WindowLanes
	pools  map[views.RunwayWindow]views.PoolSpan
	look   Look
}

type glanceLine struct {
	name  line
	gauge glanceGauge
}

type glanceGauge struct {
	spark         sparkline
	figure        line
	words         gauge
	wordsAtFigure bool
}

type sparkline interface {
	spark(c *canvas, look Look, x, y, width int)
}

func (g glance) draw(c *canvas, l glanceLaid, x, y int) {
	in := c.within(bounds{x: x, y: y, width: l.width, rows: l.rows()})
	accounts, pool := g.lines(l)
	in.text(x+l.column, y, strings.ToUpper(runwayWeek), dimInk)
	for i, a := range accounts {
		g.row(in, l, x, y+2+2*i, a)
	}
	if pool != nil {
		row := y + 2*len(accounts)
		in.line(x, row+1, line{{rule(l.width), borderInk}})
		g.row(in, l, x, row+2, *pool)
	}
	for i, k := range l.key {
		in.line(x, y+l.bodyRows()+1+i, k)
	}
}

func (g glance) row(c *canvas, l glanceLaid, x, y int, r glanceLine) {
	c.line(x, y, r.name)
	gg, at := r.gauge, x+l.column
	gg.spark.spark(c, g.look, at, y, l.spark)
	figure := at + l.spark + 1
	words, end := figure, figure+percentCells+2+l.words
	if !gg.wordsAtFigure {
		c.right(figure+percentCells, y, gg.figure)
		words += percentCells + 2
	}
	c.line(words, y, gg.words.led(gg.words.words.fitted(end-words)))
}

func (g glance) lines(l glanceLaid) ([]glanceLine, *glanceLine) {
	accounts, names := graphsNamed(g.m, l.accounts)
	lines := make([]glanceLine, len(accounts))
	for i, a := range accounts {
		_, known := g.m.Account(a.ID)
		lines[i] = glanceLine{name: names[i].line(l.column), gauge: g.accountGauge(a, known)}
	}
	return lines, g.poolLine(names)
}

func (g glance) poolLine(names []accountName) *glanceLine {
	week := shownWindow{key: GraphsWindow.KeyIn(g.m), name: runwayWeek}
	row, ok := poolRow(g.m, names, []shownWindow{week})
	if !ok {
		return nil
	}
	return &glanceLine{name: poolNamed, gauge: glanceGauge{spark: poolSpark{span: g.pools[GraphsWindow]}, words: row.gauges[0], wordsAtFigure: true}}
}

func (g glance) accountGauge(a status.AccountNow, known bool) glanceGauge {
	key := GraphsWindow.KeyIn(g.m)
	win, _ := a.Window(key)
	if !known {
		win.Kind = status.WindowUnread
	}
	card := burnCardOf(a, key, g.trails[Ref{Account: a.ID, Window: key}], g.m.Now)
	card.heldSince = g.heldSince(a, key)
	gg := glanceGauge{spark: card, words: gauge{of: Ref{Account: a.ID, Window: key}, words: wordsOf(win, g.m.Now)}}
	if drawsEmpty(win) {
		gg.figure = line{noFigure}
	} else {
		gg.figure = line{roomFigure(gg.words.of, win.Used, a.OutOfPool, win.Kind == status.WindowStale)}
	}
	if a.OutOfPool {
		gg.words.words = gg.words.words.faint()
	}
	return gg
}

func (g glance) heldSince(a status.AccountNow, key string) time.Time {
	lanes := g.lanes[GraphsWindow]
	l, _ := lanes.lane(a.ID)
	return l.HeldSince(a, key, lanes.Timeline)
}

type poolSpark struct {
	span views.PoolSpan
}

func (p poolSpark) spark(c *canvas, look Look, x, y, width int) {
	now := p.span.Timeline.NowColumn()
	for col, room := range p.span.Columns[:min(width, len(p.span.Columns))] {
		k := lastingInk
		if col >= now {
			k = aheadInk(k)
		}
		if eighths := roomEighths(1-room.Used, 1); room.Known && eighths > 0 {
			fillUp(c, look, x+col, y, eighths, func(int) ink { return k })
		}
	}
}

func (f Frame) glanceDrawn(c *canvas, m status.Moment, laid graphsLaid, placed graphsPlaced) {
	body := placed.body(laid.glance.width)
	glance{m: m, trails: f.Trails, lanes: f.Graphs.Lanes, pools: f.Graphs.Spans, look: f.Look}.draw(c, laid.glance, body.x, body.y)
}

func aheadInk(k ink) ink {
	k.fade, k.dim = 1-(1-k.fade)*(1-aheadFade), true
	return k
}

func glanceKey() []line {
	return []line{
		{{sparkTile, lastingInk}, {" room left, start to reset", mutedInk}},
		{{sparkTile, aheadInk(lastingInk)}, {" heading", mutedInk}},
		{{outMark, outInk}, {" runs out", mutedInk}},
		{{"66%", strongInk}, {" room left now", mutedInk}},
	}
}
