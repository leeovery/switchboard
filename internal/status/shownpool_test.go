package status_test

import (
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/status"
)

// Default is unfenced and holds side, Acme is fenced and holds work, and Client
// is fenced and holds none.
var shownPools = config.Pools{
	{ID: "b2n8", Label: "Default"},
	{ID: "q7mt", Label: "Acme", Dirs: []string{"/home/me/Code/acme"}, WrittenDirs: []string{"~/Code/acme"}},
	{ID: "r2d4", Label: "Client", Dirs: []string{"/home/me/Code/client", "/home/me/Code/client-api"}, WrittenDirs: []string{"~/Code/client", "~/Code/client-api"}},
}

var shownAccounts = config.Accounts{{ID: "work", Label: "Work", Pool: "q7mt"}, {ID: "side", Label: "Side", Pool: "B2N8"}}

func TestAPoolShownIsTheConfigsByItsID(t *testing.T) {
	tests := []struct {
		name string
		id   string
		want status.ShownPool
	}{
		{name: "unfenced", id: "b2n8", want: status.ShownPool{ID: "b2n8", Label: "Default", Accounts: 1, Pools: 3, Turn: status.PoolTurn(shownPools.IDs(), "b2n8")}},
		{name: "fenced, its id in another case", id: "Q7MT", want: status.ShownPool{ID: "q7mt", Label: "Acme", Dirs: []string{"~/Code/acme"}, Accounts: 1, Pools: 3, Turn: status.PoolTurn(shownPools.IDs(), "q7mt")}},
		{name: "with no accounts", id: "r2d4", want: status.ShownPool{ID: "r2d4", Label: "Client", Dirs: []string{"~/Code/client", "~/Code/client-api"}, Pools: 3, Turn: status.PoolTurn(shownPools.IDs(), "r2d4")}},
		{name: "none named", id: "", want: status.ShownPool{Pools: 3}},
		{name: "one not configured", id: "x9z9", want: status.ShownPool{Pools: 3}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := status.PoolShown(shownPools, shownAccounts, tt.id)
			if got.ID != tt.want.ID || got.Label != tt.want.Label || !slices.Equal(got.Dirs, tt.want.Dirs) || got.Accounts != tt.want.Accounts || got.Pools != tt.want.Pools || got.Turn != tt.want.Turn {
				t.Errorf("PoolShown(%q) = %+v, want %+v", tt.id, got, tt.want)
			}
		})
	}
}

// The later of two ids that hash to turns side by side steps away.
func TestAPoolsTurnFollowsFromItsIDAndStandsApart(t *testing.T) {
	sets := [][]string{
		{"b2n8", "q7mt"},
		{"b2n8", "q7mt", "r2d4", "d3wn"},
		{"k3f9", "a0a0", "zzzz", "m4zq"},
		{"b2n8", "k0q6"},
		{"b2n8", "k0q6", "q7mt", "r2d4"},
		{"b2n8", "k0q6", "q7mt"},
	}
	if b, k := status.PoolTurn([]string{"b2n8"}, "b2n8"), status.PoolTurn([]string{"k0q6"}, "k0q6"); math.Abs(b-k) >= 50 {
		t.Fatalf("b2n8 and k0q6 alone are turned %v and %v, want them within 50 degrees, so the sets below test the step away", b, k)
	}
	for _, ids := range sets {
		turns := make([]float64, len(ids))
		for i, id := range ids {
			turns[i] = status.PoolTurn(ids, id)
			if turns[i] < 75 || turns[i] >= 285 {
				t.Errorf("PoolTurn(%v, %q) = %v, want from 75 up to 285, clear of the badge's hue", ids, id, turns[i])
			}
			if again, upper := status.PoolTurn(ids, id), status.PoolTurn(ids, strings.ToUpper(id)); again != turns[i] || upper != turns[i] {
				t.Errorf("PoolTurn(%v, %q) = %v, then %v, and %v in capitals, want the same each time", ids, id, turns[i], again, upper)
			}
			if first := status.PoolTurn(ids[:i+1], id); first != turns[i] {
				t.Errorf("PoolTurn of %q is %v among %v, %v among the pools up to it, want it the same", id, turns[i], ids, first)
			}
		}
		for i := range turns {
			for j := i + 1; j < len(turns); j++ {
				if apart := math.Abs(turns[i] - turns[j]); apart < 50-1e-9 {
					t.Errorf("among %v, %q and %q are turned %v and %v, %.1f degrees apart, want 50 at least", ids, ids[i], ids[j], turns[i], turns[j], apart)
				}
			}
		}
	}
}

