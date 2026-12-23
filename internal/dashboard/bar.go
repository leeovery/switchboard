package dashboard

import (
	"slices"

	"github.com/leeovery/switchboard/internal/ledger"
)

var blocks = [...]string{"", "▏", "▎", "▍", "▌", "▋", "▊", "▉", "█"}

const (
	trackCell = "░"
	paceMark  = "┃"
	capMark   = "╎"
)

func along(i, width int) float64 {
	return float64(i) / float64(max(width-1, 1))
}

func eighthsBar(c *canvas, look Look, x, y, eighths int, amounts []ledger.Picodollars, hues []hue) {
	cells := (eighths + 7) / 8
	runs := splitCells(amounts, cells)
	part, last := eighths%8, lastRun(runs)
	if part == 0 || last < 0 {
		stackedBar(c, look, x, y, runs, hues)
		return
	}
	runs[last]--
	stackedBar(c, look, x, y, runs, hues)
	c.text(x+cells-1, y, blocks[part], hues[last].ink())
}

func lastRun(runs []int) int {
	for i, n := range slices.Backward(runs) {
		if n > 0 {
			return i
		}
	}
	return -1
}

func barUnits[N ~int64 | ~float64](part, whole N, units int) int {
	if part <= 0 || whole <= 0 {
		return 0
	}
	return max(1, halfEven(float64(units)*float64(part)/float64(whole)))
}
