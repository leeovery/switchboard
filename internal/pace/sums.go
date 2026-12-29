package pace

import (
	"cmp"
	"slices"
	"time"
)

// minute counts whole minutes since 1970.
type minute int64

func minuteOf(t time.Time) minute {
	return minute(t.Unix() / 60)
}

func (m minute) start() time.Time {
	return time.Unix(int64(m)*60, 0).UTC()
}

type sum struct {
	at minute
	of float64
}

// sums holds a sum for each minute that has one, oldest first.
type sums []sum

func (s sums) find(at minute) (int, bool) {
	return slices.BinarySearchFunc(s, at, func(m sum, at minute) int { return cmp.Compare(m.at, at) })
}

func (s *sums) add(at minute, v float64) {
	i, found := s.find(at)
	if !found {
		*s = slices.Insert(*s, i, sum{at: at})
	}
	(*s)[i].of += v
}

// between leaves to out.
func (s sums) between(from, to minute) sums {
	first, _ := s.find(from)
	end, _ := s.find(to)
	return s[first:end]
}

func (s sums) total() float64 {
	var total float64
	for _, m := range s {
		total += m.of
	}
	return total
}

func (s *sums) forget(before minute) {
	i, _ := s.find(before)
	*s = slices.Delete(*s, 0, i)
}
