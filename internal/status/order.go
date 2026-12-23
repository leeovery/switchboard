package status

import (
	"cmp"
	"iter"
	"math"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/score"
)

// The order the owner reads windows in, such as 7d, 5h, 7d_oi. Lists for
// agents, and what's recorded, keep quota's order instead.
func CompareWindows(p score.Policy) func(a, b string) int {
	return func(a, b string) int {
		sharedA, sharedB := p.IsShared(a), p.IsShared(b)
		switch {
		case sharedA != sharedB && sharedA:
			return -1
		case sharedA != sharedB:
			return 1
		case sharedA:
			return cmp.Or(cmp.Compare(shortness(a), shortness(b)), cmp.Compare(a, b))
		}
		return quota.CompareKeys(a, b)
	}
}

// A key whose length can't be read counts as shortest.
func shortness(key string) time.Duration {
	if length, ok := quota.Length(key); ok {
		return -length
	}
	return math.MaxInt64
}

func (m Moment) CompareWindows(a, b string) int {
	return CompareWindows(m.policy)(a, b)
}

// SharedWindows leaves out one that every account lacks.
func (m Moment) SharedWindows() []string {
	shared := slices.DeleteFunc(slices.Clone(m.policy.Shared), m.lackedByAll)
	return slices.SortedFunc(slices.Values(shared), m.CompareWindows)
}

func (m Moment) lackedByAll(key string) bool {
	return lackedByEvery(func(yield func([]string) bool) {
		for _, a := range m.Accounts {
			if !yield(a.lacks) {
				return
			}
		}
	}, key)
}

// False if there are no accounts, as any to come may have it.
func lackedByEvery(lacks iter.Seq[[]string], key string) bool {
	some := false
	for l := range lacks {
		if !slices.Contains(l, key) {
			return false
		}
		some = true
	}
	return some
}

// Listed gives a shared window before it's read, so rows hold still. A model's
// own shows only once some account has used it, or is held in it.
func (m Moment) Listed() []string {
	return m.listed(WindowNow.shows)
}

// One a limit names shows even at 0%, after a reset. A limit naming no window
// holds them all alike, so shows none.
func (w WindowNow) shows() bool {
	// Capped implies used, and is here to say so.
	return w.used() || w.HeldAsOwn || w.Capped
}

// Reported is every window Listed may give, so a layout can hold still as their
// use comes and goes.
func (m Moment) Reported() []string {
	return m.listed(func(WindowNow) bool { return true })
}

func (m Moment) listed(models func(WindowNow) bool) []string {
	keys := m.SharedWindows()
	for _, a := range m.Accounts {
		for _, w := range a.Windows {
			if !w.Shared && models(w) {
				keys = append(keys, w.Key)
			}
		}
	}
	return slices.Compact(slices.SortedFunc(slices.Values(keys), m.CompareWindows))
}
