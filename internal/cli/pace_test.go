package cli_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/leeovery/switchboard/internal/cli"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/readings"
	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/skill"
	"github.com/leeovery/switchboard/internal/status"
)

const (
	pacedBuild = "0b5c6f2e-7d41-4a3b-9c8e-1f2a3b4c5d6e"
	pacedDocs  = "0b5c9d33-1111-4a3b-9c8e-1f2a3b4c5d6e"
	pacedWeb   = "77aa88bb-2222-4a3b-9c8e-1f2a3b4c5d6e"
	pacedNotes = "88bb99cc-3333-4a3b-9c8e-1f2a3b4c5d6e"
	pacedIdle  = "99ccaadd-4444-4a3b-9c8e-1f2a3b4c5d6e"
)

// The pool uses 2.7% of an account an hour, a percent worth $2, and can take 2.2%.
func tooFast() status.Pace {
	return status.Pace{
		PoolID: "b2n8", PoolLabel: "Default", From: october(7, 12, 12, 0), To: october(7, 13, 12, 0),
		Used: 0.027, Recent: new(0.03), CanTake: 0.0222, Until: october(11, 1, 0, 0), PercentWorth: 2,
		Sessions: []status.PacedSession{
			{ID: pacedBuild, Name: "api-build", Used: 0.0095, Worth: 1.9, ComeTo: 0.0078, Main: 0.0015, Subagents: []status.PacedSubagent{
				{ID: "a51f03c2d4e5f6071", Used: 0.005, Worth: 1}, {ID: "b62a14d3e5f607182", Used: 0.003, Worth: 0.6},
			}},
			{ID: pacedDocs, Name: "docs-build", Used: 0.0073, Worth: 1.46, ComeTo: 0.006, Main: 0.0073},
			{ID: pacedWeb, Used: 0.004, Worth: 0.8, Untold: status.UntoldNew, Main: 0.004},
			{ID: pacedNotes, Name: "notes", Used: 0.0002, Worth: 0.04, Untold: status.UntoldSmall, Main: 0.0002},
			{ID: pacedIdle, Name: "idle", Untold: status.UntoldSmall},
		},
	}
}

func using(used float64) func(*status.Pace) {
	return func(p *status.Pace) { p.Used, p.Recent = used, new(used) }
}

// The last 20 minutes are down to 1.3% an hour, so the router asks for nothing.
func slowing(p *status.Pace) {
	p.Recent = new(0.013)
	p.Sessions[0].ComeTo, p.Sessions[1].ComeTo = 0, 0
}

func fromARouterWithoutRecent(p *status.Pace) {
	p.Recent = nil
}

// It uses 1.8% an hour, so each may go up by the same share.
func withRoom(p *status.Pace) {
	using(0.0182)(p)
	p.Sessions[0].ComeTo, p.Sessions[1].ComeTo = 0.0116, 0.0089
}

func withALighterOne(p *status.Pace) {
	p.Sessions[1].ComeTo, p.Sessions[1].Untold = 0, status.UntoldLighter
}

func tellingNone(p *status.Pace) {
	p.Told = new(false)
}

func ableToTakeNothing(p *status.Pace) {
	p.CanTake = 0
	for i := range p.Sessions {
		p.Sessions[i].ComeTo = 0
	}
}

func justStarted(p *status.Pace) {
	*p = status.Pace{PoolID: p.PoolID, PoolLabel: p.PoolLabel, CanTake: p.CanTake, Until: p.Until, Unknown: status.PaceStarting}
}

// A session's own part of an unknown use is unknown too.
func unknownUse(p *status.Pace) {
	p.Unknown, p.Used, p.Recent, p.PercentWorth = status.PaceTooLittleUse, 0, nil, 0
	for i := range p.Sessions {
		s := &p.Sessions[i]
		s.Used, s.Main, s.ComeTo, s.Untold = 0, 0, 0, ""
		for j := range s.Subagents {
			s.Subagents[j].Used = 0
		}
	}
}

