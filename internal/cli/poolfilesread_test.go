package cli_test

import (
	"encoding/json"
	"log/slog"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/cli"
	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/identity"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/readings"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

const splitSession = "7c1d2e3f-0005-4a00-8000-000000000005"

func splitDeps(t *testing.T) cli.Deps {
	t.Helper()
	deps := pooledDeps(t, false)
	appendRequests(t, deps,
		ledger.Line{At: october(7, 11, 30, 0), Request: "s1", Session: splitSession, Account: "side", Pool: "b2n8"},
		ledger.Line{At: october(7, 11, 40, 0), Request: "s2", Session: splitSession, Account: "side", Pool: "b2n8"},
		ledger.Line{At: october(7, 11, 50, 0), Request: "s3", Session: splitSession, Account: "work", Pool: "q7mt"},
	)
	return deps
}

func loadedConfig(t *testing.T, deps cli.Deps) *config.Config {
	t.Helper()
	path, err := config.Path(deps.Getenv, deps.HomeDir)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path, deps.HomeDir)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func poolReadOf(t *testing.T, deps cli.Deps, id string) views.PoolRead {
	t.Helper()
	record := func() identity.Record { return identity.Record{} }
	return views.PoolRead{ID: id, First: "b2n8", PoolOf: status.AccountPools(loadedConfig(t, deps).Accounts, record)}
}

func dashboardsFollower(t *testing.T, deps cli.Deps) *ledger.Follower {
	t.Helper()
	cfg := loadedConfig(t, deps)
	first := ledger.FirstPool(func() string { return "b2n8" })
	return ledger.NewFollower(stateDir(t, deps), deps.Now, ledger.CapsOf(cfg.Accounts, claude.SharedWindows()), views.DigestVersion, slog.New(slog.DiscardHandler), first)
}

func dashboardsPage(t *testing.T, deps cli.Deps, pool, id string) map[string]any {
	t.Helper()
	now := deps.Now()
	read := views.ReadSession(poolReadOf(t, deps, pool).Ledger(dashboardsFollower(t, deps)), now, id)
	page, ok := views.SessionPageOf(id, views.PageSources{Unlisted: true, Read: read, Prices: ledger.Pricing, Keep: config.DefaultLedgerKeep, Now: now})
	if !ok {
		t.Fatalf("the dashboard has no page of %s in pool %s", status.ShortID(id), pool)
	}
	data, err := json.Marshal(page.Named(status.NamesOf(loadedConfig(t, deps).Accounts, nil)))
	if err != nil {
		t.Fatal(err)
	}
	return jsonObject(t, string(data))
}

func jsonObject(t *testing.T, text string) map[string]any {
	t.Helper()
	var object map[string]any
	if err := json.Unmarshal([]byte(text), &object); err != nil {
		t.Fatalf("%q isn't a JSON object: %v", text, err)
	}
	delete(object, "schema")
	return object
}

func TestASplitSessionsPageIsOfItsWorkInThePoolAlone(t *testing.T) {
	deps := splitDeps(t)
	for _, tt := range []struct {
		args     []string
		pool     string
		requests float64
	}{
		{args: []string{"--pool", "b2n8"}, pool: "b2n8", requests: 2},
		{args: []string{"--pool", "q7mt"}, pool: "q7mt", requests: 1},
		{pool: "q7mt", requests: 1},
	} {
		got := run(t, deps, append([]string{"sessions", splitSession, "--json"}, tt.args...)...)
		if got.code != 0 {
			t.Fatalf("switchboard sessions %s --json %s = %+v, want its page", status.ShortID(splitSession), strings.Join(tt.args, " "), got)
		}
		page, want := jsonObject(t, got.stdout), dashboardsPage(t, deps, tt.pool, splitSession)
		delete(page, "pool")
		delete(page, "pool_label")
		if !reflect.DeepEqual(page, want) {
			t.Errorf("switchboard sessions %s --json %s printed\n%v\nwant the dashboard's page in pool %s\n%v", status.ShortID(splitSession), strings.Join(tt.args, " "), page, tt.pool, want)
		}
		if totals, _ := page["totals"].(map[string]any); totals["requests"] != tt.requests {
			t.Errorf("switchboard sessions %s --json %s totals %v, want %v requests, those in pool %s alone", status.ShortID(splitSession), strings.Join(tt.args, " "), totals, tt.requests, tt.pool)
		}
	}
}

func digestedAsTheRouter(t *testing.T, deps cli.Deps) {
	t.Helper()
	quiet, state, now := slog.New(slog.DiscardHandler), stateDir(t, deps), deps.Now()
	caps := ledger.CapsOf(loadedConfig(t, deps).Accounts, claude.SharedWindows())
	l := ledger.Open(ledger.Dir(state), 400*24*time.Hour, deps.Now, ledger.HistoryIn(readings.Files(readings.Dir(state), quiet)), caps, quiet,
		ledger.Digesting(views.Digests{}), ledger.FirstPool(func() string { return "b2n8" }))
	l.SummariseEnded(now)
	l.DigestEnded(t.Context(), now)
	if found, _ := filepath.Glob(filepath.Join(ledger.Dir(state), "digest-2026-10-06*")); len(found) == 0 {
		t.Fatal("no digest of 6 October was written")
	}
}

func TestASplitSessionOnADigestedDayIsReadInItsPoolNowElseInThePoolNamed(t *testing.T) {
	deps := pooledDeps(t, false)
	appendRequests(t, deps,
		ledger.Line{At: october(6, 11, 30, 0), Request: "s1", Session: splitSession, Account: "side", Pool: "b2n8"},
		ledger.Line{At: october(6, 11, 40, 0), Request: "s2", Session: splitSession, Account: "side", Pool: "b2n8"},
		ledger.Line{At: october(6, 11, 50, 0), Request: "s3", Session: splitSession, Account: "work", Pool: "q7mt"},
	)
	digestedAsTheRouter(t, deps)
	for _, tt := range []struct {
		args     []string
		pool     string
		requests []string
	}{
		{args: []string{"--pool", "b2n8"}, pool: "b2n8", requests: []string{"s1", "s2"}},
		{args: []string{"--pool", "q7mt"}, pool: "q7mt", requests: []string{"s3"}},
		{pool: "q7mt", requests: []string{"s3"}},
	} {
		asked := strings.Join(tt.args, " ")
		got := run(t, deps, append([]string{"sessions", splitSession, "--json"}, tt.args...)...)
		if got.code != 0 {
			t.Fatalf("switchboard sessions %s --json %s = %+v, want its page", status.ShortID(splitSession), asked, got)
		}
		page, want := jsonObject(t, got.stdout), dashboardsPage(t, deps, tt.pool, splitSession)
		if page["pool"] != tt.pool {
			t.Errorf("switchboard sessions %s --json %s read pool %v, want %s", status.ShortID(splitSession), asked, page["pool"], tt.pool)
		}
		delete(page, "pool")
		delete(page, "pool_label")
		if !reflect.DeepEqual(page, want) {
			t.Errorf("switchboard sessions %s --json %s printed\n%v\nwant the dashboard's page in pool %s\n%v", status.ShortID(splitSession), asked, page, tt.pool, want)
		}
		got = run(t, deps, append([]string{"requests", "--session", splitSession, "--since", "2026-10-01", "--json"}, tt.args...)...)
		if requests := fieldsOf(t, got, "request"); got.code != 0 || !slices.Equal(requests, tt.requests) {
			t.Errorf("switchboard requests --session %s --since 2026-10-01 --json %s printed %q (%+v), want %q", status.ShortID(splitSession), asked, requests, got, tt.requests)
		}
	}
}

func TestASessionsPageNamesThePoolItsOf(t *testing.T) {
	deps := splitDeps(t)
	for _, tt := range []struct {
		session string
		args    []string
		id      string
		label   string
	}{
		{session: splitSession, id: "q7mt", label: "Acme"},
		{session: splitSession, args: []string{"--pool", "b2n8"}, id: "b2n8", label: "Default"},
		{session: sessionB, id: "q7mt", label: "Acme"},
		{session: sessionA, id: "b2n8", label: "Default"},
	} {
		asked := strings.Join(append([]string{status.ShortID(tt.session)}, tt.args...), " ")
		got := run(t, deps, append([]string{"sessions", tt.session, "--json"}, tt.args...)...)
		if page := jsonObject(t, got.stdout); got.code != 0 || page["pool"] != tt.id || page["pool_label"] != tt.label {
			t.Errorf("switchboard sessions %s --json gave the pool %v labelled %v (%+v), want %s labelled %s", asked, page["pool"], page["pool_label"], got, tt.id, tt.label)
		}
		got = run(t, deps, append([]string{"sessions", tt.session, "--pretty"}, tt.args...)...)
		if want := "pool " + tt.label + "\n\nsession "; got.code != 0 || !strings.HasPrefix(got.stdout, want) {
			t.Errorf("switchboard sessions %s --pretty printed\n%s\nwant it headed %q", asked, got.stdout, want)
		}
	}
}

func TestASessionWithNoWorkInThePoolNamedIsNotFoundThere(t *testing.T) {
	deps := pooledDeps(t, false)
	for _, id := range []string{sessionA, sessionC} {
		got := run(t, deps, "sessions", id, "--pool", "q7mt", "--json")
		want := "no session " + id + " in the ledger, or among the router's sessions in pool Acme"
		if got.code == 0 || got.stdout != "" || !strings.Contains(got.stderr, want) {
			t.Errorf("switchboard sessions %s --pool q7mt --json = %+v, want it refused, saying %q", status.ShortID(id), got, want)
		}
		if got := run(t, deps, "sessions", id, "--pool", "b2n8", "--json"); got.code != 0 || !strings.Contains(got.stdout, id) {
			t.Errorf("switchboard sessions %s --pool b2n8 --json = %+v, want its page in Default", status.ShortID(id), got)
		}
	}
}

func TestASplitSessionsRequestsAreThoseInItsPoolNowElseInThePoolNamed(t *testing.T) {
	deps := splitDeps(t)
	for _, tt := range []struct {
		args []string
		want []string
	}{
		{args: nil, want: []string{"s3"}},
		{args: []string{"--pool", "q7mt"}, want: []string{"s3"}},
		{args: []string{"--pool", "b2n8"}, want: []string{"s1", "s2"}},
		{args: []string{"--account", "side"}, want: nil},
		{args: []string{"--account", "work"}, want: []string{"s3"}},
	} {
		got := run(t, deps, append([]string{"requests", "--session", splitSession, "--json"}, tt.args...)...)
		if requests := fieldsOf(t, got, "request"); got.code != 0 || !slices.Equal(requests, tt.want) {
			t.Errorf("switchboard requests --session %s --json %s printed %q (%+v), want %q", status.ShortID(splitSession), strings.Join(tt.args, " "), requests, got, tt.want)
		}
	}
	got := run(t, deps, "requests", "--session", splitSession, "--pretty")
	if !strings.HasPrefix(got.stdout, "pool Acme\n\n") {
		t.Errorf("switchboard requests --session %s --pretty printed\n%s\nwant it to name the pool it read, Acme", status.ShortID(splitSession), got.stdout)
	}
}

func TestASplitSessionInAPoolNothingKeepsIsRefusedSayingSo(t *testing.T) {
	deps := pooledDeps(t, false)
	appendRequests(t, deps,
		ledger.Line{At: october(7, 11, 30, 0), Request: "u1", Session: splitSession, Account: "side", Pool: "b2n8"},
		ledger.Line{At: october(7, 11, 40, 0), Request: "u2", Session: splitSession, Account: "side", Pool: "x9z9"},
	)
	const want = `can't tell which pool to read: the newest request names pool "x9z9", which neither the config nor the accounts record keeps`
	for _, args := range [][]string{{"sessions", splitSession}, {"requests", "--session", splitSession}} {
		got := run(t, deps, append(args, "--json")...)
		if got.code == 0 || got.stdout != "" || !strings.Contains(got.stderr, want) || strings.Contains(got.stderr, "--pool") {
			t.Errorf("switchboard %s --json = %+v, want it refused, saying %q, and nothing of --pool", strings.Join(args, " "), got, want)
		}
	}
}

const acmeLaterConfig = `[[account]]
id    = "work"
label = "Work"
pool  = "q7mt"
plan  = "max"

[[account]]
id    = "side"
label = "Side"
pool  = "b2n8"

[[pool]]
id    = "b2n8"
label = "Default"

[[pool]]
id    = "q7mt"
label = "Acme"
dirs  = ["/work/acme"]
`

func TestHistoryOfAPoolCountsItsDaysFromItsFirstWork(t *testing.T) {
	deps := pooledDeps(t, false)
	path, err := config.Path(deps.Getenv, deps.HomeDir)
	if err != nil {
		t.Fatal(err)
	}
	writeStateFile(t, filepath.Dir(path), filepath.Base(path), []byte(acmeLaterConfig))
	appendRequests(t, deps, ledger.Line{At: time.Date(2026, 9, 28, 9, 0, 0, 0, time.Local), Request: "d0", Session: sessionC, Account: "side", Pool: "b2n8"})
	for day := 1; day <= 6; day++ {
		appendRequests(t, deps, ledger.Line{At: october(day, 9, 0, 0), Request: "d" + strconv.Itoa(day), Session: sessionC, Account: "side", Pool: "b2n8"})
	}
	got := run(t, deps, "history", "--pool", "q7mt", "--json")
	if got.code != 0 {
		t.Fatalf("switchboard history --pool q7mt --json = %+v", got)
	}
	printed := jsonObject(t, got.stdout)
	for _, first := range []struct{ block, key, want string }{
		{block: "days", key: "day", want: "2026-10-07"},
		{block: "tokens", key: "week", want: "2026-10-05"},
		{block: "months", key: "month", want: "2026-10"},
	} {
		if got := firstListed(printed[first.block], first.key); got != first.want {
			t.Errorf("switchboard history --pool q7mt --json lists its %s from %q, want from %q, the first holding Acme's first work", first.block, got, first.want)
		}
	}
	year, _ := printed["year"].(map[string]any)
	if got := firstListed(year["days"], "day"); got != "2026-10-07" {
		t.Errorf("switchboard history --pool q7mt --json lists its year from %q, want from Acme's first work, 2026-10-07", got)
	}
	tab, unbegun := dashboardsPast(t, deps, "q7mt", october(7, 0, 0, 0))
	for _, figures := range []struct {
		name string
		of   func(views.Past) any
	}{
		{name: "plans", of: pastPlans},
		{name: "months", of: pastMonths},
		{name: "tokens", of: pastTokens},
	} {
		want, before := asJSON(t, figures.of(tab)), asJSON(t, figures.of(unbegun))
		if reflect.DeepEqual(want, before) {
			t.Fatalf("the dashboard's %s are alike counted from Acme's first work and from the first day it shows, so they can't tell where it counted from", figures.name)
		}
		if !reflect.DeepEqual(printed[figures.name], want) {
			t.Errorf("switchboard history --pool q7mt --json gave the %s\n%v\nwant those counted from Acme's first work, 7 October, as the dashboard counts them\n%v", figures.name, printed[figures.name], want)
		}
	}
}

func dashboardsPast(t *testing.T, deps cli.Deps, pool string, want time.Time) (begun, unbegun views.Past) {
	t.Helper()
	cfg, now := loadedConfig(t, deps), deps.Now()
	read, follower := poolReadOf(t, deps, pool), dashboardsFollower(t, deps)
	first, err := read.Start(follower).FirstDay(now)
	began, _, err := ledger.Begins(first, err, now)
	if err != nil || !began.Equal(want) {
		t.Fatalf("pool %s's work begins %v, %v, as the dashboard reads it, want %v", pool, began, err, want)
	}
	from := views.YearFrom(0, now, cfg.WeekStarts)
	in := views.HistoryInput{
		From: from, Now: now, Prices: ledger.Pricing, Accounts: cfg.Accounts.InPool(pool),
		WeekStarts: cfg.WeekStarts, WeekWindow: claude.WeekWindow, Family: claude.Provider{}.Family,
	}
	unbegun = views.NewPast(in, read.Days(follower).Days(from))
	return unbegun.Begun(began), unbegun
}

func pastPlans(p views.Past) any {
	page := p.Accounts(views.LengthThirtyDays.Now())
	var plans []views.PlanCost
	for _, row := range page.Rows {
		plans = append(plans, row.Plan)
	}
	return append(plans, page.All.Plan)
}

func pastMonths(p views.Past) any {
	rows := p.Year(views.YearAsk{}).ByMonth
	months := make([]views.Month, len(rows))
	for i, r := range rows {
		months[i] = r.Month
	}
	return months
}

func pastTokens(p views.Past) any {
	periods := p.TokensOver(views.LengthTwelveWeeks.Now()).Periods
	weeks := make([]views.TokenWeek, 0, len(periods))
	for _, t := range slices.Backward(periods) {
		weeks = append(weeks, views.TokenWeek{Week: t.First, Tokens: t.Tokens, Worth: t.Worth, Against: t.Against, ByAccount: t.ByAccount, ByModel: t.ByModel,
			ByAsker: t.ByAsker, ByKind: t.ByKind})
	}
	return weeks
}

func firstListed(printed any, key string) string {
	rows, _ := printed.([]any)
	if len(rows) == 0 {
		return ""
	}
	value, _ := rows[0].(map[string]any)[key].(string)
	return value
}

func asJSON(t *testing.T, v any) any {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var decoded any
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatal(err)
	}
	return decoded
}
