package dashboard

import (
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/leeovery/switchboard/internal/dashboard/flex"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/views"
)

type sectionForm int

const (
	weeksOfOne sectionForm = iota
	weeksInBands
	weeksInATable
)

func (d detailDrawn) weeksForm() sectionForm {
	switch {
	case d.id != "":
		return weeksOfOne
	case d.bands().shown > 0:
		return weeksInBands
	}
	return weeksInATable
}

func (d detailDrawn) weeksShown() int {
	shown := d.l.weeks
	switch d.weeksForm() {
	case weeksInBands:
		shown = d.bands().shown
	case weeksInATable:
		shown = d.table().shown
	}
	return min(shown, len(d.page.Weeks))
}

func (d detailDrawn) reach() int {
	return reachedOver(d.page.Reaches, d.weeksShown())
}

// Counted by the configured accounts, read or not, so what's under it stands where
// it will once the page is read.
func (d detailDrawn) weeksRows() int {
	switch d.weeksForm() {
	case weeksInBands:
		return d.bandsRows()
	case weeksInATable:
		return tableRows(len(d.accounts))
	}
	return oneWeeksRows
}

func (d detailDrawn) bandsRows() int {
	return bandHeight * (len(d.accounts) + 1)
}

func (d detailDrawn) weeksAt() int {
	return d.ruleRow() + partsApart
}

func (d detailDrawn) worthAt() int {
	return d.weeksAt() + d.weeksRows() + 1
}

func (d detailDrawn) weeksSection(c *canvas, y int) {
	switch d.weeksForm() {
	case weeksInBands:
		d.inBands(c, y)
	case weeksInATable:
		d.asATable(c, y, line{{"WEEKS", headingInk}})
	default:
		weeks := d.l.weeksIn(d.l.weeksCells(), d.weeksShown())
		d.byDay(c, y, weeks)
		d.weeks(c, y+weeksUnderDays, weeks)
		d.facts(c, y+factsUnderDays)
	}
}

func (d detailDrawn) weeksNames(gap int) int {
	widest := allAccountsNamed.width()
	for _, a := range d.f.Accounts.Accounts {
		n := accountName{label: labelled(a.Label, a.ID), primary: a.Primary, unrouted: true}
		widest = max(widest, n.cells(ansi.StringWidth(n.label)))
	}
	return min(widest+gap, mostNames)
}

func (d detailDrawn) bands() bandsLayout {
	return bandsIn(d.l.panel, d.weeksNames(bandNameGap), d.l.edge())
}

func (d detailDrawn) tableFrom(x, end int) weeksTable {
	return tableIn(x, d.weeksNames(nameGap), end)
}

func (d detailDrawn) table() weeksTable {
	return d.tableFrom(d.l.panel, d.l.edge())
}

func (d detailDrawn) inBands(c *canvas, y int) {
	b := d.bands()
	reach := d.reach()
	b.draw(c, d.f.Look, y, weekBand{name: allAccountsNamed, peaks: d.page.All.Peaks, facts: d.page.All.Facts(reach)})
	b.more(c, y+bandRows, reach)
	for i, a := range d.accounts {
		row, ok := d.rowOf(a.ID)
		if !ok {
			continue
		}
		_, known := d.m.Account(a.ID)
		band := weekBand{name: listName(a).line(b.names), peaks: row.Peaks, facts: row.Facts(reach), capAt: capKept(a, known)}
		b.draw(c, d.f.Look, y+bandHeight*(i+1), band)
	}
}

func (d detailDrawn) asATable(c *canvas, y int, label line) {
	d.tableAt(c, d.table(), y, label)
}

func (d detailDrawn) tableAt(c *canvas, t weeksTable, y int, label line) {
	reach := reachedOver(d.page.Reaches, min(t.shown, len(d.page.Weeks)))
	all := tableRow{name: allAccountsNamed, peaks: d.page.All.Peaks, facts: d.page.All.Facts(reach)}
	var rows []tableRow
	for _, a := range d.accounts {
		if row, ok := d.rowOf(a.ID); ok {
			rows = append(rows, tableRow{name: listName(a).line(t.names), peaks: row.Peaks, facts: row.Facts(reach)})
		}
	}
	t.draw(c, y, label, d.page.Weeks, d.page.ThisWeek, reach, all, rows)
}