func servePaces(t *testing.T, deps cli.Deps, byPool map[string]status.Pace) {
	t.Helper()
	serveRouter(t, router.SocketPath(stateDir(t, deps)), new(atomic.Int64), map[string]http.HandlerFunc{
		"GET /health": func(w http.ResponseWriter, _ *http.Request) {
			h := router.Health{OK: true, ReportsPools: true}
			for _, id := range []string{"b2n8", "q7mt"} {
				h.Pools = append(h.Pools, router.RoutedPool{ID: id})
			}
			_ = json.NewEncoder(w).Encode(h)
		},
		"GET /pace": func(w http.ResponseWriter, r *http.Request) {
			pool := r.URL.Query().Get(router.PoolQuery)
			if pool == "" {
				pool = "b2n8"
			}
			p, ok := byPool[pool]
			if !ok {
				p = status.Pace{PoolID: pool, Sessions: []status.PacedSession{}}
			}
			_ = json.NewEncoder(w).Encode(p)
		},
	})
}

func pacedText(t *testing.T, change func(*status.Pace), args ...string) string {
	t.Helper()
	deps := pooledDeps(t, false)
	p := tooFast()
	if change != nil {
		change(&p)
	}
	servePaces(t, deps, map[string]status.Pace{"b2n8": p})
	got := onATerminal.run(t, deps, append([]string{"pace"}, args...)...)
	if got.code != 0 || got.stderr != "" {
		t.Fatalf("switchboard pace %q = %+v, want it to succeed", args, got)
	}
	for line := range strings.Lines(got.stdout) {
		if cells := utf8.RuneCountInString(strings.TrimSuffix(line, "\n")); cells > 52 {
			t.Errorf("switchboard pace %q printed %q, %d wide, want 52 at most", args, line, cells)
		}
	}
	return got.stdout
}

const (
	pacedSessions = `
api-build   0.95 → 0.78  2 subagents
docs-build  0.73 → 0.60
77aa88bb    0.40         too new to be told
notes       0.02         too small to be told
`
	unadvisedSessions = `
api-build   0.95  2 subagents
docs-build  0.73
77aa88bb    0.40  too new to be told
notes       0.02  too small to be told
`
	pacedWorths = `
api-build   $1.90  2 subagents
docs-build  $1.46
77aa88bb    $0.80
notes       $0.04
`
)

