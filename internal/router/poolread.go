package router

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/redact"
	"github.com/leeovery/switchboard/internal/status"
)

// PoolQuery is the query parameter that names a pool by its id.
const PoolQuery = "pool"

type RoutedPool struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	// Dirs are absolute and clean, and WrittenDirs as the config writes them.
	// The unfenced pool has none.
	Dirs        []string `json:"dirs,omitempty"`
	WrittenDirs []string `json:"written_dirs,omitempty"`
	// Accounts are only those the router has: one just added to the config
	// waits for a restart. Primary is "" if it has none.
	Accounts []string `json:"accounts"`
	Primary  string   `json:"primary,omitempty"`
}

// poolRead holds one reading of the pools, so an answer never mixes two. In a
// config from before pools it covers every account, and in a closed table none.
type poolRead struct {
	pools *poolTable
	// "" if every is set, or in a config from before pools.
	pool  string
	every bool
	// nil in a config from before pools, whose accounts keep the primary the
	// router started with.
	primaries map[string]bool
}

func (r *Router) poolAsked(req *http.Request) (poolRead, error) {
	t := r.state.pools.current()
	pool, err := t.asked(poolNamed(req))
	if err != nil {
		return poolRead{}, err
	}
	return r.state.poolReadOf(t, pool), nil
}

func poolNamed(req *http.Request) string {
	return req.URL.Query().Get(PoolQuery)
}

func (s *state) poolReadOf(t *poolTable, pool string) poolRead {
	return poolRead{pools: t, pool: pool, primaries: t.primaries(s.accounts)}
}

func (s *state) everyAccount() poolRead {
	t := s.pools.current()
	return poolRead{pools: t, every: true, primaries: t.primaries(s.accounts)}
}

func (rd poolRead) holds(id string) bool {
	return rd.every || rd.pools.holds(rd.pool, id)
}

func (rd poolRead) primary(id string) (primary, known bool) {
	if rd.primaries == nil {
		return false, false
	}
	return rd.primaries[id], true
}

func (rd poolRead) whole() bool {
	return rd.every || !rd.pools.pooled() && rd.pools.closed == ""
}

func (rd poolRead) routes(pool string) bool {
	return rd.whole() || rd.pools.pooled() && rd.pools.of(pool) == rd.pool
}

func (rd poolRead) pin(ps pins, as accounts) status.Pin {
	if rd.every {
		return status.Pin{Accounts: as.held(func(id string) bool { return ps.spends(rd.pools, id) }).configured().IDs()}
	}
	return ps[rd.pool]
}

// A pool's demand is no other's, so a read of every pool has none.
func (rd poolRead) demandOf() (string, bool) {
	return rd.pool, !rd.every || !rd.pools.pooled()
}

// It returns kept too, so a reader doesn't take an event left out here for one
// the router has let go of. A whole read gives no ids, as before pools, and a
// closed table shows only the router's own events.
func (rd poolRead) events(all []status.Event, kept status.EventsKept) ([]status.Event, status.EventsKept) {
	if rd.whole() {
		return all, status.EventsKept{}
	}
	var shown []status.Event
	for _, e := range all {
		if rd.shows(e) {
			shown = append(shown, e)
		}
	}
	return shown, kept
}

func (rd poolRead) shows(e status.Event) bool {
	if rd.pools.closed != "" {
		return e.Pool == "" && e.Befell() == ""
	}
	return e.InPool(rd.pool, rd.pools.first, rd.pools.placedIn)
}

func (rd poolRead) named() (id, label string) {
	p, ok := rd.pools.pools.ByID(rd.pool)
	if !ok {
		return "", ""
	}
	return p.ID, p.Label
}

func (t *poolTable) asked(named string) (string, error) {
	if len(t.pools) == 0 {
		return "", nil
	}
	p, ok := t.pools.Asked(named)
	if !ok {
		return "", NeedPool(named, t.pools)
	}
	return p.ID, nil
}

type PoolNamed struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// PoolNeeded is an answer from a router that's up, so nothing should be read in
// its place.
type PoolNeeded struct {
	Named string
	Pools []PoolNamed
}

func NeedPool(named string, pools config.Pools) PoolNeeded {
	need := PoolNeeded{Named: named, Pools: make([]PoolNamed, len(pools))}
	for i, p := range pools {
		need.Pools[i] = PoolNamed{ID: p.ID, Label: p.Label}
	}
	return need
}