func TestAPoolShownIsNamedOnceThereIsASecond(t *testing.T) {
	tests := []struct {
		name                         string
		pool                         status.ShownPool
		named                        string
		turns, pooled, empty, fenced bool
	}{
		{name: "the only pool", pool: status.ShownPool{ID: "b2n8", Label: "Default", Accounts: 3, Pools: 1}, pooled: true},
		{name: "one of two", pool: status.ShownPool{ID: "b2n8", Label: "Default", Accounts: 3, Pools: 2}, named: "Default", turns: true, pooled: true},
		{name: "fenced, with no accounts", pool: status.ShownPool{ID: "q7mt", Label: "Acme", Dirs: []string{"~/Code/acme"}, Pools: 2}, named: "Acme", turns: true, pooled: true, empty: true, fenced: true},
		{name: "none shown, every pool fenced", pool: status.ShownPool{Pools: 2}, turns: true, pooled: true},
		{name: "none shown, the only pool fenced", pool: status.ShownPool{Pools: 1}, pooled: true},
		{name: "no pools", pool: status.ShownPool{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := tt.pool
			if p.Named() != tt.named || p.Turns() != tt.turns || p.Pooled() != tt.pooled || p.Empty() != tt.empty || p.Fenced() != tt.fenced {
				t.Errorf("%+v is named %q, turns %v, pooled %v, empty %v, fenced %v; want %q, %v, %v, %v, %v",
					p, p.Named(), p.Turns(), p.Pooled(), p.Empty(), p.Fenced(), tt.named, tt.turns, tt.pooled, tt.empty, tt.fenced)
			}
		})
	}
}

func TestThePoolIsNamedOnceThereIsASecond(t *testing.T) {
	for pools, want := range []bool{false, false, true, true} {
		if got := status.NamesThePool(pools); got != want {
			t.Errorf("NamesThePool(%d) = %v, want %v", pools, got, want)
		}
	}
}

func TestTheAccountsShownAreThePoolsAlone(t *testing.T) {
	tests := []struct {
		name  string
		pools config.Pools
		id    string
		want  []string
	}{
		{name: "Acme", pools: shownPools, id: "q7mt", want: []string{"work"}},
		{name: "Default, its id in another case", pools: shownPools, id: "B2N8", want: []string{"side"}},
		{name: "Client, with none", pools: shownPools, id: "r2d4"},
		{name: "none shown, every pool fenced", pools: shownPools},
		{name: "one not configured", pools: shownPools, id: "x9z9"},
		{name: "a config without pools", want: []string{"work", "side"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := status.PoolAccounts(tt.pools, shownAccounts, tt.id).IDs(); !slices.Equal(got, tt.want) {
				t.Errorf("PoolAccounts(%q) = %v, want %v", tt.id, got, tt.want)
			}
		})
	}
}

