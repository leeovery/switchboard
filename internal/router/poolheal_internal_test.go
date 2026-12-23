package router

import (
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/identity"
	"github.com/leeovery/switchboard/internal/logs/logstest"
	"github.com/leeovery/switchboard/internal/quota"
)

func movedToPools(t *testing.T, stateDir string) {
	t.Helper()
	noteFirstPool(t, stateDir, defaultPool)
	writeFile(t, filepath.Join(stateDir, "pools.moved"), "")
}

func membersOf(t *testing.T, path string) map[string]string {
	t.Helper()
	cfg, err := config.Load(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	members := make(map[string]string)
	for _, a := range cfg.Accounts {
		members[a.ID] = a.Pool
	}
	return members
}

func TestAConfigThatLosesItsPoolsIsGivenThemBackAtTheLookAsTheyLastStood(t *testing.T) {
	logstest.Capture(t)
	stateDir := t.TempDir()
	r, path := newWatchingPoolsRouter(t, stateDir)
	r.upkeep.keepRecord()
	writeConfigFile(t, path, poolsTOML(defaultPool, defaultTOML, acmeTOML))
	r.upkeep.look()
	movedToPools(t, stateDir)

	// Only Acme's directories change, which the record keeps too.
	widened := strings.Replace(acmeTOML, `["/work/acme"]`, `["/work/acme", "/work/acme-two"]`, 1)
	writeConfigFile(t, path, poolsTOML(defaultPool, defaultTOML, widened))
	r.upkeep.look()

	writeConfigFile(t, path, unpooledTOML("work", "personal", "side"))
	r.upkeep.look()
	acmeDirs := []string{"/work/acme", "/work/acme-two"}
	want := config.Pools{{ID: defaultPool, Label: "Default"}, {ID: acmePool, Label: "Acme", Dirs: acmeDirs, WrittenDirs: acmeDirs}}
	cfg, err := config.Load(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !identicalPools(cfg.Pools, want) {
		t.Errorf("healed, the config's pools are %+v, want %+v, Acme's directories as they last stood", cfg.Pools, want)
	}
	wantMembers := map[string]string{"work": defaultPool, "personal": acmePool, "side": defaultPool}
	if got := membersOf(t, path); !maps.Equal(got, wantMembers) {
		t.Errorf("healed, the config has the accounts in the pools %v, want %v", got, wantMembers)
	}

	// The pools are taken up at the look after the heal.
	r.upkeep.look()
	if got := r.proxy.pools.current().pools; !identicalPools(got, want) {
		t.Errorf("the look after the heal routes within the pools %+v, want %+v", got, want)
	}
}

func TestAHealThatFailsIsTriedOnceAMinuteHoweverTheConfigChangesAndToldOfOnce(t *testing.T) {
	log := logstest.Capture(t)
	stateDir := t.TempDir()
	r, path := newWatchingPoolsRouter(t, stateDir)
	clock := &testClock{now: start}
	r.upkeep.heal.now = clock.read
	// Done, but no first pool is noted, so there's none to heal with.
	writeFile(t, filepath.Join(stateDir, "pools.moved"), "")
	unpooled := unpooledTOML("work", "personal", "side")

	writeConfigFile(t, path, unpooled)
	r.upkeep.look()
	r.upkeep.look()
	if got, err := os.ReadFile(path); err != nil || string(got) != unpooled {
		t.Errorf("the config reads\n%s\n(%v), want it as it was\n%s", got, err, unpooled)
	}

	// The heal could be written now, but isn't tried again until a minute has
	// passed.
	writeConfigFile(t, path, unpooledTOML("work", "personal"))
	noteFirstPool(t, stateDir, defaultPool)
	clock.now = clock.now.Add(healRetry - time.Second)
	r.upkeep.look()
	if got := membersOf(t, path); !maps.Equal(got, map[string]string{"work": "", "personal": ""}) {
		t.Errorf("within a minute of the heal that failed, the config has the accounts in the pools %v, want it as it was, not tried again yet", got)
	}
	clock.now = clock.now.Add(time.Second)
	r.upkeep.look()
	if got := membersOf(t, path); !maps.Equal(got, map[string]string{"work": defaultPool, "personal": defaultPool}) {
		t.Errorf("a minute on, the config has the accounts in the pools %v, want each in the first, the unfenced one", got)
	}
	if n := timesLogged(log, "level=WARN", "couldn't heal the config"); n != 1 {
		t.Errorf("the log says the config couldn't be healed %d times, want once for the failure, however the config changed\n%s", n, log)
	}
}

// work and side are in Default, the first pool, and personal in Acme. Each had
// the id old-<id> before switchboard made ids. Default is fenced only if
// defaultDirs are given.
func movedBothWays(t *testing.T, stateDir string, defaultDirs ...string) {
	t.Helper()
	err := identity.NewFile(stateDir).Update(func(r *identity.Record) error {
		r.Accounts = []identity.Entry{
			{ID: "work", Added: start, Was: "old-work", Pool: defaultPool},
			{ID: "personal", Added: start, Was: "old-personal", Pool: acmePool},
			{ID: "side", Added: start, Was: "old-side", Pool: defaultPool},
		}
		r.Pools = []identity.PoolEntry{
			{ID: defaultPool, Added: start, First: true, Here: true, Written: identity.PoolWritten{Label: "Default", Dirs: defaultDirs}},
			{ID: acmePool, Added: start, Here: true, Written: identity.PoolWritten{Label: "Acme", Dirs: []string{"/work/acme"}}},
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(stateDir, "accounts.moved"), "")
	writeFile(t, filepath.Join(stateDir, "pools.moved"), "")
}

// old-work's id is under an escaped key, which the config's edit can't write
// its new id back to.
const unwritableIDs = "[[account]]\n\"i\\u0064\" = \"old-work\"\nlabel = \"old-work\"\n\n" +
	"[[account]]\nid = \"old-personal\"\nlabel = \"old-personal\"\n\n" +
	"[[account]]\nid = \"old-side\"\nlabel = \"old-side\"\n"

func TestALookThatCantWriteTheIDsBackWritesNoPoolsAndRoutesByTheRecord(t *testing.T) {
	log := logstest.Capture(t)
	stateDir := t.TempDir()
	movedBothWays(t, stateDir)
	r, path := newWatchingPoolsRouter(t, stateDir, func(cfg *Config) { cfg.Formerly = formerlyOld })
	readWeeks(r, map[string]quota.Window{"personal": soonWeek, "side": laterWeek, "work": latestWeek})
	upstream := servingAll(served, served, served)
	r.proxy.transport = upstream

	writeConfigFile(t, path, unwritableIDs)
	r.upkeep.look()
	r.upkeep.look()
	routeIn(t, r, workToken, "one", defaultPool, nil)
	routeIn(t, r, personalToken, "two", acmePool, nil)

	if got, err := os.ReadFile(path); err != nil || string(got) != unwritableIDs {
		t.Errorf("the config reads\n%s\n(%v), want it as it was, no pools written under the ids from before\n%s", got, err, unwritableIDs)
	}
	if sent, want := upstream.sent(), []string{"side", "personal"}; !slices.Equal(sent, want) {
		t.Errorf("the requests went out on %q, want %q: each in the pool the record keeps", sent, want)
	}
	if n := timesLogged(log, "level=WARN", "couldn't heal the config"); n != 1 {
		t.Errorf("the log says the config couldn't be healed %d times, want once\n%s", n, log)
	}
}

func TestAHealThatCantWriteThePoolsWritesTheIDsAloneIsToldOfOnceAndTriedAMinuteOn(t *testing.T) {
	log := logstest.Capture(t)
	stateDir := t.TempDir()
	// Every pool is fenced, so newcomer, in none, has none to go to.
	movedBothWays(t, stateDir, "/work/own")
	r, path := newWatchingPoolsRouter(t, stateDir, func(cfg *Config) { cfg.Formerly = formerlyOld })
	clock := &testClock{now: start}
	r.upkeep.heal.now = clock.read

	writeConfigFile(t, path, unpooledTOML("old-work", "old-personal", "old-side", "newcomer"))
	r.upkeep.look()
	if got, want := membersOf(t, path), map[string]string{"work": "", "personal": "", "side": "", "newcomer": ""}; !maps.Equal(got, want) {
		t.Fatalf("the config has the accounts in the pools %v, want %v: the ids written alone, as the pools can't be", got, want)
	}
	r.upkeep.look()
	if n := timesLogged(log, "level=INFO", "wrote the accounts' new ids back in the config"); n != 1 {
		t.Errorf("the log says the ids were written %d times, want once\n%s", n, log)
	}
	if n := timesLogged(log, "level=WARN", "couldn't heal the config"); n != 1 {
		t.Errorf("the log says the config couldn't be healed %d times, want once\n%s", n, log)
	}

	// The heal could be written now, but is tried only a minute on.
	writeConfigFile(t, path, unpooledTOML("work", "personal", "side"))
	r.upkeep.look()
	if got := membersOf(t, path); got["work"] != "" {
		t.Errorf("within a minute of the heal that failed, the config has the accounts in the pools %v, want none, not tried again yet", got)
	}
	clock.now = clock.now.Add(healRetry)
	r.upkeep.look()
	if got, want := membersOf(t, path), map[string]string{"work": defaultPool, "personal": acmePool, "side": defaultPool}; !maps.Equal(got, want) {
		t.Errorf("a minute on, the config has the accounts in the pools %v, want %v", got, want)
	}
}

func TestAConfigPutBackFromBeforeBothMovesIsHealedUnderTheNewIDsAndRoutedInItsPools(t *testing.T) {
	logstest.Capture(t)
	stateDir := t.TempDir()
	movedBothWays(t, stateDir)
	r, path := newWatchingPoolsRouter(t, stateDir, func(cfg *Config) { cfg.Formerly = formerlyOld })
	readWeeks(r, map[string]quota.Window{"personal": soonWeek, "side": laterWeek, "work": latestWeek})
	upstream := servingAll(served, served, served)
	r.proxy.transport = upstream

	writeConfigFile(t, path, unpooledTOML("old-work", "old-personal", "old-side"))
	r.upkeep.look()
	r.upkeep.look()
	defaults := routeIn(t, r, workToken, "one", defaultPool, nil)
	acmes := routeIn(t, r, personalToken, "two", acmePool, nil)

	if got, want := membersOf(t, path), map[string]string{"work": defaultPool, "personal": acmePool, "side": defaultPool}; !maps.Equal(got, want) {
		t.Errorf("healed, the config has the accounts in the pools %v, want %v, each by its new id", got, want)
	}
	if defaults.Code != http.StatusOK || acmes.Code != http.StatusOK {
		t.Errorf("Default's request was answered %d and Acme's %d, want 200 each", defaults.Code, acmes.Code)
	}
	if sent, want := upstream.sent(), []string{"side", "personal"}; !slices.Equal(sent, want) {
		t.Errorf("the requests went out on %q, want %q: each in its pool", sent, want)
	}
}

func TestARouterThatCantTellWhichPoolAnAccountIsInRoutesNothingSayingWhyTillItCan(t *testing.T) {
	log := logstest.Capture(t)
	stateDir := t.TempDir()
	writeFile(t, filepath.Join(stateDir, "pools.moved"), "")
	writeFile(t, identity.NewFile(stateDir).Path(), "not a record\n")
	path := filepath.Join(t.TempDir(), "config.toml")
	writeConfigFile(t, path, unpooledTOML("work", "personal", "side"))
	cfg := testConfig(at(start), &stubProber{}, poolTokens.Read)
	cfg.ConfigFile, cfg.StateDir = Watch(path), stateDir
	r := newTestRouterOf(t, cfg)
	readWeeks(r, map[string]quota.Window{"side": soonWeek, "personal": laterWeek, "work": latestWeek})
	upstream := servingAll(served, served, served)
	r.proxy.transport = upstream
	const why = "the config names no pools and the accounts record can't be read"

	r.upkeep.look()
	firsts := routeIn(t, r, workToken, "one", "", nil)
	acmes := routeIn(t, r, workToken, "two", acmePool, nil)
	r.upkeep.look()

	if sent := upstream.sent(); len(sent) != 0 {
		t.Errorf("the requests went out on %q, want none: which pool each account is in can't be told", sent)
	}
	for _, w := range []*httptest.ResponseRecorder{firsts, acmes} {
		if w.Code != http.StatusTooManyRequests || !strings.Contains(w.Body.String(), why) {
			t.Errorf("a request was answered %d, %s; want switchboard's 429 saying %s", w.Code, w.Body, why)
		}
	}
	if n := timesLogged(log, "level=WARN", "nothing is routed"); n != 1 {
		t.Errorf("the log says nothing is routed %d times, want once\n%s", n, log)
	}
	if health := r.Status().Router; health.Healthy || !strings.Contains(health.Reason, why) {
		t.Errorf("the status document says the router is %+v, want it unhealthy, saying %s", health, why)
	}
	// It's unhealthy but not down, so a launch still goes through it. It
	// reports pools, but none, as it routes for none.
	if h := healthOf(t, r); h.OK || !strings.Contains(h.Reason, why) || !h.ReportsPools || len(h.Pools) != 0 {
		t.Errorf("GET /health answers %+v, want it unhealthy, saying %s, reporting pools, none of them", h, why)
	}

	if err := os.Remove(identity.NewFile(stateDir).Path()); err != nil {
		t.Fatal(err)
	}
	if err := identity.NewFile(stateDir).Update(func(rec *identity.Record) error {
		*rec = recordOfThePools()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	r.upkeep.look()
	routeIn(t, r, workToken, "three", "", nil)
	routeIn(t, r, personalToken, "four", acmePool, nil)
	if sent, want := upstream.sent(), []string{"side", "personal"}; !slices.Equal(sent, want) {
		t.Errorf("once the record reads, the requests went out on %q, want %q: each in the pool it keeps", sent, want)
	}
	if health := r.Status().Router; !health.Healthy {
		t.Errorf("once the record reads, the status document says the router is %+v, want it healthy", health)
	}
}

func TestARouterStartedOnAConfigItCouldntHealKeepsAClientsAccountInItsPool(t *testing.T) {
	log := logstest.Capture(t)
	stateDir := t.TempDir()
	// Every pool is fenced, so side, in none, has none to go to, and the heal
	// at the start couldn't be written.
	err := identity.NewFile(stateDir).Update(func(r *identity.Record) error {
		r.Accounts = []identity.Entry{{ID: "work", Added: start, Pool: defaultPool}, {ID: "personal", Added: start, Pool: acmePool}}
		r.Pools = []identity.PoolEntry{
			{ID: defaultPool, Added: start, First: true, Here: true, Written: identity.PoolWritten{Label: "Default", Dirs: []string{"/work/own"}}},
			{ID: acmePool, Added: start, Here: true, Written: identity.PoolWritten{Label: "Acme", Dirs: []string{"/work/acme"}}},
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(stateDir, "pools.moved"), "")
	path := filepath.Join(t.TempDir(), "config.toml")
	writeConfigFile(t, path, unpooledTOML("work", "personal", "side"))
	cfg := testConfig(at(start), &stubProber{}, poolTokens.Read)
	cfg.ConfigFile, cfg.StateDir = Watch(path), stateDir
	cfg.Unhealed = errors.New("account side is in no pool the accounts record keeps")
	r := newTestRouterOf(t, cfg)
	readWeeks(r, map[string]quota.Window{"side": soonWeek, "personal": laterWeek, "work": latestWeek})
	upstream := servingAll(served, served, served)
	r.proxy.transport = upstream

	r.upkeep.look()
	routeIn(t, r, workToken, "one", "", nil)
	routeIn(t, r, personalToken, "two", acmePool, nil)

	if sent, want := upstream.sent(), []string{"work", "personal"}; !slices.Equal(sent, want) {
		t.Errorf("the requests went out on %q, want %q: the first's on work alone, Acme's on personal, side in no pool", sent, want)
	}
	if n := timesLogged(log, "level=WARN", "couldn't heal the config"); n != 1 {
		t.Errorf("the log says the config couldn't be healed %d times, want once, the heal as it started and the look's together\n%s", n, log)
	}
}

func TestTheHealAsTheRouterStartedIsSaidToBeTriedAgainOnlyWhereItIs(t *testing.T) {
	tests := []struct {
		name string
		// moved is whether the move to pools is done, and pooled whether the
		// config the router starts on names pools.
		moved, pooled bool
		retried       bool
	}{
		{name: "the move done, the config naming no pools: tried again each minute", moved: true, retried: true},
		{name: "the move done, the config naming pools", moved: true, pooled: true},
		{name: "before the move, the config naming no pools"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			log := logstest.Capture(t)
			stateDir := t.TempDir()
			if tt.moved {
				writeFile(t, filepath.Join(stateDir, "pools.moved"), "")
			}
			newWatchingPoolsRouter(t, stateDir, func(cfg *Config) {
				cfg.Unhealed = errors.New("write the accounts' new ids back: editing the config as text wouldn't make exactly the change meant")
				if !tt.pooled {
					cfg.Accounts, cfg.Pools = config.Accounts(testConfigured), nil
				}
			})

			if n := timesLogged(log, "level=WARN", "couldn't heal the config"); n != 1 {
				t.Errorf("the log says the config couldn't be healed %d times, want once\n%s", n, log)
			}
			if got := timesLogged(log, "level=WARN", "couldn't heal the config", "tried again each minute") == 1; got != tt.retried {
				t.Errorf("the log says the heal is tried again each minute: %v, want %v\n%s", got, tt.retried, log)
			}
		})
	}
}

func TestAHealThatFailsOnceTheConfigHadItsPoolsAgainIsToldOfAndTriedAtOnce(t *testing.T) {
	log := logstest.Capture(t)
	stateDir := t.TempDir()
	r, path := newWatchingPoolsRouter(t, stateDir)
	r.upkeep.heal.now = (&testClock{now: start}).read
	// Done, but no first pool is noted, so there's none to heal with.
	writeFile(t, filepath.Join(stateDir, "pools.moved"), "")
	unpooled := unpooledTOML("work", "personal", "side")

	writeConfigFile(t, path, unpooled)
	r.upkeep.look()
	writeConfigFile(t, path, poolsTOML(defaultPool, defaultTOML, acmeTOML))
	r.upkeep.look()
	writeConfigFile(t, path, unpooled)
	r.upkeep.look()

	if n := timesLogged(log, "level=WARN", "couldn't heal the config"); n != 2 {
		t.Errorf("the log says the config couldn't be healed %d times, want twice: tried again at once, and told of again, once it had its pools between\n%s", n, log)
	}
}

func TestTheAccountsRecordFollowsThePoolsLastFoundWhereTheConfigDoesntRead(t *testing.T) {
	logstest.Capture(t)
	r, path := newWatchingPoolsRouter(t, t.TempDir())
	const broken = "[[account]\n"

	writeConfigFile(t, path, broken)
	accounts, pools := r.upkeep.record.followed()
	if side, _ := accounts.ByID("side"); side.Pool != defaultPool || !identicalPools(pools, testPools) {
		t.Errorf("followed() = side in %q, %+v; want side in Default, and the pools the router started with", side.Pool, pools)
	}

	writeConfigFile(t, path, poolsTOML(acmePool, defaultTOML, acmeTOML))
	r.upkeep.look()
	writeConfigFile(t, path, broken)
	accounts, pools = r.upkeep.record.followed()
	if side, _ := accounts.ByID("side"); side.Pool != acmePool || !identicalPools(pools, testPools) {
		t.Errorf("followed() = side in %q, %+v; want side in Acme, and the pools, as upkeep last found the config making them", side.Pool, pools)
	}
}

func TestTheRouterTakesUpThePoolsTheMoveWritesAtOnce(t *testing.T) {
	logstest.Capture(t)
	stateDir := t.TempDir()
	path := filepath.Join(t.TempDir(), "config.toml")
	writeConfigFile(t, path, unpooledTOML("work", "personal", "side"))
	cfg := testConfig(at(start), &stubProber{}, poolTokens.Read)
	cfg.ConfigFile, cfg.StateDir = Watch(path), stateDir
	r := newTestRouterOf(t, cfg)

	if r.takeUpPools() {
		t.Error("takeUpPools() = true, want false: the config names no pools")
	}
	noteFirstPool(t, stateDir, defaultPool)
	writeConfigFile(t, path, poolsTOML(defaultPool, defaultTOML, acmeTOML))
	if !r.takeUpPools() {
		t.Fatal("takeUpPools() = false, want true: the config holds the pools")
	}
	if got := r.proxy.pools.current(); !identicalPools(got.pools, testPools) || got.first != defaultPool || !got.holds(acmePool, "personal") {
		t.Errorf("the router routes within %+v, first %q; want the config's pools, personal in Acme, Default first", got.pools, got.first)
	}
}

func TestALineOfARequestResolvedBeforeThePoolsWereTakenUpNamesThePoolItsIn(t *testing.T) {
	tests := []struct {
		name string
		pool string
		want string
	}{
		{name: "naming none: the first", want: defaultPool},
		{name: "naming Acme", pool: acmePool, want: acmePool},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logstest.Capture(t)
			r := newPoolsRouter(t, at(start), false)
			takingUp := func(req *http.Request) *http.Response {
				r.proxy.pools.follow(pooledAccounts(), testPools)
				return served(req)
			}
			r.proxy.transport = servingAll(takingUp, takingUp, takingUp)
			lines := keepingLedger(t, r)

			if w := routeIn(t, r, workToken, "one", tt.pool, nil); w.Code != http.StatusOK {
				t.Fatalf("answered %d, want 200", w.Code)
			}
			if got := poolsOf(lines()); !slices.Equal(got, []string{tt.want}) {
				t.Errorf("the ledger's lines name the pools %q, want one naming %q, the pools taken up as it was answered", got, tt.want)
			}
		})
	}
}
