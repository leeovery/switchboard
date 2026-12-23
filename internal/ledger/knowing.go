package ledger

import (
	"maps"
	"slices"
	"strings"
)

// A remade day loses nothing held knew. Lines are never taken away while the day is kept, so fewer
// now means some were lost, and readings may have been pruned: each figure is the higher of the
// two, and lists are joined. If lines were lost and as many filed since, the counts fall short, as
// which were lost can't be told.
func (s Summary) knowing(held Summary) Summary {
	s.Accounts = knowingAll(s.Accounts, held.Accounts, func(a AccountDay) string { return a.Account }, AccountDay.knowing, strings.Compare)
	s.Lines = max(s.Lines, held.Lines, s.linesCounted())
	return s
}

// lines counts the day's files' lines, unread ones too. held is nil if there's none.
func (s Summary) made(lines int, held *Summary) Summary {
	s.Lines = lines
	if held != nil {
		return s.knowing(*held)
	}
	return s
}

// One pool's lines may be lost and another's filed since, so the whole is raised to its pools' sum.
// A day of no work keeps the pool held named, even none.
func (a AccountDay) knowing(held AccountDay) AccountDay {
	a = a.pooled(knowingAll(a.poolDays(), held.poolDays(), PoolDay.key, PoolDay.knowing, strings.Compare))
	a.Work = a.Work.knowing(held.Work)
	if len(a.Pools) > 1 {
		a.Work = a.Work.knowing(wholeOf(a.Pools))
	}
	if a.Idle() {
		a.Pool = held.IdlePool()
	}
	a.Highest, a.Rise = higher(a.Highest, held.Highest), higher(a.Rise, held.Rise)
	a.Limits = limitsKnowing(a.Limits, held.Limits)
	a.Resets = resetsKnowing(a.Resets, held.Resets)
	a.MinutesAtCap, a.MinutesAtLimit = more(a.MinutesAtCap, held.MinutesAtCap), more(a.MinutesAtLimit, held.MinutesAtLimit)
	a.ReadBefore = together(a.ReadBefore, held.ReadBefore)
	return a
}

// Moves are left out: they count sessions, and one can move in two pools, so only the account's
// whole has each once.
func wholeOf(pools []PoolDay) Work {
	works := make([]Work, len(pools))
	for i, p := range pools {
		works[i] = p.Work
	}
	whole := mergedWorks(works)
	whole.MovedOn, whole.MovedOff = 0, 0
	return whole
}

func (p PoolDay) knowing(held PoolDay) PoolDay {
	p.Work = p.Work.knowing(held.Work)
	return p
}

func (w Work) knowing(held Work) Work {
	w.SessionIDs = named(w.SessionIDs, held.SessionIDs, held.Sessions)
	w.Sessions = max(w.Sessions, held.Sessions, len(w.SessionIDs))
	w.MovedOn, w.MovedOff = max(w.MovedOn, held.MovedOn), max(w.MovedOff, held.MovedOff)
	w.Models = knowingAll(w.Models, held.Models, ModelDay.key, ModelDay.knowing, byModel)
	return w
}

// nil if held never named its sessions and fewer ids are known than it counted: which are missing
// is unknown.
func named(ids, held []string, counted int) []string {
	ids = together(ids, held)
	if held == nil && len(ids) < counted {
		return nil
	}
	return ids
}

// nil only if both are.
func together(ids, held []string) []string {
	if ids == nil && held == nil {
		return nil
	}
	all := append(append(make([]string, 0, len(ids)+len(held)), ids...), held...)
	slices.Sort(all)
	return slices.Compact(all)
}

// nil only if both are.
func higher(uses, held map[string]float64) map[string]float64 {
	if uses == nil && held == nil {
		return nil
	}
	all := maps.Clone(uses)
	if all == nil {
		all = make(map[string]float64, len(held))
	}
	for key, u := range held {
		if have, ok := all[key]; !ok || u > have {
			all[key] = u
		}
	}
	return all
}

// It may append to limits.
func limitsKnowing(limits, held []Limit) []Limit {
	for _, l := range held {
		if !slices.ContainsFunc(limits, l.same) {
			limits = append(limits, l)
		}
	}
	slices.SortStableFunc(limits, func(x, y Limit) int { return x.At.Compare(y.At) })
	return limits
}

