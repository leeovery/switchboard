package views

import "slices"

// Pool is the pool's lane. Of is zero where there's none, as with one account.
type Pool struct {
	Of      int
	Key     string
	Columns []PoolColumn
}

// An account whose state isn't known counts as without room. Known is false
// where none's state is, and the column is blank.
type PoolColumn struct {
	With  int
	Known bool
}

func (c PoolColumn) Limited() bool {
	return c.Known && c.With == 0
}

func (p Pool) Limited() bool {
	return slices.ContainsFunc(p.Columns, PoolColumn.Limited)
}

func (from LanesFrom) poolOf(lanes []Lane) Pool {
	in := from.Moment.Pool().Accounts
	if len(in) == 0 {
		return Pool{}
	}
	members := slices.DeleteFunc(slices.Clone(lanes), func(l Lane) bool { return !slices.Contains(in, l.ID) })
	of, ok := from.poolCounts(len(members))
	if !ok {
		return Pool{}
	}
	pool := Pool{Of: of, Key: from.viewKey(), Columns: make([]PoolColumn, max(from.Timeline.Columns, 0))}
	for _, l := range members {
		until := from.roomUntil(l.ID, len(pool.Columns))
		for c := range pool.Columns {
			pool.Columns[c].Known = pool.Columns[c].Known || l.Cells[c] != CellUnknown
			if c < until && l.Cells[c].HasRoom() {
				pool.Columns[c].With++
			}
		}
	}
	return pool
}

// An account whose read is refused counts without room from now on, whatever
// its lane draws: the router sends it nothing till a read comes back clean.
func (from LanesFrom) roomUntil(id string, columns int) int {
	now := from.Timeline.NowColumn()
	if a, ok := from.Moment.Account(id); ok && a.RefusedRead != 0 && now >= 0 {
		return now
	}
	return columns
}

func (from LanesFrom) poolCounts(members int) (int, bool) {
	key := from.viewKey()
	if w, ok := poolWindow(from.Moment, key); ok {
		return w.Of, true
	}
	return members, members > 0 && !from.Moment.PoolLacks(key)
}

type Drawn struct {
	Cells  []Cell
	Resets bool
	New    bool
}

func drawnOf(lanes []Lane) Drawn {
	var d Drawn
	for _, l := range lanes {
		for _, c := range l.Cells {
			if c != CellUnknown && !slices.Contains(d.Cells, c) {
				d.Cells = append(d.Cells, c)
			}
		}
		d.Resets = d.Resets || len(l.Resets) > 0
		d.New = d.New || l.New.Columns > 0
	}
	slices.Sort(d.Cells)
	return d
}
