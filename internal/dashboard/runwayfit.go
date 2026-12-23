package dashboard

import "github.com/leeovery/switchboard/internal/dashboard/flex"

type runwayStep int

const (
	runwayRoomy runwayStep = iota
	runwayTwoRows
	runwayNoGaps
	runwayComingCut
	runwayScrolled
)

const (
	legendGivesWay = iota + 1
	comingGivesWay
	axisGapGivesWay
)

// It shares (c)'s first turn, as no step holds both.
const learningGivesWay = 1

const (
	runwayAxisRows = 3
	runwayPoolRows = 2
)

const (
	runwayLearningPart = iota
	runwayAxisPart
	runwayAxisGapPart
	runwayLanesPart
	runwayPoolPart
	runwayComingPart
	runwaySparePart
	runwayLegendPart
)

const noRow = -1

type runwayShape struct {
	legend, columns int
}

type runwayHolds struct {
	lanes                        int
	pool, room, coming, learning bool
	lines                        int
}

func (r RunwayShown) holds() runwayHolds {
	if r.Lanes == nil {
		return runwayHolds{}
	}
	pool := r.Lanes.Pool.Of > 0
	return runwayHolds{
		lanes: len(r.Lanes.Accounts), pool: pool, room: pool && r.Timeline.NowColumn() >= 0,
		coming: r.Back.IsZero(), lines: len(r.Coming), learning: r.Lanes.Learning,
	}
}

func (h runwayHolds) poolRows(shown int) int {
	rows := 0
	if h.pool {
		rows = runwayPoolRows
	}
	if h.room || shown < h.lanes {
		rows++
	}
	return rows
}

// runwayFit holds the row each part starts on, noRow where it isn't drawn. The
// zero runwayFit draws nothing.
type runwayFit struct {
	step                            runwayStep
	fits                            bool
	axis                            int
	lanes, apart                    int
	first, shown, accounts          int
	pool, room, out                 int
	coming, lines, legend, learning int
	// rest is the row after the spare rows.
	rest                int
	place               latelyPlace
	lately, latelyLines int
}

// LATELY is placed only in rows left empty, so it never costs the lanes or
// COMING UP a step of compaction.
func (f Frame) runwayFitted(top int) runwayFit {
	shape := runwayShape{legend: f.runwayLegendRows(), columns: len(f.comingColumns())}
	return f.latelyIn(f.runwayFittedAs(top, shape))
}

func (f Frame) latelyIn(fit runwayFit) runwayFit {
	place := f.latelyPlaceOf()
	if !fit.draws(fit.coming) || place == comingAlone {
		return fit
	}
	lines, rows := len(f.Runway.Coming), fit.rest-fit.coming-1
	whole := fit.lines == comingRows(lines, len(f.comingColumns()))
	switch {
	case place == latelySideBySide && lines <= rows:
		fit.place, fit.lately, fit.lines = latelySideBySide, fit.coming, lines
	case whole && fit.lines+2+latelyLeastLines <= rows:
		fit.place, fit.lately = latelyStacked, fit.coming+1+fit.lines+1
	default:
		return fit
	}
	fit.latelyLines = fit.rest - fit.lately - 1
	return fit
}

func (f Frame) runwayFittedAs(top int, shape runwayShape) runwayFit {
	holds, rows := f.Runway.holds(), f.Height-underView+1-top
	if holds.lanes == 0 {
		return runwayFit{}
	}
	holds.learning = holds.learning && learningLine.width() <= f.Width
	for step := range runwayScrolled {
		if fit, ok := shape.laidOut(step, top, rows, holds, holds.lanes); ok {
			return fit
		}
	}
	for shown := holds.lanes - 1; shown > 0; shown-- {
		if fit, ok := shape.laidOut(runwayScrolled, top, rows, holds, shown); ok {
			return f.scrolledTo(fit)
		}
	}
	return runwayFit{}
}

func (f Frame) scrolledTo(fit runwayFit) runwayFit {
	fit.first = Scrolling{Most: fit.accounts - fit.shown}.clamped(f.Scroll)
	return fit
}

func (s runwayShape) laidOut(step runwayStep, top, rows int, holds runwayHolds, shown int) (runwayFit, bool) {
	at, fits := flex.Lay(rows, s.parts(step, holds, shown)...)
	if !fits {
		return runwayFit{}, false
	}
	pool, coming, legend, learning := at[runwayPoolPart], at[runwayComingPart], at[runwayLegendPart], at[runwayLearningPart]
	under := top + pool.At + pool.Size - 1
	fit := runwayFit{
		step: step, fits: true, axis: top + at[runwayAxisPart].At,
		lanes: top + at[runwayLanesPart].At, apart: step.apart(), shown: shown, accounts: holds.lanes,
		pool:   rowWhere(holds.pool, top+pool.At),
		room:   rowWhere(holds.room, under),
		out:    rowWhere(shown < holds.lanes, under),
		coming: rowWhere(coming.Size > 0, top+coming.At), lines: max(coming.Size-1, 0),
		legend:   rowWhere(legend.Size > 0, top+legend.At),
		learning: rowWhere(learning.Size > 0, top+learning.At),
		rest:     top + at[runwaySparePart].At + at[runwaySparePart].Size, lately: noRow,
	}
	return fit, true
}