// nil only if both are.
func resetsKnowing(resets, held []Reset) []Reset {
	if resets == nil && held == nil {
		return nil
	}
	resets = append([]Reset{}, resets...)
	for _, h := range held {
		if i := slices.IndexFunc(resets, h.same); i >= 0 {
			resets[i] = resets[i].knowing(h)
		} else {
			resets = append(resets, h)
		}
	}
	slices.SortFunc(resets, byWhen)
	return resets
}

func (r Reset) knowing(held Reset) Reset {
	switch {
	case held.Before > r.Before:
		return held
	case held.Before == r.Before:
		r.Reserve = higherReserve(r.Reserve, held.Reserve)
	}
	return r
}

// nil, unknown, only if both are.
func more(n, held *int) *int {
	if n == nil || held != nil && *held > *n {
		return held
	}
	return n
}

func (m ModelDay) knowing(held ModelDay) ModelDay {
	m.Unsent, m.Checks, m.Counts = max(m.Unsent, held.Unsent), max(m.Checks, held.Checks), max(m.Counts, held.Counts)
	m.SessionIDs = named(m.SessionIDs, held.SessionIDs, held.Sessions)
	m.Sessions = max(m.Sessions, held.Sessions, len(m.SessionIDs))
	whole, askers := m.use(), usesOf(m.Askers)
	askers.atLeast(usesOf(held.Askers))
	whole.atLeast(held.use())
	// One asker's lines may be lost and another's filed since.
	whole.atLeast(askers.whole())
	m.Hours = hoursKnowing(m, held, whole.upstream)
	m.Upstream, m.NoUsage, m.Usage, m.Askers = whole.upstream, whole.noUsage, whole.usage.json(), askers.days()
	return m
}

// Hours are taken whole from the day with more upstream, never the higher of each hour: they must
// sum to Upstream. If its askers came to more than either day had, whose hours those are is unknown.
func hoursKnowing(m, held ModelDay, upstream int) *[24]int {
	switch {
	case upstream == m.Upstream && m.Hours != nil:
		return m.Hours
	case upstream == held.Upstream:
		return held.Hours
	}
	return nil
}

func (m ModelDay) key() modelKey {
	return modelKey{model: m.Model, geo: m.InferenceGeo}
}

func (l Limit) same(other Limit) bool {
	return l.Window == other.Window && l.At.Equal(other.At) && l.ResetsAt.Equal(other.ResetsAt)
}

func (r Reset) same(other Reset) bool {
	return r.Window == other.Window && r.At.Equal(other.At)
}

func knowingAll[D any, K comparable](days, held []D, key func(D) K, knowing func(day, held D) D, compare func(a, b K) int) []D {
	byKey := make(map[K]D, len(days)+len(held))
	for _, d := range days {
		byKey[key(d)] = d
	}
	for _, h := range held {
		if d, ok := byKey[key(h)]; ok {
			byKey[key(h)] = knowing(d, h)
		} else {
			byKey[key(h)] = h
		}
	}
	all := make([]D, 0, len(byKey))
	for _, k := range slices.SortedFunc(maps.Keys(byKey), compare) {
		all = append(all, byKey[k])
	}
	return all
}

// What comes to nothing is left out.
func (c counts) less(others []counts) counts {
	rest := make(counts)
	for name, v := range c {
		switch v := v.(type) {
		case int64:
			for _, o := range others {
				n, _ := o[name].(int64)
				v -= n
			}
			if v != 0 {
				rest[name] = v
			}
		case counts:
			within := make([]counts, len(others))
			for i, o := range others {
				within[i], _ = o[name].(counts)
			}
			if v = v.less(within); len(v) > 0 {
				rest[name] = v
			}
		}
	}
	return rest
}

func (c counts) atLeast(other counts) {
	for name, v := range other {
		switch v := v.(type) {
		case int64:
			if n, ok := c[name].(int64); !ok || v > n {
				c[name] = v
			}
		case counts:
			c.within(name).atLeast(v)
		}
	}
}