func (e PoolNeeded) Error() string {
	named := make([]string, len(e.Pools))
	for i, p := range e.Pools {
		named[i] = prose.Clean(p.ID) + " (" + prose.Clean(prose.LabelOr(p.Label, p.ID)) + ")"
	}
	if e.Named == "" {
		return "every pool is fenced: name a pool, " + prose.ListOr(named)
	}
	return fmt.Sprintf("there's no pool %q: name %s", redact.Text(e.Named), prose.ListOr(named))
}

// It passes over ids the router doesn't have, as pinning refuses those itself,
// and gives "" if it has none of them.
func (t *poolTable) poolOfAll(ids []string, as accounts) (string, error) {
	if len(t.pools) == 0 {
		return "", nil
	}
	var pool string
	var each []string
	for _, id := range ids {
		a, ok := as.byID(id)
		if !ok {
			continue
		}
		in, pooled := t.in(id)
		if !pooled {
			return "", fmt.Errorf("%s is in no pool, as the config no longer has it, so it can't be pinned", accountSaid(a.Account))
		}
		each = append(each, accountSaid(a.Account)+" is in pool "+t.label(in))
		switch {
		case pool == "":
			pool = in
		case in != pool:
			return "", fmt.Errorf("pin accounts of one pool: %s", strings.Join(slices.Compact(each), ", "))
		}
	}
	return pool, nil
}

func (t *poolTable) pinStands(pool string, ids []string, as accounts) error {
	if err := t.shut(); err != nil {
		return err
	}
	in, err := t.poolOfAll(ids, as)
	if err != nil {
		return err
	}
	if in != pool {
		return errors.New("the accounts to pin have just moved pool, as the config changed: pin them again")
	}
	return nil
}

// A session's own pin can still be cleared, as that needs no pool.
func (t *poolTable) shut() error {
	if t.closed == "" {
		return nil
	}
	return fmt.Errorf("%s: no pin can be set, nor a pool's cleared, till it can", t.closed)
}

func (t *poolTable) sessionMay(pool string, a account) error {
	if err := t.shut(); err != nil {
		return err
	}
	in := t.of(pool)
	switch at, placed := t.in(a.ID); {
	case !placed:
		return fmt.Errorf("%s is in no pool, as the config no longer has it, so it can't be pinned", accountSaid(a.Account))
	case at != in:
		return fmt.Errorf("%s is in pool %s; this session is in pool %s", accountSaid(a.Account), t.label(at), t.label(in))
	}
	return nil
}

func (t *poolTable) label(pool string) string {
	if p, ok := t.pools.ByID(pool); ok {
		return prose.Clean(prose.LabelOr(p.Label, p.ID))
	}
	return prose.Clean(pool)
}

func accountSaid(a config.Account) string {
	return prose.AccountNamed(a.Label, a.ID)
}

func (t *poolTable) routed(pool string, as accounts) accounts {
	return as.held(func(id string) bool { return t.holds(pool, id) })
}

// The pool's first account stands in if the router doesn't have its primary.
func (t *poolTable) primaryOf(pool string, as accounts) string {
	in := t.routed(pool, as)
	if len(t.pools) == 0 || len(in) == 0 {
		return ""
	}
	return in[config.PrimaryIndex(in, func(a account) bool { return a.ID == t.primary[pool] })].ID
}

func (t *poolTable) primaries(as accounts) map[string]bool {
	if len(t.pools) == 0 {
		return nil
	}
	primaries := make(map[string]bool, len(t.pools))
	for _, p := range t.pools {
		if id := t.primaryOf(p.ID, as); id != "" {
			primaries[id] = true
		}
	}
	return primaries
}

func (t *poolTable) reported(as accounts) []RoutedPool {
	var pools []RoutedPool
	for _, p := range t.pools {
		pools = append(pools, RoutedPool{
			ID:          p.ID,
			Label:       p.Label,
			Dirs:        slices.Clone(p.Dirs),
			WrittenDirs: slices.Clone(p.WrittenDirs),
			Accounts:    t.routed(p.ID, as).configured().IDs(),
			Primary:     t.primaryOf(p.ID, as),
		})
	}
	return pools
}
