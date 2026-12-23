package status

import (
	"math"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/readings"
	"github.com/leeovery/switchboard/internal/score"
)

// Readings are indexed by account and window, so a window's last reading by a
// moment, and the run of readings that shows a hold, are found by a search
// rather than a scan.
type Readings struct {
	of map[string][]series
}

// Index holds read rather than copying it, so it must not change after.
func Index(read []readings.Reading) Readings {
	type window struct{ account, key string }
	found := make(map[window]int)
	var windows []window
	var places [][]int
	for i, r := range read {
		w := window{r.Account, r.Key}
		j, ok := found[w]
		if !ok {
			j = len(windows)
			found[w] = j
			windows, places = append(windows, w), append(places, nil)
		}
		places[j] = append(places[j], i)
	}
	indexed := Readings{of: make(map[string][]series)}
	for j, w := range windows {
		indexed.of[w.account] = append(indexed.of[w.account], seriesOf(w.key, read, places[j]))
	}
	return indexed
}

func (r Readings) window(id, key string) series {
	i := slices.IndexFunc(r.of[id], func(s series) bool { return s.key == key })
	if i < 0 {
		return series{}
	}
	return r.of[id][i]
}

func (r Readings) readingBy(id, key string, t time.Time) (readings.Reading, bool) {
	s := r.window(id, key)
	k := s.lastBy(t)
	if k < 0 {
		return readings.Reading{}, false
	}
	return *s.reading(k), true
}

// Resets includes those made by hand, at the reading that shows them, as a hold
// lifts then.
func (r Readings) Resets(id, key string) []time.Time {
	s := r.window(id, key)
	var resets []time.Time
	var was quota.Window
	for k := range s.places {
		read := s.reading(k)
		w := read.Window()
		if !w.ResetsAt.IsZero() && !w.ResetsAt.Equal(was.ResetsAt) {
			resets = append(resets, w.ResetsAt)
		}
		if at, ok := score.ResetBetween(was, w, read.At); ok {
			resets = append(resets, at)
		}
		was = w
	}
	return resets
}

// places are the window's readings in read, oldest first. capping is worked out
// once for each reserve in force today.
type series struct {
	key     string
	read    []readings.Reading
	places  []int
	holding func() holding
	capping func(now float64) capping
}

// chain is, for each reading, the first of its chain: each read before the one
// before it had reset. held is each one's use, infinite if it's spent.
type holding struct {
	chain []int
	held  lows
}

// Each is how far a reading's use is past its reserve, below 0 short of it. A
// spent reading is lowest in capped, as that's a limit and not a cap, and
// highest in held, as it still holds.
type capping struct {
	capped, held lows
}

func seriesOf(key string, read []readings.Reading, places []int) series {
	byTime := func(i, j int) int { return read[i].At.Compare(read[j].At) }
	if !slices.IsSortedFunc(places, byTime) {
		slices.SortStableFunc(places, byTime)
	}
	s := series{key: key, read: read, places: places}
	s.holding = sync.OnceValue(s.holdingOf)
	s.capping = memoised(s.cappingOf)
	return s
}

func memoised[K comparable, V any](f func(K) V) func(K) V {
	var mu sync.Mutex
	held := make(map[K]V)
	return func(k K) V {
		mu.Lock()
		defer mu.Unlock()
		v, ok := held[k]
		if !ok {
			v = f(k)
			held[k] = v
		}
		return v
	}
}

func (s series) holdingOf() holding {
	h := holding{chain: make([]int, len(s.places))}
	for k := 1; k < len(s.places); k++ {
		h.chain[k] = k
		if !s.reading(k - 1).Window().ResetBy(s.reading(k).At) {
			h.chain[k] = h.chain[k-1]
		}
	}
	h.held = lowsOf(len(s.places), func(k int) float64 { return s.use(k, math.Inf(1)) })
	return h
}

func (s series) cappingOf(now float64) capping {
	return capping{
		capped: lowsOf(len(s.places), func(k int) float64 { return s.pastCap(k, now, math.Inf(-1)) }),
		held:   lowsOf(len(s.places), func(k int) float64 { return s.pastCap(k, now, math.Inf(1)) }),
	}
}

