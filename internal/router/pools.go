package router

import (
	"fmt"
	"maps"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/identity"
	"github.com/leeovery/switchboard/internal/idmove"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
)

// A poolTable is never changed once made, only replaced whole, so a request
// never reads one half changed.
type poolTable struct {
	// None in a config from before pools: every account is then in the one pool
	// there is.
	pools  config.Pools
	poolOf map[string]string
	// The pool of a request that names none, as from a session started before
	// pools.
	first string
	// was is the last pool of each account that has left the config since the
	// router started. recorded is where the accounts record keeps each account
	// poolOf lacks, such as one removed before then.
	was      map[string]string
	recorded map[string]string
	// The primary's account id, by pool id.
	primary map[string]string
	// Why nothing is routed, as which pool each account is in can't be told. ""
	// while it routes.
	closed string
	// Closed once membership replaces the table. nil in a table it never
	// stored.
	replaced chan struct{}
}

// first is the accounts record's first pool. A config shared with another Mac
// may not have it, if this Mac moved to pools before that config reached it,
// and the config's own first is then used.
func newPoolTable(accounts config.Accounts, pools config.Pools, first string, idNow func(id string) string) *poolTable {
	t := &poolTable{
		pools: slices.Clone(pools), poolOf: make(map[string]string, len(accounts)), primary: make(map[string]string),
	}
	for _, a := range accounts {
		id := idNow(a.ID)
		t.poolOf[id] = a.Pool
		if a.Primary {
			t.primary[a.Pool] = id
		}
	}
	t.first = pools.First(first)
	return t
}

func closedTable(why string) *poolTable {
	return &poolTable{poolOf: map[string]string{}, primary: map[string]string{}, closed: why}
}

// A pool that isn't configured comes back as it was named.
func (t *poolTable) of(named string) string {
	if !t.pooled() {
		return ""
	}
	if named == "" {
		return t.first
	}
	if p, ok := t.pools.ByID(named); ok {
		return p.ID
	}
	return named
}

func (t *poolTable) holds(pool, id string) bool {
	switch {
	case t.closed != "":
		return false
	case !t.pooled():
		return true
	}
	in, ok := t.poolOf[id]
	return ok && in == pool
}