func TestPaceShowsHowThePoolStandsAndWhatEachSessionIsToComeTo(t *testing.T) {
	tests := []struct {
		name   string
		change func(*status.Pace)
		want   string
	}{
		{name: "too fast", want: `pool Default · last hour

using        2.70% of an account an hour
can take     2.22%, until more comes back Sun 01:00
ease off     to 82% of what's used, biggest first
` + pacedSessions},
		{name: "too fast, with a long-running session others use more than", change: withALighterOne, want: `pool Default · last hour

using        2.70% of an account an hour
can take     2.22%, until more comes back Sun 01:00
ease off     to 82% of what's used, biggest first

api-build   0.95 → 0.78  2 subagents
docs-build  0.73         others use more
77aa88bb    0.40         too new to be told
notes       0.02         too small to be told
`},
		{name: "too fast, with telling off", change: tellingNone, want: `pool Default · last hour

using        2.70% of an account an hour
can take     2.22%, until more comes back Sun 01:00
ease off     to 82% of what's used, biggest first
telling      off in the config: no session is told
` + pacedSessions},
		{name: "with room", change: withRoom, want: `pool Default · last hour

using        1.82% of an account an hour
can take     2.22%, until more comes back Sun 01:00
room for     22% more

api-build   0.95 → 1.16  2 subagents
docs-build  0.73 → 0.89
77aa88bb    0.40         too new to be told
notes       0.02         too small to be told
`},
		{name: "slowing", change: slowing, want: `pool Default · last hour

using        2.70% of an account an hour
can take     2.22%, until more comes back Sun 01:00
slowing      1.30% an hour in the last 20 minutes
` + unadvisedSessions},
		{name: "too fast, from a router that gives no recent use", change: fromARouterWithoutRecent, want: `pool Default · last hour

using        2.70% of an account an hour
can take     2.22%, until more comes back Sun 01:00
ease off     to 82% of what's used, biggest first
` + pacedSessions},
		{name: "too fast by less than a tenth of a percent", change: func(p *status.Pace) { using(0.0102)(p); p.CanTake = 0.0096 }, want: `pool Default · last hour

using        1.02% of an account an hour
can take     0.96%, until more comes back Sun 01:00
ease off     to 94% of what's used, biggest first
` + pacedSessions},
		{name: "4% over", change: using(0.0231), want: `pool Default · last hour

using        2.31% of an account an hour
can take     2.22%, until more comes back Sun 01:00
on pace
` + unadvisedSessions},
		{name: "with no top-up it's tight for", change: func(p *status.Pace) { p.Until = time.Time{} }, want: `pool Default · last hour

using        2.70% of an account an hour
can take     2.22%
ease off     to 82% of what's used, biggest first
` + pacedSessions},
		{name: "able to take nothing", change: ableToTakeNothing, want: `pool Default · last hour

using        2.70% of an account an hour
can take     nothing until more comes back Sun 01:00
` + unadvisedSessions},
		{name: "with nothing used", change: func(p *status.Pace) { p.Used, p.Recent, p.Sessions = 0, new(0.0), nil }, want: `pool Default · last hour

using        0.00% of an account an hour
can take     2.22%, until more comes back Sun 01:00
room for     all of it
`},
		{name: "used too little to measure by", change: unknownUse, want: `pool Default · last hour

using        not known yet
can take     2.22% of an account an hour
until        more comes back Sun 01:00

Too little was used in the last day to measure by.
What's below is worth at API prices.
` + pacedWorths},
		{name: "with the router just started", change: justStarted, want: `pool Default · last hour

using        not known yet
can take     2.22% of an account an hour
until        more comes back Sun 01:00

The router started a moment ago, and is still
reading what was used before.
`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := pacedText(t, tt.change); got != tt.want {
				t.Errorf("switchboard pace printed\n%s\nwant\n%s", got, tt.want)
			}
		})
	}
}

func TestPaceCutsALongNameToKeepARowToAPhonesWidth(t *testing.T) {
	got := pacedText(t, func(p *status.Pace) { p.Sessions[0].Name = strings.Repeat("build-", 20) })
	if want := "build-build-build  0.95 → 0.78  2 subagents"; !strings.Contains(got, want) {
		t.Errorf("switchboard pace printed\n%s\nwant it to hold %q", got, want)
	}
}

func TestPaceOfASessionShowsItsPartsTheBiggestFirst(t *testing.T) {
	const parts = `
a51f03c2  0.50
b62a14d3  0.30
main      0.15
`
	tests := []struct {
		name, session string
		change        func(*status.Pace)
		want          string
	}{
		{name: "too fast, by the 8 characters the hook gives", session: "0b5c6f2e", want: `
session      api-build
using        0.95% of an account an hour
ease off     to 0.78%
` + parts},
		{name: "with room", session: "0b5c6", change: withRoom, want: `
session      api-build
using        0.95% of an account an hour
room to      go up to 1.16%
` + parts},
		{name: "on pace", session: pacedBuild, change: using(0.022), want: `
session      api-build
using        0.95% of an account an hour
on pace
` + parts},
		{name: "slowing", session: pacedBuild, change: slowing, want: `
session      api-build
using        0.95% of an account an hour
slowing      the pool, in the last 20 minutes
` + parts},
		{name: "too new, with the pool slowing", session: "77", change: slowing, want: `
session      77aa88bb
using        0.40% of an account an hour
too new to be told

main  0.40
`},
		{name: "with nothing to take", session: "0b5c6", change: ableToTakeNothing, want: `
session      api-build
using        0.95% of an account an hour
can take     nothing until more comes back Sun 01:00
` + parts},
		{name: "too fast, with others using more", session: "0b5c9", change: withALighterOne, want: `
session      docs-build
using        0.73% of an account an hour
others use more, so not asked

main  0.73
`},
		{name: "too fast, with telling off", session: "0b5c6f2e", change: tellingNone, want: `
session      api-build
using        0.95% of an account an hour
ease off     to 0.78%
telling      off in the config: no session is told
` + parts},
		{name: "too new", session: "77", want: `
session      77aa88bb
using        0.40% of an account an hour
too new to be told

main  0.40
`},
		{name: "idle for the last hour", session: "99", want: `
session      idle
using        0.00% of an account an hour
too small to be told
`},
		{name: "with the use unknown", session: "0b5c6f2e", change: unknownUse, want: `
session      api-build
used         $1.90

Too little was used in the last day to measure by.
What's below is worth at API prices.

a51f03c2  $1.00
b62a14d3  $0.60
main      $0.30
`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got, want := pacedText(t, tt.change, "--session", tt.session), "pool Default · last hour\n"+tt.want; got != want {
				t.Errorf("switchboard pace --session %s printed\n%s\nwant\n%s", tt.session, got, want)
			}
		})
	}
}

