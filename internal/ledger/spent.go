package ledger

import (
	"cmp"
	"slices"
	"strings"
)

// Requests' spend summed by model and geo, as counts, so it's priced only when shown. It must price
// to exactly what its requests would one by one. A copy is its own: adding to one never changes the
// other.
type Spent struct {
	// Sorted by model, then geo. The slice may be shared with copies, so never write into it.
	groups []spentGroup
}

type spentGroup struct {
	model, geo        string
	billed            bill
	costly, unmetered bool
}

// A quota check still counts as a request, but its usage isn't priced.
func spentOf(model, geo string, s Spend) spentGroup {
	s = s.worthy()
	return spentGroup{model: model, geo: geo, billed: s.all, costly: s.costly, unmetered: s.unmetered}
}

func (sp *Spent) Add(model, geo string, s Spend) {
	sp.with(spentOf(model, geo, s))
}

// For what a move cost, as CacheWriteSpend prices it.
func (sp *Spent) AddCacheWrites(model, geo string, s Spend) {
	sp.with(spentGroup{model: model, geo: geo, billed: s.cacheWrites(), unmetered: s.unmetered})
}

// groups is copied, as a copy of sp may share it.
func (sp *Spent) with(g spentGroup) {
	i, found := slices.BinarySearchFunc(sp.groups, g, compareGroups)
	var groups []spentGroup
	if found {
		groups = slices.Clone(sp.groups)
	} else {
		groups = slices.Insert(slices.Clip(sp.groups), i, spentGroup{model: g.model, geo: g.geo})
	}
	groups[i] = groups[i].and(g)
	sp.groups = groups
}

func (g spentGroup) and(o spentGroup) spentGroup {
	for c, n := range o.billed.charged {
		g.billed.charged[c] += n
	}
	g.billed.unpriced = withPaths(g.billed.unpriced, o.billed.unpriced)
	g.costly, g.unmetered = g.costly || o.costly, g.unmetered || o.unmetered
	return g
}

func compareGroups(a, b spentGroup) int {
	return cmp.Or(strings.Compare(a.model, b.model), strings.Compare(a.geo, b.geo))
}

// paths is sorted, each once, and never changed in place, as copies share it.
func withPaths(paths, more []string) []string {
	if !slices.ContainsFunc(more, func(path string) bool { _, found := slices.BinarySearch(paths, path); return !found }) {
		return paths
	}
	all := slices.Concat(paths, more)
	slices.Sort(all)
	return slices.Compact(all)
}

// false if the table priced none of them. Summing counts before pricing gives exactly the sum of
// each priced alone, overflow included.
func (t Table) SummedSpent(sp Spent, date string) (Worth, bool) {
	var sum Worth
	priced := false
	for _, g := range sp.groups {
		w, ok := t.summedOf(g, date)
		sum, priced = sum.and(priced, w, ok)
	}
	return sum, priced
}

func (t Table) summedOf(g spentGroup, date string) (Worth, bool) {
	w, _, ok := t.summable(g.model, g.geo, g.billed, g.costly, g.unmetered, date)
	return w, ok
}
