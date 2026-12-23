package views_test

import (
	"go/types"
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/switchboard/internal/sourcecheck"
)

// A drawing package must not work out a fact of the ledger's lines, the
// router's events or sessions, or the request stream: views owns each rule two
// views share.

var drawingPackages = []string{
	"internal/cli",
	"internal/dashboard",
	"internal/dashboard/watch",
}

// readersAllowed may read raw data. The list only shrinks.
var readersAllowed = []string{
	// These turn raw data into what views read, or pass it through as JSON.
	"internal/dashboard/watch/traffic.go",
	"internal/dashboard/watch/stream.go:joined",
	"internal/dashboard/watch/stream.go:Model.numbering",
	"internal/cli/requests.go:writeLines",
	"internal/cli/events.go:eventsJSON.follow",
}

// callsAllowed take raw data but are safe to call. The list only shrinks.
var callsAllowed = []string{
	// The status verb's text, and the account a session's last model goes to.
	"status.Moment.Text", "status.Session.AccountID",
}

var (
	rawTypes = []string{
		"events.Held", "events.Line",
		"ledger.AccountDay", "ledger.Answer", "ledger.AskerDay", "ledger.Held", "ledger.Hints", "ledger.Line", "ledger.ModelDay",
		"ledger.PoolDay", "ledger.Priced", "ledger.PricedAsker", "ledger.PricedModel", "ledger.Reply", "ledger.Shape", "ledger.Spend", "ledger.Summary", "ledger.Tried",
		"ledger.Work",
		"quota.Tokens",
		"readings.Reading",
		"router.StreamEvent",
		"status.Assignment", "status.Event", "status.Session",
	}
	readsRaw = []string{
		"claude.LimitStatus", "claude.LimitWindows", "claude.WindowsRead",
		"claude.KeptWindows", "claude.WindowsReadOf",
		"ledger.Answered", "ledger.Ending.Failed", "ledger.Line.Upstream",
		"ledger.Reply.CacheLife", "ledger.Reply.Tokens", "ledger.Spend.CacheLife", "ledger.Spend.Tokens", "ledger.SpendOf", "ledger.Spent.Add",
		"ledger.Spent.AddCacheWrites",
		"ledger.Table.CacheWrite", "ledger.Table.CacheWriteSpend", "ledger.Table.Costs", "ledger.Table.Priced", "ledger.Table.Request", "ledger.Table.Rewrite",
		"ledger.Table.RewriteSpend", "ledger.Table.SamePrices", "ledger.Table.Summed", "ledger.Table.SummedSpend", "ledger.Table.SummedSpent",
		"ledger.Table.Worth",
		"status.ProjectOf", "status.Projects.Of", "claude.ScratchpadSlug", "claude.SlugDir", "claude.Slug",
	}
	absorbed = map[string]string{
		"prose.When":                         "prose.Dated",
		"status.ShortID":                     "status.ShownID",
		"claude.WindowLabel":                 "status.NameOfKey",
		"prose.Minutes":                      "views.Turn.Took",
		"prose.Stint":                        "views.SessionPage.Stays",
		"status.SessionWords":                "views.SessionPage.Where",
		"status.ShortWords":                  "views.SessionPage.Where",
		"status.MovedFrom":                   "views.SessionPage.Where",
		"status.MovedNothing":                "views.SessionPage.Where",
		"prose.Later":                        "views.SessionPage.Where",
		"status.EventWords":                  "views.SessionMove.Said",
		"prose.Hours":                        "views.Story.Columns",
		"views.AccountTotals.LeftAtReset":    "views.AccountsRow.WeekLeft",
		"views.AccountTotals.RanOut":         "views.AccountsRow.RanOutOn",
		"views.AccountsRow.RanOut":           "views.AccountsRow.RanOutOn",
		"status.Moment.Then":                 "views.Lanes.Look",
		"status.Moment.Told":                 "views.Lanes.Look",
		"views.AccountTotals.Limits":         "views.AccountTotals' LimitCount and LimitsHit",
		"views.Month.Limits":                 "views.Month.LimitCount",
		"quota.Sort":                         "status.CompareWindows",
		"quota.Compare":                      "status.CompareWindows",
		"quota.CompareKeys":                  "status.CompareWindows",
		"score.Policy.IsShared":              "status.Moment.Listed",
		"score.Policy.Shared":                "status.Moment's Listed and SharedWindows",
		"views.AccountTotals.MinutesAtCap":   "views.AccountTotals.AtCapOrLimit",
		"views.AccountTotals.MinutesAtLimit": "views.AccountTotals.AtCapOrLimit",
		"status.ProjectNames":                "views.ProjectsPage",
		"views.DaySession.Uses":              "views.ProjectsPage",
		"views.DaySession.FirstRequest":      "views.PeriodSession",
		"views.DaySession.LastRequest":       "views.PeriodSession",
		"views.Length.Name":                  "views.Dial.Name",
		"views.Length.Title":                 "views.Dial.Title",
		"views.Length.Within":                "views.Dial.Within",
		"prose.DaysAt":                       "views.Dial.When",
		"views.RunningOn":                    "views.RunningIn",
		"views.LimitHit":                     "views.AccountsPage.LimitHitOver",
		"views.LimitHitOfTheLast":            "views.AccountsPage.LimitHitOver",
		"views.Activity.DayState":            "views.PeriodSession.DayState",
	}
	absorbedIn = map[string][]string{
		// The verbs keep 8 characters of an id, as logs do.
		"status.ShortID": {"internal/dashboard", "internal/dashboard/watch"},
		// history's text and JSON give every window's.
		"views.AccountTotals.LeftAtReset": {"internal/dashboard", "internal/dashboard/watch"},
		"views.AccountTotals.RanOut":      {"internal/dashboard", "internal/dashboard/watch"},
		// history's text gives a range's weeks by their count alone.
		"views.LimitHit": {"internal/dashboard", "internal/dashboard/watch"},
	}
	// builtInTheWatch is built once a change, as it's too costly for a draw, so the
	// dashboard calls none. Each must be declared by views, or the ban passes
	// anything.
	builtInTheWatch = []string{
		"views.CallsOf", "views.DaySessions", "views.DaySessionsOn", "views.EventsRead.Back", "views.EventsRead.Look", "views.EventsRead.Refiled",
		"views.EventsRead.Skips", "views.EventsRead.Took", "views.EventsSince", "views.EventsTable.Details",
		"views.FindSessions", "views.HeldSessions.Awaited", "views.HeldSessions.Fed", "views.HeldSessions.Holding",
		"views.HeldSessions.List", "views.HeldSessions.Unread", "views.HeldSessions.With", "views.HeldSessions.Without",
		"views.HoldSessions", "views.Lanes.Look", "views.ListSessions", "views.ListWanted", "views.LogEvents", "views.LogFilter.KeptFrom",
		"views.LogRows", "views.LogSessions", "views.Patch", "views.ReadDay", "views.ReadEvents",
		"views.RunwayReadings", "views.StubsOf", "views.Today", "views.Took", "views.TotalsOn",
		"views.EventsRead.From", "views.HeldSessions.Unheld", "views.LogLines.Rows", "views.LogLinesOf", "views.LogRead.From", "views.LogRead.Gen", "views.LogRead.HoldsTold",
		"views.LogRead.Taken", "views.LogRead.TakenBack", "views.LogRead.Wanted", "views.ReadLog", "views.SessionGains.Retell", "views.StreamWanted",
		"views.HeldPage.Closing", "views.HeldPage.Found", "views.HeldPage.Held", "views.HeldPage.Joined", "views.HeldPage.Opening", "views.HeldPage.ReadTurn", "views.HeldPage.TurnOf", "views.HeldPage.Turned", "views.ReadPage",
		"views.SessionsWanted.Paging", "views.HeldSessions.Len",
		"views.HeldPage.On",
		"views.ReadSessionDays", "views.SessionDays.Tailed", "views.SessionDays.Projects", "views.ProjectsPage.Project",
		"views.SessionDays.SessionLog", "views.SessionDays.Joined", "views.SessionDays.Without", "views.SessionDays.Owed", "views.SessionDays.Told",
		"views.SessionDays.TodayAlone", "views.AccountsPage.Hourly", "views.ReadDayFold", "views.SessionDays.TodayFold", "views.DayFold.Tailed", "views.Period.HoursFold", "views.Period.Day",
		"views.DialOf", "views.Period.Back", "views.Period.On", "views.Period.Shorter", "views.Period.Longer",
		"views.ReadLatelyTo", "views.AccountLatelyTo", "views.Period.From", "views.Period.AccountsFrom",
		"views.BegunOf", "views.Begun.Known", "views.Begun.Oldest",
	}
)

