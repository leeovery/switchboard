package views_test

import (
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

func TestTheLogRowsEverySessionOfThePeriodAsItsProjectRowsIt(t *testing.T) {
	in := projectsIn(views.LengthThisWeek.Now(), now, listedRunning(repoSession, "/code/switchboard", "/code/switchboard"))
	days := heldDays(now, projectsWorld()...)
	log, page := days.SessionLog(in), days.Projects(in)
	var ids []string
	for _, s := range log.Sessions {
		ids = append(ids, s.Session)
	}
	if want := []string{repoSession, ownSession, clientSession, nowhereSession, worktreeSession}; !reflect.DeepEqual(ids, want) {
		t.Fatalf("the log lists\n%v\nwant\n%v", ids, want)
	}
	rowed := make(map[string]views.PeriodSession)
	for _, r := range page.Rows {
		project, _ := page.Project(r.Path)
		for _, s := range project.Sessions {
			s.ProjectName = r.Name
			rowed[s.Session] = s
		}
	}
	for _, s := range log.Sessions {
		if !reflect.DeepEqual(s, rowed[s.Session]) {
			t.Errorf("the log rows %s as\n%+v\nwant it as its project rows it,\n%+v", s.Session, s, rowed[s.Session])
		}
	}
	if log.Period != views.LengthThisWeek.Now() || !reflect.DeepEqual(log.All, page.All) {
		t.Errorf("the log is of %q, totalling %+v; want this week, totalling every project's, %+v", log.Period, log.All, page.All)
	}
}

const (
	overnightSession  = "0e000000-0000-4000-8000-000000000001"
	yesterdaysSession = "0c000000-0000-4000-8000-000000000002"
	countOnlySession  = "0d000000-0000-4000-8000-000000000003"
)

func counted(session, dir string, at time.Time) ledger.Line {
	return ledger.Line{At: at.UTC(), Request: session + "-count-" + at.Format(time.TimeOnly), Session: session, Kind: ledger.KindCount, Dir: dir, Account: "work", Model: opus, Status: 200}
}

func routedOn(id, dir string) status.Session {
	return status.Session{ID: id, Assignments: []status.Assignment{{Model: opus, Account: "work", Dir: dir, Project: dir, Reason: "sticky", AssignedAt: now, LastSeen: now}}}
}

func todaysListAndLog(lines []ledger.Line, running ...status.Session) (views.SessionList, views.SessionLog) {
	l := sessionsLedger(lines, now)
	list := views.ListSessions(views.SessionSources{Running: running, Ledger: l, Prices: ledger.Pricing, Now: now})
	days := views.ReadSessionDays(l, now.AddDate(0, 0, -40), now, views.PoolRead{}).Tailed(l.Day(dayfile.DateOf(now)), true, nil, nil, now, views.PoolRead{})
	return list, days.SessionLog(projectsIn(views.LengthToday.Now(), now, list.Sessions...))
}

func linesOf(held ...ledger.Held) []ledger.Line {
	lines := make([]ledger.Line, len(held))
	for i, h := range held {
		lines[i] = h.Line
	}
	return lines
}

// The token count after midnight must not show yesterday's session as ended yesterday.
func TestTodaysLogIsTodaysList(t *testing.T) {
	lines := slices.Concat(
		linesOf(projectAsks(repoSession, "/code/switchboard", "/code/switchboard", "work", october(7, 10, 0), october(7, 11, 0))...),
		linesOf(projectAsks(ownSession, "/code/own", "/code/own", "work", october(7, 9, 0), october(7, 9, 30))...),
		linesOf(projectAsks(clientSession, "/code/client", "/code/client", "work", october(6, 15, 0))...),
		linesOf(projectAsks(yesterdaysSession, "/code/client", "/code/client", "work", october(6, 22, 0))...),
		[]ledger.Line{counted(yesterdaysSession, "/code/client", october(7, 0, 30)), counted(countOnlySession, "/code/client", october(7, 8, 0))},
	)
	slices.SortFunc(lines, func(a, b ledger.Line) int { return a.At.Compare(b.At) })
	list, log := todaysListAndLog(lines, routedOn(repoSession, "/code/switchboard"))
	listed := list.Named(status.Names{}).Sessions
	var rows []views.ListedSession
	for _, s := range log.Sessions {
		rows = append(rows, s.ListedSession)
	}
	if len(listed) != 2 || !reflect.DeepEqual(rows, listed) {
		t.Fatalf("today's log rows\n%+v\nwant today's List's two, row for row,\n%+v", rows, listed)
	}
	if got := []string{log.Sessions[0].EndedOn, log.Sessions[1].EndedOn}; !reflect.DeepEqual(got, []string{"", "2026-10-07"}) {
		t.Errorf("the rows end on %q, want the running one on none, the other today", got)
	}
	if log.All.Sessions != list.Today.Sessions || log.All.Requests != list.Today.Requests {
		t.Errorf("today's log totals %d sessions and %d requests, want the List's %d and %d", log.All.Sessions, log.All.Requests, list.Today.Sessions, list.Today.Requests)
	}
}

func TestASessionAcrossMidnightStartsTheDayBefore(t *testing.T) {
	lines := linesOf(projectAsks(overnightSession, "/code/switchboard", "/code/switchboard", "work", october(6, 23, 30), october(7, 0, 30))...)
	list, log := todaysListAndLog(lines, routedOn(overnightSession, "/code/switchboard"))
	if len(log.Sessions) != 1 || !log.Sessions[0].Started.Equal(october(6, 23, 30)) {
		t.Fatalf("today's log is %+v, want the session started yesterday at 23:30", log.Sessions)
	}
	l := sessionsLedger(lines, now)
	days := views.ReadSessionDays(l, now, now, views.PoolRead{}).Tailed(l.Day(dayfile.DateOf(now)), true, nil, nil, now, views.PoolRead{})
	page := days.Projects(projectsIn(views.LengthToday.Now(), now, list.Sessions...))
	project, _ := page.Project("/code/switchboard")
	if len(project.Sessions) != 1 || !project.Sessions[0].Started.Equal(october(6, 23, 30)) {
		t.Errorf("its project's SESSIONS is %+v, want it started yesterday at 23:30", project.Sessions)
	}
}

func TestASessionNeitherRunningNorEndedIsRuledByItsLastRequestsDay(t *testing.T) {
	asking := views.ListedSession{Session: yesterdaysSession, Dir: "/code/client", Activity: views.Activity{Doing: views.Asking}, Ended: october(6, 20, 0), Requests: 1}
	days := heldDays(now, slices.Concat(
		projectAsks(ownSession, "/code/own", "/code/own", "work", october(7, 10, 0)),
		projectAsks(yesterdaysSession, "/code/client", "/code/client", "work", october(6, 20, 0)),
		projectAsks(worktreeSession, "/code/switchboard", "/code/switchboard", "work", october(7, 8, 0)),
		projectAsks(clientSession, "/code/client", "/code/client", "work", october(6, 15, 0)),
	)...)
	log := days.SessionLog(projectsIn(views.LengthThisWeek.Now(), now, asking))
	var got []string
	for _, s := range log.Sessions {
		got = append(got, s.Session+" "+s.EndedOn)
	}
	want := []string{ownSession + " 2026-10-07", worktreeSession + " 2026-10-07", yesterdaysSession + " 2026-10-06", clientSession + " 2026-10-06"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the log lists\n%v\nwant\n%v", got, want)
	}
}

func TestProjectsAndTheLogCountTheSameSessionsOfThePeriod(t *testing.T) {
	days := heldDays(now, slices.Concat(
		projectAsks(repoSession, "/code/switchboard", "/code/switchboard", "work", october(7, 9, 0)),
		heldOf(counted(countOnlySession, "/code/switchboard", october(7, 9, 30)), counted(yesterdaysSession, "/code/client", october(7, 8, 0))),
		heldOf(counted(ownSession, "/code/own", october(7, 10, 0))),
	)...)
	in := projectsIn(views.LengthToday.Now(), now, listedRunning(ownSession, "/code/own", "/code/own"), listedRunning(clientSession, "/code/idle", "/code/idle"))
	page, log := days.Projects(in), days.SessionLog(in)
	counts := make(map[string]int)
	for _, r := range page.Rows {
		counts[r.Path] = r.Sessions
		if project, _ := page.Project(r.Path); len(project.Sessions) != r.Sessions {
			t.Errorf("%q's SESSIONS rows %d, want its row's %d", r.Path, len(project.Sessions), r.Sessions)
		}
	}
	if want := map[string]int{"/code/switchboard": 1, "/code/own": 1, "/code/idle": 1}; !reflect.DeepEqual(counts, want) {
		t.Errorf("Projects counts the sessions %v, want %v: none of token counts alone, each running", counts, want)
	}
	var ids []string
	for _, s := range log.Sessions {
		ids = append(ids, s.Session)
	}
	slices.Sort(ids)
	if want := []string{ownSession, repoSession, clientSession}; !reflect.DeepEqual(ids, want) {
		t.Errorf("the log lists %v, want %v", ids, want)
	}
	if page.All.Sessions != 3 || !reflect.DeepEqual(log.All, page.All) {
		t.Errorf("Projects totals %+v and the log %+v, want both three sessions, alike", page.All, log.All)
	}
}

func relisted(listed []views.ListedSession, id string, a views.Activity) []views.ListedSession {
	listed = slices.Clone(listed)
	for i := range listed {
		if listed[i].Session == id {
			listed[i].Activity = a
		}
	}
	return listed
}

func TestLiveTellsWhatASessionRunningDoesAsABuildWould(t *testing.T) {
	days := heldDays(now, projectsWorld()...)
	listed := []views.ListedSession{listedRunning(repoSession, "/code/switchboard", "/code/switchboard"), listedRunning(ownSession, "/code/own/api", "/code/own/api")}
	asking := relisted(listed, repoSession, views.Activity{Doing: views.Asking, Since: october(7, 9, 2), LastSeen: october(7, 9, 2)})
	built := projectsIn(views.LengthThisWeek.Now(), now, listed...)
	page, log := days.Projects(built), days.SessionLog(built)
	project, _ := page.Project("/code/switchboard")
	fresh := projectsIn(views.LengthThisWeek.Now(), now, asking...)
	wantPage, wantLog := days.Projects(fresh), days.SessionLog(fresh)
	wantProject, _ := wantPage.Project("/code/switchboard")

	lived, changed := page.Live(fresh.List)
	if !changed || !reflect.DeepEqual(lived.Rows, wantPage.Rows) || !reflect.DeepEqual(lived.All, wantPage.All) {
		t.Errorf("Live told the page, changed %t, as\n%+v\nwant it changed, as a build would,\n%+v", changed, lived.Rows, wantPage.Rows)
	}
	if got := lived.ProjectLive(project); !reflect.DeepEqual(got, wantProject) {
		t.Errorf("the project's page told live is\n%+v\nwant it as a build would,\n%+v", got, wantProject)
	}
	if got, _ := lived.Project("/code/switchboard"); !reflect.DeepEqual(got, wantProject) {
		t.Errorf("the project's page built of the page told live is\n%+v\nwant it as a build would,\n%+v", got, wantProject)
	}
	logLived, changed := log.Live(fresh.List)
	if !changed || !reflect.DeepEqual(logLived.Sessions, wantLog.Sessions) || !reflect.DeepEqual(logLived.All, wantLog.All) {
		t.Errorf("Live told the log, changed %t, as\n%+v\nwant it changed, as a build would,\n%+v", changed, logLived.Sessions, wantLog.Sessions)
	}

	streamed := views.SessionList{Sessions: relisted(asking, repoSession, views.Activity{Doing: views.Answering, Since: october(7, 9, 2), LastSeen: october(7, 9, 2), Chars: 400})}
	streamedOn := views.SessionList{Sessions: relisted(asking, repoSession, views.Activity{Doing: views.Answering, Since: october(7, 9, 2), LastSeen: october(7, 9, 2), Chars: 4000})}
	lived, _ = lived.Live(streamed)
	logLived, _ = logLived.Live(streamed)
	if _, changed := lived.Live(streamedOn); changed {
		t.Error("the page told live changed again as an answer streamed on, want it unchanged")
	}
	if _, changed := logLived.Live(streamedOn); changed {
		t.Error("the log told live changed again as an answer streamed on, want it unchanged")
	}
}
