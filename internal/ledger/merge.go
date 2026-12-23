package ledger

import (
	"cmp"
	"encoding/json"
	"maps"
	"slices"
	"strings"
)

// A field a later version added isn't kept.
func mergedWritten(a, b json.RawMessage) (json.RawMessage, error) {
	var dayA, dayB AccountDay
	if err := json.Unmarshal(a, &dayA); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &dayB); err != nil {
		return nil, err
	}
	return json.Marshal(mergedDays(dayA, dayB))
}

// Two ids of one account become one, a's. A figure only one day read is that day's.
func mergedDays(a, b AccountDay) AccountDay {
	return AccountDay{
		Account:        a.Account,
		Pool:           cmp.Or(a.IdlePool(), b.IdlePool()),
		Work:           mergedWork(a.Work, b.Work),
		Highest:        mergedMaps(a.Highest, b.Highest, func(x, y float64) float64 { return max(x, y) }),
		Rise:           mergedMaps(a.Rise, b.Rise, func(x, y float64) float64 { return x + y }),
		Resets:         resetsKnowing(a.Resets, b.Resets),
		Limits:         limitsKnowing(slices.Clone(a.Limits), b.Limits),
		MinutesAtCap:   summedMinutes(a.MinutesAtCap, b.MinutesAtCap),
		MinutesAtLimit: summedMinutes(a.MinutesAtLimit, b.MinutesAtLimit),
		ReadBefore:     unionOf(a.ReadBefore, b.ReadBefore),
	}.pooled(mergedBy(slices.Concat(a.poolDays(), b.poolDays()), PoolDay.key, mergedPool, strings.Compare))
}

func mergedWork(a, b Work) Work {
	sessions, ids := mergedSessions(a.Sessions, a.SessionIDs, b.Sessions, b.SessionIDs)
	return Work{Models: mergedModels(a.Models, b.Models), Sessions: sessions, SessionIDs: ids, MovedOn: a.MovedOn + b.MovedOn,
		MovedOff: a.MovedOff + b.MovedOff}
}

func mergedPool(a, b PoolDay) PoolDay {
	a.Work = mergedWork(a.Work, b.Work)
	return a
}

// The hours are unknown, nil, if either day never counted them.
func mergedModels(a, b []ModelDay) []ModelDay {
	return mergedBy(slices.Concat(a, b), ModelDay.key, mergedModel, byModel)
}

func mergedBy[D any, K comparable](days []D, key func(D) K, merge func(a, b D) D, compare func(a, b K) int) []D {
	merged := make(map[K]D, len(days))
	for _, d := range days {
		if held, ok := merged[key(d)]; ok {
			d = merge(held, d)
		}
		merged[key(d)] = d
	}
	var all []D
	for _, k := range slices.SortedFunc(maps.Keys(merged), compare) {
		all = append(all, merged[k])
	}
	return all
}

func mergedModel(a, b ModelDay) ModelDay {
	m := a
	m.Upstream, m.NoUsage, m.Unsent = a.Upstream+b.Upstream, a.NoUsage+b.NoUsage, a.Unsent+b.Unsent
	m.Checks, m.Counts = a.Checks+b.Checks, a.Counts+b.Counts
	m.Hours = nil
	if a.Hours != nil && b.Hours != nil {
		var hours [24]int
		for i := range hours {
			hours[i] = a.Hours[i] + b.Hours[i]
		}
		m.Hours = &hours
	}
	m.Sessions, m.SessionIDs = mergedSessions(a.Sessions, a.SessionIDs, b.Sessions, b.SessionIDs)
	usage := make(counts)
	usage.add(a.Usage)
	usage.add(b.Usage)
	m.Usage = nil
	if len(usage) > 0 {
		m.Usage, _ = json.Marshal(usage)
	}
	return m
}

func mergedSessions(countA int, idsA []string, countB int, idsB []string) (int, []string) {
	if idsA == nil || idsB == nil {
		return countA + countB, nil
	}
	named := make(sessions)
	for _, id := range slices.Concat(idsA, idsB) {
		named.add(id)
	}
	ids := named.ids()
	return len(ids) + unnamed(countA, idsA) + unnamed(countB, idsB), ids
}

func mergedMaps(a, b map[string]float64, merge func(x, y float64) float64) map[string]float64 {
	if a == nil && b == nil {
		return nil
	}
	merged := maps.Clone(a)
	if merged == nil {
		merged = make(map[string]float64, len(b))
	}
	for key, v := range b {
		if held, ok := merged[key]; ok {
			v = merge(held, v)
		}
		merged[key] = v
	}
	return merged
}

func summedMinutes(a, b *int) *int {
	if a == nil || b == nil {
		return cmp.Or(a, b)
	}
	sum := *a + *b
	return &sum
}

func unionOf(a, b []string) []string {
	both := slices.Concat(a, b)
	slices.Sort(both)
	return slices.Compact(both)
}