func (s series) pastCap(k int, now, spent float64) float64 {
	r := s.reading(k)
	switch reserve := readings.ReserveThen(r.Reserve, now); {
	case score.Spent(r.Window()):
		return spent
	case reserve <= 0:
		return math.Inf(-1)
	default:
		return r.Utilization - score.ReserveFrom(reserve)
	}
}

func (s series) reading(k int) *readings.Reading {
	return &s.read[s.places[k]]
}

func (s series) use(k int, spent float64) float64 {
	if r := s.reading(k); !score.Spent(r.Window()) {
		return r.Utilization
	}
	return spent
}

func (s series) lastBy(t time.Time) int {
	return sort.Search(len(s.places), func(k int) bool { return s.reading(k).At.After(t) }) - 1
}

// A spent run lifts at the first reading after it that isn't spent. A capped
// one lifts only at one that's neither capped nor spent, as a cap turned to a
// limit hasn't lifted.
func (s series) readBy(t time.Time, reach Reach, now float64) (windowRead, bool) {
	k := s.lastBy(t)
	if k < 0 {
		return windowRead{}, false
	}
	last := s.reading(k)
	w := windowRead{last: last.Window(), reserve: readings.ReserveThen(last.Reserve, now)}
	if score.Spent(w.last) {
		h := s.holding()
		w.spent = s.run(k, h.chain[k], h.held.lastBelow(k, math.Inf(1)), h.held.firstBelow(k, math.Inf(1)), reach)
	}
	if score.HeldByReserve(w.last, w.reserve) {
		h, c := s.holding(), s.capping(now)
		w.capped = s.run(k, h.chain[k], c.capped.lastBelow(k, 0), c.held.firstBelow(k, 0), reach)
	}
	return w, true
}

// before and after are the nearest readings that don't show the hold, and
// chained is where the k-th's chain starts. A run lifts early only if the
// reading after came before the reset, as when the window was reset by hand.
func (s series) run(k, chained, before, after int, reach Reach) run {
	r := run{shown: true, from: s.begun(max(before+1, chained), reach)}
	if after >= 0 && !s.reading(k).Window().ResetBy(s.reading(after).At) {
		r.lifted = s.reading(after).At
	}
	return r
}

// begun is zero if the run may have begun before the readings do: k is the
// window's first reading from an edge on, and its window started before that
// edge.
func (s series) begun(k int, reach Reach) time.Time {
	at := s.reading(k).At
	for _, edge := range reach.edges() {
		if edge.IsZero() || at.Before(edge) || k > 0 && !s.reading(k-1).At.Before(edge) {
			continue
		}
		if began, _, spanned := s.reading(k).Window().Span(); !spanned || began.Before(edge) {
			return time.Time{}
		}
	}
	return at
}

// lows is a tree of minimums, to find the nearest value below a bound without a
// scan. Node i's children are 2i and 2i+1, and the values start at size.
type lows struct {
	size int
	low  []float64
}

func lowsOf(n int, value func(int) float64) lows {
	size := 1
	for size < n {
		size *= 2
	}
	low := make([]float64, 2*size)
	for i := range size {
		low[size+i] = math.Inf(1)
		if i < n {
			low[size+i] = value(i)
		}
	}
	for i := size - 1; i > 0; i-- {
		low[i] = min(low[2*i], low[2*i+1])
	}
	return lows{size: size, low: low}
}

// -1 if there's none.
func (l lows) lastBelow(k int, bound float64) int {
	return l.last(1, 0, l.size, k, bound)
}

func (l lows) last(node, lo, hi, k int, bound float64) int {
	if lo >= k || l.low[node] >= bound {
		return -1
	}
	if hi-lo == 1 {
		return lo
	}
	mid := (lo + hi) / 2
	if i := l.last(2*node+1, mid, hi, k, bound); i >= 0 {
		return i
	}
	return l.last(2*node, lo, mid, k, bound)
}

func (l lows) firstBelow(k int, bound float64) int {
	return l.first(1, 0, l.size, k, bound)
}

func (l lows) first(node, lo, hi, k int, bound float64) int {
	if hi <= k+1 || l.low[node] >= bound {
		return -1
	}
	if hi-lo == 1 {
		return lo
	}
	mid := (lo + hi) / 2
	if i := l.first(2*node, lo, mid, k, bound); i >= 0 {
		return i
	}
	return l.first(2*node+1, mid, hi, k, bound)
}
