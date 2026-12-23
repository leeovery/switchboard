package dashboard

import (
	"slices"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/dashboard/flex"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

const (
	worthRows       = 6
	worthRowsLeast  = 3
	halvesApart     = 4
	weekDays        = 7
	dayColumnLeast  = 8
	dayColumnsApart = 2
	shareBarLeast   = 20
)

// In the order they show: as rows run short, the last leaves first.
const (
	sectionWorth = iota
	sectionModels
	sectionAccounts
	projectSections
)

type projectForm int

const (
	projectStacked projectForm = iota
	projectMiddling
	projectWide
)

type projectDrawn struct {
	f     Frame
	m     status.Moment
	now   time.Time
	page  views.ProjectPage
	worth views.WorthBy
	form  projectForm
	split int
	kept  int
	chart int
}

func projectDrawnOf(f Frame, m status.Moment, now time.Time, page views.ProjectPage) projectDrawn {
	d := projectDrawn{f: f, m: m, now: now, page: page, kept: projectSections, chart: worthRows}
	d.form, d.split = d.formOf()
	d.worth = d.worthFitting()
	return d
}

func (d projectDrawn) worthFitting() views.WorthBy {
	cells := d.f.Width
	if d.form == projectWide {
		cells = d.split
	}
	return d.page.WorthBy.Fitting(chartFits(cells))
}

func chartFits(cells int) func(buckets int) bool {
	return func(buckets int) bool {
		_, fits := flex.Lay(cells, chartPart(buckets, 1, 0))
		return fits
	}
}

func chartPart(buckets, column, apart int) flex.Part {
	least := max(buckets*(column+apart)-apart, 0)
	return flex.Part{Least: least, Natural: least}
}

// Whatever the period, so the form holds as the dial turns.
func (d projectDrawn) halfLeast() int {
	coarsest := d.page.WorthBy.Coarsest()
	return max(chartPart(weekDays, dayColumnLeast, dayColumnsApart).Least, chartPart(len(coarsest.Buckets), 1, 0).Least)
}

// BY MODEL is measured at the page's most, not the project's own, so the form holds as the choice
// moves.
func (d projectDrawn) formOf() (projectForm, int) {
	right := max(d.modelsMost(), d.accountsWhole())
	if left, _, ok := halves(d.f.Width, halvesApart, max(d.halfLeast(), right)); ok {
		return projectWide, left.Size
	}
	if _, half, ok := halves(d.f.Width, 0, right); ok {
		return projectMiddling, half.At
	}
	return projectStacked, 0
}

func halves(width, apart, least int) (left, right flex.Span, ok bool) {
	spans, ok := flex.Lay(width, flex.Part{Least: least, Grows: true}, flex.Part{Least: least, Grows: true, Gap: apart, Odd: true})
	return spans[0], spans[1], ok
}

func (d projectDrawn) modelsMost() int {
	cells := d.versionCells()
	if page := d.f.Projects.Page; page != nil {
		cells = max(cells, page.Most.VersionCells)
	}
	return versionAt + cells + 1 + percentCells
}

func (d projectDrawn) versionCells() int {
	cells := 0
	for _, v := range d.page.ByModel {
		cells = max(cells, line{{v.Version.Name, secondaryInk}}.width())
	}
	return cells
}

func (d projectDrawn) accountsWhole() int {
	return labelIndent + d.namesCells() + shareBarLeast + listGap + percentCells
}

func (d projectDrawn) namesCells() int {
	return accountsColumn(nameGap, namesOf(d.m)).Natural
}

func (d projectDrawn) heights() [projectSections]int {
	return d.heightsOf(len(d.page.ByModel), len(d.page.OnAccounts))
}

func (d projectDrawn) heightsOf(versions, accounts int) [projectSections]int {
	return [projectSections]int{1 + d.chart + 2, 1 + versions, 1 + accounts}
}

func (d projectDrawn) height(kept int) int {
	return d.lain(d.heights(), kept)
}

func (d projectDrawn) lain(h [projectSections]int, kept int) int {
	stacked := func(parts ...int) int {
		rows := 0
		for _, n := range parts {
			if n > 0 {
				rows += n + min(rows, 1)
			}
		}
		return rows
	}
	shown := func(section int) int {
		if section < kept {
			return h[section]
		}
		return 0
	}
	switch d.form {
	case projectWide:
		return max(shown(sectionWorth), stacked(shown(sectionModels), shown(sectionAccounts)))
	case projectMiddling:
		return stacked(shown(sectionWorth), max(shown(sectionModels), shown(sectionAccounts)))
	}
	return stacked(shown(sectionWorth), shown(sectionModels), shown(sectionAccounts))
}

func (d projectDrawn) squeezed(chart int) projectDrawn {
	d.chart = chart
	return d
}

func (d projectDrawn) head(c *canvas, y int) {
	var running line
	if live := d.page.Live; live > 0 {
		running = line{{"●", positiveInk}, {" " + prose.Grouped(live), secondaryInk}, {" running", mutedInk}}
		c.right(d.f.Width, y, running)
	}
	x := c.line(0, y, projectNamed(d.page.ProjectRow)) + listGap
	if !d.page.Pathless() {
		room := d.f.Width - x - running.width() - listGap
		c.line(x, y, line{{status.DirPath(d.page.Path, "", room), mutedInk}})
	}
}

func projectNumbers(p views.ProjectRow, width int) []line {
	parts := []line{
		logCounted(p.Sessions, "session", titleInk),
		logCounted(p.Requests, "request", titleInk),
		pricedWorth(p.Worth, titleInk),
	}
	if share, ok := views.ShareSaid(p.Share); ok {
		parts = append(parts, line{{share, titleInk}, {" of all use", mutedInk}})
	}
	parts = append(parts, line{{prose.Millions(p.Tokens.Total), titleInk}, {" tokens", mutedInk}})
	return wrapped(span{" · ", mutedInk}, width, parts)
}

func pricedWorth(w views.Worth, k ink) line {
	said := line{{w.Rounded(), k}}
	if w.Amount == nil && len(w.Unpriced) > 0 {
		return said
	}
	return append(said, span{" at API prices", mutedInk})
}

func (d projectDrawn) sections(c *canvas, y int) int {
	ends := []int{y}
	at := func(section, x, row, width int) int {
		if section >= d.kept {
			return row
		}
		end := d.section(c, section, x, row, width)
		ends = append(ends, end)
		return end + 1
	}
	switch d.form {
	case projectWide:
		at(sectionWorth, 0, y, d.split)
		right := d.split + halvesApart
		at(sectionAccounts, right, at(sectionModels, right, y, d.f.Width-right), d.f.Width-right)
	case projectMiddling:
		under := at(sectionWorth, 0, y, d.f.Width)
		at(sectionModels, 0, under, d.split)
		at(sectionAccounts, d.split, under, d.f.Width-d.split)
	default:
		at(sectionAccounts, 0, at(sectionModels, 0, at(sectionWorth, 0, y, d.f.Width), d.f.Width), d.f.Width)
	}
	return slices.Max(ends)
}

func (d projectDrawn) section(c *canvas, section, x, y, width int) int {
	switch section {
	case sectionWorth:
		return d.worthBy(c, x, y, width)
	case sectionModels:
		return d.byModel(c, x, y, width)
	}
	return d.onAccounts(c, x, y, width)
}

func (d projectDrawn) worthBy(c *canvas, x, y, width int) int {
	c.line(x, y, line{{"WORTH BY " + strings.ToUpper(bucketWord[d.worth.Unit]), headingInk}})
	worthChart(c, d.f.Look, x, y+1, width, d.chart, namedSlots, d.worth, peakWorth(d.worth))
	c.line(x, y+1+d.chart+1, worthPeak(d.worth))
	return y + d.heights()[sectionWorth]
}

func (d projectDrawn) byModel(c *canvas, x, y, width int) int {
	c.line(x, y, line{{"BY MODEL", headingInk}})
	cells := d.versionCells()
	for i, v := range d.page.ByModel {
		versionHead(c, x, y+1+i, v.Version, cells)
		c.rightFit(x+versionAt+cells+1+percentCells, x+width, y+1+i, shareParts(v.Share, secondaryInk)...)
	}
	return y + 1 + len(d.page.ByModel)
}

func (d projectDrawn) onAccounts(c *canvas, x, y, width int) int {
	c.line(x, y, line{{"ON ACCOUNTS", headingInk}})
	names := d.namesCells()
	bar := width - labelIndent - names - listGap - percentCells
	for i, a := range d.page.OnAccounts {
		row, at := y+1+i, x+labelIndent
		c.line(at, row, d.accountNamed(a).line(names))
		eighthsBar(c, d.f.Look, at+names, row, shareEighths(a.Share, bar), []ledger.Picodollars{1}, []hue{worthInk.hue()})
		c.rightFit(at+names+bar+listGap+percentCells, x+width, row, shareParts(a.Share, secondaryInk)...)
	}
	return y + 1 + len(d.page.OnAccounts)
}

// The routing and pool marks tell of now, so a period gone leaves them off.
func (d projectDrawn) accountNamed(a views.AccountShare) accountName {
	now, ok := d.m.Account(a.Account)
	if !ok {
		return accountName{label: labelled(a.Label, a.Account)}
	}
	n := namesAt([]status.AccountNow{now})[0]
	if d.f.Dial.Gone() {
		n.best, n.out = false, false
	}
	return n
}

func shareEighths(share *float64, cells int) int {
	if share == nil {
		return 0
	}
	return barUnits(*share, 1, cells*8)
}
