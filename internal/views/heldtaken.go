package views

import (
	"maps"
	"slices"
)

// stacked holds what's been taken in layers that never change, so copies share
// them. A layer half the size of the one under it is merged into it, which
// keeps both the copying and the number of layers small.
type stacked[T any] struct {
	top   T
	size  int
	under *stacked[T]
}

func (s *stacked[T]) with(more T, size int, merge func(under, over T) T) *stacked[T] {
	if size == 0 {
		return s
	}
	top := &stacked[T]{top: more, size: size, under: s}
	for top.under != nil && 2*top.size >= top.under.size {
		u := top.under
		top = &stacked[T]{top: merge(u.top, top.top), size: u.size + top.size, under: u.under}
	}
	return top
}

type answersHeld struct {
	layers *stacked[answerLayer]
}

type answerLayer struct {
	answers []answered
	keys    map[turnKey]int
}

func heldOf(answers []answered) answersHeld {
	return answersHeld{}.with(answers)
}

func (h answersHeld) with(added []answered) answersHeld {
	keys := make(map[turnKey]int, len(added))
	for i := range added {
		keys[added[i].key()]++
	}
	return answersHeld{h.layers.with(answerLayer{answers: added, keys: keys}, len(added), mergedLayers)}
}

func mergedLayers(under, over answerLayer) answerLayer {
	keys := maps.Clone(under.keys)
	for k, n := range over.keys {
		keys[k] += n
	}
	return answerLayer{answers: slices.Concat(under.answers, over.answers), keys: keys}
}

func (h answersHeld) all() []answered {
	var layers [][]answered
	for s := h.layers; s != nil; s = s.under {
		layers = append(layers, s.top.answers)
	}
	slices.Reverse(layers)
	return slices.Concat(layers...)
}

func (h answersHeld) count(k turnKey) int {
	n := 0
	for s := h.layers; s != nil; s = s.under {
		n += s.top.keys[k]
	}
	return n
}

// given are the answers h lacks. One read and ended before sealedTo is in the
// points: a whole read counts those, to be checked against how many were let
// go, and a gain passes them over, as a line is filed as its request ends. One
// read before it but ended after would change what's sealed, so it can't be
// placed.
func (h answersHeld) given(given []answered, sealedTo instant, whole bool) ([]answered, int, bool) {
	var added []answered
	sealed := 0
	unheld := h.unheld(given)
	for i := range unheld {
		a := &unheld[i]
		switch both, either := a.sealedBy(sealedTo); {
		case both && whole:
			sealed++
		case both:
		case either:
			return nil, 0, false
		default:
			added = append(added, *a)
		}
	}
	return added, sealed, true
}

// The result is given itself, shared, if nothing is passed over.
func (h answersHeld) unheld(given []answered) []answered {
	read := countedOnceOf(len(given))
	var unheld []answered
	copied := false
	for i := range given {
		a := &given[i]
		k := a.key()
		again := read.again(k, h.count(k))
		switch {
		case again && !copied:
			unheld, copied = slices.Clone(given[:i]), true
		case !again && copied:
			unheld = append(unheld, *a)
		}
	}
	if !copied {
		return given
	}
	return unheld
}
