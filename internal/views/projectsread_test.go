package views_test

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"reflect"
	"slices"
	"testing"
	"testing/fstest"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

func scratchMachine() status.Projects {
	dir := &fstest.MapFile{Mode: fs.ModeDir}
	machine := fstest.MapFS{
		"Users/you/Code/api/.claude/worktrees/fix": dir,
		"scratch/tmp/claude-501":                   dir,
	}
	return status.NewProjects(status.ProjectsConfig{Root: machine, Home: "/Users/you", TempDir: "/var/run/tmp", UID: 501})
}

func scratchID(n int) string {
	return fmt.Sprintf("5c0a0000-0000-4000-8000-%012d", n)
}

// A third of the scratchpads' lines name the directory alone, as before
// projects, a third the project too, as v0.9.0 did, and a third a directory cut
// from its front.
func scratchWorld(scratched, beside int) []ledger.Held {
	at := october(5, 10, 0)
	lines := projectAsks(repoSession, "~/Code/api", "~/Code/api", "work", at)
	for n := range scratched {
		id := scratchID(n)
		pad := "/scratch/tmp/claude-501/-Users-you-Code-api/" + scratchID(1000+n) + "/scratchpad"
		dir, project := pad, ""
		switch n % 3 {
		case 1:
			project = pad
		case 2:
			dir = "…tmp/claude-501/-Users-you-Code-api--claude-worktrees-fix/" + scratchID(1000+n) + "/scratchpad/probe"
		}
		lines = append(lines, projectAsk(id, dir, project, "work", opus, at.Add(time.Duration(n)*time.Second)))
	}
	for n := range beside {
		lines = append(lines, projectAsk(scratchID(2000+n), fmt.Sprintf("/scratch/tmp/call-%d", n), "", "work", opus, at.Add(time.Hour)))
	}
	return lines
}

func TestTheSessionsOfAProjectsScratchpadsAreItsOwn(t *testing.T) {
	in := projectsIn(views.LengthThisWeek.Now(), now)
	in.Projects = scratchMachine()
	page := heldDays(now, scratchWorld(30, 4)...).Projects(in)
	type row struct {
		path, name         string
		sessions, requests int
		temporary          bool
	}
	var got []row
	for _, r := range page.Rows {
		got = append(got, row{path: r.Path, name: r.Name, sessions: r.Sessions, requests: r.Requests, temporary: r.Temporary()})
	}
	want := []row{
		{path: "~/Code/api", name: "api", sessions: 31, requests: 31},
		{path: status.TemporaryFolders, sessions: 4, requests: 4, temporary: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the rows are %+v, want %+v", got, want)
	}
	project, ok := page.Project("~/Code/api")
	if !ok {
		t.Fatal("no page of ~/Code/api")
	}
	for _, s := range project.Sessions {
		if s.Project != "~/Code/api" {
			t.Errorf("session %s of ~/Code/api lists its project as %q", s.Session, s.Project)
		}
	}
}

func TestTheListReadsAScratchpadsSessionAsItsProjects(t *testing.T) {
	pad := "/scratch/tmp/claude-501/-Users-you-Code-api/" + scratchID(1000) + "/scratchpad"
	line := ledger.Line{
		At: now.Add(-time.Minute).UTC(), Request: "r1", Session: scratchID(0), Kind: ledger.KindMessage, Dir: pad, Project: pad,
		Account: "work", Model: opus, Status: 200, Class: ledger.ClassMain,
	}
	list := views.ListSessions(views.SessionSources{Ledger: fakeLedger{lines: []ledger.Line{line}, now: now}, Projects: scratchMachine(), Now: now})
	i := slices.IndexFunc(list.Sessions, func(s views.ListedSession) bool { return s.Session == scratchID(0) })
	if i < 0 {
		t.Fatal("the List lists no session of the scratchpad")
	}
	if got := list.Sessions[i]; got.Project != "~/Code/api" || got.Dir != pad {
		t.Errorf("the List has the session in %q of %q, want in %q of ~/Code/api", got.Dir, got.Project, pad)
	}
}

func TestTheHeadsOfDaysGoneCountAScratchpadsSessionsAsTheirLinesDo(t *testing.T) {
	lines := scratchWorld(9, 2)
	build := views.Digests{}.Day()
	for _, l := range lines {
		build.Take(l.Line)
	}
	built, err := build.Built()
	if err != nil {
		t.Fatal(err)
	}
	day := dayfile.DateOf(lines[0].At)
	headed := views.ReadSessionDays(sidedLedger{sides: map[string]json.RawMessage{day: built.Side}}, now.AddDate(-1, 0, 0), now, views.PoolRead{})
	in := projectsIn(views.LengthThisWeek.Now(), now)
	in.Projects = scratchMachine()
	rowsOf := func(page views.ProjectsPage) []string {
		var rows []string
		for _, r := range page.Rows {
			rows = append(rows, fmt.Sprintf("%s %d sessions", r.Path, r.Sessions))
		}
		return rows
	}
	got, read := rowsOf(headed.Projects(in)), rowsOf(heldDays(now, lines...).Projects(in))
	if want := []string{"~/Code/api 10 sessions", status.TemporaryFolders + " 2 sessions"}; !reflect.DeepEqual(got, want) || !reflect.DeepEqual(read, want) {
		t.Errorf("of the day's head, the rows are %v, and of its lines %v, want %v", got, read, want)
	}
}

func BenchmarkProjectsOfManyScratchpads(b *testing.B) {
	days := heldDays(now, scratchWorld(3000, 300)...)
	in := projectsIn(views.LengthThisWeek.Now(), now)
	in.Projects = scratchMachine()
	for b.Loop() {
		days.Projects(in)
	}
}

func BenchmarkProjectsOfManyScratchpadsReadFirst(b *testing.B) {
	days := heldDays(now, scratchWorld(3000, 300)...)
	in := projectsIn(views.LengthThisWeek.Now(), now)
	for b.Loop() {
		in.Projects = scratchMachine()
		days.Projects(in)
	}
}

func BenchmarkProjectsOfManyScratchpadsReadAsProjectOf(b *testing.B) {
	days := heldDays(now, scratchWorld(3000, 300)...)
	in := projectsIn(views.LengthThisWeek.Now(), now)
	for b.Loop() {
		days.Projects(in)
	}
}
