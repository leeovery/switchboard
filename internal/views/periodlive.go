package views

import (
	"maps"
	"slices"
)

// Live tells the running sessions' activity afresh and rebuilds nothing else,
// so list must run the same sessions, in the same places, on the same accounts.
func (p ProjectsPage) Live(list SessionList) (ProjectsPage, bool) {
	if !p.in.lists() || doingAlike(p.in.List, list) {
		return p, false
	}
	p.in.List, p.Rows = list, slices.Clone(p.Rows)
	for i, r := range p.Rows {
		p.Rows[i].Activity = p.tallies[r.Path].doingIn(list)
	}
	return p, true
}

func (p ProjectsPage) ProjectLive(page ProjectPage) ProjectPage {
	if i := slices.IndexFunc(p.Rows, func(r ProjectRow) bool { return r.Path == page.Path }); i >= 0 {
		page.Activity = p.Rows[i].Activity
	}
	page.Sessions = liveRows(page.Sessions, p.in.List)
	return page
}

// The same condition on list as ProjectsPage.Live.
func (l SessionLog) Live(list SessionList) (SessionLog, bool) {
	if !l.in.lists() || doingAlike(l.in.List, list) {
		return l, false
	}
	l.in.List, l.Sessions = list, liveRows(l.Sessions, list)
	return l, true
}

type rowDoing struct {
	activity Activity
	mark     RowMark
}

// How far an answer has streamed is ignored, as no row says it.
func (d rowDoing) alike(o rowDoing) bool {
	a, b := d.activity, o.activity
	return a.Doing == b.Doing && a.Since.Equal(b.Since) && a.Status == b.Status && a.Stale == b.Stale && a.LastSeen.Equal(b.LastSeen) && d.mark == o.mark
}

func liveRows(rows []PeriodSession, list SessionList) []PeriodSession {
	doing := runningDoing(list)
	rows = slices.Clone(rows)
	for i, r := range rows {
		if d, ok := doing[r.Session]; ok && r.Running {
			rows[i].Activity, rows[i].Mark = d.activity, d.mark
		}
	}
	return rows
}

func runningDoing(list SessionList) map[string]rowDoing {
	doing := make(map[string]rowDoing)
	for _, s := range list.Sessions {
		if s.Running {
			doing[s.Session] = rowDoing{activity: s.Activity, mark: s.Mark}
		}
	}
	return doing
}

func doingAlike(a, b SessionList) bool {
	return maps.EqualFunc(runningDoing(a), runningDoing(b), rowDoing.alike)
}
