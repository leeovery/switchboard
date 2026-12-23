package dashboard

import (
	"slices"

	"github.com/leeovery/switchboard/internal/dashboard/flex"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/theme"
	"github.com/leeovery/switchboard/internal/views"
)

var worthInk = ink{token: theme.AccentPrimary}

var bucketWord = map[views.BucketUnit]string{views.ByHour: "hour", views.ByTwoHours: "2 hours", views.ByDay: "day", views.ByWeek: "week", views.ByMonth: "month"}

type chartSlot struct {
	x, width int
}

type chartLay func(width int, names []line) []chartSlot

func chartApart(width, buckets int) int {
	for _, try := range []struct{ apart, least int }{{2, 4}, {1, 1}} {
		if _, fits := flex.Lay(width, chartPart(buckets, try.least, try.apart)); fits {
			return try.apart
		}
	}
	return 0
}

func chartSlots(width, buckets int) []chartSlot {
	if buckets == 0 {
		return nil
	}
	apart := chartApart(width, buckets)
	slots := make([]chartSlot, buckets)
	if apart == 0 {
		for i := range slots {
			x := evenShare(i, width, buckets)
			slots[i] = chartSlot{x: x, width: max(evenShare(i+1, width, buckets)-x, 1)}
		}
		return slots
	}
	column := (width+apart)/buckets - apart
	spare, gaps := width-(buckets*(column+apart)-apart), max(buckets-1, 1)
	for i := range slots {
		slots[i] = chartSlot{x: i*(column+apart) + evenShare(i, spare, gaps), width: column}
	}
	return slots
}

func evenShare(i, cells, parts int) int {
	return (i*cells + parts/2) / parts
}

func namedSlots(width int, names []line) []chartSlot {
	buckets := len(names)
	for cells := width; cells >= buckets && buckets > 0; cells-- {
		slots := chartSlots(cells, buckets)
		if slots[buckets-1].x+names[buckets-1].width() <= width {
			return slots
		}
	}
	return chartSlots(width, buckets)
}

// The spare stays at the right: it's the gutter between charts side by side.
func compareSlots(width, buckets int) []chartSlot {
	if buckets == 0 {
		return nil
	}
	apart := chartApart(width, buckets)
	return chartSlots((width+apart)/buckets*buckets-apart, buckets)
}

func compareLay(width int, names []line) []chartSlot {
	return compareSlots(width, len(names))
}

func worthChart(c *canvas, look Look, x, top, width, rows int, lay chartLay, by views.WorthBy, against ledger.Picodollars) {
	names := bucketNames(by)
	slots := lay(width, names)
	worthColumns(c, look, x, top+rows-1, rows, slots, by, against)
	chartAxis(c, x, top+rows, width, slots, names)
}

func worthColumns(c *canvas, look Look, x, floor, rows int, slots []chartSlot, by views.WorthBy, top ledger.Picodollars) {
	for i, b := range by.Buckets {
		eighths := barUnits(amountOf(b.Worth), top, rows*8)
		for col := range slots[i].width {
			fillUp(c, look, x+slots[i].x+col, floor, eighths, func(int) ink { return worthInk })
		}
	}
}

func peakWorth(by views.WorthBy) ledger.Picodollars {
	if by.Peak < 0 {
		return 0
	}
	return amountOf(by.Buckets[by.Peak].Worth)
}

func bucketNames(by views.WorthBy) []line {
	names := make([]line, len(by.Buckets))
	for i, b := range by.Buckets {
		names[i] = axisName(b.Axis, i == by.Now())
	}
	return names
}

func axisName(named string, now bool) line {
	switch {
	case named == "":
		return nil
	case now:
		return line{{named, strongInk}}
	}
	return line{{named, dimInk}}
}

func chartAxis(c *canvas, x, y, width int, slots []chartSlot, names []line) {
	next := width + 1
	for i, named := range slices.Backward(names) {
		if named.width() == 0 || slots[i].x+named.width() >= next {
			continue
		}
		c.line(x+slots[i].x, y, named)
		next = slots[i].x
	}
}

func worthPeak(by views.WorthBy) line {
	named, worth, ok := peakParts(by)
	if !ok {
		return nil
	}
	return partsSaid([]part{named, worth})
}

func peakParts(by views.WorthBy) (named, worth part, ok bool) {
	said := by.PeakNamed()
	if said == "" {
		return part{}, part{}, false
	}
	return wordsIn("peak "+said+" ", mutedInk), figureIn(by.Buckets[by.Peak].Rounded(), titleInk), true
}
