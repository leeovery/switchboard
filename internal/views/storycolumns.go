package views

import (
	"math"
	"slices"
	"sort"
	"time"

	"github.com/leeovery/switchboard/internal/prose"
)

const foldColumns = 5

const leastStretch = 3

// Times every half hour, or hour past hourlyPast, none within the clearances of a fold, an end,
// another time or the width's end.
const (
	hourlyPast = 4 * time.Hour
	foldClear  = 20 * time.Minute
	startClear = 8 * time.Minute
	endClear   = 10 * time.Minute
	timesApart = 8
	rightClear = 10
)

// StoryColumns shares a story's minutes evenly over the width, less foldColumns a fold, never
// rounded and never more than a column a minute. Where folds would take over half the width, the
// oldest are merged.
type StoryColumns struct {
	// A column is the mean over its minutes, a minute cut by an edge shared by overlap. A fold's
	// columns have none, and the last column includes the newest minute.
	Rates     []float64
	Folds     []int
	Moves     []StoryMove
	Stretches []StoryStretch
	Axis      []AxisLabel
	scale     storyScale
}

type StoryMove struct {
	SessionMove
	Column int
}

type StoryStretch struct {
	Account     string
	First, Last int
}

type AxisLabel struct {
	Column int
	Text   string
	End    bool
}

// Its cost is in columns and stretches, never requests, so a page lays it afresh every frame.
func (s Story) Columns(width int) StoryColumns {
	if s.Start.IsZero() {
		return StoryColumns{}
	}
	sc, ok := s.scaled(width)
	if !ok {
		return StoryColumns{}
	}
	c := StoryColumns{Rates: sc.rates(s.Sent), scale: sc}
	newest := len(c.Rates) - 1
	for j := range sc.folds {
		c.Folds = append(c.Folds, sc.foldFirst(j))
	}
	for _, m := range s.Moves {
		if !sc.hides(m.At) {
			c.Moves = append(c.Moves, StoryMove{SessionMove: m, Column: sc.opening(m.At)})
		}
	}
	c.Stretches = s.stretched(sc, newest)
	c.Axis = s.axis(sc, width, newest)
	return c
}

// A time a fold hides falls in the column of the last minute before it.
func (c StoryColumns) At(t time.Time) int {
	if len(c.Rates) == 0 {
		return 0
	}
	return c.scale.at(t)
}

func (c StoryColumns) Folded(column int) bool {
	return slices.ContainsFunc(c.Folds, func(first int) bool { return column >= first && column < first+foldColumns })
}

type storyScale struct {
	start  time.Time
	folds  []Fold
	folded []int
	before []int
	total  int
	edges  []float64
}

func (s Story) scaled(width int) (storyScale, bool) {
	sc := storyScale{start: s.Start.Truncate(time.Minute), folds: mergedFolds(s.Folds, width)}
	for _, f := range sc.folds {
		n := sc.minute(f.To) - sc.minute(f.From) - 1
		sc.folded, sc.total = append(sc.folded, n), sc.total-n
	}
	sc.total += sc.minute(s.End)
	base := width - foldColumns*len(sc.folds)
	perColumn := columnSpanOf(sc.total, base)
	last := min(perColumn.column(sc.total), base-1)
	if last < len(sc.folds) {
		return storyScale{}, false
	}
	sc.edges = make([]float64, last+2)
	for b := range last + 1 {
		sc.edges[b] = perColumn.start(b)
	}
	sc.edges[last+1] = float64(sc.total + 1)
	// A fold comes before the column its come-back minute falls in, but after
	// the fold before it and with a column left for each after it, so every
	// stretch of minutes between folds keeps a column of its own.
	prev := 0
	for j, f := range sc.folds {
		back := sc.unfolded(f.To)
		b := min(max(perColumn.column(back), prev+1), last-(len(sc.folds)-1-j))
		sc.edges[b], sc.before, prev = float64(back), append(sc.before, b), b
	}
	return sc, true
}

type columnSpan struct {
	minutes, columns int
}

func columnSpanOf(total, base int) columnSpan {
	if total <= base || base < 1 {
		return columnSpan{minutes: 1, columns: 1}
	}
	return columnSpan{minutes: total, columns: base}
}

// In whole numbers, so a minute on a column's edge never lands in the column before, which would
// stand for no minutes.
func (s columnSpan) column(m int) int {
	return m * s.columns / s.minutes
}

func (s columnSpan) start(b int) float64 {
	return float64(b*s.minutes) / float64(s.columns)
}

func mergedFolds(folds []Fold, width int) []Fold {
	most := max(width/(2*foldColumns), 1)
	if len(folds) <= most {
		return folds
	}
	cut := len(folds) - most
	return slices.Concat([]Fold{{From: folds[0].From, To: folds[cut].To}}, folds[cut+1:])
}

func (sc storyScale) minute(t time.Time) int {
	return int(t.Truncate(time.Minute).Sub(sc.start) / time.Minute)
}

func (sc storyScale) unfolded(t time.Time) int {
	gone := 0
	for j, f := range sc.folds {
		if t.Before(f.To) {
			if t.After(f.From) {
				t = f.From
			}
			break
		}
		gone += sc.folded[j]
	}
	return sc.minute(t) - gone
}

func (sc storyScale) hides(t time.Time) bool {
	_, hidden := sc.hiding(t)
	return hidden
}

func (sc storyScale) base(u int) int {
	n := len(sc.edges) - 1
	return min(sort.Search(n, func(b int) bool { return sc.edges[b+1] > float64(u) }), n-1)
}

func (sc storyScale) drawn(b int) int {
	folds := 0
	for _, before := range sc.before {
		if before <= b {
			folds++
		}
	}
	return b + foldColumns*folds
}