func TestPaceSaysHowMuchRoomANearlyIdlePoolHas(t *testing.T) {
	for _, tt := range []struct {
		used float64
		want string
	}{
		{used: 0.0112, want: "98% more"},
		{used: 0.0111, want: "twice as much"},
		{used: 0.0074, want: "3 times as much"},
		{used: 0.00223, want: "9 times as much"},
		{used: 0.00222, want: "over 10 times as much"},
		{used: 0.00015, want: "over 10 times as much"},
	} {
		t.Run(tt.want, func(t *testing.T) {
			got := pacedText(t, using(tt.used))
			if want := "room for     " + tt.want + "\n"; !strings.Contains(got, want) {
				t.Errorf("switchboard pace, using %v of 0.0222, printed\n%s\nwant it to hold %q", tt.used, got, want)
			}
		})
	}
}

func TestPaceOfASessionSaysTheRouterIsStillStartingAsThePoolsDoes(t *testing.T) {
	whole := pacedText(t, justStarted)
	if got := pacedText(t, justStarted, "--session", "0b5c6f2e"); got != whole {
		t.Errorf("switchboard pace --session 0b5c6f2e, the router just started, printed\n%s\nwant what switchboard pace does\n%s", got, whole)
	}
	if doc := pacedDocument(t, justStarted, "--session", "0b5c6f2e"); doc.Unknown != "starting" || len(doc.Sessions) != 0 {
		t.Errorf("switchboard pace --session 0b5c6f2e, the router just started, printed %+v, want it unknown, as starting, with no session", doc)
	}
}

func TestPaceRefusesASessionItCantTell(t *testing.T) {
	deps := pooledDeps(t, false)
	servePaces(t, deps, map[string]status.Pace{"b2n8": tooFast()})
	for given, want := range map[string]string{
		"0b5c": "Error: session 0b5c could be any of these, so give more of its id:\n  " + pacedBuild + "\n  " + pacedDocs + "\n",
		"ffff": "Error: no session ffff used anything lately: switchboard pace lists those that did, and --since reaches further back\n",
	} {
		t.Run(given, func(t *testing.T) {
			if got, want := run(t, deps, "pace", "--session", given), (result{stderr: want, code: 1}); got != want {
				t.Errorf("switchboard pace --session %s = %+v, want %+v", given, got, want)
			}
		})
	}
}

func TestPaceSinceSaysASessionUsedNothingInTheSpan(t *testing.T) {
	want := result{stderr: "Error: no session 77aa used anything since then: an earlier --since reaches further back\n", code: 1}
	if got := run(t, spentSince(t, 0.16, nil), "pace", "--session", "77aa", "--since", "3h", "--pool", "b2n8"); got != want {
		t.Errorf("switchboard pace --session 77aa --since 3h = %+v, want %+v", got, want)
	}
}

