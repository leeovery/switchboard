package router

// A config from before pools has one pool, "".
func (t *poolTable) each() []string {
	if !t.pooled() {
		return []string{""}
	}
	ids := make([]string, len(t.pools))
	for i, p := range t.pools {
		ids[i] = p.ID
	}
	return ids
}

// It reports false for an account in no pool, and for every account of a closed
// table.
func (t *poolTable) in(id string) (string, bool) {
	if !t.pooled() {
		return "", t.closed == ""
	}
	pool, ok := t.poolOf[id]
	return pool, ok && t.configured(pool)
}

func (t *poolTable) within(pool string) bool {
	if !t.pooled() {
		return pool == "" && t.closed == ""
	}
	return t.configured(pool)
}

// All work from before pools belongs to the first pool. It reports false for a
// pool that has been removed.
func (t *poolTable) standing(pool string) (string, bool) {
	if pool == "" && t.pooled() {
		pool = t.first
	}
	if !t.within(pool) {
		return "", false
	}
	if p, ok := t.pools.ByID(pool); ok {
		return p.ID, true
	}
	return pool, true
}