// It can include accounts the router won't have until it restarts.
func (t *poolTable) members(pool string) []string {
	var ids []string
	for id := range t.poolOf {
		if t.holds(pool, id) {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids
}

func (t *poolTable) serves(named, id string) bool {
	return t.holds(t.of(named), id)
}

func (t *poolTable) named(id string) string {
	if !t.apart() {
		return ""
	}
	p, _ := t.pools.ByID(t.poolOf[id])
	return prose.LabelOr(p.Label, p.ID)
}

func (t *poolTable) pooled() bool {
	return len(t.pools) > 0
}

func (t *poolTable) configured(pool string) bool {
	_, ok := t.pools.ByID(pool)
	return ok
}

func (t *poolTable) placed(id string) bool {
	_, ok := t.poolOf[id]
	return ok
}

func (t *poolTable) lastIn(id string) (string, bool) {
	if pool, ok := t.poolOf[id]; ok {
		return pool, true
	}
	pool, ok := t.was[id]
	return pool, ok
}

func (t *poolTable) poolIn(id string) string {
	if pool, ok := t.lastIn(id); ok {
		return pool
	}
	return t.recorded[id]
}

func (t *poolTable) placedIn(id string) (string, bool) {
	pool := t.poolIn(id)
	return pool, pool != ""
}

func (t *poolTable) after(before *poolTable, recorded map[string]string) *poolTable {
	next := *t
	next.recorded = recorded
	next.was = maps.Clone(before.was)
	if next.was == nil {
		next.was = make(map[string]string)
	}
	for id, pool := range before.poolOf {
		if pool != "" {
			next.was[id] = pool
		}
	}
	for id := range t.poolOf {
		delete(next.was, id)
	}
	return &next
}

func (t *poolTable) stored() *poolTable {
	fresh := *t
	fresh.replaced = make(chan struct{})
	return &fresh
}

func (t *poolTable) sameAs(u *poolTable) bool {
	return identicalPools(t.pools, u.pools) && maps.Equal(t.poolOf, u.poolOf) && t.first == u.first &&
		maps.Equal(t.primary, u.primary) && maps.Equal(t.was, u.was) && maps.Equal(t.recorded, u.recorded) && t.closed == u.closed
}

// An account the table doesn't have goes in no pool, as which it's in can't be
// told.
func (t *poolTable) keeping(accounts config.Accounts, idNow func(id string) string) *poolTable {
	kept := &poolTable{pools: t.pools, first: t.first, primary: t.primary, poolOf: make(map[string]string, len(accounts))}
	for _, a := range accounts {
		id := idNow(a.ID)
		if pool, ok := t.poolOf[id]; ok {
			kept.poolOf[id] = pool
		}
	}
	return kept
}

// These are the pools the heal writes back, so the router routes as the config
// will be. An account the record keeps in no pool never serves. It fails if the
// move to pools isn't done.
func keptTable(record identity.Record, accounts config.Accounts, idNow func(id string) string, homeDir func() (string, error)) (*poolTable, error) {
	ids := make([]string, len(accounts))
	for i, a := range accounts {
		ids[i] = idNow(a.ID)
	}
	kept, err := idmove.PoolsKept(record, ids)
	if err != nil {
		return nil, err
	}
	pools, err := config.ReadPools(kept.Pools, homeDir)
	if err != nil {
		return nil, fmt.Errorf("the pools the accounts record keeps can't be read as the config's: %w", err)
	}
	first, _ := record.FirstPool()
	t := newPoolTable(nil, pools, first.ID, sameID)
	for i, id := range ids {
		pool := kept.In[id]
		if pool == "" {
			continue
		}
		t.poolOf[id] = pool
		if idmove.PrimaryKept(record, pool, id, accounts[i].Primary) {
			t.primary[pool] = id
		}
	}
	return t, nil
}

func (t *poolTable) apart() bool {
	return status.NamesThePool(len(t.pools))
}

func (t *poolTable) shown(pool string) string {
	if !t.apart() {
		return ""
	}
	if p, ok := t.pools.ByID(pool); ok {
		return prose.Clean(prose.LabelOr(p.Label, p.ID))
	}
	return pool
}

// membership follows the config's pools at each look upkeep takes, without a
// restart.
type membership struct {
	table atomic.Pointer[poolTable]
	// moved is whether the move to pools is done, which is known even if the
	// record can't be read. record reports false if it can't be.
	record  func() (identity.Record, bool)
	moved   func() bool
	idNow   func(id string) string
	homeDir func() (string, error)
	// Called with mu held, so in the order the tables are replaced. It must not
	// call follow.
	swapped func()

	// mu is held throughout follow, and guards what follows. told is the last
	// table made from a config with pools, or from the accounts record: nil if
	// none has been. said is what was last logged of a config that names no
	// pools, so it's logged once.
	mu       sync.Mutex
	accounts config.Accounts
	pools    config.Pools
	followed bool
	told     *poolTable
	said     string
}

func newMembership(record func() (identity.Record, bool), moved func() bool, idNow func(id string) string, homeDir func() (string, error)) *membership {
	m := &membership{record: record, moved: moved, idNow: idNow, homeDir: homeDir, swapped: func() {}}
	m.table.Store(newPoolTable(nil, nil, "", idNow).stored())
	return m
}

func unpooled() *membership {
	return newMembership(noRecord, never, sameID, nil)
}

func (m *membership) first() string {
	r, _ := m.record()
	first, _ := r.FirstPool()
	return first.ID
}

func (m *membership) heirs(accounts config.Accounts, pools config.Pools) heirs {
	return heirs{accounts: accounts, pools: pools, first: sync.OnceValue(m.first), poolWas: m.poolWas}
}

func (m *membership) poolWas(id string) string {
	return m.current().poolIn(id)
}

func (m *membership) current() *poolTable {
	return m.table.Load()
}

// The record is read at every look, so one that couldn't be read is taken up
// once it can be, and no request ever reads it. The move to pools writes the
// first pool to the record before it writes the config, so a changed config
// finds it there.
func (m *membership) follow(accounts config.Accounts, pools config.Pools) {
	m.mu.Lock()
	defer m.mu.Unlock()
	record, readable := m.record()
	current := m.current()
	made := current
	if !m.unchanged(accounts, pools) {
		made = m.made(record, readable, accounts, pools)
	}
	recorded := current.recorded
	if readable {
		recorded = recordedPools(record, made.poolOf)
	}
	// A table that changes nothing isn't stored, so its readers aren't woken.
	// One that is gets a replaced of its own, so none is closed twice.
	if next := made.after(current, recorded); !next.sameAs(current) {
		close(m.table.Swap(next.stored()).replaced)
		m.swapped()
	}
	m.accounts, m.pools, m.followed = slices.Clone(accounts), slices.Clone(pools), true
}

// m.mu must be held.
func (m *membership) unchanged(accounts config.Accounts, pools config.Pools) bool {
	return m.followed && len(pools) > 0 && slices.Equal(accounts, m.accounts) && identicalPools(pools, m.pools)
}

// Once the move to pools is done, a config that names none has lost them, as
// one put back by hand has. Taking it at its word would send one pool's work
// out on another's accounts, so the pools stand as kept says. m.mu must be
// held.
func (m *membership) made(record identity.Record, readable bool, accounts config.Accounts, pools config.Pools) *poolTable {
	if len(pools) > 0 {
		first, _ := record.FirstPool()
		m.told, m.said = newPoolTable(accounts, pools, first.ID, m.idNow), ""
		return m.told
	}
	kept, said := m.kept(record, readable, accounts)
	if kept == nil {
		return newPoolTable(accounts, nil, "", m.idNow)
	}
	if said != m.said {
		m.said = said
		logger.Warn(said)
	}
	return kept
}

const lostPools = "the config names no pools"

// The accounts record's pools come first, then those last told. With neither,
// the table is closed and nothing is routed. nil means the config is from
// before pools. m.mu must be held.
func (m *membership) kept(record identity.Record, readable bool, accounts config.Accounts) (*poolTable, string) {
	if !m.moved() {
		if m.told == nil {
			return nil, ""
		}
		return m.keptAsTold(accounts, "the move to pools isn't done")
	}
	why := "the accounts record can't be read"
	if readable {
		t, err := keptTable(record, accounts, m.idNow, m.homeDir)
		if err == nil {
			m.told = t
			return t, lostPools + "; the router routes within those the accounts record keeps of this Mac's config till the config is given them again"
		}
		why = err.Error()
	}
	if m.told != nil {
		return m.keptAsTold(accounts, why)
	}
	closed := lostPools + " and " + why + ", so the pool each account is in can't be told"
	return closedTable(closed), closed + "; nothing is routed till that's put right"
}

// m.mu must be held, and told set.
func (m *membership) keptAsTold(accounts config.Accounts, why string) (*poolTable, string) {
	return m.told.keeping(accounts, m.idNow), lostPools + ", and " + why + "; the pools stand as the router last routed within them, " +
		"an account new to them in none, till the config is given them again"
}

// Each account is given by its old id too, for a router that started on the ids
// from before switchboard made them.
func recordedPools(record identity.Record, poolOf map[string]string) map[string]string {
	served := slices.DeleteFunc(slices.Clone(record.Accounts), func(e identity.Entry) bool {
		_, has := poolOf[e.ID]
		_, had := poolOf[e.Was]
		return e.Pool == "" || has || e.Was != "" && had
	})
	pools := make(map[string]string, 2*len(served))
	for _, e := range served {
		if e.Was != "" {
			pools[e.Was] = e.Pool
		}
	}
	for _, e := range served {
		pools[e.ID] = e.Pool
	}
	return pools
}

func identicalPools(a, b config.Pools) bool {
	return slices.EqualFunc(a, b, func(p, q config.Pool) bool {
		return p.ID == q.ID && p.Label == q.Label && slices.Equal(p.Dirs, q.Dirs) && slices.Equal(p.WrittenDirs, q.WrittenDirs)
	})
}

func recordIn(stateDir string) func() (identity.Record, bool) {
	if stateDir == "" {
		return noRecord
	}
	file := identity.NewFile(stateDir)
	return func() (identity.Record, bool) {
		r, err := file.Read()
		if err != nil {
			logger.Debug("can't read the accounts record's pools; the config's first stands in", "error", err)
			return identity.Record{}, false
		}
		return r, true
	}
}

func movedIn(stateDir string) func() bool {
	if stateDir == "" {
		return never
	}
	return func() bool { return idmove.PoolsMoved(stateDir) }
}

func noRecord() (identity.Record, bool) {
	return identity.Record{}, false
}

func never() bool {
	return false
}

func sameID(id string) string {
	return id
}