// The hook's line gives no pool, so a session in a fenced one has to be found.
func TestPaceFindsASessionInWhateverPoolItsIn(t *testing.T) {
	deps := pooledDeps(t, false)
	acme := tooFast()
	acme.PoolID, acme.PoolLabel, acme.Sessions = "q7mt", "Acme", acme.Sessions[:1]
	other := tooFast()
	other.Sessions = other.Sessions[1:]
	servePaces(t, deps, map[string]status.Pace{"b2n8": other, "q7mt": acme})

	for _, args := range [][]string{{"pace", "--session", "0b5c6f2e"}, {"pace", "--session", "0b5c6f2e", "--pool", "q7mt"}} {
		got := onATerminal.run(t, deps, args...)
		if want := "pool Acme · last hour\n\nsession      api-build\n"; !strings.HasPrefix(got.stdout, want) {
			t.Errorf("switchboard %q = %+v, want it to start %q", args, got, want)
		}
	}
	if got := run(t, deps, "pace", "--session", "0b5c6f2e", "--pool", "b2n8"); got.code != 1 {
		t.Errorf("switchboard pace --session 0b5c6f2e --pool b2n8 = %+v, want it refused, as the session isn't in that pool", got)
	}
}

type pacedJSON struct {
	Schema       int                `json:"schema"`
	Pool         string             `json:"pool"`
	PoolLabel    string             `json:"pool_label"`
	From         time.Time          `json:"from"`
	To           time.Time          `json:"to"`
	Unknown      string             `json:"unknown"`
	Used         *float64           `json:"used"`
	Recent       *float64           `json:"recent"`
	CanTake      float64            `json:"can_take"`
	Until        time.Time          `json:"until"`
	Advice       string             `json:"advice"`
	Scale        float64            `json:"scale"`
	PercentWorth float64            `json:"percent_worth"`
	Told         *bool              `json:"told"`
	Sessions     []pacedSessionJSON `json:"sessions"`
}

type pacedSessionJSON struct {
	Session   string         `json:"session"`
	Name      string         `json:"name"`
	Used      float64        `json:"used"`
	Worth     float64        `json:"worth"`
	ComeTo    *float64       `json:"come_to"`
	Untold    string         `json:"untold"`
	Main      paceUseJSON    `json:"main"`
	Subagents []subagentJSON `json:"subagents"`
}

type paceUseJSON struct {
	Used  float64 `json:"used"`
	Worth float64 `json:"worth"`
}

type subagentJSON struct {
	ID string `json:"id"`
	paceUseJSON
}

func pacedDocument(t *testing.T, change func(*status.Pace), args ...string) pacedJSON {
	t.Helper()
	deps := pooledDeps(t, false)
	p := tooFast()
	if change != nil {
		change(&p)
	}
	servePaces(t, deps, map[string]status.Pace{"b2n8": p})
	return pacedDocumentFrom(t, deps, args...)
}

func pacedDocumentFrom(t *testing.T, deps cli.Deps, args ...string) pacedJSON {
	t.Helper()
	got := run(t, deps, append([]string{"pace"}, args...)...)
	var doc pacedJSON
	if err := json.Unmarshal([]byte(got.stdout), &doc); got.code != 0 || err != nil {
		t.Fatalf("switchboard pace %q = %+v, want JSON (%v)", args, got, err)
	}
	holdsSchemaFirst(t, got.stdout)
	return doc
}

