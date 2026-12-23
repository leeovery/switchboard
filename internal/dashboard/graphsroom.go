package dashboard

import (
	"slices"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/dashboard/flex"
	"github.com/leeovery/switchboard/internal/views"
)

// leastCardCells reads a week's days as ╵Mon, each whole. Narrower cards than two
// across make every drop look like a cliff.
const (
	leastCardCells  = 35
	cardGap         = 4
	mostCardsAcross = 2
)

// A chart taller than mostChart distorts.
const (
	leastChart = 5
	mostChart  = 19
)

// graphsGiven is all that lays Graphs out, so the page holds still as reads come.
type graphsGiven struct {
	width, rows int
	shown       GraphsSections
	accounts    config.Accounts
	look        Look
	past        map[GraphsSection]pastBody
}

type graphsStep struct {
	apart bool
	chart int
}

func graphsSteps() []graphsStep {
	steps := []graphsStep{{chart: leastChart}}
	for h := leastChart; h <= mostChart; h++ {
		steps = append(steps, graphsStep{apart: true, chart: h})
	}
	return steps
}

func (s graphsStep) cardRows() int {
	rows := 1 + s.chart + 1
	if s.apart {
		rows += 2
	}
	return rows
}

const glanceWhenGap = 10

type graphsShape struct {
	units    [][]GraphsSection
	across   []flex.Span
	accounts config.Accounts
	width    int
	pool     poolStacked
	paired   []flex.Span
	glance   glanceLaid
	when     int
	past     map[GraphsSection]pastBody
	poolPart int
	legend   []line
	room     int
}

func (g graphsGiven) shape() graphsShape {
	s := graphsShape{accounts: g.accounts, width: g.width, pool: poolKeyed(g.accounts, g.look), paired: g.paired(), past: g.past, poolPart: -1}
	for _, section := range EveryGraphsSection() {
		switch {
		case !g.shown.Has(section):
		case section == GraphsWhen && s.paired != nil:
			s.units[len(s.units)-1] = append(s.units[len(s.units)-1], section)
		default:
			s.units = append(s.units, []GraphsSection{section})
		}
	}
	s.across = cardsAcross(len(g.accounts), g.width)
	s.glance, s.when = layGlance(g.accounts, s.columns(GraphsGlance).Size), whenRows(s.columns(GraphsWhen).Size, g.look)
	if g.shown.Has(GraphsWeek) {
		s.legend = burnLegend(g.width, g.reserved())
		s.legend = s.legend[:min(len(s.legend), max(g.rows-1, 0))]
		if pooled(g.accounts) {
			s.poolPart = 1 + slices.IndexFunc(s.units, func(u []GraphsSection) bool { return u[0] == GraphsWeek })
		}
	}
	s.room = max(g.rows-len(s.legend), 0)
	return s
}

func (g graphsGiven) paired() []flex.Span {
	if !g.shown.Has(GraphsGlance) || !g.shown.Has(GraphsWhen) {
		return nil
	}
	if spans, ok := glanceBesideWhen(g.accounts, g.width); ok {
		return spans
	}
	return nil
}

func glanceBesideWhen(accounts config.Accounts, width int) ([]flex.Span, bool) {
	glance, when := atNatural(glancePart(accounts)), atNatural(hoursPart())
	when.Gap = glanceWhenGap
	spans, ok := flex.Lay(width, glance, when)
	if !ok {
		return nil, false
	}
	odd := spans[1].Size - hoursWhole(spans[1].Size)
	spans[0].Size += odd
	spans[1].At += odd
	spans[1].Size -= odd
	return spans, true
}

func atNatural(p flex.Part) flex.Part {
	p.Least = p.Natural
	return p
}

func (s graphsShape) columns(section GraphsSection) flex.Span {
	if s.paired != nil {
		switch section {
		case GraphsGlance:
			return s.paired[0]
		case GraphsWhen:
			return s.paired[1]
		}
	}
	return flex.Span{Size: s.width}
}

func (g graphsGiven) reserved() bool {
	return slices.ContainsFunc(g.accounts, func(a config.Account) bool { return a.Reserve > 0 })
}

// A row of fewer cards keeps these columns, so the same burn draws the same slope.
func cardsAcross(k, width int) []flex.Span {
	if spans := chartsFitting(min(max(k, 1), mostCardsAcross), width, cardGap, leastCardCells); len(spans) > 0 {
		return spans
	}
	return []flex.Span{{Size: max(width, 0)}}
}

func chartsFitting(k, room, gap, least int) []flex.Span {
	for n := k; n > 0; n-- {
		if spans, ok := chartRow(n, room, gap, least); ok {
			return spans
		}
	}
	return nil
}

func chartRow(n, room, gap, least int) ([]flex.Span, bool) {
	each := (room+gap)/n - gap
	parts := make([]flex.Part, n)
	for i := range parts {
		parts[i] = flex.Part{Least: least, Natural: each, Gap: gap}
	}
	return flex.Lay(room, parts...)
}

