package prose

import (
	"cmp"
	"math"
	"strconv"
	"strings"
)

func Percent(utilization float64) string {
	return strconv.Itoa(WholePercent(utilization)) + "%"
}

// PercentShort is Percent of a share heading towards end. Short of end it never reads as it, so
// 0.996 of 1 is "99%", but it never reads below from, the use shown beside it.
func PercentShort(share, end, from float64) string {
	return strconv.Itoa(max(min(WholePercent(share), WholePercent(end)-1), WholePercent(from))) + "%"
}

// PercentSet never rounds, so a share reads as it was set, such as "2.5%".
func PercentSet(share float64) string {
	// The point is moved in the text, as multiplying 0.07 by 100 leaves a sliver.
	whole, places, _ := strings.Cut(strconv.FormatFloat(share, 'f', -1, 64), ".")
	places += "00"[min(len(places), 2):]
	whole = strings.TrimLeft(whole+places[:2], "0")
	places = strings.TrimRight(places[2:], "0")
	if places != "" {
		places = "." + places
	}
	return cmp.Or(whole, "0") + places + "%"
}

// PercentTenths is "2.7%", for shares of a few percent.
func PercentTenths(share float64) string {
	return Tenths(share*100) + "%"
}

// PercentHundredths is "0.95%", for shares of about a percent.
func PercentHundredths(share float64) string {
	return Points(share) + "%"
}

// Points is a share in hundredths, as "0.95" is of 0.0095.
func Points(share float64) string {
	return toPlaces(share*100, 2)
}

func PercentWhole() string {
	return Percent(1)
}

// PercentLeft is 100 less what Percent shows, so the two sum to 100%, and it's never negative.
func PercentLeft(utilization float64) string {
	return strconv.Itoa(max(100-WholePercent(utilization), 0)) + "%"
}

// WholePercent rounds a half to even.
func WholePercent(utilization float64) int {
	return int(math.RoundToEven(utilization * 100))
}

// NearestTenth rounds a half to even, as Tenths writes it.
func NearestTenth(x float64) float64 {
	// Adding 0 makes -0, which a tiny negative rounds to, a 0 that isn't written "-0.0".
	return math.RoundToEven(x*10)/10 + 0
}

func Tenths(x float64) string {
	return toPlaces(NearestTenth(x), 1)
}

// Ratio is "3.8×", and whole from 100, as "123×", so it takes five cells at most up to 9999×.
func Ratio(x float64) string {
	if NearestTenth(x) < ratioWholeFrom {
		return Tenths(x) + "×"
	}
	return strconv.FormatFloat(math.RoundToEven(x), 'f', 0, 64) + "×"
}

const ratioWholeFrom = 100

// GroupedTo is "1,240", "12.5" or "100": no trailing zeros.
func GroupedTo(x float64, places int) string {
	figure := toPlaces(x, places)
	if strings.Contains(figure, ".") {
		figure = strings.TrimSuffix(strings.TrimRight(figure, "0"), ".")
	}
	if figure == "-0" {
		figure = "0"
	}
	return withThousands(figure)
}

func toPlaces(x float64, places int) string {
	return strconv.FormatFloat(x, 'f', places, 64)
}

func withThousands(figure string) string {
	sign, digits := "", figure
	if unsigned, ok := strings.CutPrefix(figure, "-"); ok {
		sign, digits = "-", unsigned
	}
	whole, places, pointed := strings.Cut(digits, ".")
	var b strings.Builder
	b.WriteString(sign)
	for i, d := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(d)
	}
	if pointed {
		b.WriteString("." + places)
	}
	return b.String()
}
