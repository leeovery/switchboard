package dashboard

import (
	"slices"

	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/views"
)

const (
	weeksChartRows    = 5
	worthChartRows    = 4
	compareWeeksUnder = weeksChartRows + 2
	compareWorthUnder = worthChartRows + 2
)

const (
	compareWeeksSays  = "each week at its peak"
	compareMonthsSays = compareWeeksSays + ", a month its fullest"
	compareWorthSays  = "at API prices, by "
	compareOwnScale   = " · its own scale"
)

const capLevel = "┄"

func (cp compared) weeksSection(c *canvas, y int, columns []compareColumn) int {
	cp.weeksHead(c, y, y+1)
	floor := y + weeksChartRows
	for _, col := range columns {
		names := cp.reachNames(col.row)
		slots := compareSlots(col.head, len(names))
		cp.capLine(c, col, floor, slots)
		for i, p := range col.row.Reached {
			peakColumn(c, cp.f.Look, col.x+slots[i].x, floor, weeksChartRows, slots[i].width, p)
		}
		chartAxis(c, col.x, floor+1, col.head, slots, names)
		c.line(col.x, floor+2, fitParts(col.width, weeksFacts(col.row.Reaching).fitting(col.width)...))
	}
	return floor + 2
}

func (cp compared) weeksHead(c *canvas, y, first int) {
	says := compareWeeksSays
	if cp.page.Period.Length() == views.LengthTwelveMonths {
		says = compareMonthsSays
	}
	c.line(0, y, groupHead("WEEKS", says, false))
	c.heading(y, first)
}

func (cp compared) capLine(c *canvas, col compareColumn, floor int, slots []chartSlot) {
	capAt := capKept(col.account, !col.all && col.known)
	if capAt <= 0 || len(slots) == 0 {
		return
	}
	last := slots[len(slots)-1]
	capLevelLine(c, col.x, floor, weeksChartRows, last.x+last.width, capAt)
}

// At 12 months a column is a month, not this week, even where its peak is open.
func (cp compared) reachNames(row views.AccountsRow) []line {
	weekly := cp.page.Period.Length() != views.LengthTwelveMonths
	names := make([]line, len(cp.page.Reach))
	for i, b := range cp.page.Reach {
		names[i] = axisName(b.Axis, cp.page.ThisWeek && i == len(cp.page.Reach)-1)
		if weekly && i < len(row.Reached) && row.Reached[i].Open {
			names[i] = line{{views.PeakSoFar, secondaryInk}}
		}
	}
	return names
}

func weeksFacts(v views.AccountVerdict) partForms {
	if v.Weeks == 0 {
		return partForms{{figurePart(line{noFigure}, Number{})}}
	}
	limits := factsLimits(v)
	apart := []part{wordsIn(" · ", dimInk)}
	var forms partForms
	for _, left := range leftFacts(v) {
		forms = append(forms, slices.Concat(limits, apart, left))
	}
	return append(forms, limits)
}

func factsLimits(v views.AccountVerdict) []part {
	if v.All {
		return saidParts(views.ShortOnOutOf(v.Limits, v.Weeks), strongInk)
	}
	return saidParts(views.LimitHitOutOf(v.Limits, v.Weeks), dimInk)
}

func leftFacts(v views.AccountVerdict) partForms {
	if v.LeftAtReset == nil {
		return nil
	}
	return partForms{saidParts(views.LeftAtAReset(*v.LeftAtReset), dimInk), saidParts(views.Left(*v.LeftAtReset), dimInk)}
}

func (cp compared) worthSection(c *canvas, y int, columns []compareColumn) int {
	fits := chartFits(cp.laid.narrowest())
	cp.worthHead(c, y, y+1, fits)
	scale := cp.worthScale(fits)
	for _, col := range columns {
		by, against := scale.of(col)
		worthChart(c, cp.f.Look, col.x, y+1, col.head, worthChartRows, compareLay, by, against)
		c.line(col.x, y+1+worthChartRows+1, fitParts(col.width, peakForms(by, col.all).fitting(col.width)...))
	}
	return y + compareWorthUnder
}

func (cp compared) worthHead(c *canvas, y, first int, fits func(buckets int) bool) {
	c.line(0, y, groupHead("WORTH", compareWorthSays+bucketWord[cp.page.All.WorthBy.Fitting(fits).Unit], false))
	c.heading(y, first)
}

// top is the highest bucket of every configured account, shown or not, so
// scrolling the columns never rescales them.
type worthScaled struct {
	fits func(buckets int) bool
	top  ledger.Picodollars
}

func (cp compared) worthScale(fits func(buckets int) bool) worthScaled {
	s := worthScaled{fits: fits}
	for _, row := range cp.page.Rows {
		s.top = max(s.top, peakWorth(row.WorthBy.Fitting(fits)))
	}
	return s
}

func (s worthScaled) of(col compareColumn) (views.WorthBy, ledger.Picodollars) {
	by := col.row.WorthBy.Fitting(s.fits)
	if col.all {
		return by, peakWorth(by)
	}
	return by, s.top
}

func peakForms(by views.WorthBy, all bool) partForms {
	named, worth, ok := peakParts(by)
	if !ok {
		return partForms{nil}
	}
	forms := partForms{{named, worth}, {worth}}
	if all {
		forms = slices.Insert(forms, 0, []part{named, worth, wordsIn(compareOwnScale, dimInk)})
	}
	return forms
}

func groupHead(name, says string, narrow bool) line {
	if narrow {
		return line{{name, headingInk}}
	}
	return line{{name, headingInk}, {"  " + says, faintInk}}
}