// Of the configured accounts, so a pin that narrows the pool never changes the
// rows the key takes.
func poolKeyed(accounts config.Accounts, look Look) poolStacked {
	var stack views.PoolStack
	if pooled(accounts) {
		for _, a := range accounts {
			stack.Accounts = append(stack.Accounts, views.PoolStackAccount{ID: a.ID, Label: a.Label})
		}
	}
	return poolStacked{stack: stack, look: look}
}

func whenRows(width int, look Look) int {
	return hoursGrid{look: look}.rows(hoursLaid(width))
}

func (s graphsShape) rowsOf(section GraphsSection, step graphsStep) int {
	switch section {
	case GraphsPool:
		return sectionHead + s.pool.rows(s.width, step.chart)
	case GraphsGlance:
		return sectionHead + s.glance.rows()
	case GraphsWhen:
		return sectionHead + s.when
	case GraphsYear, GraphsMonths, GraphsModels:
		return sectionHead + s.past[section].rows
	}
	down := s.cardsDown()
	return sectionHead + down*step.cardRows() + max(down-1, 0)
}

func (s graphsShape) cardsDown() int {
	return (len(s.accounts) + len(s.across) - 1) / len(s.across)
}

type graphsLaid struct {
	graphsStep
	graphsShape
	sections []graphsPlaced
	poolLine int
	rows     int
}

type graphsPlaced struct {
	section  GraphsSection
	at, rows int
	across   flex.Span
}

func (p graphsPlaced) body(width int) bounds {
	return bounds{x: p.across.At, y: p.at + sectionHead, width: width, rows: max(p.rows-sectionHead, 0)}
}

func (p graphsPlaced) head() bounds {
	return bounds{x: p.across.At, y: p.at, width: p.across.Size, rows: 1}
}

// GraphsPoolColumns is the width of POOL's chart, which the watch builds its
// stack across.
func GraphsPoolColumns(width int) int {
	return max(width, 0)
}

// GraphsGlanceColumns is the width of GLANCE's sparklines, which the watch builds
// the pool's room across.
func GraphsGlanceColumns(width int, sections GraphsSections, accounts config.Accounts) int {
	g := graphsGiven{width: width, shown: sections, accounts: accounts}
	s := graphsShape{width: width, paired: g.paired()}
	return layGlance(accounts, s.columns(GraphsGlance).Size).spark
}

func (s graphsShape) laidAt(step graphsStep) graphsLaid {
	parts := make([]flex.Part, 0, len(s.units)+1)
	for _, unit := range s.units {
		rows := 0
		for _, section := range unit {
			rows = max(rows, s.rowsOf(section, step))
		}
		parts = append(parts, flex.Part{Least: rows, Natural: rows, Gap: 1})
	}
	if s.poolPart >= 0 {
		parts = slices.Insert(parts, s.poolPart, flex.Part{Least: 1, Natural: 1, Gap: 1})
	}
	spans, _ := flex.Lay(s.room, parts...)
	l := graphsLaid{graphsStep: step, graphsShape: s, poolLine: -1}
	units := s.units
	for i, span := range spans {
		if i == s.poolPart {
			l.poolLine = span.At
		} else {
			for _, section := range units[0] {
				l.sections = append(l.sections, graphsPlaced{section: section, at: span.At, rows: span.Size, across: s.columns(section)})
			}
			units = units[1:]
		}
		l.rows = span.At + span.Size
	}
	return l
}

func (l graphsLaid) fits() bool {
	return l.rows <= l.room
}

func layGraphs(g graphsGiven) graphsLaid {
	s := g.shape()
	steps := graphsSteps()
	laid := s.laidAt(steps[0])
	for _, step := range steps[1:] {
		next := s.laidAt(step)
		if !next.fits() {
			break
		}
		laid = next
	}
	return laid
}

func (f Frame) graphsLaid() graphsLaid {
	return layGraphs(graphsGiven{width: f.Width, rows: f.viewRows(), shown: f.Graphs.Sections, accounts: f.Graphs.Accounts, look: f.Look, past: f.pastBodies()})
}

func (l graphsLaid) paged() rowsPaged {
	var heads []headed
	for _, s := range l.sections {
		body := s.at + sectionHead
		heads = append(heads, headed{at: s.at, first: body})
		if s.section == GraphsGlance {
			heads = append(heads, headed{at: body, first: body + sectionHead})
		}
		for _, h := range l.past[s.section].heads {
			heads = append(heads, headed{at: body + h.at, first: body + h.first})
		}
	}
	slices.SortStableFunc(heads, func(a, b headed) int { return a.at - b.at })
	return rowsPaged{rows: l.room, content: l.rows, heads: heads}
}

type cardLaid struct {
	label, words int
	chart        bounds
}

func (l graphsLaid) cards(placed graphsPlaced) []cardLaid {
	cards := make([]cardLaid, len(l.accounts))
	per := len(l.across)
	for i := range cards {
		col, y := l.across[i%per], placed.at+sectionHead+i/per*(l.cardRows()+1)
		c := cardLaid{label: y, words: y, chart: bounds{x: col.At, y: y + 1, width: col.Size, rows: l.chart + 1}}
		if l.apart {
			c.words, c.chart.y = y+1, y+3
		}
		cards[i] = c
	}
	return cards
}