func TestAPoolShownIsEmptyAsTheRoutersDocumentOfItHasIt(t *testing.T) {
	one := []status.AccountNow{{ID: "work"}}
	acme := status.ShownPool{ID: "q7mt", Label: "Acme", Pools: 2}
	acmeOfOne := acme
	acmeOfOne.Accounts = 1
	tests := []struct {
		name           string
		pool           status.ShownPool
		mo             status.Moment
		empty, waiting bool
	}{
		{name: "none in the config, none read yet", pool: acme, empty: true},
		{name: "none in the config, one routed since", pool: acme, mo: status.Moment{Routed: true, PoolID: "Q7MT", Accounts: one}},
		{name: "one in the config, none read yet", pool: acmeOfOne},
		{name: "one in the config, none routed yet", pool: acmeOfOne, mo: status.Moment{Routed: true, PoolID: "q7mt"}, empty: true, waiting: true},
		{name: "one in the config, routed", pool: acmeOfOne, mo: status.Moment{Routed: true, PoolID: "q7mt", Accounts: one}},
		{name: "one in the config, probed with none", pool: acmeOfOne, mo: status.Moment{Probed: true, PoolID: "q7mt"}},
		{name: "none in the config, probed with one", pool: acme, mo: status.Moment{Probed: true, PoolID: "q7mt", Accounts: one}, empty: true},
		{name: "one in the config, another pool's document", pool: acmeOfOne, mo: status.Moment{Routed: true, PoolID: "b2n8"}},
		{name: "one in the config, a document of no pool", pool: acmeOfOne, mo: status.Moment{Routed: true}},
		{name: "no pool shown", pool: status.ShownPool{Pools: 2}, mo: status.Moment{Routed: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.pool.AsRead(tt.mo)
			if got.Empty() != tt.empty || got.Waiting() != tt.waiting {
				t.Errorf("%+v, as read, is empty %v, waiting %v; want %v, %v", tt.pool, got.Empty(), got.Waiting(), tt.empty, tt.waiting)
			}
		})
	}
}

func TestAPoolShownTheRouterRefusesRoutesNone(t *testing.T) {
	acme := status.ShownPool{ID: "q7mt", Label: "Acme", Pools: 2}
	acmeOfOne := acme
	acmeOfOne.Accounts = 1
	tests := []struct {
		name           string
		pool           status.ShownPool
		empty, waiting bool
	}{
		{name: "none in the config", pool: acme, empty: true},
		{name: "one in the config", pool: acmeOfOne, empty: true, waiting: true},
		{name: "no pool shown", pool: status.ShownPool{Accounts: 1, Pools: 2}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			answer := status.RouterAnswer{Health: status.Health{Healthy: true}, Restart: status.Restart{Reason: status.RestartForConfig}}
			got := tt.pool.Refused(answer)
			if got.Empty() != tt.empty || got.Waiting() != tt.waiting {
				t.Errorf("%+v, refused, is empty %v, waiting %v; want %v, %v", tt.pool, got.Empty(), got.Waiting(), tt.empty, tt.waiting)
			}
			if refusing := got.Refusing; (refusing != nil) != tt.empty || refusing != nil && *refusing != answer {
				t.Errorf("%+v, refused, holds the router's answer %+v; want %+v where it's empty, else none", tt.pool, refusing, answer)
			}
		})
	}
}

