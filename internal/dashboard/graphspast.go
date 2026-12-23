package dashboard

import (
	"cmp"
	"slices"

	"github.com/leeovery/switchboard/internal/views"
)

const modelsStripRow = 3

type pastBody struct {
	rows  int
	heads []headed
}

type pastLaid struct {
	year     yearDrawn
	yearOK   bool
	models   daysLayout
	modelsOK bool
}

// pastKey must hold all that pastLaid and its drawing read: a copy of a Built
// frame that differs in none of it shares what was laid out.
type pastKey struct {
	width int
	look  Look
	shown GraphsSections
	year  *views.YearPage
	days  *views.DaysPage
	split views.YearAsk
	alone string
}

func (f Frame) pastKey() pastKey {
	g := f.Graphs
	return pastKey{width: f.Width, look: f.Look, shown: g.Sections, year: g.Year, days: g.Days, split: g.Split, alone: g.yearShown()}
}

func (f Frame) pastLaid() pastLaid {
	if f.built != nil && f.built.pastOf == f.pastKey() {
		return f.built.past()
	}
	return f.layPast()
}

func (f Frame) layPast() pastLaid {
	var p pastLaid
	if s := f.Graphs.Sections; s.Has(GraphsYear) || s.Has(GraphsMonths) {
		p.year, p.yearOK = f.graphsYear()
	}
	if f.Graphs.Sections.Has(GraphsModels) {
		p.models, p.modelsOK = f.modelsLaid(0)
	}
	return p
}

func (f Frame) pastBodies() map[GraphsSection]pastBody {
	bodies := map[GraphsSection]pastBody{GraphsYear: {rows: 1}, GraphsMonths: {rows: 1}, GraphsModels: {rows: 1}}
	p := f.pastLaid()
	if y := p.year; p.yearOK {
		year := pastBody{rows: y.daysRows()}
		if !y.laid.beside {
			year.heads = []headed{{at: yearNumbersRow, first: yearNumbersRow + 1}}
		}
		months := y.laid.byMonth
		bodies[GraphsYear] = year
		bodies[GraphsMonths] = pastBody{rows: y.height(), heads: []headed{{at: months.heads, first: months.first}}}
	}
	if l := p.models; p.modelsOK {
		models := pastBody{rows: l.keyRow + 1}
		for i := range l.page.ByModel {
			models.heads = append(models.heads, l.named(l.familyRow(i))...)
		}
		bodies[GraphsModels] = models
	}
	return bodies
}

func (f Frame) pastDrawn(c *canvas, placed graphsPlaced) {
	top, p := placed.body(f.Width).y, f.pastLaid()
	switch y := p.year; {
	case placed.section == GraphsModels:
		f.modelsDrawn(c, p, top)
	case !p.yearOK:
	case placed.section == GraphsYear:
		y.days(c, top)
	default:
		y.months(c, top)
		y.dots(c, y.form.barX, top+y.dotsRow())
	}
}

func (f Frame) pastSays(s GraphsSection, cells int) line {
	switch s {
	case GraphsMonths:
		if p := f.pastLaid(); p.yearOK {
			return p.year.byMonthSaid(cells)
		}
	case GraphsModels:
		if said := (line{{byModelSays, faintInk}}); said.width() <= cells {
			return said
		}
	}
	return nil
}

func (f Frame) graphsYear() (yearDrawn, bool) {
	g := f.Graphs
	if g.Year == nil {
		return yearDrawn{}, false
	}
	return f.yearFor(yearDrawn{page: *g.Year, ask: g.Split, alone: g.yearShown()}), true
}

func (f Frame) modelsLaid(top int) (daysLayout, bool) {
	p := f.Graphs.Days
	if p == nil || !p.Recorded() {
		return daysLayout{}, false
	}
	l := f.daysStripped(*p, top, !f.daysWideFits(*p, f.modelsKey(false)), modelsStripRow)
	l.keyRows, l.keyRow = 1, l.stripRow(l.familyRow(len(p.ByModel)-1))+2
	return l, true
}

func (f Frame) modelsDrawn(c *canvas, p pastLaid, top int) {
	switch l := p.models.down(top); {
	case p.modelsOK:
		f.daysWeeks(c, l)
		f.familyStrips(c, l)
		c.line(0, l.keyRow, f.modelsKey(l.narrow).fit(f.edge()))
	case f.Graphs.Days != nil:
		c.line(0, top, line{{nothingRecorded, dimInk}}.fit(f.edge()))
	}
}

func (l daysLayout) down(top int) daysLayout {
	l.top, l.keyRow = l.top+top, l.keyRow+top
	return l
}

func (f Frame) modelsKey(narrow bool) line {
	if narrow {
		return slices.Concat(f.daysShades(), line{{"   ", ink{}}}, daysToCome())
	}
	return slices.Concat(f.daysShadesSaid(), line{{"    ", ink{}}}, daysToCome())
}

func (g GraphsShown) yearShown() string {
	return yearShownOf(g.Split, g.Accounts, g.Read)
}

func (g GraphsShown) SplitShown() string {
	return cmp.Or(g.yearShown(), allUse)
}

func (g GraphsShown) Cycled() (GraphsShown, bool) {
	if g.Year == nil {
		return g, false
	}
	var changed bool
	g.Split, changed = cycledAsk(g.Split, *g.Year)
	return g, changed
}

func (g GraphsShown) Moved(by int) (GraphsShown, bool) {
	var moved bool
	g.Split, moved = movedAsk(g.Split, g.Accounts, by)
	return g, moved
}
