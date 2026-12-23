package views

import (
	"maps"
	"slices"

	"github.com/leeovery/switchboard/internal/status"
)

// What changes it returns afresh, so a copy never sees it change.
type Patched struct {
	lines map[string]PatchedLine
}

// Jacks count down the line from 0, and one past its rows grows it. A stub may
// come later than its session left, as the request stream can tell of a move
// before the router counts it, so Left remembers the jacks.
type PatchedLine struct {
	Calls []Plugged
	Stubs []int
	Left  []Plugged
}

type Plugged struct {
	Session string
	Jack    int
}

func (p Patched) Line(account string) PatchedLine {
	l := p.lines[account]
	return PatchedLine{Calls: slices.Clone(l.Calls), Stubs: slices.Clone(l.Stubs), Left: slices.Clone(l.Left)}
}

func StubsOf(m status.Moment) map[string]int {
	stubs := make(map[string]int)
	for _, a := range m.Accounts {
		if a.LimitMoved > 0 {
			stubs[a.ID] = a.LimitMoved
		}
	}
	return stubs
}

// Calls keep their places and jacks run in order down the line, so no two cords
// cross. A new or moved session joins the foot.
func Patch(kept Patched, calls []Call, stubs map[string]int) Patched {
	on := make(map[string][]string)
	goes := make(map[string][]string)
	for _, c := range calls {
		on[c.Account] = append(on[c.Account], c.Session)
		goes[c.Session] = append(goes[c.Session], c.Account)
	}
	patched := Patched{lines: make(map[string]PatchedLine)}
	accounts := slices.Concat(slices.Collect(maps.Keys(kept.lines)), slices.Collect(maps.Keys(on)), slices.Collect(maps.Keys(stubs)))
	for _, account := range slices.Compact(slices.Sorted(slices.Values(accounts))) {
		elsewhere := func(session string) bool {
			return slices.ContainsFunc(goes[session], func(a string) bool { return a != account })
		}
		l := kept.lines[account].patched(on[account], stubs[account], elsewhere)
		if len(l.Calls) > 0 || len(l.Stubs) > 0 || len(l.Left) > 0 {
			patched.lines[account] = l
		}
	}
	return patched
}

func (l PatchedLine) patched(on []string, stubs int, elsewhere func(session string) bool) PatchedLine {
	runs := make(map[string]bool, len(on))
	for _, session := range on {
		runs[session] = true
	}
	next := PatchedLine{Left: slices.Clone(l.Left)}
	plugged := make(map[string]bool, len(on))
	for _, c := range l.Calls {
		switch {
		case runs[c.Session]:
			next.Calls = append(next.Calls, c)
			plugged[c.Session] = true
		case elsewhere(c.Session):
			next.Left = append(next.Left, c)
		}
	}
	next.Stubs = slices.Clone(l.Stubs[:min(len(l.Stubs), stubs)])
	if hung := min(stubs-len(next.Stubs), len(next.Left)); hung > 0 {
		cut := len(next.Left) - hung
		for _, c := range next.Left[cut:] {
			next.Stubs = append(next.Stubs, c.Jack)
		}
		next.Left = next.Left[:cut]
	}
	j := next.jacks()
	for _, session := range on {
		if !plugged[session] {
			next.Calls = append(next.Calls, Plugged{Session: session, Jack: j.free()})
			plugged[session] = true
		}
	}
	next.inOrder()
	for len(next.Stubs) < stubs {
		next.Stubs = append(next.Stubs, j.free())
	}
	next.Left = slices.DeleteFunc(next.Left, func(c Plugged) bool {
		return j.taken[c.Jack] || plugged[c.Session]
	})
	return next
}

func (l PatchedLine) inOrder() {
	sorted := make([]int, len(l.Calls))
	for i, c := range l.Calls {
		sorted[i] = c.Jack
	}
	slices.Sort(sorted)
	for i := range l.Calls {
		l.Calls[i].Jack = sorted[i]
	}
}

// A look frees no jack, so the first free one only moves down.
type jacks struct {
	taken map[int]bool
	first int
}

func (l PatchedLine) jacks() *jacks {
	j := &jacks{taken: make(map[int]bool, len(l.Calls)+len(l.Stubs))}
	for _, c := range l.Calls {
		j.taken[c.Jack] = true
	}
	for _, jack := range l.Stubs {
		j.taken[jack] = true
	}
	return j
}

func (j *jacks) free() int {
	for j.taken[j.first] {
		j.first++
	}
	j.taken[j.first] = true
	return j.first
}
