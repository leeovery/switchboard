// Package flex lays parts out along a row's cells or down a column's rows, so no
// view works out widths and heights for itself.
package flex

import (
	"math"
	"slices"
)

// Narrows and Leaves count in one sequence of turns, the lowest taken first. A
// number under 0 counts as 0.
type Part struct {
	Least   int  // the fewest it's still readable at
	Natural int  // what it takes whole, held within Least and Most
	Most    int  // no less than Least; 0 for none
	Grows   bool // never where it narrows in a turn
	Narrows int  // the turn; 0 narrows freely, before any turn
	Leaves  int  // the turn it gives way in; 0 never
	Kept    int  // what it keeps where it gives way, no more than Least
	Gap     int  // the cells or rows before it, if it isn't the first shown
	Odd     bool // whether it takes the odd cell where it shares evenly with others
}

// A part Left keeping nothing has no cells and no gap. Any other keeps its gap
// even at no cells, so give a part that grows a Least of 1 to hide that.
type Span struct {
	At, Size int
	Left     bool
}

// Lay takes the turns only while the parts pass room: a turn's narrowing parts
// give cells, the last first, then its leaving parts go together. The free parts
// stand at Least meanwhile, then take what's spare: up to Natural in order, then
// evenly among those that grow with a Most, then those without. It reports false
// where they don't fit even so.
func Lay(room int, parts ...Part) ([]Span, bool) {
	l := newLaying(parts)
	for _, turn := range l.turns() {
		lacking := l.taken() - room
		if lacking <= 0 {
			break
		}
		l.narrow(turn, lacking)
		if l.taken() > room {
			l.leave(turn)
		}
	}
	spare := room - l.taken()
	if spare < 0 {
		return l.spans(), false
	}
	spare = l.raise(spare)
	spare = l.share(spare, l.sharing(Part.growsToMost))
	l.share(spare, l.sharing(Part.growsOn))
	return l.spans(), true
}

func (p Part) held() Part {
	p.Least, p.Most, p.Narrows, p.Gap = max(p.Least, 0), max(p.Most, 0), max(p.Narrows, 0), max(p.Gap, 0)
	if p.Most > 0 {
		p.Most = max(p.Most, p.Least)
		p.Natural = min(p.Natural, p.Most)
	}
	p.Natural = max(p.Natural, p.Least)
	p.Kept = min(max(p.Kept, 0), p.Least)
	return p
}

func (p Part) Decided(span Span) (Part, bool) {
	switch {
	case span.Left && span.Size == 0:
		return p, false
	case span.Left:
		p = Part{Least: span.Size, Natural: span.Size, Gap: p.Gap}
	}
	p.Leaves, p.Narrows = 0, 0
	return p, true
}

func (p Part) growsToMost() bool {
	return p.Grows && p.Most > 0
}

func (p Part) growsOn() bool {
	return p.Grows && p.Most == 0
}

type laying struct {
	parts []Part
	sizes []int
	left  []bool
}

func newLaying(parts []Part) *laying {
	l := &laying{parts: make([]Part, len(parts)), sizes: make([]int, len(parts)), left: make([]bool, len(parts))}
	for i, p := range parts {
		p = p.held()
		l.parts[i], l.sizes[i] = p, p.Natural
		if p.Narrows == 0 {
			l.sizes[i] = p.Least
		}
	}
	return l
}

func (l *laying) turns() []int {
	var turns []int
	for _, p := range l.parts {
		for _, turn := range [...]int{p.Narrows, p.Leaves} {
			if turn > 0 {
				turns = append(turns, turn)
			}
		}
	}
	slices.Sort(turns)
	return slices.Compact(turns)
}

func (l *laying) narrow(turn, lacking int) {
	for i, p := range slices.Backward(l.parts) {
		if p.Narrows == turn && !l.left[i] {
			by := min(l.sizes[i]-p.Least, lacking)
			l.sizes[i] -= by
			lacking -= by
		}
	}
}

func (l *laying) leave(turn int) {
	for i, p := range l.parts {
		if p.Leaves == turn {
			l.sizes[i], l.left[i] = p.Kept, true
		}
	}
}

func (l *laying) free(i int) bool {
	return l.parts[i].Narrows == 0 && !l.left[i]
}

func (l *laying) raise(spare int) int {
	for i, p := range l.parts {
		if l.free(i) {
			by := min(p.Natural-l.sizes[i], spare)
			l.sizes[i] += by
			spare -= by
		}
	}
	return spare
}

func (l *laying) sharing(such func(Part) bool) []int {
	var odd, rest []int
	for i, p := range l.parts {
		switch {
		case !l.free(i) || !such(p):
		case p.Odd:
			odd = append(odd, i)
		default:
			rest = append(rest, i)
		}
	}
	return append(odd, rest...)
}

func (l *laying) share(spare int, among []int) int {
	for spare > 0 {
		among = slices.DeleteFunc(among, func(i int) bool { return l.headroom(i) == 0 })
		if len(among) == 0 {
			break
		}
		each := max(spare/len(among), 1)
		for _, i := range among {
			by := min(each, l.headroom(i), spare)
			l.sizes[i] += by
			spare -= by
		}
	}
	return spare
}

func (l *laying) headroom(i int) int {
	if l.parts[i].Most == 0 {
		return math.MaxInt
	}
	return l.parts[i].Most - l.sizes[i]
}

func (l *laying) shown(i int) bool {
	return !l.left[i] || l.sizes[i] > 0
}

func (l *laying) spans() []Span {
	spans := make([]Span, len(l.parts))
	at, first := 0, true
	for i, p := range l.parts {
		if l.shown(i) {
			if !first {
				at += p.Gap
			}
			first = false
		}
		spans[i] = Span{At: at, Size: l.sizes[i], Left: l.left[i]}
		at += l.sizes[i]
	}
	return spans
}

func (l *laying) taken() int {
	spans := l.spans()
	if len(spans) == 0 {
		return 0
	}
	last := spans[len(spans)-1]
	return last.At + last.Size
}
