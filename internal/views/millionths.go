package views

import "math"

// millionths is a share of a window in millionths, as the ledger rounds a rise.
// It's finer than any reading, so sums and comparisons carry no floating point
// error.
type millionths int64

const whole millionths = 1_000_000

func millionthsOf(share float64) millionths {
	return millionths(math.Round(share * float64(whole)))
}

func (m millionths) share() float64 {
	return float64(m) / float64(whole)
}

func (m millionths) left() millionths {
	return max(whole-m, 0)
}

func meanOf(sum millionths, n int) float64 {
	return float64(sum) / (float64(n) * float64(whole))
}
