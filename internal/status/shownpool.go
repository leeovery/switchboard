package status

import (
	"hash/fnv"
	"math"
	"slices"
	"strings"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/prose"
)

// ID is "" if no pool is shown: the config has none, or has several and none
// was named. Routing is how many accounts the router's document has in the
// pool, once Routed. Refusing is nil unless the router refuses to read the
// pool. Turn is in degrees from the badge's hue.
type ShownPool struct {
	ID, Label string
	Dirs      []string
	Accounts  int
	Pools     int
	Routed    bool
	Routing   int
	Refusing  *RouterAnswer
	Turn      float64
}

type RouterAnswer struct {
	Health  Health
	Restart Restart
}

func (a RouterAnswer) Moment() Moment {
	return Moment{Routed: true, Health: a.Health, Restart: a.Restart}
}

func PoolShown(pools config.Pools, accounts config.Accounts, id string) ShownPool {
	p, ok := pools.ByID(id)
	if !ok {
		return ShownPool{Pools: len(pools)}
	}
	return ShownPool{ID: p.ID, Label: prose.LabelOr(p.Label, p.ID), Dirs: slices.Clone(p.WrittenDirs), Accounts: len(PoolAccounts(pools, accounts, p.ID)), Pools: len(pools), Turn: PoolTurn(pools.IDs(), p.ID)}
}

// The turn comes from the pool's id, and is moved only to stand apart from
// pools before it, so a pool keeps its colour as others are added after it.
func PoolTurn(ids []string, id string) float64 {
	var taken []float64
	for _, each := range ids {
		turn := spreadTurn(hashedTurn(each), taken)
		if strings.EqualFold(each, id) {
			return turn
		}
		taken = append(taken, turn)
	}
	return hashedTurn(id)
}

// In degrees from the badge's hue. The band keeps every pool's clear of it.
const (
	poolTurnClear = 75
	poolTurnBand  = 360 - 2*poolTurnClear
	poolTurnApart = 50
)

func hashedTurn(id string) float64 {
	h := fnv.New32a()
	h.Write([]byte(strings.ToLower(id)))
	return poolTurnClear + float64(h.Sum32()%(poolTurnBand*10))/10
}

// The nearest turn in the band that's far enough from every one taken. If
// there's none, the turn farthest from them all.
func spreadTurn(turn float64, taken []float64) float64 {
	nearest := func(c float64) float64 {
		near := math.Inf(1)
		for _, t := range taken {
			near = min(near, math.Abs(c-t))
		}
		return near
	}
	// A turn set exactly poolTurnApart away can come out a hair short.
	const slack = 1e-9
	if nearest(turn) >= poolTurnApart-slack {
		return turn
	}
	lo, hi := float64(poolTurnClear), float64(poolTurnClear+poolTurnBand)
	candidates := []float64{lo, hi}
	for _, t := range taken {
		candidates = append(candidates, t-poolTurnApart, t+poolTurnApart)
	}
	best, found := 0.0, false
	for _, c := range candidates {
		if c < lo || c > hi || nearest(c) < poolTurnApart-slack {
			continue
		}
		if !found || math.Abs(c-turn) < math.Abs(best-turn) || math.Abs(c-turn) == math.Abs(best-turn) && c < best {
			best, found = c, true
		}
	}
	if found {
		return best
	}
	sorted := slices.Sorted(slices.Values(taken))
	points := []float64{lo, hi}
	for i := 1; i < len(sorted); i++ {
		points = append(points, (sorted[i-1]+sorted[i])/2)
	}
	best = points[0]
	for _, c := range points[1:] {
		if far, was := nearest(c), nearest(best); far > was || far == was && math.Abs(c-turn) < math.Abs(best-turn) {
			best = c
		}
	}
	return best
}

// None if no pool has the id, so one pool's accounts never show in another's.
func PoolAccounts(pools config.Pools, accounts config.Accounts, id string) config.Accounts {
	if len(pools) == 0 {
		return accounts
	}
	p, ok := pools.ByID(id)
	if !ok {
		return nil
	}
	return accounts.InPool(p.ID)
}

func NamesThePool(pools int) bool {
	return pools > 1
}

// The label is used as it is, as PoolShown has cleaned it. A session's page
// asks at every scroll, and prose.Clean would send the frame's contents to the
// heap each time.
func (p ShownPool) Named() string {
	if p.ID == "" || !p.Turns() {
		return ""
	}
	return p.Label
}

func (p ShownPool) Turns() bool {
	return NamesThePool(p.Pools)
}

// One pool is enough for P to turn, as the config may have gained another
// since.
func (p ShownPool) Pooled() bool {
	return p.Pools > 0
}

func (p ShownPool) Empty() bool {
	if p.ID == "" {
		return false
	}
	if p.Routed {
		return p.Routing == 0
	}
	return p.Accounts == 0
}

// The router takes up accounts only as it restarts.
func (p ShownPool) Waiting() bool {
	return p.Empty() && p.Accounts > 0
}

func (p ShownPool) AsRead(mo Moment) ShownPool {
	if mo.Routed && p.ID != "" && config.SamePool(mo.PoolID, p.ID) {
		p.Routed, p.Routing = true, len(mo.Accounts)
	}
	return p
}

// The router refuses a pool added since it started, until it restarts.
func (p ShownPool) Refused(answer RouterAnswer) ShownPool {
	if p.ID != "" {
		p.Routed, p.Routing, p.Refusing = true, 0, &answer
	}
	return p
}

func (d Document) AccountsChanged(before Document) bool {
	if before.GeneratedAt.IsZero() {
		return false
	}
	return !slices.EqualFunc(before.Accounts, d.Accounts, func(a, b Account) bool { return a.ID == b.ID })
}

type Placement struct {
	pools    config.Pools
	accounts config.Accounts
}

func Placed(pools config.Pools, accounts config.Accounts) Placement {
	return Placement{pools: pools, accounts: accounts}
}

func (p Placement) Same(q Placement) bool {
	return slices.Equal(p.accounts, q.accounts) && slices.EqualFunc(p.pools, q.pools, func(a, b config.Pool) bool {
		return a.ID == b.ID && a.Label == b.Label && slices.Equal(a.Dirs, b.Dirs) && slices.Equal(a.WrittenDirs, b.WrittenDirs)
	})
}

func (p ShownPool) Fenced() bool {
	return len(p.Dirs) > 0
}

// An id no pool has turns to the first.
func PoolAfter(pools config.Pools, id string) (config.Pool, bool) {
	if len(pools) == 0 {
		return config.Pool{}, false
	}
	i := slices.IndexFunc(pools, func(p config.Pool) bool { return config.SamePool(p.ID, id) })
	return pools[(i+1)%len(pools)], true
}

func PoolAgain(pools config.Pools, id string) (config.Pool, bool) {
	if p, ok := pools.ByID(id); ok {
		return p, true
	}
	return PoolAfter(pools, id)
}
