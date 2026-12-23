package dashboard

import (
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

const (
	bandRows    = 4
	bandHeight  = bandRows + 1
	bandNameGap = 1
	bandPitch   = weekColumnCells + weeksApart
)

const (
	tableApart  = 2
	limitsHead  = "limits"
	atResetHead = "at a reset"
)

func moreWeeks(n int) line {
	if n <= 0 {
		return nil
	}
	return line{{"‹ " + prose.Grouped(n) + " more", dimInk}}
}

func reachedOver(reach, shown int) int {
	return max(reach, shown)
}

// factsMost is the most weeks a page holds. The facts' cells are measured at it,
// so the columns hold still as the facts change.
const factsMost = 53

func bandFactsCells() int {
	whole := 1.0
	widest := 0
	for _, all := range []bool{false, true} {
		v := views.AccountVerdict{All: all, Weeks: factsMost, Limits: factsMost, LeftAtReset: &whole}
		for _, row := range bandFacts(v, 0) {
			widest = max(widest, partsWidth(row))
		}
	}
	return widest
}

// cells of 0 gives the fullest form.
func bandFacts(v views.AccountVerdict, cells int) [][]part {
	if v.Weeks == 0 {
		return [][]part{{figurePart(line{noFigure}, Number{})}}
	}
	rows := [][]part{factsLimits(v)}
	if left := leftFacts(v); left != nil {
		if cells == 0 {
			return append(rows, left[0])
		}
		rows = append(rows, left.fitting(cells))
	}
	return rows
}

type bandsLayout struct {
	x, names, shown, facts int
}

func bandsIn(x, names, end int) bandsLayout {
	b := bandsLayout{x: x, names: names, facts: bandFactsCells()}
	b.shown = max((end-b.at()-b.facts)/bandPitch, 0)
	return b
}

func (b bandsLayout) at() int {
	return b.x + b.names
}

func (b bandsLayout) factsAt() int {
	return b.at() + b.shown*bandPitch
}

// capAt is a share of the week, 0 where there's no reserve.
type weekBand struct {
	name  line
	peaks []views.WeekPeak
	facts views.AccountVerdict
	capAt float64
}

func (b bandsLayout) draw(c *canvas, look Look, y int, band weekBand) {
	c.line(b.x, y, band.name.fit(b.names-1))
	shown := lastPeaks(band.peaks, b.shown)
	floor := y + bandRows - 1
	if band.capAt > 0 && len(shown) > 0 {
		capLevelLine(c, b.at(), floor, bandRows, (len(shown)-1)*bandPitch+columnCells, band.capAt)
	}
	for i, p := range shown {
		x := b.at() + i*bandPitch
		peakColumn(c, look, x, floor, bandRows, columnCells, p)
		said := peakPart(p, secondaryInk, Number{}).drawn()
		c.line(x+(weekColumnCells-said.width())/2, y+bandRows, said)
	}
	for i, row := range bandFacts(band.facts, b.facts) {
		c.line(b.factsAt(), y+i, fitParts(b.facts, row...))
	}
}

func (b bandsLayout) more(c *canvas, y, reach int) {
	c.line(b.x, y, moreWeeks(reach-b.shown).fit(b.names-1))
}

func lastPeaks(peaks []views.WeekPeak, n int) []views.WeekPeak {
	return peaks[max(len(peaks)-n, 0):]
}

func capLevelLine(c *canvas, x, floor, rows, width int, capAt float64) {
	row := min(int(capAt*float64(rows)), rows-1)
	c.text(x, floor-row, strings.Repeat(capLevel, width), dimInk)
}

func capKept(a status.AccountNow, known bool) float64 {
	if !known || a.Reserve <= 0 {
		return 0
	}
	return a.Cap
}

type weeksTable struct {
	x, names, shown, limits, left int
}

func tableIn(x, names, end int) weeksTable {
	whole := 1.0
	t := weeksTable{x: x, names: names, limits: ansi.StringWidth(limitsHead), left: ansi.StringWidth(atResetHead)}
	for _, all := range []bool{false, true} {
		v := views.AccountVerdict{All: all, Weeks: factsMost, Limits: factsMost, LeftAtReset: &whole}
		t.limits = max(t.limits, partsWidth(factsLimits(v)))
		t.left = max(t.left, partsWidth(leftFacts(v).shortest()))
	}
	t.shown = max((end-x-names-t.limits-tableApart-t.left)/bandPitch, 0)
	return t
}

func tableRows(accounts int) int {
	return 3 + accounts
}

func (t weeksTable) at(i int) int {
	return t.x + t.names + i*bandPitch
}

func (t weeksTable) limitsAt() int {
	return t.at(t.shown)
}

func (t weeksTable) leftAt() int {
	return t.limitsAt() + t.limits + tableApart
}

type tableRow struct {
	name  line
	peaks []views.WeekPeak
	facts views.AccountVerdict
}

func (t weeksTable) draw(c *canvas, y int, label line, weeks []string, thisWeek bool, reach int, all tableRow, accounts []tableRow) {
	if more := moreWeeks(reach - t.shown); more != nil {
		label = more
	}
	c.line(t.x, y, label.fit(t.names-1))
	shown := weeks[max(len(weeks)-t.shown, 0):]
	for i, week := range shown {
		c.right(t.at(i)+weekColumnCells, y, weekHead(week, thisWeek && i == len(shown)-1))
	}
	c.line(t.limitsAt(), y, line{{limitsHead, faintInk}})
	c.line(t.leftAt(), y, line{{atResetHead, faintInk}})
	t.row(c, y+1, all)
	for i, row := range accounts {
		t.row(c, y+3+i, row)
	}
}

func (t weeksTable) row(c *canvas, y int, r tableRow) {
	c.line(t.x, y, r.name.fit(t.names-1))
	for i, p := range lastPeaks(r.peaks, t.shown) {
		end := t.at(i) + peakCells
		if p.Open && p.Share != nil {
			end += openHang
		}
		c.right(end, y, peakPart(p, strongInk, Number{}).drawn())
	}
	if r.facts.Weeks == 0 {
		c.line(t.limitsAt(), y, line{noFigure})
		return
	}
	c.line(t.limitsAt(), y, fitParts(t.limits, factsLimits(r.facts)...))
	if left := leftFacts(r.facts); left != nil {
		c.line(t.leftAt(), y, fitParts(t.left, left.shortest()...))
	}
}