func (d detailDrawn) rowOf(id string) (views.AccountsRow, bool) {
	page, row := pageRowOf(d.page, id)
	return row, page != nil
}

func (l detailLayout) weeksIn(room, count int) []flex.Span {
	return latestFitting(room, count, l.step()-l.gap, l.gap)
}

func (d detailDrawn) byDay(c *canvas, y int, weeks []flex.Span) {
	c.line(d.l.panel, y, line{{"BY DAY", headingInk}})
	held := d.row.Days
	first := max(len(held)-7*len(weeks), 0)
	coming := len(held) - d.page.ToCome - first
	for i, day := range views.ShadedDays(held[first:]) {
		x := d.l.cx() + weeks[i/7].At + i%7*d.l.dw
		if i >= coming {
			c.line(x, y, dayToCome(d.l.dw))
			continue
		}
		c.line(x, y, d.f.daySwatch(dayInk(day.Level), day.Level, day.Limit, d.l.dw))
	}
	heads := d.page.Weeks[max(len(d.page.Weeks)-len(weeks), 0):]
	for i, week := range heads {
		c.line(d.l.cx()+weeks[i].At, y+1, weekHead(week, d.page.ThisWeek && i == len(heads)-1))
	}
	c.line(d.l.panel, y+1, moreWeeks(d.page.Reaches-len(weeks)).fit(d.l.into-1))
}

func dayToCome(cells int) line {
	return line{{strings.Repeat("·", cells), faintInk}}
}

func (d detailDrawn) weeks(c *canvas, y int, weeks []flex.Span) {
	c.line(d.l.panel, y, line{{"WEEKS", headingInk}})
	cells := d.l.weekBar()
	peaks := d.row.Peaks[max(len(d.row.Peaks)-len(weeks), 0):]
	for i, p := range peaks {
		x := d.l.cx() + weeks[len(weeks)-len(peaks)+i].At
		peakBar(p).draw(c, d.f.Look, x, y, cells)
		c.line(x+cells+1, y, peakSaid(p))
	}
}

func peakBar(p views.WeekPeak) usageBar {
	if p.Share == nil {
		return usageBar{empty: true}
	}
	return usageBar{used: *p.Share, capAt: 1}
}

func peakSaid(p views.WeekPeak) line {
	if p.Share == nil {
		return line{noFigure}
	}
	peak := prose.WholePercent(*p.Share)
	if p.AtCap {
		return line{{strconv.Itoa(peak), exhaustedInk}}
	}
	return line{{strconv.Itoa(peak), mutedInk}}
}

func (d detailDrawn) facts(c *canvas, y int) {
	cells := d.l.edge() - d.l.panel
	c.line(d.l.panel, y, fitParts(cells, d.factsSaid().fitting(cells)...))
}

func (d detailDrawn) factsSaid() partForms {
	return detailFacts(d.page, d.row.Facts(d.reach()), d.m.Now)
}

func (d detailDrawn) worth(c *canvas, y int) {
	c.line(d.l.panel, y, line{{"WORTH", headingInk}})
	cells := d.l.weeksCells()
	worthAcross(c, d.f.Look, d.l.cx(), y, cells, d.row.WorthBy)
}

func worthAcross(c *canvas, look Look, x, y, cells int, charts views.WorthCharts) {
	by := charts.Fitting(chartFits(cells))
	worthChart(c, look, x, y, cells, detailWorthChart, namedSlots, by, peakWorth(by))
	c.line(x, y+detailWorthChart+1, fitParts(cells, peakForms(by, false).fitting(cells)...))
}

func (d detailDrawn) rule(c *canvas, y int) {
	head := line{{"┄┄ ", borderInk}, {d.page.WeeksShown(d.weeksShown(), d.m.Now), faintInk}, {" ", borderInk}}
	rest := d.l.edge() - d.l.panel - head.width()
	c.line(d.l.panel, y, append(head, span{strings.Repeat("┄", max(rest, 0)), borderInk}))
}
