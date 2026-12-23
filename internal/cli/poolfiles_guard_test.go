package cli_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/switchboard/internal/sourcecheck"
)

// A verb reads the recorded files, or makes a reader of them, through
// poolfiles.go alone, where reads are narrowed to its pool.

// The list only shrinks: an entry must still be there, and still break the rule.
var poolFilesAllowed = []string{
	// The verbs' readers and the dashboard's, made: a verb reads its pool's
	// through poolfiles.go.
	"internal/cli/readers.go:app.followerIn",
	"internal/cli/readers.go:app.stateReadersKnowing",
	// The router's events' follower, which reads their files itself: a verb
	// makes and follows one through poolfiles.go.
	"internal/cli/eventsfollower.go",
	// The watch reads these through the pool it shows.
	"internal/cli/dashboardpool.go:shownPools.ledgerOn",
	"internal/cli/dashboardpool.go:shownPools.shownFiled",
	"internal/cli/dashboardpool.go:shownPools.turn",
	"internal/cli/readers.go:app.dashboardPools",
	"internal/cli/readers.go:app.readers",
}

const poolFilesFix = "read the recorded files in the pool through filedPool's methods in internal/cli/poolfiles.go, adding one there"

const poolFilesAllowedFix = "remove it from poolFilesAllowed in internal/cli/poolfiles_guard_test.go"

// Making a reader is banned, not only its reads: one handed on, as to a view,
// reads every pool's unseen.
var rawReads = []string{
	"cli.app.followerIn",
	"cli.app.ledgerReader",
	"cli.app.readers",
	"cli.eventsFollower.listing",
	"cli.eventsFollower.poll",
	"cli.eventsFollower.readOn",
	"cli.eventsFollower.run",
	"cli.filedPool.read",
	"cli.newEventsFollower",
	"cli.shownPools.events",
	"cli.shownPools.ledgerOn",
	"cli.stateReaders.events",
	"cli.stateReaders.ledger",
	"cli.stateReaders.readings",
	"dayfile.NewTail",
	"events.Files",
	"events.NewReader",
	"ledger.NewFollower",
	"ledger.NewReader",
	"ledger.Reader.Days",
	"ledger.Reader.DaysOn",
	"ledger.Reader.FirstDay",
	"ledger.Reader.Lines",
	"readings.NewReader",
}

func TestTheVerbsReadThePoolsRecordedFilesThroughItsReadAlone(t *testing.T) {
	root := sourcecheck.ModuleRoot(t)
	sourcecheck.ReportEach(t, poolFilesBreaches(t, root, sourcecheck.ModulePath(t, root), poolFilesAllowed))
}

func poolFilesBreaches(t *testing.T, root, module string, allowed []string) []string {
	t.Helper()
	used := make(map[string]sourcecheck.Ban, len(rawReads))
	for _, name := range rawReads {
		used[name] = sourcecheck.Ban{Says: rawReadSays(name)}
	}
	rule := sourcecheck.Rule{Names: sourcecheck.NamesIn(module), Used: used}
	return sourcecheck.Check(t, root, module, rule, []string{"internal/cli"}, sourcecheck.Allowance{
		Entries: append([]string{"internal/cli/poolfiles.go"}, allowed...), List: "poolFilesAllowed", Fix: poolFilesAllowedFix,
	})
}

func rawReadSays(name string) string {
	return name + " reads the recorded files outside the pool's read; " + poolFilesFix
}