func TestPaceGivesTheSameFiguresAsJSON(t *testing.T) {
	doc := pacedDocument(t, nil)

	if doc.Pool != "b2n8" || doc.PoolLabel != "Default" || doc.Used == nil || *doc.Used != 0.027 || doc.Recent == nil || *doc.Recent != 0.03 || doc.CanTake != 0.0222 || doc.PercentWorth != 2 ||
		!doc.Until.Equal(october(11, 1, 0, 0)) || !doc.From.Equal(october(7, 12, 12, 0)) || !doc.To.Equal(october(7, 13, 12, 0)) {
		t.Errorf("switchboard pace printed %+v, want the router's figures", doc)
	}
	if want := doc.CanTake / *doc.Used; doc.Advice != "ease" || doc.Scale != want {
		t.Errorf("switchboard pace printed advice %q and scale %v, want ease and %v", doc.Advice, doc.Scale, want)
	}
	var ids []string
	for _, s := range doc.Sessions {
		ids = append(ids, s.Session)
	}
	if want := []string{pacedBuild, pacedDocs, pacedWeb, pacedNotes}; !slices.Equal(ids, want) {
		t.Fatalf("switchboard pace printed the sessions %q, want each that used anything, by its whole id, %q", ids, want)
	}
	build, web := doc.Sessions[0], doc.Sessions[2]
	if build.ComeTo == nil || *build.ComeTo != 0.0078 || build.Main != (paceUseJSON{Used: 0.0015, Worth: 0.3}) || len(build.Subagents) != 2 || build.Subagents[0].ID != "a51f03c2d4e5f6071" {
		t.Errorf("switchboard pace printed %+v, want what it's to come to, and its parts by their whole ids", build)
	}
	if web.ComeTo != nil || web.Untold != "new" {
		t.Errorf("switchboard pace printed %+v, want it untold as new, with nothing to come to", web)
	}
}

func TestPaceSaysInJSONWhichSessionIsLighterAndThatNoneIsTold(t *testing.T) {
	doc := pacedDocument(t, withALighterOne)
	if docs := doc.Sessions[1]; docs.Untold != "lighter" || docs.ComeTo != nil {
		t.Errorf("switchboard pace printed %+v, want docs-build untold as lighter, with nothing to come to", docs)
	}
	if doc.Told != nil {
		t.Errorf("switchboard pace printed told %t, want it left out while sessions are told", *doc.Told)
	}

	off := pacedDocument(t, tellingNone)
	if off.Told == nil || *off.Told {
		t.Errorf("switchboard pace printed told %v with telling off, want false", off.Told)
	}
	if off.Advice != "ease" || off.Sessions[0].ComeTo == nil {
		t.Errorf("switchboard pace printed %+v with telling off, want the figures all the same", off)
	}
}

func TestPaceGivesNoAdviceAsJSONWhereTheTextHasNoArrow(t *testing.T) {
	for name, change := range map[string]func(*status.Pace){"on pace": using(0.022), "slowing": slowing, "unknown": unknownUse} {
		t.Run(name, func(t *testing.T) {
			doc := pacedDocument(t, change)
			if doc.Advice != "" || doc.Scale != 0 || slices.ContainsFunc(doc.Sessions, func(s pacedSessionJSON) bool { return s.ComeTo != nil }) {
				t.Errorf("switchboard pace printed %+v, want no advice, scale or come_to", doc)
			}
			if known := doc.Unknown == ""; known != (doc.Used != nil) {
				t.Errorf("switchboard pace printed used %v and unknown %q, want one or the other", doc.Used, doc.Unknown)
			}
			if (doc.Recent == nil) != (doc.Used == nil) {
				t.Errorf("switchboard pace printed used %v and recent %v, want both or neither", doc.Used, doc.Recent)
			}
		})
	}
}

func TestPaceOfASessionAsJSONHoldsItAlone(t *testing.T) {
	doc := pacedDocument(t, nil, "--session", "0b5c9")
	if len(doc.Sessions) != 1 || doc.Sessions[0].Session != pacedDocs || doc.Used == nil || *doc.Used != 0.027 {
		t.Errorf("switchboard pace --session printed %+v, want the pool's figures and docs-build alone", doc)
	}
}

func TestPaceNeedsARouterThatCanSayIt(t *testing.T) {
	t.Run("not running", func(t *testing.T) {
		for _, args := range [][]string{{"pace"}, {"pace", "--session", "0b5c"}, {"pace", "--since", "3h"}} {
			if got, want := run(t, pooledDeps(t, false), args...), (result{stderr: routerDown, code: 1}); got != want {
				t.Errorf("switchboard %q = %+v, want %+v", args, got, want)
			}
		}
	})
	t.Run("from before it", func(t *testing.T) {
		deps := pooledDeps(t, false)
		serveRouter(t, router.SocketPath(stateDir(t, deps)), new(atomic.Int64), nil)
		want := result{stderr: "Error: the router can't say the pool's pace, as it started before switchboard could: restart it with switchboard service restart\n", code: 1}
		if got := run(t, deps, "pace"); got != want {
			t.Errorf("switchboard pace = %+v, want %+v", got, want)
		}
	})
}

