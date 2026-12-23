package views

import (
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
)

func TestEveryPeriodsCoarsestChartHoldsBucketsMostAtMost(t *testing.T) {
	most := 0
	for day := range 366 {
		now := time.Date(2026, time.January, 1, 13, 0, 0, 0, time.Local).AddDate(0, 0, day)
		hours := hourWorths{date: dayfile.DateOf(now)}
		for starts := time.Sunday; starts <= time.Saturday; starts++ {
			for _, period := range Lengths() {
				for _, given := range []*hourWorths{nil, &hours} {
					n := len(worthCharts(period.Now(), now, starts, time.Time{}, dayWorths{}, given).Coarsest().Buckets)
					if n > BucketsMost {
						t.Fatalf("on %s, weeks from %s, %s's coarsest chart has %d buckets, want %d at most", now.Format(time.DateOnly), starts, period.Name(), n, BucketsMost)
					}
					most = max(most, n)
				}
			}
		}
	}
	if most != BucketsMost {
		t.Errorf("the coarsest charts have %d buckets at most, want BucketsMost, %d", most, BucketsMost)
	}
}
