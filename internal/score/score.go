// Package score judges accounts by their usage windows and picks which to use. It's pure: the
// clock is passed in, and a Policy names the windows that matter.
package score

import (
	"cmp"
	"math"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/quota"
)

const (
	// minUntilReset stops a reset minutes away from dominating the score.
	minUntilReset = time.Hour
	// Another account must beat the preferred one's score by this much, so near-equals don't trade
	// places.
	hysteresis = 0.2
	// Scores within band of the highest are near enough that the tiebreak window decides.
	band = 0.2
	// Tolerance is how close two scores, or shares of a window, count as equal, for rounding.
	Tolerance = 1e-9
	endless   = time.Duration(math.MaxInt64)
)

type Policy struct {
	// Shared are the windows every model draws on.
	Shared     []string
	Perishable string
	// Tiebreak decides between near-equal scores, as what's left of it at its reset is lost.
	Tiebreak string
	// Started is the window a request starts. Once past its reset with nothing read since, it has
	// lapsed and isn't running.
	Started string
	// Pressure is the window whose pace of use is watched.
	Pressure string
}

func (p Policy) Equal(q Policy) bool {
	return slices.Equal(p.Shared, q.Shared) && p.Perishable == q.Perishable && p.Tiebreak == q.Tiebreak &&
		p.Started == q.Started && p.Pressure == q.Pressure
}

func (p Policy) IsShared(key string) bool {
	return slices.Contains(p.Shared, key)
}

func (p Policy) Lapsed(windows []quota.Window, now time.Time) []string {
	var keys []string
	for _, w := range windows {
		if p.HasLapsed(w, now) {
			keys = append(keys, w.Key)
		}
	}
	return keys
}

// AsOf empties each lapsed window. The others stand as read, even past their reset.
func (p Policy) AsOf(windows []quota.Window, now time.Time) []quota.Window {
	standing := slices.Clone(windows)
	for i, w := range standing {
		if p.HasLapsed(w, now) {
			standing[i] = quota.Window{Key: w.Key, Label: w.Label}
		}
	}
	return standing
}

func (p Policy) HasLapsed(w quota.Window, now time.Time) bool {
	return w.Key == p.Started && w.ResetBy(now)
}

type Candidate struct {
	ID      string
	Windows []quota.Window
	// Reserve is the share of every window Pick leaves unused.
	Reserve float64
	// Rate is the pressure window's, a share of it an hour: zero when unknown.
	Rate float64
	// PerishableRate is the perishable window's, a share of it an hour, unknown unless
	// PerishableKnown is set.
	PerishableRate  float64
	PerishableKnown bool
}

// Available is false for no windows, as nothing is known of the account. A window reset since it
// was read counts as fresh.
func Available(windows []quota.Window, reserve float64, applies func(key string) bool, now time.Time) bool {
	return len(windows) > 0 && !slices.ContainsFunc(windows, func(w quota.Window) bool { return Keeps(w, reserve, applies, now) })
}

// Keeps reports whether w keeps its account from taking a request.
func Keeps(w quota.Window, reserve float64, applies func(key string) bool, now time.Time) bool {
	return applies(w.Key) && (Spent(w) || HeldByReserve(w, reserve)) && !w.ResetBy(now)
}

// AtReserve returns the windows the reserve alone holds back, none of them spent.
func AtReserve(windows []quota.Window, reserve float64, now time.Time) []string {
	var keys []string
	for _, w := range windows {
		if HeldByReserve(w, reserve) && !w.ResetBy(now) {
			keys = append(keys, w.Key)
		}
	}
	return keys
}

// LetGo returns when the reserve stops holding the account back. It reports false if it holds
// nothing, or a reset it waits on isn't known.
func LetGo(windows []quota.Window, reserve float64, applies func(key string) bool, now time.Time) (time.Time, bool) {
	var last time.Time
	for _, w := range windows {
		switch {
		case !applies(w.Key) || !HeldByReserve(w, reserve) || w.ResetBy(now):
		case w.ResetsAt.IsZero():
			return time.Time{}, false
		case w.ResetsAt.After(last):
			last = w.ResetsAt
		}
	}
	return last, !last.IsZero()
}

// Perishability is the rate of use, a share an hour, that would waste none of the perishable
// window. The reserve isn't counted, as it isn't the router's to use, and a window that has reset
// counts as a whole one to come.
func (p Policy) Perishability(windows []quota.Window, reserve float64, now time.Time) (float64, bool) {
	w, ok := find(windows, p.Perishable)
	if !ok {
		return 0, false
	}
	length, ok := quota.Length(w.Key)
	if !ok || w.ResetsAt.IsZero() {
		return 0, false
	}
	room := 1 - reserve
	remaining, until := room-w.Utilization, w.ResetsAt.Sub(now)
	if w.ResetBy(now) {
		remaining, until = room, length
	}
	return min(max(remaining, 0), room) / max(until, minUntilReset).Hours(), true
}

type Choice struct {
	ID     string
	Pinned bool
	// PassedOver is the account under pressure that turned the choice, "" when pressure changed
	// nothing.
	PassedOver string
	Pressure   Pressure
}

// Pick takes the highest perishability of those available, passing over any under pressure unless
// all are. Within 20% of the highest, the soonest tiebreak reset wins, an unknown or past one
// last. preferred is kept unless another scores 20% higher.
func (p Policy) Pick(candidates []Candidate, applies func(key string) bool, preferred string, now time.Time) (Choice, bool) {
	// The forecast picks thousands of times a play: few enough accounts are rated
	// off the heap.
	var few [8]rating
	ratings := p.qualifying(few[:0], candidates, applies, now)
	if len(ratings) == 0 {
		return Choice{}, false
	}
	chosen := among(ratings)
	c := Choice{ID: best(chosen, preferred)}
	if regardless := best(ratings, preferred); len(chosen) < len(ratings) && regardless != c.ID {
		passed := passedOver(ratings, regardless)
		c.PassedOver, c.Pressure = passed.id, passed.pressure
	}
	return c, true
}