func TestPaceReadsARouterThatHasRoutedTooLittleToMeasureBy(t *testing.T) {
	srv := newServeSetup(t, fakeClaudeAPI(t), nil)
	srv.start(t)
	srv.route(t, sessionOne, "claude-haiku-4-5-20251001")

	doc := pacedDocumentFrom(t, srv.deps)

	if doc.Unknown == "" || doc.Used != nil || doc.Advice != "" {
		t.Errorf("switchboard pace printed %+v, want the use unknown, saying why, and no advice", doc)
	}
}

// Opus 5.5 is $20 a million tokens out.
func spentLine(id, session, subagent string, dollars int, at time.Time) ledger.Line {
	return ledger.Line{
		At: at, Request: id, Kind: ledger.KindMessage, Session: session, Model: "claude-opus-5-5", Account: "side", Pool: "b2n8", Reason: "sticky",
		Status: 200, Attempts: 1, TotalMS: 100, AgentID: subagent,
		Usage: json.RawMessage(fmt.Sprintf(`{"output_tokens":%d}`, dollars*50_000)),
	}
}

func weekAt(at time.Time, used float64) readings.Reading {
	return readings.Reading{At: at, Account: "side", Key: "7d", Utilization: used, ResetsAt: october(12, 10, 0, 0), Status: quota.StatusAllowed}
}

// api-build spent $12 in the last 4 hours, $8 of it by a subagent, and docs-build $4. The week rose by
// risen since a reading from before them.
func spentSince(t *testing.T, risen float64, change func(*status.Pace)) cli.Deps {
	t.Helper()
	deps := pooledDeps(t, false)
	state := stateDir(t, deps)
	build := spentLine("s2", pacedBuild, "", 4, october(7, 10, 0, 0))
	build.Name = "api-build"
	elsewhere := spentLine("s5", pacedWeb, "", 40, october(7, 11, 0, 0))
	elsewhere.Pool, elsewhere.Account = "q7mt", "work"
	fileDay(t, state,
		spentLine("s1", pacedNotes, "", 100, october(7, 8, 0, 0)),
		build,
		spentLine("s3", pacedBuild, "a51f03c2d4e5f6071", 8, october(7, 11, 0, 0)),
		spentLine("s4", pacedDocs, "", 4, october(7, 12, 0, 0)),
		elsewhere,
	)
	acme := weekAt(october(7, 12, 30, 0), 0.9)
	acme.Account = "work"
	writeReadings(t, readings.Dir(state), weekAt(october(6, 9, 0, 0), 0.1), weekAt(october(7, 8, 30, 0), 0.4), weekAt(october(7, 12, 30, 0), 0.4+risen), acme)
	p := tooFast()
	if change != nil {
		change(&p)
	}
	servePaces(t, deps, map[string]status.Pace{"b2n8": p})
	return deps
}

func TestPaceSinceMeasuresByWhatTheSpansOwnRisesWereWorth(t *testing.T) {
	const span = `pool Default · since 09:12

`
	tests := []struct {
		name   string
		risen  float64
		change func(*status.Pace)
		want   string
	}{
		{name: "ten points or more: $16 took 16 of them over 4 hours", risen: 0.16, want: span + `using        4.00% of an account an hour
can take     2.22%, until more comes back Sun 01:00

api-build  3.00  1 subagent
0b5c9d33   1.00
`},
		{name: "fewer: $16 at the router's $2 a point", risen: 0.09, want: span + `using        2.00% of an account an hour
can take     2.22%, until more comes back Sun 01:00

api-build  1.50  1 subagent
0b5c9d33   0.50
`},
		{name: "ten points or more, where the router can't measure", risen: 0.16, change: unknownUse, want: span + `using        4.00% of an account an hour
can take     2.22%, until more comes back Sun 01:00

api-build  3.00  1 subagent
0b5c9d33   1.00
`},
		{name: "fewer, where the router can't measure", risen: 0.09, change: unknownUse, want: span + `using        not known yet
can take     2.22% of an account an hour
until        more comes back Sun 01:00

Too little was used in the last day to measure by.
What's below is worth at API prices.

api-build  $12.00  1 subagent
0b5c9d33   $4.00
`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got, want := onATerminal.run(t, spentSince(t, tt.risen, tt.change), "pace", "--since", "4h"), (result{stdout: tt.want}); got != want {
				t.Errorf("switchboard pace --since 4h = %+v, want %+v", got, want)
			}
		})
	}
}