func (sc storyScale) foldFirst(j int) int {
	return sc.before[j] + foldColumns*j
}

func (sc storyScale) at(t time.Time) int {
	return sc.drawn(sc.base(sc.unfolded(t)))
}

func (sc storyScale) opening(t time.Time) int {
	for j, f := range sc.folds {
		if t.Equal(f.To) {
			return sc.foldFirst(j) + foldColumns - 1
		}
	}
	return sc.at(t)
}

func (sc storyScale) rates(sent SentTimes) []float64 {
	n := len(sc.edges) - 1
	rates := make([]float64, sc.drawn(n-1)+1)
	for b := range n {
		lo, hi := sc.edges[b], sc.edges[b+1]
		rates[sc.drawn(b)] = sc.sentOver(sent, lo, hi) / (hi - lo)
	}
	return rates
}

func (sc storyScale) sentOver(sent SentTimes, lo, hi float64) float64 {
	first, last := int(lo), int(math.Ceil(hi))-1
	if first == last {
		return float64(sc.sentIn(sent, first, first+1)) * (hi - lo)
	}
	return float64(sc.sentIn(sent, first, first+1))*(float64(first+1)-lo) + float64(sc.sentIn(sent, first+1, last)) +
		float64(sc.sentIn(sent, last, last+1))*(hi-float64(last))
}

func (sc storyScale) sentIn(sent SentTimes, u, v int) int {
	if v <= u {
		return 0
	}
	from, to := sc.startOf(u), sc.startOf(v)
	n := sent.before(to) - sent.before(from)
	for _, f := range sc.folds {
		if f.To.After(from) && f.From.Before(to) {
			n -= max(0, min(sent.before(to), sent.before(f.To))-max(sent.before(from), sent.before(f.From.Add(1))))
		}
	}
	return n
}

func (sc storyScale) startOf(u int) time.Time {
	gone := 0
	for j, f := range sc.folds {
		if u <= sc.minute(f.From)-gone {
			break
		}
		gone += sc.folded[j]
	}
	return sc.start.Add(time.Duration(u+gone) * time.Minute)
}

func (s Story) stretched(sc storyScale, newest int) []StoryStretch {
	shown := slices.DeleteFunc(slices.Clone(s.Stretches), func(st Stretch) bool { return sc.hides(st.From) })
	var drawn []StoryStretch
	for i, st := range shown {
		first, last := sc.opening(st.From), newest
		if j := slices.IndexFunc(sc.folds, func(f Fold) bool { return !f.From.Before(st.From) }); j >= 0 {
			last = sc.foldFirst(j)
		}
		if i+1 < len(shown) {
			last = min(last, sc.opening(shown[i+1].From)-1)
		}
		if last-first+1 >= leastStretch {
			drawn = append(drawn, StoryStretch{Account: st.Account, First: first, Last: last})
		}
	}
	return drawn
}

type axisLabels []AxisLabel

func (a *axisLabels) place(l AxisLabel, width int) bool {
	end := l.Column + len(l.Text)
	if l.Column < 0 || end > width {
		return false
	}
	for _, p := range *a {
		if l.Column <= p.Column+len(p.Text) && p.Column <= end {
			return false
		}
	}
	*a = append(*a, l)
	return true
}

func (s Story) axis(sc storyScale, width, newest int) []AxisLabel {
	var a axisLabels
	start := AxisLabel{Text: prose.TimeOfDay(s.End, s.Start)}
	a.place(start, width)
	end := AxisLabel{Text: "now", End: true}
	if s.Ended {
		end.Text = "ended"
	}
	end.Column = width - len(end.Text)
	if newest < width-1 {
		end.Column = min(max(newest+1, len(start.Text)+1), end.Column)
	}
	a.place(end, width)
	for j, f := range sc.folds {
		a.place(AxisLabel{Column: sc.foldFirst(j), Text: prose.Hours(f.To.Sub(f.From))}, width)
		a.place(AxisLabel{Column: sc.foldFirst(j) + foldColumns, Text: prose.TimeOfDay(s.End, f.To)}, width)
	}
	s.times(sc, width, &a)
	slices.SortFunc(a, func(x, y AxisLabel) int { return x.Column - y.Column })
	return a
}

func (s Story) times(sc storyScale, width int, a *axisLabels) {
	step := 30 * time.Minute
	if time.Duration(sc.total)*time.Minute > hourlyPast {
		step = time.Hour
	}
	end := s.End.Truncate(time.Minute)
	from := s.Start.In(s.End.Location())
	t := time.Date(from.Year(), from.Month(), from.Day(), from.Hour(), 0, 0, 0, from.Location())
	prev := -timesApart
	for ; !t.After(end); t = t.Add(step) {
		if f, ok := sc.hiding(t); ok {
			t = t.Add(f.To.Sub(t).Truncate(step))
			continue
		}
		column := sc.at(t)
		if t.Sub(sc.start) < startClear || end.Sub(t) < endClear || sc.nearFold(t) || column-prev < timesApart || column > width-rightClear {
			continue
		}
		if a.place(AxisLabel{Column: column, Text: prose.TimeOfDay(s.End, t)}, width) {
			prev = column
		}
	}
}

func (sc storyScale) hiding(t time.Time) (Fold, bool) {
	i := slices.IndexFunc(sc.folds, func(f Fold) bool { return t.After(f.From) && t.Before(f.To) })
	if i < 0 {
		return Fold{}, false
	}
	return sc.folds[i], true
}

func (sc storyScale) nearFold(t time.Time) bool {
	return slices.ContainsFunc(sc.folds, func(f Fold) bool {
		return t.Sub(f.From).Abs() < foldClear || t.Sub(f.To).Abs() < foldClear
	})
}