var rawPackages = []string{"events", "ledger", "quota", "readings", "router", "status"}

const (
	rawFix         = "read what views makes of it, where each rule two views share has one owner"
	readsRawFix    = "read the fact views works out of it"
	callFix        = "read what views makes of it, or name the call in callsAllowed in internal/views/guard_test.go, saying why a drawing package may make it"
	allowedFix     = "remove it from readersAllowed in internal/views/guard_test.go"
	allowedCallFix = "remove it from callsAllowed in internal/views/guard_test.go"
	builtFix       = "remove it from builtInTheWatch in internal/views/guard_test.go"
)

func absorbedSays(name, owner string) string {
	return name + " is absorbed by " + owner + "; use " + owner + ", the rule's one owner"
}

func builtSays(name string) string {
	return name + " is built in the watch once each change; draw what it holds"
}

func TestDrawingReadsTheViewsAlone(t *testing.T) {
	t.Parallel()
	root := sourcecheck.ModuleRoot(t)
	sourcecheck.ReportEach(t, drawingBreaches(t, root, sourcecheck.ModulePath(t, root), drawingPackages, readersAllowed, callsAllowed, builtInTheWatch))
}

func TestTheDrawingGuardFindsWhatItGuardsAgainst(t *testing.T) {
	root := sourcecheck.WriteModule(t, drawingFixture)
	got := drawingBreaches(t, root, "example.com/fixture", []string{"internal/cli", "internal/dashboard"}, []string{
		"internal/cli/allowed.go",
		"internal/cli/kept.go",
		"internal/cli/gone.go",
		"internal/cli/readers.go:allowedReader",
		"internal/cli/readers.go:printer.allowedMethod",
		"internal/cli/readers.go:keptReader",
		"internal/cli/readers.go:goneReader",
	}, []string{"ledger.Held.Filed", "status.Session.Line", "ledger.Held.Gone"}, []string{
		"views.LogRows", "views.LogRead.Grown", "views.Gone", "views.LogRead.Gone", "views.Gone.Grown", "views.Row", "views.Row.Session",
	})
	want := []string{
		"internal/cli/calls.go:15: ledger.Table.Summed works a fact out of raw data; " + readsRawFix,
		"internal/cli/calls.go:15: ledger.Held.Line reads raw data's fields; " + rawFix,
		"internal/cli/calls.go:16: ledger.Line.Upstream works a fact out of raw data; " + readsRawFix,
		"internal/cli/calls.go:17: ledger.Held.Reply reads raw data's fields; " + rawFix,
		"internal/cli/calls.go:17: ledger.Reply.Tokens works a fact out of raw data; " + readsRawFix,
		"internal/cli/calls.go:18: claude.LimitWindows works a fact out of raw data; " + readsRawFix,
		"internal/cli/calls.go:19: ledger.Line.Failed takes raw data, ledger.Line; " + callFix,
		"internal/cli/calls.go:20: ledger.Count takes raw data, ledger.Line; " + callFix,
		"internal/cli/calls.go:21: status.Grouped takes raw data, status.Session; " + callFix,
		"internal/cli/calls.go:22: " + absorbedSays("prose.When", "prose.Dated"),
		"internal/cli/calls.go:23: " + absorbedSays("prose.When", "prose.Dated"),
		"internal/cli/fields.go:13: ledger.Held.At reads raw data's fields; " + rawFix,
		"internal/cli/fields.go:14: ledger.Held.Usage reads raw data's fields; " + rawFix,
		"internal/cli/fields.go:15: ledger.Line.Status reads raw data's fields; " + rawFix,
		"internal/cli/fields.go:16: quota.Tokens.Input reads raw data's fields; " + rawFix,
		"internal/cli/fields.go:17: router.StreamEvent.Kind reads raw data's fields; " + rawFix,
		"internal/cli/fields.go:18: status.Session.Assignments reads raw data's fields; " + rawFix,
		"internal/cli/fields.go:18: status.Assignment.Account reads raw data's fields; " + rawFix,
		"internal/cli/fields.go:20: events.Held.Line reads raw data's fields; " + rawFix,
		"internal/cli/fields.go:20: events.Line.Event reads raw data's fields; " + rawFix,
		"internal/cli/fields.go:20: status.Event.ID reads raw data's fields; " + rawFix,
		"internal/cli/fields.go:25: ledger.Held.Session reads raw data's fields; " + rawFix,
		"internal/cli/order.go:9: " + absorbedSays("quota.CompareKeys", "status.CompareWindows"),
		"internal/cli/readers.go:13: ledger.Held.Session reads raw data's fields; " + rawFix,
		"internal/dashboard/dashboard.go:12: status.Event.ID reads raw data's fields; " + rawFix,
		"internal/dashboard/dashboard.go:15: " + absorbedSays("status.ShortID", "status.ShownID"),
		"internal/dashboard/dashboard.go:17: " + builtSays("views.LogRows"),
		"internal/dashboard/dashboard.go:19: " + builtSays("views.LogRead.Grown"),
		"internal/cli/kept.go: readersAllowed allows it, but it keeps the rule; " + allowedFix,
		"internal/cli/gone.go: readersAllowed allows it, but it's gone; " + allowedFix,
		"internal/cli/readers.go:keptReader: readersAllowed allows it, but it keeps the rule; " + allowedFix,
		"internal/cli/readers.go:goneReader: readersAllowed allows it, but it's gone; " + allowedFix,
		"ledger.Held.Gone: callsAllowed allows it, but no drawing package calls it; " + allowedCallFix,
		"views.Gone: builtInTheWatch bans it, but views declares no such function; " + builtFix,
		"views.LogRead.Gone: builtInTheWatch bans it, but views declares no such function; " + builtFix,
		"views.Gone.Grown: builtInTheWatch bans it, but views declares no such function; " + builtFix,
		"views.Row: builtInTheWatch bans it, but views declares no such function; " + builtFix,
		"views.Row.Session: builtInTheWatch bans it, but views declares no such function; " + builtFix,
	}
	if !slices.Equal(got, want) {
		t.Errorf("found\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

var drawingFixture = map[string]string{
	"go.mod": "module example.com/fixture\n",
	"internal/quota/quota.go": `package quota

type Tokens struct{ Input, Output int }

func CompareKeys(a, b string) int { return 0 }
`,
	"internal/cli/order.go": `package cli

import (
	"slices"

	"example.com/fixture/internal/quota"
)

func ordered(keys []string) { slices.SortFunc(keys, quota.CompareKeys) }
`,
	"internal/ledger/ledger.go": `package ledger

import (
	"time"

	"example.com/fixture/internal/quota"
)

type Line struct {
	At      time.Time
	Session string
	Status  int
	Reply
}

type Reply struct{ Usage []byte }

type Held struct {
	Line
	JSON []byte
}

type Table struct{}

type Reader struct{}

func (t Table) Summed(l *Line, date string) (int, bool) { return 0, false }
func (l *Line) Upstream() bool                         { return false }
func (l *Line) Failed() bool                           { return l.Status >= 400 }
func (r Reply) Tokens() (quota.Tokens, bool)           { return quota.Tokens{}, false }
func (h Held) Filed() []byte                           { return h.JSON }
func (h Held) Gone()                                   {}
func (r Reader) Lines() []Held                         { return nil }
func Count(lines []Line) int                           { return len(lines) }
`,
	"internal/events/events.go": `package events

import "example.com/fixture/internal/status"

type Line struct{ Event status.Event }

type Held struct{ Line }
`,
	"internal/status/status.go": `package status

import "time"

type Event struct{ ID int }

type Session struct {
	ID          string
	Assignments []Assignment
}

type Assignment struct{ Account string }

func ShortID(id string) string              { return id }
func ShownID(id string) string              { return id }
func (s Session) Line(now time.Time) string { return s.ID }
func Grouped(by map[string]Session) int     { return len(by) }
`,
	"internal/prose/prose.go": `package prose

import "time"

func When(now, t time.Time) string  { return "" }
func Dated(now, t time.Time) string { return "" }
func Clean(text string) string      { return text }
`,
	"internal/router/router.go": `package router

type StreamEvent struct{ Kind string }
`,
	"internal/claude/claude.go": `package claude

func LimitWindows(limits map[string]string) []string { return nil }
`,
	"internal/views/views.go": `package views

import "example.com/fixture/internal/ledger"

type Row struct{ Session string }

type LogRead struct{}

func RowOf(h ledger.Held) Row    { return Row{Session: h.Session} }
func (r LogRead) Grown() LogRead { return r }
func LogRows(r LogRead) []Row    { return nil }
`,
	"internal/cli/calls.go": `package cli

import (
	"time"

	"example.com/fixture/internal/claude"
	"example.com/fixture/internal/ledger"
	"example.com/fixture/internal/prose"
	"example.com/fixture/internal/status"
)

func calls(h ledger.Held, by map[string]status.Session, now time.Time) []any {
	var table ledger.Table
	return []any{
		table.Summed(&h.Line, ""),
		h.Upstream(),
		h.Reply.Tokens,
		claude.LimitWindows,
		h.Failed(),
		ledger.Count(nil),
		status.Grouped(by),
		prose.When(now, now),
		prose.When,
	}
}
`,
	"internal/cli/fields.go": `package cli

import (
	"example.com/fixture/internal/events"
	"example.com/fixture/internal/ledger"
	"example.com/fixture/internal/quota"
	"example.com/fixture/internal/router"
	"example.com/fixture/internal/status"
)

func fields(h *ledger.Held, l ledger.Line, t quota.Tokens, e router.StreamEvent, s status.Session, held []events.Held) []any {
	return []any{
		h.At,
		h.Usage,
		l.Status,
		t.Input,
		e.Kind,
		s.Assignments[0].Account,
		func() int {
			return held[0].Line.Event.ID
		}(),
	}
}

var named = ledger.Held{}.Session
`,
	"internal/cli/clean.go": `package cli

import (
	"time"

	"example.com/fixture/internal/ledger"
	"example.com/fixture/internal/prose"
	"example.com/fixture/internal/status"
	"example.com/fixture/internal/views"
)

func clean(r ledger.Reader, s status.Session, now time.Time) string {
	rows := views.LogRows(views.LogRead{}.Grown())
	for _, h := range r.Lines() {
		rows = append(rows, views.RowOf(h))
		_ = h.Filed()
	}
	return rows[0].Session + prose.Dated(now, now) + prose.Clean("") + s.Line(now) + status.ShortID(rows[0].Session)
}
`,
	"internal/cli/readers.go": `package cli

import "example.com/fixture/internal/ledger"

type printer struct{ h ledger.Held }

func allowedReader(h ledger.Held) string { return h.Session + string(h.Filed()) }

func (p printer) allowedMethod() string { return p.h.Session }

func keptReader() string { return "" }

func unallowed(h ledger.Held) string { return h.Session }
`,
	"internal/cli/allowed.go": `package cli

import "example.com/fixture/internal/ledger"

func allowed(h ledger.Held) int { return h.Status }
`,
	"internal/cli/kept.go": `package cli

func kept() {}
`,
	"internal/cli/cli_test.go": `package cli

import "example.com/fixture/internal/ledger"

func tested(h ledger.Held) int { return h.Status }
`,
	"internal/dashboard/dashboard.go": `package dashboard

import (
	"example.com/fixture/internal/status"
	"example.com/fixture/internal/views"
)

func drawn(events []status.Event) int {
	if len(events) == 0 {
		return 0
	}
	return events[0].ID
}

func named(id string) string { return status.ShortID(id) + status.ShownID(id) }

func frame(r views.LogRead) int { return len(views.LogRows(r)) }

var grow = views.LogRead.Grown
`,
}

func drawingBreaches(t *testing.T, root, module string, dirs, allowed, calls, built []string) []string {
	t.Helper()
	problems := sourcecheck.Check(t, root, module, drawingRule(module, calls, built), dirs, sourcecheck.Allowance{
		Entries: allowed, List: "readersAllowed", Fix: allowedFix,
		Calls: "callsAllowed", Callers: "drawing package", CallFix: allowedCallFix,
	})
	return append(problems, builtGone(t, root, module, built, "builtInTheWatch", builtFix)...)
}

func builtGone(t *testing.T, root, module string, built []string, list, fix string) []string {
	t.Helper()
	views := imported(t, root, module, "views")
	var gone []string
	for _, name := range built {
		if _, ok := lookup(views, name).(*types.Func); !ok {
			gone = append(gone, name+": "+list+" bans it, but views declares no such function; "+fix)
		}
	}
	return gone
}

func imported(t *testing.T, root, module, pkg string) *types.Package {
	t.Helper()
	imported, err := sourcecheck.NewLoader(t, root, module, nil).Import(module + "/internal/" + pkg)
	if err != nil {
		t.Fatal(err)
	}
	return imported
}

func lookup(pkg *types.Package, name string) types.Object {
	declared, ok := strings.CutPrefix(name, pkg.Name()+".")
	if !ok {
		return nil
	}
	typ, member, isMember := strings.Cut(declared, ".")
	if !isMember {
		return pkg.Scope().Lookup(declared)
	}
	named, ok := pkg.Scope().Lookup(typ).(*types.TypeName)
	if !ok {
		return nil
	}
	found, _, _ := types.LookupFieldOrMethod(named.Type(), true, pkg, member)
	return found
}

func drawingRule(module string, calls, built []string) sourcecheck.Rule {
	used := make(map[string]sourcecheck.Ban)
	for _, name := range readsRaw {
		used[name] = sourcecheck.Ban{Says: name + " works a fact out of raw data; " + readsRawFix}
	}
	for name, owner := range absorbed {
		used[name] = sourcecheck.Ban{Says: absorbedSays(name, owner), In: absorbedIn[name]}
	}
	for _, name := range built {
		used[name] = sourcecheck.Ban{Says: builtSays(name), In: []string{"internal/dashboard"}}
	}
	return sourcecheck.Rule{
		Names:   sourcecheck.NamesIn(module),
		Fields:  rawTypes,
		Read:    func(field string) string { return field + " reads raw data's fields; " + rawFix },
		Used:    used,
		Owners:  rawPackages,
		Takes:   func(fn, raw string) string { return fn + " takes raw data, " + raw + "; " + callFix },
		Allowed: calls,
	}
}