func TestPlacementsAreTheSameWhereEveryPoolAndAccountIs(t *testing.T) {
	was := status.Placed(shownPools, shownAccounts)
	pools := func(change func(config.Pools)) config.Pools {
		changed := slices.Clone(shownPools)
		change(changed)
		return changed
	}
	accounts := func(change func(config.Accounts)) config.Accounts {
		changed := slices.Clone(shownAccounts)
		change(changed)
		return changed
	}
	tests := []struct {
		name     string
		pools    config.Pools
		accounts config.Accounts
		same     bool
	}{
		{name: "unchanged", pools: slices.Clone(shownPools), accounts: slices.Clone(shownAccounts), same: true},
		{name: "an account relabelled", pools: shownPools, accounts: accounts(func(as config.Accounts) { as[0].Label = "Work 2" })},
		{name: "an account on another plan", pools: shownPools, accounts: accounts(func(as config.Accounts) { as[0].Plan = "max" })},
		{name: "an account marked primary", pools: shownPools, accounts: accounts(func(as config.Accounts) { as[1].Primary = true })},
		{name: "an account given a reserve", pools: shownPools, accounts: accounts(func(as config.Accounts) { as[1].Reserve = 0.05 })},
		{name: "an account moved to another pool", pools: shownPools, accounts: accounts(func(as config.Accounts) { as[1].Pool = "r2d4" })},
		{name: "an account added", pools: shownPools, accounts: append(slices.Clone(shownAccounts), config.Account{ID: "spare", Pool: "r2d4"})},
		{name: "the accounts reordered", pools: shownPools, accounts: config.Accounts{shownAccounts[1], shownAccounts[0]}},
		{name: "a pool relabelled", pools: pools(func(ps config.Pools) { ps[2].Label = "Clients" }), accounts: shownAccounts},
		{name: "a pool fenced elsewhere", pools: pools(func(ps config.Pools) { ps[1].Dirs, ps[1].WrittenDirs = []string{"/home/me/acme"}, []string{"~/acme"} }), accounts: shownAccounts},
		{name: "a pool removed", pools: shownPools[:2], accounts: shownAccounts},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := status.Placed(tt.pools, tt.accounts).Same(was); got != tt.same {
				t.Errorf("Same() = %v, want %v", got, tt.same)
			}
		})
	}
}

func TestThePoolShownIsReadAgainElseTheOnePWouldTurnTo(t *testing.T) {
	tests := []struct{ id, want string }{
		{id: "Q7MT", want: "q7mt"},
		{id: "x9z9", want: "b2n8"},
	}
	for _, tt := range tests {
		if got, ok := status.PoolAgain(shownPools, tt.id); !ok || got.ID != tt.want {
			t.Errorf("PoolAgain(%q) = %q, %v; want %q", tt.id, got.ID, ok, tt.want)
		}
	}
	if got, ok := status.PoolAgain(nil, "q7mt"); ok {
		t.Errorf("PoolAgain() of no pools = %q, want none", got.ID)
	}
}

func TestPTurnsToTheNextPoolInTheConfigsOrder(t *testing.T) {
	tests := []struct {
		from, want string
	}{
		{from: "b2n8", want: "q7mt"},
		{from: "Q7MT", want: "r2d4"},
		{from: "r2d4", want: "b2n8"},
		{from: "", want: "b2n8"},
		{from: "x9z9", want: "b2n8"},
	}
	for _, tt := range tests {
		if got, ok := status.PoolAfter(shownPools, tt.from); !ok || got.ID != tt.want {
			t.Errorf("PoolAfter(%q) = %q, %v; want %q", tt.from, got.ID, ok, tt.want)
		}
	}
	if got, ok := status.PoolAfter(nil, "b2n8"); ok {
		t.Errorf("PoolAfter() of no pools = %q, want none", got.ID)
	}
}

func TestADocumentsAccountsHaveChangedWhereTheOneBeforeHeldOthers(t *testing.T) {
	work, side := status.Account{ID: "work"}, status.Account{ID: "side"}
	read := func(accounts ...status.Account) status.Document {
		return status.Document{GeneratedAt: time.Date(2026, 11, 13, 9, 0, 0, 0, time.UTC), Accounts: accounts}
	}
	tests := []struct {
		name        string
		before, now status.Document
		changed     bool
	}{
		{name: "the same", before: read(work, side), now: read(work, side)},
		{name: "one taken up", before: read(work), now: read(work, side), changed: true},
		{name: "one let go", before: read(work, side), now: read(work), changed: true},
		{name: "none read before", now: read(work)},
	}
	for _, tt := range tests {
		if got := tt.now.AccountsChanged(tt.before); got != tt.changed {
			t.Errorf("%s: AccountsChanged() = %v, want %v", tt.name, got, tt.changed)
		}
	}
}