// Choose takes a pinned account while one has room, else Picks from them all.
func (p Policy) Choose(candidates []Candidate, pinned []string, applies func(key string) bool, preferred string, now time.Time) (Choice, bool) {
	if c, ok := p.PickPinned(candidates, pinned, applies, preferred, now); ok {
		return c, true
	}
	return p.Pick(candidates, applies, preferred, now)
}

// PickPinned spends each pinned account's reserve, as a pin runs accounts to their limits. If
// none can be scored, it takes the first pinned with room, or with nothing read of it.
func (p Policy) PickPinned(candidates []Candidate, pinned []string, applies func(key string) bool, preferred string, now time.Time) (Choice, bool) {
	named := spending(candidates, pinned)
	if c, ok := p.Pick(named, applies, preferred, now); ok {
		c.Pinned = true
		return c, true
	}
	for _, id := range pinned {
		i := slices.IndexFunc(named, func(c Candidate) bool { return c.ID == id })
		if i >= 0 && (len(named[i].Windows) == 0 || Available(named[i].Windows, 0, applies, now)) {
			return Choice{ID: id, Pinned: true}, true
		}
	}
	return Choice{}, false
}

func spending(candidates []Candidate, pinned []string) []Candidate {
	var named []Candidate
	for _, c := range candidates {
		if slices.Contains(pinned, c.ID) {
			c.Reserve = 0
			named = append(named, c)
		}
	}
	return named
}

func among(ratings []rating) []rating {
	under := func(r rating) bool { return r.pressure.Under }
	if !slices.ContainsFunc(ratings, under) {
		return ratings
	}
	if relieved := slices.DeleteFunc(slices.Clone(ratings), under); len(relieved) > 0 {
		return relieved
	}
	return ratings
}

func best(ratings []rating, preferred string) string {
	highest := slices.MaxFunc(ratings, byScore).score
	if i := slices.IndexFunc(ratings, func(r rating) bool { return r.id == preferred }); i >= 0 && !worthMoving(highest, ratings[i].score) {
		return preferred
	}
	var first *rating
	for i := range ratings {
		// The first of equals stays, which settles a full tie by order.
		if r := &ratings[i]; nearEnough(r.score, highest) && (first == nil || rank(*r, *first) < 0) {
			first = r
		}
	}
	return first.id
}

func passedOver(ratings []rating, regardless string) rating {
	pressed := slices.DeleteFunc(slices.Clone(ratings), func(r rating) bool { return !r.pressure.Under })
	if i := slices.IndexFunc(pressed, func(r rating) bool { return r.id == regardless }); i >= 0 {
		return pressed[i]
	}
	return slices.MaxFunc(pressed, byScore)
}

type rating struct {
	id            string
	score         float64
	untilTiebreak time.Duration
	// shortest is the use of the shortest window that applies.
	shortest float64
	pressure Pressure
}

func (p Policy) qualifying(ratings []rating, candidates []Candidate, applies func(string) bool, now time.Time) []rating {
	for _, c := range candidates {
		score, ok := p.Perishability(c.Windows, c.Reserve, now)
		if !ok || !Available(c.Windows, c.Reserve, applies, now) {
			continue
		}
		ratings = append(ratings, rating{
			id:            c.ID,
			score:         score,
			untilTiebreak: p.untilTiebreak(c.Windows, applies, now),
			shortest:      shortestUse(c.Windows, applies, now),
			pressure:      p.PressureOf(c, now),
		})
	}
	return ratings
}

func (p Policy) untilTiebreak(windows []quota.Window, applies func(string) bool, now time.Time) time.Duration {
	w, ok := find(windows, p.Tiebreak)
	if !ok || !applies(w.Key) || !w.ResetsAt.After(now) {
		return endless
	}
	return w.ResetsAt.Sub(now)
}

func shortestUse(windows []quota.Window, applies func(string) bool, now time.Time) float64 {
	var shortest *quota.Window
	for i := range windows {
		if w := &windows[i]; applies(w.Key) && (shortest == nil || quota.Compare(*w, *shortest) < 0) {
			shortest = w
		}
	}
	if shortest == nil || shortest.ResetBy(now) {
		return 0
	}
	return shortest.Utilization
}

func find(windows []quota.Window, key string) (quota.Window, bool) {
	i := slices.IndexFunc(windows, func(w quota.Window) bool { return w.Key == key })
	if i < 0 {
		return quota.Window{}, false
	}
	return windows[i], true
}

func byScore(a, b rating) int {
	return cmp.Compare(a.score, b.score)
}

func rank(a, b rating) int {
	return cmp.Or(
		cmp.Compare(a.untilTiebreak, b.untilTiebreak),
		compareScores(b.score, a.score),
		cmp.Compare(a.shortest, b.shortest),
	)
}

func compareScores(a, b float64) int {
	if math.Abs(a-b) <= Tolerance {
		return 0
	}
	return cmp.Compare(a, b)
}

// A score no higher never wins, however small the two are.
func worthMoving(score, preferred float64) bool {
	return score > preferred && score >= preferred*(1+hysteresis)-Tolerance
}

func nearEnough(score, highest float64) bool {
	return score >= highest*(1-band)-Tolerance
}