func TestPaceSinceOfASessionSplitsItOverTheSpan(t *testing.T) {
	doc := pacedDocumentFrom(t, spentSince(t, 0.16, nil), "--since", "09:12", "--session", "0b5c6f2e")
	if doc.Recent != nil {
		t.Errorf("switchboard pace --since 09:12 printed recent %v, want it left out", *doc.Recent)
	}
	if doc.Advice != "" || len(doc.Sessions) != 1 || doc.Sessions[0].Main.Worth != 4 || len(doc.Sessions[0].Subagents) != 1 || doc.Sessions[0].Subagents[0].Worth != 8 {
		t.Errorf("switchboard pace --since 09:12 --session 0b5c6f2e printed %+v, want api-build's $4 of its own and $8 of its subagent, and no advice", doc)
	}
}

// Counted from the day's midnight, the use would read less than half what it was.
func TestPaceSinceBeginsNoEarlierThanThePoolsFirstRequest(t *testing.T) {
	for since, want := range map[string]time.Time{"30d": october(7, 8, 0, 0), "05:00": october(7, 8, 0, 0), "09:12": october(7, 9, 12, 0)} {
		t.Run(since, func(t *testing.T) {
			if doc := pacedDocumentFrom(t, spentSince(t, 0.16, nil), "--since", since); !doc.From.Equal(want) {
				t.Errorf("switchboard pace --since %s printed from %v, want %v, as the pool's first request came at 08:00", since, doc.From, want)
			}
		})
	}
}

func TestPaceSinceRefusesAnHourOrLess(t *testing.T) {
	deps := pooledDeps(t, false)
	servePaces(t, deps, map[string]status.Pace{"b2n8": tooFast()})
	want := result{stderr: "Error: --since must reach back over an hour, as the pace is measured over an hour at least: leave it out for the last hour's\n", code: 1}
	for _, since := range []string{"1h", "30m"} {
		if got := run(t, deps, "pace", "--since", since); got != want {
			t.Errorf("switchboard pace --since %s = %+v, want %+v", since, got, want)
		}
	}
}

func TestTheGuideNamesOnlyCommandsAndFlagsThereAre(t *testing.T) {
	root := cli.NewRootCommand(testDeps(nil, t.TempDir()))
	for _, told := range regexp.MustCompile("`switchboard ([a-z][^`]*)`").FindAllStringSubmatch(strings.Join(strings.Fields(skill.Guide()), " "), -1) {
		t.Run(told[1], func(t *testing.T) {
			cmd, rest, err := root.Find(strings.Fields(told[1]))
			if err != nil || cmd == root {
				t.Fatalf("the guide has Claude run switchboard %s, which there's no command for (%v)", told[1], err)
			}
			for _, arg := range rest {
				if name, long := strings.CutPrefix(arg, "--"); long && name != "help" && cmd.Flags().Lookup(name) == nil && cmd.InheritedFlags().Lookup(name) == nil {
					t.Errorf("the guide has Claude run switchboard %s, but %s takes no %s", told[1], cmd.CommandPath(), arg)
				}
			}
		})
	}
	if !strings.Contains(skill.Guide(), "`switchboard pace") {
		t.Error("the guide doesn't name switchboard pace")
	}
}
