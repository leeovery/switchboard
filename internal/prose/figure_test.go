package prose_test

import (
	"strconv"
	"strings"
	"testing"

	"github.com/leeovery/switchboard/internal/prose"
)

func TestPercent(t *testing.T) {
	tests := []struct {
		utilization float64
		whole       int
		want        string
	}{
		{utilization: 0, whole: 0, want: "0%"},
		{utilization: 0.004, whole: 0, want: "0%"},
		{utilization: 0.23, whole: 23, want: "23%"},
		{utilization: 0.125, whole: 12, want: "12%"},
		{utilization: 0.625, whole: 62, want: "62%"},
		{utilization: 0.996, whole: 100, want: "100%"},
		{utilization: 1.04, whole: 104, want: "104%"},
	}
	for _, tt := range tests {
		if got := prose.WholePercent(tt.utilization); got != tt.whole {
			t.Errorf("WholePercent(%v) = %d, want %d", tt.utilization, got, tt.whole)
		}
		if got := prose.Percent(tt.utilization); got != tt.want {
			t.Errorf("Percent(%v) = %q, want %q", tt.utilization, got, tt.want)
		}
	}
}

func TestPercentShortStaysBelowItsEndAndAtItsUse(t *testing.T) {
	tests := []struct {
		name             string
		share, end, from float64
		want             string
	}{
		{name: "well short of its limit, as Percent has it", share: 0.92, end: 1, from: 0.5, want: "92%"},
		{name: "rounding up to its limit", share: 0.996, end: 1, from: 0.5, want: "99%"},
		{name: "rounding to its limit's half", share: 0.995, end: 1, from: 0.5, want: "99%"},
		{name: "rounding down below its limit", share: 0.994, end: 1, from: 0.5, want: "99%"},
		{name: "rounding up to its cap", share: 0.977, end: 0.98, from: 0.5, want: "97%"},
		{name: "short of a cap set to a fraction, below the 97% it shows as", share: 0.972, end: 0.9749, from: 0.5, want: "96%"},
		{name: "short of a cap set to a fraction, never below the use it heads from", share: 0.972, end: 0.9749, from: 0.97, want: "97%"},
		{name: "from a use that shows as its limit, as that use does", share: 0.997, end: 1, from: 0.996, want: "100%"},
		{name: "nothing, short of a cap at nothing", share: 0, end: 0.004, want: "0%"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := prose.PercentShort(tt.share, tt.end, tt.from); got != tt.want {
				t.Errorf("PercentShort(%v, %v, %v) = %q, want %q", tt.share, tt.end, tt.from, got, tt.want)
			}
		})
	}
}

func TestASmallShareInTenthsOfAPercentAndInPoints(t *testing.T) {
	tests := []struct {
		share         float64
		tenth, points string
	}{
		{share: 0, tenth: "0.0%", points: "0.00"},
		{share: 0.02713, tenth: "2.7%", points: "2.71"},
		{share: 0.0095, tenth: "1.0%", points: "0.95"},
		{share: 0.02, tenth: "2.0%", points: "2.00"},
		{share: 0.1234, tenth: "12.3%", points: "12.34"},
	}
	for _, tt := range tests {
		if tenth, points := prose.PercentTenths(tt.share), prose.Points(tt.share); tenth != tt.tenth || points != tt.points {
			t.Errorf("%v is %q and %q, want %q and %q", tt.share, tenth, points, tt.tenth, tt.points)
		}
	}
}

func TestPercentHundredths(t *testing.T) {
	tests := []struct {
		share float64
		want  string
	}{
		{share: 0, want: "0.00%"},
		{share: 0.006, want: "0.60%"},
		{share: 0.0095, want: "0.95%"},
		{share: 0.1234, want: "12.34%"},
	}
	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			if got := prose.PercentHundredths(tt.share); got != tt.want {
				t.Errorf("PercentHundredths(%v) = %q, want %q", tt.share, got, tt.want)
			}
		})
	}
}

func TestPercentSet(t *testing.T) {
	tests := []struct {
		share float64
		want  string
	}{
		{share: 0, want: "0%"},
		{share: 0.05, want: "5%"},
		{share: 0.07, want: "7%"},
		{share: 0.025, want: "2.5%"},
		{share: 0.1234, want: "12.34%"},
		{share: 0.99, want: "99%"},
		{share: 0.9999, want: "99.99%"},
		{share: 0.99999, want: "99.999%"},
		{share: 0.00001, want: "0.001%"},
		{share: 0.5, want: "50%"},
		{share: 0.1, want: "10%"},
	}
	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			if got := prose.PercentSet(tt.share); got != tt.want {
				t.Errorf("PercentSet(%v) = %q, want %q", tt.share, got, tt.want)
			}
		})
	}
}