func TestThePoolFilesGuardFindsWhatItGuardsAgainst(t *testing.T) {
	root := sourcecheck.WriteModule(t, poolFilesFixture)
	got := poolFilesBreaches(t, root, "example.com/fixture", []string{
		"internal/cli/dashboard.go:readers",
		"internal/cli/dashboard.go:kept",
	})
	want := []string{
		"internal/cli/follow.go:9: " + rawReadSays("cli.eventsFollower.listing"),
		"internal/cli/follow.go:10: " + rawReadSays("cli.eventsFollower.poll"),
		"internal/cli/follow.go:11: " + rawReadSays("cli.eventsFollower.readOn"),
		"internal/cli/follow.go:12: " + rawReadSays("cli.newEventsFollower"),
		"internal/cli/follow.go:12: " + rawReadSays("events.Files"),
		"internal/cli/follow.go:13: " + rawReadSays("dayfile.NewTail"),
		"internal/cli/follow.go:14: " + rawReadSays("cli.shownPools.events"),
		"internal/cli/follow.go:15: " + rawReadSays("cli.shownPools.ledgerOn"),
		"internal/cli/follow.go:16: " + rawReadSays("cli.app.readers"),
		"internal/cli/verbs.go:26: " + rawReadSays("ledger.Reader.Lines"),
		"internal/cli/verbs.go:30: " + rawReadSays("cli.filedPool.read"),
		"internal/cli/verbs.go:30: " + rawReadSays("cli.stateReaders.ledger"),
		"internal/cli/verbs.go:34: " + rawReadSays("ledger.Reader.Days"),
		"internal/cli/verbs.go:38: " + rawReadSays("cli.app.ledgerReader"),
		"internal/cli/verbs.go:42: " + rawReadSays("ledger.NewReader"),
		"internal/cli/verbs.go:43: " + rawReadSays("ledger.NewFollower"),
		"internal/cli/verbs.go:47: " + rawReadSays("events.NewReader"),
		"internal/cli/verbs.go:47: " + rawReadSays("cli.stateReaders.events"),
		"internal/cli/verbs.go:51: " + rawReadSays("readings.NewReader"),
		"internal/cli/verbs.go:51: " + rawReadSays("cli.stateReaders.readings"),
		"internal/cli/verbs.go:55: " + rawReadSays("cli.eventsFollower.run"),
		"internal/cli/dashboard.go:kept: poolFilesAllowed allows it, but it keeps the rule; " + poolFilesAllowedFix,
	}
	if !slices.Equal(got, want) {
		t.Errorf("found\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

var poolFilesFixture = map[string]string{
	"go.mod": "module example.com/fixture\n",
	"internal/ledger/ledger.go": `package ledger

type Reader struct{}

func NewReader() *Reader { return nil }

func (*Reader) Lines() []string { return nil }
func (*Reader) Days() []string  { return nil }

type Follower struct{}

func NewFollower() *Follower { return nil }
`,
	"internal/dayfile/dayfile.go": `package dayfile

type Files struct{}

type Tail struct{}

func NewTail() *Tail { return nil }
`,
	"internal/events/events.go": `package events

import "example.com/fixture/internal/dayfile"

type Reader struct{}

func NewReader() *Reader { return nil }

func Files() *dayfile.Files { return nil }
`,
	"internal/readings/readings.go": `package readings

type Reader struct{}

func NewReader() *Reader { return nil }
`,
	"internal/views/views.go": `package views

import "example.com/fixture/internal/ledger"

type PoolRead struct{}

func (PoolRead) Ledger(l *int) *int { return l }

type HistoryInput struct{ Ledger *ledger.Reader }

func NewHistory(HistoryInput) []string { return nil }
`,
	"internal/cli/poolfiles.go": `package cli

import (
	"example.com/fixture/internal/dayfile"
	"example.com/fixture/internal/events"
	"example.com/fixture/internal/ledger"
	"example.com/fixture/internal/readings"
	"example.com/fixture/internal/views"
)

type app struct{}

type shownPools struct{ events *events.Reader }

func (shownPools) ledgerOn() *ledger.Follower { return ledger.NewFollower() }

func (*app) readers() stateReaders { return stateReaders{} }

type filedPool struct{ read views.PoolRead }

type stateReaders struct {
	ledger   *int
	events   *events.Reader
	readings *readings.Reader
}

type eventsFollower struct{}

func (*eventsFollower) run() {}

func (*eventsFollower) listing() *dayfile.Tail { return dayfile.NewTail() }

func (*eventsFollower) poll() {}

func (*eventsFollower) readOn() {}

func newEventsFollower(*dayfile.Files) *eventsFollower { return nil }

func eventsFollowing(s shownPools, a *app) *eventsFollower {
	f := newEventsFollower(events.Files())
	_, _, _, _ = f.listing(), s.events, s.ledgerOn(), a.readers()
	f.poll()
	f.readOn()
	return f
}

func (*app) ledgerReader() *ledger.Reader { return ledger.NewReader() }

func (p filedPool) sessions(r stateReaders) *int { return p.read.Ledger(r.ledger) }

func (p filedPool) lines(r *ledger.Reader) []string { return r.Lines() }

func (p filedPool) followed(f *eventsFollower) { f.run() }

func eventsHeld(r stateReaders) (*events.Reader, *readings.Reader) {
	_, _ = r.events, r.readings
	return events.NewReader(), readings.NewReader()
}
`,
	"internal/cli/verbs.go": `package cli

import (
	"example.com/fixture/internal/events"
	"example.com/fixture/internal/ledger"
	"example.com/fixture/internal/readings"
	"example.com/fixture/internal/views"
)

func requests(r *ledger.Reader, p filedPool) []string {
	return p.lines(r)
}

func sessions(r stateReaders, p filedPool) *int {
	return p.sessions(r)
}

func ok(r *ledger.Reader) *ledger.Reader {
	return r
}

func raw(r *ledger.Reader, s stateReaders, p filedPool) {
	_ = ok(r)
	_ = requests(r, p)
	_ = sessions(s, p)
	_ = r.Lines()
}

func rawSessions(s stateReaders, p filedPool) *int {
	return p.read.Ledger(s.ledger)
}

func rawDays(r *ledger.Reader) []string {
	return r.Days()
}

func rawHistory(a *app) []string {
	return views.NewHistory(views.HistoryInput{Ledger: a.ledgerReader()})
}

func rawLedgers() (*ledger.Reader, *ledger.Follower) {
	return ledger.NewReader(),
		ledger.NewFollower()
}

func rawEvents(s stateReaders) (*events.Reader, *events.Reader) {
	return events.NewReader(), s.events
}

func rawReadings(s stateReaders) (*readings.Reader, *readings.Reader) {
	return readings.NewReader(), s.readings
}

func rawFollowed(f *eventsFollower) {
	f.run()
}
`,
	"internal/cli/follow.go": `package cli

import (
	"example.com/fixture/internal/dayfile"
	"example.com/fixture/internal/events"
)

func rawFollowing(f *eventsFollower, s shownPools, a *app) {
	_ = f.listing()
	f.poll()
	f.readOn()
	_ = newEventsFollower(events.Files())
	_ = dayfile.NewTail()
	_ = s.events
	_ = s.ledgerOn()
	_ = a.readers()
}
`,
	"internal/cli/dashboard.go": `package cli

func readers(r stateReaders) *int {
	return r.ledger
}

func kept() {}
`,
}
