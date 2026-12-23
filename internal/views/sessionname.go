package views

import (
	"math"
	"slices"

	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
)

// ID is set only where another row of the list shows the same project and name, else "".
type ShownName struct {
	Name     string
	Worktree bool
	ID       string
}

func (s ListedSession) ShownName() ShownName {
	shown, _ := s.shownName()
	return shown
}

// It never names a session by its directory: that's the project's name, shown beside it already.
func (s ListedSession) shownName() (shown ShownName, byID bool) {
	if name := prose.Clean(s.Name); name != "" {
		return ShownName{Name: name}, false
	}
	if worktree, ok := status.WorktreeName(s.Dir); ok && prose.Clean(worktree) != "" {
		return ShownName{Name: prose.Clean(worktree), Worktree: true}, false
	}
	return ShownName{Name: status.ShownID(s.Session)}, true
}

func (s PeriodSession) ShownName() ShownName {
	shown, byID := s.shownName()
	id := prose.Truncate(prose.Clean(s.Session), max(s.IDCells, status.IDShown))
	switch {
	case byID:
		shown.Name = id
	case s.Twinned:
		shown.ID = id
	}
	return shown
}

func toldApart(rows []PeriodSession) {
	type alike struct {
		project, name string
		byID          bool
	}
	groups := make(map[alike][]int)
	for i, r := range rows {
		name, byID := r.shownName()
		key := alike{project: r.ProjectName, byID: byID}
		if !byID {
			key.name = name.Name
		}
		groups[key] = append(groups[key], i)
	}
	for key, at := range groups {
		if len(at) < 2 {
			continue
		}
		ids := make([]string, len(at))
		for j, i := range at {
			ids[j] = rows[i].Session
		}
		for j, cells := range idCellsApart(ids) {
			rows[at[j]].Twinned, rows[at[j]].IDCells = !key.byID, cells
		}
	}
}

// Ids alike throughout can't be told apart, so each shows whole.
func idCellsApart(ids []string) []int {
	cleaned := make([][]rune, len(ids))
	for i, id := range ids {
		cleaned[i] = []rune(prose.Clean(id))
	}
	order := make([]int, len(ids))
	for i := range order {
		order[i] = i
	}
	slices.SortFunc(order, func(a, b int) int { return slices.Compare(cleaned[a], cleaned[b]) })
	cells := make([]int, len(ids))
	for k, i := range order {
		shared := 0
		if k > 0 {
			shared = sharedStart(cleaned[i], cleaned[order[k-1]])
		}
		if k+1 < len(order) {
			shared = max(shared, sharedStart(cleaned[i], cleaned[order[k+1]]))
		}
		cells[i] = min(len(cleaned[i]), max(status.IDShown, shared+1))
	}
	return cells
}

func sharedStart(a, b []rune) int {
	n := 0
	for n < len(a) && n < len(b) && a[n] == b[n] {
		n++
	}
	return n
}

func projectNamedAlone(project string) string {
	if project == status.TemporaryFolders {
		return ""
	}
	for _, name := range status.ProjectNames([]string{project}, math.MaxInt) {
		return name
	}
	return ""
}

func (s ListedSession) place() sessionPlace {
	return sessionPlace{dir: s.Dir, project: s.Project, name: s.Name}
}