// No lane scrolls while the legend or COMING UP shows.
func (s runwayShape) parts(step runwayStep, holds runwayHolds, shown int) []flex.Part {
	lanes, pool := shown*step.apart(), holds.poolRows(shown)
	parts := []flex.Part{
		runwayLearningPart: {},
		runwayAxisPart:     {Least: runwayAxisRows, Natural: runwayAxisRows},
		runwayAxisGapPart:  {},
		runwayLanesPart:    {Least: lanes, Natural: lanes},
		runwayPoolPart:     {Least: pool, Natural: pool},
		runwaySparePart:    {Grows: true},
		runwayLegendPart:   {},
	}
	if step == runwayRoomy && holds.learning {
		parts[runwayLearningPart] = flex.Part{Least: 1, Natural: 1, Leaves: learningGivesWay}
		parts[runwayAxisPart].Gap = 1
	}
	if step == runwayScrolled {
		return parts
	}
	parts[runwayAxisGapPart] = flex.Part{Least: 1, Natural: 1}
	parts[runwayComingPart] = s.comingPart(step, holds)
	parts[runwayLegendPart] = flex.Part{Least: s.legend, Natural: s.legend, Gap: step.gap(runwayNoGaps)}
	if !holds.coming {
		parts[runwayLegendPart].Gap = step.underPool(holds)
	}
	if step == runwayComingCut {
		parts[runwayLegendPart].Leaves = legendGivesWay
		parts[runwayComingPart].Leaves = comingGivesWay
		parts[runwayAxisGapPart].Leaves = axisGapGivesWay
	}
	return parts
}

// From (c) it keeps two rows of lines at the least, so the first is never only
// how many more.
func (s runwayShape) comingPart(step runwayStep, holds runwayHolds) flex.Part {
	if !holds.coming {
		return flex.Part{}
	}
	rows := comingRows(holds.lines, s.columns)
	natural, least := 1+rows, 1+min(rows, 2)
	if step < runwayComingCut {
		least = natural
	}
	return flex.Part{Least: least, Natural: natural, Gap: step.underPool(holds)}
}

func (s runwayStep) underPool(holds runwayHolds) int {
	if s == runwayRoomy && !holds.pool {
		return 0
	}
	return s.gap(runwayNoGaps)
}

func (s runwayStep) gap(closes runwayStep) int {
	if s < closes {
		return 1
	}
	return 0
}

func (s runwayStep) apart() int {
	if s == runwayRoomy {
		return 3
	}
	return 2
}

func rowWhere(drawn bool, row int) int {
	if !drawn {
		return noRow
	}
	return row
}

func (r runwayFit) draws(row int) bool {
	return r.fits && row != noRow
}

func (r runwayFit) laneRow(i int) (int, bool) {
	if i < r.first || i >= r.first+r.shown {
		return 0, false
	}
	return r.lanes + (i-r.first)*r.apart, true
}

func (r runwayFit) scrolling(int) Scrolling {
	return Scrolling{Most: r.accounts - r.shown, Page: r.shown}
}

var lanesOut = []outForm{{noun: "account", gap: " · ", inks: subtleOut}, {gap: " · ", inks: subtleOut}}

func (f Frame) runwayOut(c *canvas, laid runwayLaid) {
	if said := f.outSaid(laid); said != nil {
		c.right(f.Width, laid.fit.out, said)
	}
}

func (f Frame) outSaid(laid runwayLaid) line {
	fit := laid.fit
	if !fit.draws(fit.out) {
		return nil
	}
	at, _ := flex.Lay(f.Width, f.runwayOutParts(laid)...)
	return outOfView(fit.first, fit.accounts-fit.first-fit.shown, at[runwayOutWords].Size, lanesOut...)
}

func (f Frame) outCells(laid runwayLaid) int {
	said := f.outSaid(laid)
	if said == nil {
		return 0
	}
	return nameGap + said.width()
}

const (
	runwayOutRoom = iota
	runwayOutWords
)

func (f Frame) runwayOutParts(laid runwayLaid) []flex.Part {
	parts := []flex.Part{runwayOutRoom: {}, runwayOutWords: {Grows: true}}
	if x, room := f.roomSaid(laid); room != nil {
		cells := x + room.width()
		parts[runwayOutRoom] = flex.Part{Least: cells, Natural: cells}
		parts[runwayOutWords].Gap = nameGap
	}
	return parts
}