func TestAWindowsRoomLeftIsWhatItsUseAsSaidLeaves(t *testing.T) {
	tests := []struct {
		utilization float64
		want        string
	}{
		{utilization: 0, want: "100%"},
		{utilization: 0.34, want: "66%"},
		{utilization: 0.685, want: "32%"},
		{utilization: 0.125, want: "88%"},
		{utilization: 0.995, want: "0%"},
		{utilization: 1, want: "0%"},
		{utilization: 1.02, want: "0%"},
	}
	for _, tt := range tests {
		if got := prose.PercentLeft(tt.utilization); got != tt.want {
			t.Errorf("PercentLeft(%v) = %q, want %q", tt.utilization, got, tt.want)
		}
	}
	for thousandths := range 1051 {
		used := float64(thousandths) / 1000
		left, _ := strconv.Atoi(strings.TrimSuffix(prose.PercentLeft(used), "%"))
		if sum := prose.WholePercent(used) + left; sum != max(100, prose.WholePercent(used)) {
			t.Errorf("used %v is said %q, leaving %q, summing to %d%%, want 100%% within its limit", used, prose.Percent(used), prose.PercentLeft(used), sum)
		}
	}
}

func TestPercentWholeIsAWindowUsedWhole(t *testing.T) {
	if got := prose.PercentWhole(); got != prose.Percent(1) {
		t.Errorf("PercentWhole = %q, want %q", got, prose.Percent(1))
	}
	for thousandths := range 1001 {
		if said := prose.Percent(float64(thousandths) / 1000); len(said) > len(prose.PercentWhole()) {
			t.Errorf("Percent(%v) = %q, wider than PercentWhole's %q", float64(thousandths)/1000, said, prose.PercentWhole())
		}
	}
}

func TestAFigureToATenthRoundsAHalfToTheEvenOne(t *testing.T) {
	tests := []struct {
		x       float64
		nearest float64
		tenths  string
		ratio   string
	}{
		{x: 0, nearest: 0, tenths: "0.0", ratio: "0.0×"},
		{x: 1.5, nearest: 1.5, tenths: "1.5", ratio: "1.5×"},
		{x: 3.8166, nearest: 3.8, tenths: "3.8", ratio: "3.8×"},
		{x: 0.96, nearest: 1, tenths: "1.0", ratio: "1.0×"},
		{x: 0.94, nearest: 0.9, tenths: "0.9", ratio: "0.9×"},
		{x: 0.25, nearest: 0.2, tenths: "0.2", ratio: "0.2×"},
		{x: 0.75, nearest: 0.8, tenths: "0.8", ratio: "0.8×"},
		{x: 1.25, nearest: 1.2, tenths: "1.2", ratio: "1.2×"},
		{x: -0.04, nearest: 0, tenths: "0.0", ratio: "0.0×"},
		{x: 99.94, nearest: 99.9, tenths: "99.9", ratio: "99.9×"},
		{x: 99.95, nearest: 100, tenths: "100.0", ratio: "100×"},
		{x: 100, nearest: 100, tenths: "100.0", ratio: "100×"},
		{x: 123.4, nearest: 123.4, tenths: "123.4", ratio: "123×"},
		{x: 1234.5, nearest: 1234.5, tenths: "1234.5", ratio: "1234×"},
	}
	for _, tt := range tests {
		if got := prose.NearestTenth(tt.x); got != tt.nearest {
			t.Errorf("NearestTenth(%v) = %v, want %v", tt.x, got, tt.nearest)
		}
		if got := prose.Tenths(tt.x); got != tt.tenths {
			t.Errorf("Tenths(%v) = %q, want %q", tt.x, got, tt.tenths)
		}
		if got := prose.Ratio(tt.x); got != tt.ratio {
			t.Errorf("Ratio(%v) = %q, want %q", tt.x, got, tt.ratio)
		}
	}
}

func TestAFigureGroupedToPlacesSetsItsThousandsApart(t *testing.T) {
	tests := []struct {
		x      float64
		places int
		want   string
	}{
		{x: 90, places: 0, want: "90"},
		{x: 1240, places: 0, want: "1,240"},
		{x: 0.3, places: 1, want: "0.3"},
		{x: 0.30000000000000004, places: 1, want: "0.3"},
		{x: 0.5, places: 2, want: "0.5"},
		{x: 100, places: 1, want: "100"},
		{x: 1240, places: 2, want: "1,240"},
		{x: 0.04, places: 1, want: "0"},
		{x: -0.04, places: 1, want: "0"},
		{x: 12345.67, places: 2, want: "12,345.67"},
		{x: -0.5, places: 1, want: "-0.5"},
		{x: -1234.5, places: 1, want: "-1,234.5"},
	}
	for _, tt := range tests {
		if got := prose.GroupedTo(tt.x, tt.places); got != tt.want {
			t.Errorf("GroupedTo(%v, %d) = %q, want %q", tt.x, tt.places, got, tt.want)
		}
	}
}
