package dashboard

import (
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

type listedSession struct {
	id, dir, on string
	doing       views.Activity
	started     time.Time
	requests    int
	worth       int
	mark        views.RowMark
	moved       int64
}

func (s listedSession) listed() views.ListedSession {
	l := views.ListedSession{
		Session: s.id, Dir: s.dir, Account: s.on, Model: opus, Running: s.doing.Doing != views.Ended,
		Started: s.started, Requests: s.requests, Worth: worthOf(s.worth), Activity: s.doing, Mark: s.mark,
	}
	if !l.Running {
		l.Ended = s.doing.Since
	}
	if s.moved > 0 {
		l.Routing = movedBy(status.ReasonMovedOff+"work "+status.WhyReserve, "work", s.moved)
	}
	return l
}

func (s listedSession) logged() views.PeriodSession {
	l := s.listed()
	if l.Running {
		return views.PeriodSession{ListedSession: l}
	}
	return views.PeriodSession{ListedSession: l, EndedOn: l.Ended.Format(time.DateOnly)}
}

func (s listedSession) placed(name string) views.PeriodSession {
	l := s.logged()
	l.ProjectName, l.Name = path.Base(s.dir), name
	return l
}

func movedBy(reason, from string, moved int64) views.RoutingSaid {
	facts := status.Facts{From: from, To: "side"}
	r := views.RoutingSaid{Words: status.RoutingWords(reason, facts), Brief: status.BriefWords(reason, facts), From: from}
	if moved > 0 {
		r.Cost = cents(moved)
	}
	return r
}

func idleFor(d time.Duration) views.Activity {
	return views.Activity{Doing: views.Idle, Since: routedAt.Add(-d)}
}

func endedAt(hour, minute int) views.Activity {
	return views.Activity{Doing: views.Ended, Since: routedClock(1, hour, minute)}
}

var (
	asking    = views.Activity{Doing: views.Asking}
	answering = views.Activity{Doing: views.Answering}
)

func yesterdayClock(hour, minute int) time.Time {
	return routedClock(1, hour, minute).AddDate(0, 0, -1)
}

// 8a2c's move came yesterday, so the List gives it no routing, though the
// frames draw one.
func framedList() *views.SessionLog {
	sessions := []listedSession{
		{"db8a71e3", "~/Code/infra", "side", idleFor(50 * time.Second), yesterdayClock(15, 8), 126, 1137, views.MarkMoved, 66},
		{"9c2e47b1", "~/Code/website", "personal", idleFor(9 * time.Minute), routedClock(1, 11, 55), 267, 2715, views.NoMark, 0},
		{"d28c5e17", "~/Code/switchboard", "side", asking, routedClock(1, 12, 2), 445, 4820, views.MarkAsking, 182},
		{"41e0b6c2", "~/Code/docs", "personal", idleFor(34 * time.Second), routedClock(1, 12, 47), 158, 1786, views.NoMark, 0},
		{"7f3a0c94", "~/Code/api", "side", answering, routedClock(1, 14, 12), 84, 894, views.MarkAnswering, 98},
		{"c61b2f8d", "~/Code/mobile", "side", answering, routedClock(1, 14, 41), 5, 29, views.MarkAnswering, 0},
		{"5b19d3e7", "~/Code/mobile", "personal", endedAt(11, 21), routedClock(1, 10, 2), 38, 312, views.NoMark, 0},
		{"3d7a8e12", "~/Code/docs", "work", endedAt(10, 15), routedClock(1, 9, 40), 12, 84, views.NoMark, 0},
		{"e0c4f5a9", "~/Code/infra", "work", endedAt(10, 2), routedClock(1, 9, 12), 19, 147, views.NoMark, 0},
		{"a8f1b2c6", "~/Code/website", "side", endedAt(9, 28), routedClock(1, 8, 31), 24, 195, views.NoMark, 0},
		{"2b6d9f04", "~/Code/api", "work", endedAt(9, 5), routedClock(1, 7, 58), 31, 261, views.NoMark, 0},
		{"5e7d0a3b", "~/Code/api", "side", endedAt(0, 41), yesterdayClock(23, 47), 17, 128, views.NoMark, 0},
		{"4b0e6c1f", "~/Code/infra", "work", endedAt(0, 31), yesterdayClock(15, 52), 5, 31, views.NoMark, 0},
		{"8a2c5e7b", "~/Code/docs", "side", endedAt(0, 18), yesterdayClock(16, 55), 9, 63, views.NoMark, 0},
	}
	log := views.SessionLog{Period: views.LengthToday.Now()}
	for _, s := range sessions {
		log.Sessions = append(log.Sessions, s.logged())
	}
	log.All = views.ProjectTotals{Live: 6, Sessions: 14, Requests: 1240, Worth: worthOf(12602)}
	return &log
}

func listFrame(t *testing.T, width, height int, log *views.SessionLog) Frame {
	t.Helper()
	f := frameOf(width, height)
	f.Look = Screen(builtin(t, "nord"))
	f.View, f.SessionsTab = Sessions, SessionsShown{Shown: SessionsList, Log: log}
	if log != nil {
		f = f.over(log.Period)
	}
	return f
}

func listOf(sessions ...listedSession) *views.SessionLog {
	return logOver(views.LengthToday.Now(), sessions...)
}

func listedLog(sessions ...views.ListedSession) *views.SessionLog {
	log := views.SessionLog{Period: views.LengthToday.Now()}
	for _, l := range sessions {
		s := views.PeriodSession{ListedSession: l}
		if !l.Running {
			s.EndedOn = l.Ended.Format(time.DateOnly)
		}
		log.Sessions = append(log.Sessions, s)
	}
	log.All.Sessions = len(sessions)
	return &log
}

func placedList(sessions ...views.PeriodSession) *views.SessionLog {
	return &views.SessionLog{Period: views.LengthToday.Now(), Sessions: sessions, All: views.ProjectTotals{Sessions: len(sessions)}}
}

func logOver(period views.Period, sessions ...listedSession) *views.SessionLog {
	log := views.SessionLog{Period: period}
	cents := 0
	for _, s := range sessions {
		log.Sessions = append(log.Sessions, s.logged())
		log.All.Requests += s.requests
		cents += s.worth
	}
	log.All.Sessions, log.All.Worth = len(sessions), worthOf(cents)
	return &log
}

var d28cMoved = listedSession{"d28c5e17", "~/Code/switchboard", "side", asking, routedClock(1, 12, 2), 445, 4820, views.MarkAsking, 182}

func TestTheListsColumnsByWidth(t *testing.T) {
	whole := "  session           on        model      state        started          requests    worth"
	moved := "↑ switchboard d28c  side      opus-5-5   asking       12:02                 445   $48.20"
	tests := []struct {
		width      int
		heads, row string
	}{
		{width: 220, heads: whole + "  routing", row: moved + "  from work · at its cap  $1.82"},
		{width: 160, heads: whole + "  routing", row: moved + "  from work · at its cap  $1.82"},
		{width: 114, heads: whole + "  routing", row: moved + "  from work · at i…  $1.82"},
		{
			width: 113,
			heads: "  session                                    on        model      state        started          requests    worth",
			row:   "↑ switchboard d28c                           side      opus-5-5   asking       12:02                 445   $48.20",
		},
		{
			width: 108,
			heads: "  session                               on        model      state        started          requests    worth",
			row:   "↑ switchboard d28c                      side      opus-5-5   asking       12:02                 445   $48.20",
		},
		{width: 88, heads: whole, row: moved},
		{
			width: 87,
			heads: "  session                   on        model      state        started          requests",
			row:   "↑ switchboard d28c          side      opus-5-5   asking       12:02                 445",
		},
		{
			width: 79,
			heads: "  session           on        model      state        started          requests",
			row:   "↑ switchboard d28c  side      opus-5-5   asking       12:02                 445",
		},
		{
			width: 78,
			heads: "  session                           on        model      state        requests",
			row:   "↑ switchboard d28c                  side      opus-5-5   asking            445",
		},
		{
			width: 73,
			heads: "  session                      on        model      state        requests",
			row:   "↑ switchboard d28c             side      opus-5-5   asking            445",
		},
		{
			width: 52,
			heads: "  session            on        state        requests",
			row:   "↑ switchboard d28c   side      asking            445",
		},
	}
	for _, tt := range tests {
		t.Run(strconv.Itoa(tt.width), func(t *testing.T) {
			f := listFrame(t, tt.width, 37, placedList(d28cMoved.placed("")))
			c := f.page(framedDoc(nil, nil), routedAt)
			top := f.top()
			if got := rowOf(c, top); got != tt.heads {
				t.Errorf("the heads read\n%q\nwant\n%q", got, tt.heads)
			}
			if got := rowOf(c, top+1); got != tt.row {
				t.Errorf("d28c's row reads\n%q\nwant\n%q", got, tt.row)
			}
		})
	}
}

var listLeaving = []listPart{listRouting, listWorth, listStarted, listModel}

func listLeasts(n listNaturals) map[listPart]int {
	return map[listPart]int{
		listSession: 11, listOn: min(n.on, 14), listModel: max(9, n.model), listState: 11,
		listStarted: max(15, n.started), listRequests: 8, listWorth: max(7, n.worth), listRouting: 24,
	}
}

func TestTheListsColumnsLeaveInTheirOrder(t *testing.T) {
	sessions := []listNaturals{{}, {project: len("switchboard"), name: len("d28c")}, {project: 24, name: 14}}
	said := []listNaturals{{}, {model: len("sonnet-5-5"), worth: len("$126.75+")}, {model: len("opus-5-5-preview"), worth: len("$11549.04+")}}
	for _, on := range []int{8, 14, 22} {
		for _, named := range sessions {
			for _, worded := range said {
				n := listNaturals{on: on, model: worded.model, worth: worded.worth, project: named.project, name: named.name}
				before := listColumnsOf(51, n)
				for width := 52; width <= 220; width++ {
					columns := listColumnsOf(width, n)
					for _, wrong := range slices.Concat(listLaidAsDesigned(width, n), listWidensSteadily(before, columns)) {
						t.Errorf("of %+v at %d, %s: %+v", n, width, wrong, columns)
					}
					before = columns
				}
			}
		}
	}
}

func listSessionCells(n listNaturals) (whole, natural int) {
	whole = n.name
	if n.project > 0 {
		whole = n.project + 1 + n.name
	}
	return whole, min(29, max(whole, 11))
}

func listWidensSteadily(before, after []listColumn) []string {
	back := 0
	for _, col := range after {
		if !slices.ContainsFunc(before, func(b listColumn) bool { return b.part == col.part }) {
			back += col.width + listGap
		}
	}
	narrowed := 0
	for _, p := range []listPart{listSession, listOn} {
		narrowed += max(before[p].width-after[p].width, 0)
	}
	switch {
	case back == 0 && narrowed > 0:
		return []string{fmt.Sprintf("the session or on narrows, by %d cells, with no column back", narrowed)}
	case back > 0 && narrowed != back-1:
		return []string{fmt.Sprintf("the session and on narrow by %d cells where %d came back, want %d", narrowed, back, back-1)}
	}
	return nil
}

func listLaidAsDesigned(width int, n listNaturals) []string {
	on := n.on
	whole, natural := listSessionCells(n)
	leasts, columns := listLeasts(n), listColumnsOf(width, n)
	shown := map[listPart]listColumn{}
	var wrong []string
	taken, x := -listGap, listFrom
	for _, col := range columns {
		if col.x != x || col.width < leasts[col.part] {
			wrong = append(wrong, fmt.Sprintf("%s is from %d, %d cells, want from %d, at least %d", col.head(), col.x, col.width, x, leasts[col.part]))
		}
		shown[col.part] = col
		taken += leasts[col.part] + listGap
		x = col.x + col.width + listGap
	}
	left := 0
	for left < len(listLeaving) && !hasPart(shown, listLeaving[left]) {
		left++
	}
	for _, p := range slices.Concat(listLeaving[left:], []listPart{listSession, listOn, listState, listRequests}) {
		if !hasPart(shown, p) {
			wrong = append(wrong, listPartFacts[p].head+" left out of turn")
		}
	}
	if room := width - listFrom; taken > room || left > 0 && taken+listGap+listReturns(leasts, listLeaving[left-1], on, natural) <= room {
		wrong = append(wrong, fmt.Sprintf("the leasts shown take %d of %d cells, %d columns left", taken, room, left))
	}
	session, routing, last := shown[listSession], shown[listRouting], columns[len(columns)-1]
	switch {
	case shown[listOn].width > leasts[listOn] && session.width < natural:
		wrong = append(wrong, "on takes cells past its least before the session's natural")
	case (hasPart(shown, listWorth) || hasPart(shown, listStarted)) && session.width < natural:
		wrong = append(wrong, "worth or started shows beside a session cut short")
	case hasPart(shown, listRouting) && (routing.x+routing.width != width || session.width < natural || session.width > max(natural, whole) || shown[listOn].width != on):
		wrong = append(wrong, "routing shows short of the last column, or beside a session or on cut short, or a session past its whole")
	case hasPart(shown, listRouting) && session.width < whole && routing.width > leasts[listRouting]:
		wrong = append(wrong, "routing takes cells past its least before the session's whole")
	case !hasPart(shown, listRouting) && (shown[listOn].width > on || last.x+last.width != width):
		wrong = append(wrong, "with routing left, a column but the session grows past its natural, or the row ends short of the last column")
	case !hasPart(shown, listRouting) && session.width > natural && shown[listOn].width != on:
		wrong = append(wrong, "with routing left, the session grows past its natural beside on cut short")
	}
	if listCut(shown, listModel, n.model) || listCut(shown, listWorth, n.worth) {
		wrong = append(wrong, "model or worth shown cut short")
	}
	return wrong
}

func listReturns(leasts map[listPart]int, p listPart, on, natural int) int {
	switch p {
	case listRouting:
		return leasts[p] + natural - leasts[listSession] + on - leasts[listOn]
	case listWorth, listStarted:
		return leasts[p] + natural - leasts[listSession]
	}
	return leasts[p]
}

func listCut(shown map[listPart]listColumn, p listPart, natural int) bool {
	col, ok := shown[p]
	return ok && col.width < natural
}

func hasPart(shown map[listPart]listColumn, p listPart) bool {
	_, ok := shown[p]
	return ok
}

func longListDoc() status.Document {
	doc := framedDoc(nil, nil)
	long := map[string]string{"work": "work-team-plan", "personal": "personal-research", "side": "side-hustle-consulting"}
	for i := range doc.Accounts {
		doc.Accounts[i].Label = long[doc.Accounts[i].ID]
	}
	return doc
}

func TestTheListHoldsLongNamesWholeWhereTheyFit(t *testing.T) {
	infra := listedSession{"db8a71e3", "~/Code/infra-terraform-modules", "side", idleFor(50 * time.Second), yesterdayClock(15, 8), 126, 1137, views.MarkMoved, 0}
	docs := listedSession{"3d7a8e12", "~/Code/docs-site-getting-started", "work", endedAt(10, 15), routedClock(1, 9, 40), 12, 84, views.NoMark, 0}
	tests := []struct {
		width int
		rows  []string
	}{
		{width: 108, rows: []string{
			"▸ infra-terraform-modules  plan  side-hustle-co…  opus-5-5   idle 50s     yesterday 15:08       126   $11.37",
			"  docs-site-getting-start… docs  work-team-plan   opus-5-5   ended 10:15  09:40                  12    $0.84",
		}},
		{width: 73, rows: []string{
			"▸ infra-terraform… plan  side-hustle-c…  opus-5-5   idle 50s          126",
			"  docs-site-getti… docs  work-team-plan  opus-5-5   ended 10:15        12",
		}},
		{width: 138, rows: []string{
			"▸ infra-terraform-modules   plan                        side-hustle-consulting  opus-5-5   idle 50s     yesterday 15:08       126   $11.37",
			"  docs-site-getting-started docs                        work-team-plan          opus-5-5   ended 10:15  09:40                  12    $0.84",
		}},
		{width: 173, rows: []string{
			"▸ infra-terraform-modules   plan  side-hustle-consulting  opus-5-5   idle 50s     yesterday 15:08       126   $11.37",
			"  docs-site-getting-started docs  work-team-plan          opus-5-5   ended 10:15  09:40                  12    $0.84",
		}},
	}
	for _, tt := range tests {
		t.Run(strconv.Itoa(tt.width), func(t *testing.T) {
			f := listFrame(t, tt.width, 30, placedList(infra.placed("plan"), docs.placed("docs")))
			c := f.page(longListDoc(), routedAt)
			for _, want := range tt.rows {
				named := strings.Fields(string([]rune(want)[2:]))[0]
				if got := rowOf(c, rowSaying(c, 2, named)); !strings.HasPrefix(got, want) {
					t.Errorf("%s's row reads\n%q\nwant it to start\n%q", named, got, want)
				}
			}
		})
	}
}

func TestTheListHoldsALongAccountWholeBesideShortSessions(t *testing.T) {
	api := listedSession{"7f3a5c90", "~/Code/api", "side", idleFor(50 * time.Second), routedClock(1, 12, 47), 126, 1137, views.NoMark, 0}
	tests := []struct {
		width      int
		heads, row string
	}{
		{
			width: 85,
			heads: "  session      on                   model      state        started          requests",
			row:   "  api auth     side-hustle-consul…  opus-5-5   idle 50s     12:47                 126",
		},
		{
			width: 90,
			heads: "  session      on               model      state        started          requests    worth",
			row:   "  api auth     side-hustle-co…  opus-5-5   idle 50s     12:47                 126   $11.37",
		},
		{
			width: 104,
			heads: "  session             on                      model      state        started          requests    worth",
			row:   "  api auth            side-hustle-consulting  opus-5-5   idle 50s     12:47                 126   $11.37",
		},
		{
			width: 108,
			heads: "  session                 on                      model      state        started          requests    worth",
			row:   "  api auth                side-hustle-consulting  opus-5-5   idle 50s     12:47                 126   $11.37",
		},
	}
	for _, tt := range tests {
		t.Run(strconv.Itoa(tt.width), func(t *testing.T) {
			f := listFrame(t, tt.width, 30, placedList(api.placed("auth")))
			c := f.page(longListDoc(), routedAt)
			if got := rowOf(c, f.top()); got != tt.heads {
				t.Errorf("the heads read\n%q\nwant\n%q", got, tt.heads)
			}
			if got := rowOf(c, rowSaying(c, 2, "api")); got != tt.row {
				t.Errorf("api's row reads\n%q\nwant\n%q", got, tt.row)
			}
		})
	}
}

func labelledListDoc() status.Document {
	doc := framedDoc(nil, nil)
	labels := map[string]string{"work": "north", "personal": "south", "side": "east"}
	for i := range doc.Accounts {
		doc.Accounts[i].Label = labels[doc.Accounts[i].ID]
	}
	return doc
}

func TestTheListsRoutingSaysWhyInAWordOrTwoNamingEachAccountByItsLabel(t *testing.T) {
	capped := status.ReasonMovedOff + "work " + status.WhyReserve
	tests := []struct {
		name    string
		routing views.RoutingSaid
		want    string
	}{
		{name: "at its cap, costed", routing: movedBy(capped, "work", 182), want: "from north · at its cap  $1.82"},
		{name: "at its limit", routing: movedBy(status.ReasonMovedOff+"work "+status.WhyLimit, "work", 0), want: "from north · at its limit"},
		{name: "refused", routing: movedBy(status.ReasonMovedOff+"work "+status.WhyRefused, "work", 0), want: "from north · refused"},
		{name: "no room", routing: movedBy(status.ReasonMovedOff+"work "+status.WhyNoRoom, "work", 0), want: "from north · no room"},
		{name: "compacted", routing: movedBy(status.Compacted("side", 0.354), "personal", 77), want: "from south · compacted  $0.77"},
		{name: "rescored", routing: movedBy(status.Rescored(15*time.Hour), "personal", 0), want: "from south · rescored after 15h idle"},
		{name: "moved by a pin", routing: movedBy(status.ReasonMovedByPin, "work", 0), want: "from north · pinned"},
		{name: "its pin yields", routing: movedBy(status.ReasonPinYields+"side has no room", "personal", 0), want: "from south · pin yields"},
		{name: "back where it was", routing: movedBy(status.ReasonBack, "personal", 0), want: "from south · back where it was"},
		{name: "passing an account over", routing: movedBy(status.PassingOver(status.ReasonGlobalPin, "personal"), "work", 0),
			want: "from north · south under pressure"},
		{name: "sent again after a limit", routing: views.RoutingSaid{
			Brief: status.BriefTriedWords(status.ReasonMovedOff+"work "+status.WhyLimit, status.Facts{From: "work", To: "side"}, status.Tried{Account: "work", Why: status.WhyLimit}), From: "work",
			Cost: cents(98),
		}, want: "from north · at its limit  $0.98"},
		{name: "pinned there on its own", routing: views.RoutingSaid{Brief: status.BriefWords(status.ReasonPinned, status.Facts{})}, want: "pinned"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := d28cMoved.listed()
			s.Routing = tt.routing
			f := listFrame(t, 160, 37, listedLog(s))
			c := f.page(labelledListDoc(), routedAt)
			row := rowOf(c, f.top()+1)
			if !strings.HasSuffix(row, "  "+tt.want) {
				t.Errorf("d28c's row reads\n%q\nwant its routing\n%q", row, tt.want)
			}
			for _, id := range []string{"work", "personal", "side"} {
				if strings.Contains(row, id) {
					t.Errorf("d28c's row names %s by its id:\n%q", id, row)
				}
			}
		})
	}
}

func TestTheListsWorthAndModelAreWholeBeforeRoutingGrows(t *testing.T) {
	big := d28cMoved.listed()
	big.Model, big.Worth = sonnet, views.Worth{Amount: cents(54904), Unpriced: []string{"claude-opus-9"}}
	big.Routing = movedBy(status.Compacted("side", 0.354), "personal", 77)
	small := framedList().Sessions[1]
	for _, width := range []int{160, 200} {
		t.Run(strconv.Itoa(width), func(t *testing.T) {
			f := listFrame(t, width, 37, listedLog(big, small.ListedSession))
			c := f.page(labelledListDoc(), routedAt)
			row := rowOf(c, f.top()+1)
			for _, whole := range []string{"sonnet-5-5 ", " $549.04+  ", "from south · compacted  $0.77"} {
				if !strings.Contains(row, whole) {
					t.Errorf("d28c's row reads\n%q\nwant %q whole", row, whole)
				}
			}
			other := rowOf(c, f.top()+2)
			if columnOf(other, "$27.15")+len("$27.15") != columnOf(row, "$549.04+")+len("$549.04+") {
				t.Errorf("the worths don't end at their column's end alike:\n%q\n%q", row, other)
			}
		})
	}
}

func TestTheListsColumnsHoldStill(t *testing.T) {
	doc := longListDoc()
	arrives := listedSession{"f00d4e21", "~/Code/a-directory-named-at-great-length", "an-account-named-at-great-length", answering, routedClock(1, 14, 40), 3, 21, views.MarkAnswering, 0}
	for _, width := range []int{52, 73, 108, 160} {
		t.Run(strconv.Itoa(width), func(t *testing.T) {
			f := listFrame(t, width, 17, framedList())
			still := f.listing(doc, routedAt).columns
			f.Scroll = 6
			if got := f.listing(doc, routedAt).columns; !slices.Equal(got, still) {
				t.Errorf("scrolled, its columns are\n%+v\nwant\n%+v", got, still)
			}
			f.SessionsTab.Log.Sessions = slices.Concat([]views.PeriodSession{arrives.logged()}, f.SessionsTab.Log.Sessions)
			if got := f.listing(doc, routedAt).columns; !slices.Equal(got, still) {
				t.Errorf("with %s arrived, its columns are\n%+v\nwant\n%+v", arrives.dir, got, still)
			}
		})
	}
}

func TestTheListsStateIsInkedByWhatItsDoing(t *testing.T) {
	stale := func(a views.Activity) views.Activity {
		a.Stale = true
		return a
	}
	tests := []struct {
		name  string
		doing views.Activity
		said  string
		ink   ink
		mark  views.RowMark
	}{
		{name: "asking", doing: asking, said: "asking", ink: keyInk, mark: views.MarkAsking},
		{name: "answering", doing: answering, said: "answering", ink: keyInk, mark: views.MarkAnswering},
		{name: "asking as last known", doing: stale(asking), said: "asking", ink: dimInk, mark: views.MarkAsking},
		{name: "answering as last known", doing: stale(answering), said: "answering", ink: dimInk, mark: views.MarkAnswering},
		{name: "refused as last known", doing: stale(views.Activity{Doing: views.Refused, Status: 429}), said: "✕ 429", ink: dimInk},
		{name: "throttled as last known", doing: stale(views.Activity{Doing: views.Throttled, Status: 429}), said: "… 429", ink: dimInk},
		{name: "refused", doing: views.Activity{Doing: views.Refused, Status: 429}, said: "✕ 429", ink: exhaustedInk},
		{name: "throttled", doing: views.Activity{Doing: views.Throttled, Status: 429}, said: "… 429", ink: dimInk},
		{name: "idle", doing: idleFor(34 * time.Second), said: "idle 34s", ink: mutedInk},
		{name: "ended", doing: endedAt(11, 21), said: "ended 11:21", ink: mutedInk},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := d28cMoved
			s.doing = tt.doing
			if tt.mark != views.NoMark {
				s.mark = tt.mark
			}
			f := listFrame(t, 160, 37, listOf(s))
			c := f.page(framedDoc(nil, nil), routedAt)
			y, x := rowSaying(c, 2, "d28c"), strings.Index(rowOf(c, f.top()), "state")
			if got := strings.TrimSpace(glyphsAt(c, x, y, 11)); got != tt.said {
				t.Errorf("its state reads %q, want %q", got, tt.said)
			}
			if got := c.at(x, y).ink; got != tt.ink {
				t.Errorf("its state is in %+v, want %+v", got, tt.ink)
			}
			if mark := c.at(0, y); tt.mark != views.NoMark && (mark.glyph != tt.mark.String() || mark.ink != tt.ink) {
				t.Errorf("its mark is %q in %+v, want %q in %+v", mark.glyph, mark.ink, tt.mark, tt.ink)
			}
		})
	}
}

func TestTheListsLinesAndItsEndedRule(t *testing.T) {
	db8a := listedSession{"db8a71e3", "~/Code/infra", "side", idleFor(50 * time.Second), yesterdayClock(15, 8), 126, 1137, views.MarkMoved, 66}
	b519 := listedSession{"5b19d3e7", "~/Code/mobile", "personal", endedAt(11, 21), routedClock(1, 10, 2), 38, 312, views.NoMark, 0}
	tests := []struct {
		name  string
		list  *views.SessionLog
		lines []string
		today string
	}{
		{
			name: "running alone", list: listOf(db8a, d28cMoved),
			lines: []string{"▸ db8a", "↑ d28c", ""},
			today: "today  2 sessions · 571 requests · $59.57 at API prices",
		},
		{
			name: "running, then ended", list: listOf(d28cMoved, b519),
			lines: []string{"↑ d28c", "  ended today  ─", "  5b19", ""},
			today: "today  2 sessions · 483 requests · $51.32 at API prices",
		},
		{
			name: "ended alone", list: listOf(b519),
			lines: []string{"  ended today  ─", "  5b19", ""},
			today: "today  1 session · 38 requests · $3.12 at API prices",
		},
		{name: "none", list: listOf(), lines: []string{"  no sessions today", ""}, today: "today  no sessions"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := listFrame(t, 160, 37, tt.list)
			c := f.page(framedDoc(nil, nil), routedAt)
			for i, want := range tt.lines {
				if got := rowOf(c, f.top()+1+i); !strings.HasPrefix(got, want) || want == "" && got != "" {
					t.Errorf("line %d reads %q, want it to start %q", i+1, got, want)
				}
			}
			if got := strings.TrimSpace(rowOf(c, 35)); got != tt.today {
				t.Errorf("the today line reads %q, want %q", got, tt.today)
			}
		})
	}
}

func TestTheEndedRuleAndTheEmptyListsInks(t *testing.T) {
	ended := listedSession{"5b19d3e7", "~/Code/mobile", "personal", endedAt(11, 21), routedClock(1, 10, 2), 38, 312, views.NoMark, 0}
	f := listFrame(t, 120, 37, listOf(ended))
	c := f.page(framedDoc(nil, nil), routedAt)
	y := f.top() + 1
	if got := rowOf(c, y); got != "  ended today  "+rule(105) {
		t.Errorf("the ended rule reads %q, want it ruled to the last column", got)
	}
	if words, ruled := c.at(2, y).ink, c.at(119, y).ink; words != dimInk || ruled != borderInk {
		t.Errorf("the ended rule's words are in %+v and its rule %+v, want %+v and %+v", words, ruled, dimInk, borderInk)
	}
	f.SessionsTab.Log = listOf()
	c = f.page(framedDoc(nil, nil), routedAt)
	if got := c.at(2, y).ink; got != faintInk {
		t.Errorf("no sessions today is in %+v, want %+v", got, faintInk)
	}
}

func TestThePeriodLine(t *testing.T) {
	unpriced := listOf(d28cMoved)
	unpriced.All.Worth = views.Worth{Unpriced: []string{"no_usage"}}
	week := logOver(views.LengthThisWeek.Now(), d28cMoved)
	tests := []struct {
		name          string
		width, height int
		list          *views.SessionLog
		rows          map[int]string
	}{
		{name: "this week", width: 160, height: 37, list: week, rows: map[int]string{
			35: "this week  1 session · 445 requests · $48.20 at API prices",
		}},
		{name: "wide", width: 160, height: 37, list: framedList(), rows: map[int]string{
			34: "", 35: "today  14 sessions · 1,240 requests · $126.02 at API prices",
		}},
		{name: "at 80 columns, a row", width: 80, height: 30, list: framedList(), rows: map[int]string{
			27: "", 28: "today  14 sessions · 1,240 requests · $126.02 at API prices",
		}},
		{name: "on a phone, two rows", width: 52, height: 33, list: framedList(), rows: map[int]string{
			29: "", 30: "today  14 sessions · 1,240 requests", 31: "$126.02 at API prices",
		}},
		{name: "unpriced", width: 160, height: 37, list: unpriced, rows: map[int]string{
			35: "today  1 session · 445 requests · unpriced",
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := listFrame(t, tt.width, tt.height, tt.list)
			c := f.page(framedDoc(nil, nil), routedAt)
			for y, want := range tt.rows {
				if got := rowOf(c, y); got != want {
					t.Errorf("row %d reads\n%q\nwant\n%q", y+1, got, want)
				}
			}
		})
	}
}

func TestThePeriodLinesInks(t *testing.T) {
	f := listFrame(t, 160, 37, framedList())
	c := f.page(framedDoc(nil, nil), routedAt)
	for x, want := range map[int]ink{0: dimInk, 7: secondaryInk, 9: mutedInk, 21: secondaryInk, 27: mutedInk, 38: strongInk, 46: mutedInk} {
		if got := c.at(x, 35).ink; got != want {
			t.Errorf("column %d of the today line is in %+v, want %+v", x+1, got, want)
		}
	}
}

func TestASessionOfNoRequestsTodayAndOfNoKnownStart(t *testing.T) {
	quiet := listedSession{"db8a71e3", "~/Code/infra", "side", idleFor(9 * time.Minute), time.Time{}, 0, 0, views.NoMark, 0}
	f := listFrame(t, 160, 37, listOf(quiet))
	c := f.page(framedDoc(nil, nil), routedAt)
	y := f.top() + 1
	row := rowOf(c, y)
	if want := "  db8a" + strings.Repeat(" ", 9) + "side      opus-5-5   idle 9m" + strings.Repeat(" ", 30) + "0        —"; row != want {
		t.Errorf("its row reads\n%q\nwant\n%q", row, want)
	}
	if got := c.at(columnOf(row, "—"), y).ink; got != faintInk {
		t.Errorf("its worth is in %+v, want %+v", got, faintInk)
	}
}

func TestTheListCutsItsCellsToTheirWidths(t *testing.T) {
	long := listedSession{"d28c5e17", "~/Code/a-project-named-at-length", "an-account-named-at-length", asking, routedClock(1, 12, 2), 445, 4820, views.MarkAsking, 0}
	tests := []struct {
		width int
		row   string
	}{
		{width: 160, row: "↑ a-project-named-at-length a-terminal-named-at-length  an-acco…  opus-5-5   asking       12:02                 445   $48.20"},
		{width: 108, row: "↑ a-project-named-at-l… a-terminal-na…  an-acco…  opus-5-5   asking       12:02                 445   $48.20"},
		{width: 52, row: "↑ a-pro… a-termina…  an-acco…  asking            445"},
	}
	for _, tt := range tests {
		t.Run(strconv.Itoa(tt.width), func(t *testing.T) {
			f := listFrame(t, tt.width, 37, placedList(long.placed("a-terminal-named-at-length")))
			c := f.page(framedDoc(nil, nil), routedAt)
			if got := rowOf(c, f.top()+1); got != tt.row {
				t.Errorf("its row reads\n%q\nwant\n%q", got, tt.row)
			}
		})
	}
}

func TestTheListRunsDownToItsPeriodLine(t *testing.T) {
	doc := framedDoc(nil, nil)
	f := listFrame(t, 160, 24, framedList())
	if got := f.Scrolling(doc, routedAt); got.Most != 0 {
		t.Errorf("it scrolls %+v, want nowhere", got)
	}
	c := f.page(doc, routedAt)
	for y, want := range map[int]string{7: "▸ db8a", 21: "  8a2c", 22: "today  14"} {
		if got := rowOf(c, y); !strings.HasPrefix(got, want) {
			t.Errorf("row %d reads %q, want it to start %q", y+1, got, want)
		}
	}
}

// At 160 by 23, 13 rows show 15 lines, so 2 rows scroll. A page down is 12, as
// the rule passed over is no row of its own.
func TestTheListScrollsUnderItsHeads(t *testing.T) {
	doc := framedDoc(nil, nil)
	f := listFrame(t, 160, 23, framedList())
	if got, want := f.Scrolling(doc, routedAt), (Scrolling{Most: 2, Page: 12}); got != want {
		t.Errorf("it scrolls %+v, want %+v", got, want)
	}
	if x, y, width, rows := f.scrolls(doc, routedAt); x != 0 || y != 7 || width != 160 || rows != 13 {
		t.Errorf("what scrolls is from %d along row %d, %d wide and %d rows, want its lines' rows, 8 to 20, across the frame", x, y+1, width, rows)
	}
	tests := []struct {
		scroll int
		rows   map[int]string
	}{
		{scroll: 0, rows: map[int]string{7: "▸ db8a", 19: "  5e7d", 20: "today  14", 21: "  ▼ 2 more sessions"}},
		{scroll: 1, rows: map[int]string{7: "  9c2e", 19: "  4b0e", 20: "today  14", 21: "  ▲ 1 more session · ▼ 1 more session"}},
		{scroll: 5, rows: map[int]string{6: "  session", 7: "↑ d28c", 11: "  ended today", 12: "  5b19", 19: "  8a2c", 20: "today  14", 21: "  ▲ 2 more sessions"}},
	}
	for _, tt := range tests {
		f.Scroll = tt.scroll
		c := f.page(doc, routedAt)
		for y, want := range tt.rows {
			if got := rowOf(c, y); !strings.HasPrefix(got, want) {
				t.Errorf("scrolled %d, row %d reads %q, want it to start %q", tt.scroll, y+1, got, want)
			}
		}
	}
}

func TestTheListsMarkIsInDetailsInks(t *testing.T) {
	f := listFrame(t, 160, 23, framedList())
	f.Scroll = 1
	c := f.page(framedDoc(nil, nil), routedAt)
	for x, want := range map[int]ink{2: keyMarkInk, 4: mutedInk, 19: faintInk, 21: keyMarkInk} {
		if got := c.at(x, 21).ink; got != want {
			t.Errorf("column %d of the mark is in %+v, want %+v", x+1, got, want)
		}
	}
}

func TestTheListEndsNoPageOnItsEndedRule(t *testing.T) {
	doc := framedDoc(nil, nil)
	f := listFrame(t, 160, 17, framedList())
	if got, want := f.Scrolling(doc, routedAt), (Scrolling{Most: 8, Page: 6}); got != want {
		t.Errorf("unscrolled, it scrolls %+v, want %+v", got, want)
	}
	for scroll, rows := range map[int]map[int]string{
		0: {7: "▸ db8a", 12: "↓ c61b", 13: ""},
		6: {7: "  ended today", 8: "  5b19", 13: "  5e7d"},
	} {
		f.Scroll = scroll
		c := f.page(doc, routedAt)
		for y, want := range rows {
			if got := rowOf(c, y); !strings.HasPrefix(got, want) || want == "" && got != "" {
				t.Errorf("scrolled %d, row %d reads %q, want it to start %q", scroll, y+1, got, want)
			}
		}
	}
}

func TestTheListOfARowShowsNoEndedRule(t *testing.T) {
	doc := framedDoc(nil, nil)
	list := framedList()
	f := listFrame(t, 160, 11, list)
	if got, want := f.Scrolling(doc, routedAt), (Scrolling{Most: len(list.Sessions) - 1, Page: 1}); got != want {
		t.Errorf("it scrolls %+v, want %+v", got, want)
	}
	for i, s := range list.Sessions {
		f.Scroll = i
		if got, want := rowOf(f.page(doc, routedAt), 7), status.ShownID(s.Session); !strings.Contains(got, want) {
			t.Errorf("scrolled %d, row 8 reads %q, want session %s", i, got, want)
		}
	}
	f = listFrame(t, 160, 12, list)
	f.Scroll = 6
	c := f.page(doc, routedAt)
	for y, want := range map[int]string{7: "  ended today", 8: "  5b19"} {
		if got := rowOf(c, y); !strings.HasPrefix(got, want) {
			t.Errorf("at two rows, scrolled 6, row %d reads %q, want it to start %q", y+1, got, want)
		}
	}
}

func TestThePeriodLineKeepsBothRowsAtTheListsLeast(t *testing.T) {
	doc := framedDoc(nil, nil)
	list := framedList()
	f := listFrame(t, 52, 15, list)
	if got, want := f.Scrolling(doc, routedAt), (Scrolling{Most: len(list.Sessions) - 1, Page: 1}); got != want {
		t.Errorf("it scrolls %+v, want %+v", got, want)
	}
	c := f.page(doc, routedAt)
	last := f.Height - underView
	want := []string{"today  14 sessions · 1,240 requests", "$126.02 at API prices"}
	got := []string{rowOf(c, last-1), rowOf(c, last)}
	if over := rowOf(c, last-2); !slices.Equal(got, want) || !strings.HasPrefix(over, "▸ db8a") {
		t.Errorf("the period line reads %q under %q, want %q under db8a's row", got, over, want)
	}
}

func TestTheSessionChosenIsLitAcrossTheWidth(t *testing.T) {
	doc := framedDoc(nil, nil)
	tests := []struct {
		name   string
		chosen string
		scroll int
		want   []int
	}{
		{name: "none chosen"},
		{name: "d28c", chosen: "d28c5e17", want: []int{9}},
		{name: "8a2c, ended", chosen: "8a2c5e7b", scroll: 2, want: []int{19}},
		{name: "db8a, scrolled out of view", chosen: "db8a71e3", scroll: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := listFrame(t, 160, 23, framedList())
			f.SessionsTab.Chosen, f.Scroll = Plug{Session: tt.chosen}, tt.scroll
			c := f.page(doc, routedAt)
			var lit []int
			for y := range f.Height {
				if c.at(0, y).ink.on == litInk && c.at(f.Width-1, y).ink.on == litInk {
					lit = append(lit, y)
				}
			}
			if !slices.Equal(lit, tt.want) {
				t.Errorf("rows %v are lit, want %v", lit, tt.want)
			}
		})
	}
	f := listFrame(t, 160, 37, framedList())
	f.SessionsTab.Chosen = Plug{Session: "d28c5e17"}
	if got, want := f.page(doc, routedAt).at(0, 9).ink, (ink{token: keyInk.token, bold: true, on: litInk}); got != want {
		t.Errorf("d28c's mark, chosen, is in %+v, want %+v", got, want)
	}
}

func TestAClickOnTheListsRowChoosesItsSession(t *testing.T) {
	doc := framedDoc(nil, nil)
	f := listFrame(t, 160, 23, framedList())
	f.Scroll = 1
	var got []Target
	for _, target := range f.Targets(doc, routedAt) {
		if target.On == OnSession {
			got = append(got, target)
		}
	}
	ids := []string{"9c2e47b1", "d28c5e17", "41e0b6c2", "7f3a0c94", "c61b2f8d", "", "5b19d3e7", "3d7a8e12", "e0c4f5a9", "a8f1b2c6", "2b6d9f04", "5e7d0a3b", "4b0e6c1f"}
	var want []Target
	for i, id := range ids {
		if id != "" {
			want = append(want, Target{Y: 7 + i, Width: 160, On: OnSession, Session: id})
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("the List's targets are\n%+v\nwant\n%+v", got, want)
	}
}

func TestTheListUnbuiltDrawsNothing(t *testing.T) {
	doc := framedDoc(nil, nil)
	f := listFrame(t, 160, 37, nil)
	c := f.page(doc, routedAt)
	for y := f.top(); y < f.Height-1; y++ {
		if got := rowOf(c, y); got != "" {
			t.Errorf("row %d reads %q, want it blank", y+1, got)
		}
	}
	if got := f.Scrolling(doc, routedAt); got != (Scrolling{}) {
		t.Errorf("it scrolls %+v, want nowhere", got)
	}
	for _, target := range f.Targets(doc, routedAt) {
		if target.On == OnSession {
			t.Errorf("%+v takes a click, want none", target)
		}
	}
}

func septemberClock(day, hour, minute int) time.Time {
	return time.Date(2026, 9, day, hour, minute, 0, 0, time.UTC)
}

func endedAtOn(at time.Time) views.Activity {
	return views.Activity{Doing: views.Ended, Since: at}
}

func TestTheLogGroupsEndedSessionsUnderTheirDaysRules(t *testing.T) {
	b519 := listedSession{"5b19d3e7", "~/Code/mobile", "personal", endedAt(11, 21), routedClock(1, 10, 2), 38, 312, views.NoMark, 0}
	e5d7 := listedSession{"5e7d0a3b", "~/Code/api", "side", endedAt(0, 41), yesterdayClock(23, 47), 17, 128, views.NoMark, 0}
	b931 := listedSession{"9b31c4d2", "~/Code/switchboard", "work", endedAtOn(septemberClock(30, 18, 20)), septemberClock(30, 14, 5), 402, 4790, views.NoMark, 0}
	a904 := listedSession{"9a04e1f7", "~/Code/api", "side", endedAtOn(septemberClock(29, 18, 25)), septemberClock(28, 13, 10), 400, 5500, views.NoMark, 0}
	f47b := listedSession{"47bf2a90", "~/Code/switchboard", "personal", endedAtOn(septemberClock(21, 18, 22)), septemberClock(20, 23, 0), 240, 2490, views.NoMark, 0}
	f := listFrame(t, 160, 37, logOver(views.LengthThirtyDays.Now(), d28cMoved, b519, e5d7, b931, a904, f47b))
	c := f.page(framedDoc(nil, nil), routedAt)
	top, started := f.top(), strings.Index(rowOf(c, f.top()), "started")
	tests := []struct {
		line, started, state string
	}{
		{line: "↑ d28c", started: "12:02", state: "asking"},
		{line: "  ended today  ─"},
		{line: "  5b19", started: "10:02", state: "ended 11:21"},
		{line: "  5e7d", started: "yesterday 23:47", state: "ended 00:41"},
		{line: "  ended yesterday  ─"},
		{line: "  9b31", started: "14:05", state: "ended 18:20"},
		{line: "  ended Tue  ─"},
		{line: "  9a04", started: "Mon 13:10", state: "ended 18:25"},
		{line: "  ended Mon 21 Sep  ─"},
		{line: "  47bf", started: "Sun 20 Sep 23:00", state: "ended 18:22"},
	}
	state := strings.Index(rowOf(c, top), "state")
	for i, tt := range tests {
		y := top + 1 + i
		if got := rowOf(c, y); !strings.HasPrefix(got, tt.line) {
			t.Errorf("line %d reads %q, want it to start %q", i+1, got, tt.line)
		}
		if tt.started == "" {
			continue
		}
		if got := strings.TrimSpace(glyphsAt(c, started, y, 16)); got != tt.started {
			t.Errorf("%s started %q, want %q", strings.TrimSpace(tt.line), got, tt.started)
		}
		if got := strings.TrimSpace(glyphsAt(c, state, y, 11)); got != tt.state {
			t.Errorf("%s's state reads %q, want %q", strings.TrimSpace(tt.line), got, tt.state)
		}
	}
}

func TestTheListsStartedIsAsWideAsTheWholeLogsWidest(t *testing.T) {
	log := heldDay()
	wide := listedSession{"47bf2a90", "~/Code/switchboard", "personal", endedAtOn(septemberClock(21, 18, 22)), septemberClock(20, 23, 0), 240, 2490, views.NoMark, 0}
	log.Sessions = append(log.Sessions, wide.logged())
	doc := framedDoc(nil, nil)
	startedWidth := func(f Frame) int {
		for _, col := range f.listing(doc, routedAt).columns {
			if col.part == listStarted {
				return col.width
			}
		}
		return 0
	}
	for _, measured := range []bool{false, true} {
		f := listFrame(t, 160, 16, log)
		if measured {
			f.SessionsTab.Measured = MeasureLog(log, routedAt, f.Dial)
		}
		top := startedWidth(f)
		f.Scroll = f.Scrolling(doc, routedAt).Most
		if foot := startedWidth(f); top != 16 || foot != top {
			t.Errorf("measured as built %t, started is %d cells at the top and %d at the foot, want 16 at both, as Sun 20 Sep 23:00", measured, top, foot)
		}
	}
}

func heldDay() *views.SessionLog {
	return daysLog(10, 3)
}

func daysLog(perDay ...int) *views.SessionLog {
	sessions := []listedSession{d28cMoved}
	n := 0
	for day, count := range perDay {
		for i := range count {
			at := septemberClock(30-day, 20-i, 0)
			id := fmt.Sprintf("%04x0000", 0xa000+n)
			sessions = append(sessions, listedSession{id, "~/Code/infra", "work", endedAtOn(at), at.Add(-time.Hour), 10, 100, views.NoMark, 0})
			n++
		}
	}
	return logOver(views.LengthThirtyDays.Now(), sessions...)
}

func TestRowsRevealARowAtTheNearestOffsetThatShowsIt(t *testing.T) {
	nearest := func(p rowsPaged, at, r int) int {
		for d := range p.most() + 1 {
			if up := at - d; up >= 0 && p.shows(up, r) {
				return up
			}
			if down := at + d; d > 0 && down <= p.most() && p.shows(down, r) {
				return down
			}
		}
		return at
	}
	for _, log := range []*views.SessionLog{heldDay(), daysLog(10, 1, 8), daysLog(1, 1, 1, 6)} {
		l := listFrame(t, 160, 16, log).listing(framedDoc(nil, nil), routedAt)
		for _, inserts := range []bool{true, false} {
			p := l.paged()
			p.inserts = inserts
			for r, line := range l.lines {
				if line.ruled {
					continue
				}
				for at := range p.most() + 1 {
					if got, want := p.revealing(at, r), nearest(p, at, r); got != want {
						t.Errorf("of %d lines, held over %t, from %d, row %d is revealed at %d, want %d", len(l.lines), inserts, at, r, got, want)
					}
				}
			}
		}
	}
}

func TestTheListPagesThroughEverySessionEitherWay(t *testing.T) {
	for _, log := range []*views.SessionLog{heldDay(), daysLog(10, 1, 8), daysLog(1, 1, 1, 6)} {
		lines := sessionLines(log.Sessions)
		for rows := 2; rows <= 8; rows++ {
			p := listFrame(t, 160, 16, log).listing(framedDoc(nil, nil), routedAt).paged()
			p.rows = rows
			walk := func(from, pages int) map[int]bool {
				seen := make(map[int]bool)
				for offset, before := from, -1; offset != before; before, offset = offset, p.scrolling(offset).Paged(offset, pages) {
					shownFrom, to := p.shown(offset)
					for r := p.top(shownFrom, to); r < to; r++ {
						seen[r] = true
					}
				}
				return seen
			}
			down, up := walk(0, 1), walk(p.most(), -1)
			for r, l := range lines {
				if l.row() && (!down[r] || !up[r]) {
					t.Errorf("of %d lines in %d rows, %s shows paged down %t, up %t; want both", len(lines), rows, l.session.Session, down[r], up[r])
				}
			}
		}
	}
}

func TestADaysRuleStaysAtTheTopWhileItsSessionsScrollUnderIt(t *testing.T) {
	doc := framedDoc(nil, nil)
	tests := []struct {
		name   string
		log    *views.SessionLog
		scroll int
		rows   map[int]string
		first  string
	}{
		{
			name: "to the day's first session", log: heldDay(), scroll: 1,
			rows:  map[int]string{7: "  ended yesterday  ─", 8: "  a000", 12: "  a004", 14: "  ▲ 1 more session · ▼ 8 more sessions"},
			first: "a0000000",
		},
		{
			name: "past it, into its sessions", log: heldDay(), scroll: 3,
			rows:  map[int]string{7: "  ended yesterday  ─", 8: "  a002", 12: "  a006", 14: "  ▲ 3 more sessions · ▼ 6 more sessions"},
			first: "a0020000",
		},
		{
			name: "to the day's last session", log: heldDay(), scroll: 10,
			rows:  map[int]string{7: "  ended yesterday  ─", 8: "  a009", 9: "  ended Tue  ─", 10: "  a00a", 14: "  ▲ 10 more sessions"},
			first: "a0090000",
		},
		{
			name: "to a day's only session", log: daysLog(10, 1, 8), scroll: 11,
			rows:  map[int]string{7: "  ended Tue  ─", 8: "  a00a", 9: "  ended Mon  ─", 10: "  a00b", 12: "  a00d", 14: "  ▲ 11 more sessions · ▼ 5 more sessions"},
			first: "a00a0000",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := listFrame(t, 160, 16, tt.log)
			f.Scroll = tt.scroll
			c := f.page(doc, routedAt)
			for y, want := range tt.rows {
				if got := rowOf(c, y); !strings.HasPrefix(got, want) {
					t.Errorf("row %d reads %q, want it to start %q", y+1, got, want)
				}
			}
			var first Target
			for _, target := range f.Targets(doc, routedAt) {
				if target.On == OnSession && (first.Session == "" || target.Y < first.Y) {
					first = target
				}
			}
			if first.Y != 8 || first.Session != tt.first {
				t.Errorf("the first row a click takes is %d, of %q; want 9, of %s", first.Y+1, first.Session, tt.first)
			}
		})
	}
}

func TestEveryRowTheListScrollsDrawsAnotherPage(t *testing.T) {
	doc := framedDoc(nil, nil)
	f := listFrame(t, 160, 16, daysLog(10, 1, 8))
	most := f.Scrolling(doc, routedAt).Most
	before := strings.Join(textOf(f.page(doc, routedAt).rows(Look{})), "\n")
	for scroll := 1; scroll <= most; scroll++ {
		f.Scroll = scroll
		page := strings.Join(textOf(f.page(doc, routedAt).rows(Look{})), "\n")
		if page == before {
			t.Errorf("scrolled to %d, the List draws the page it drew a row before:\n%s", scroll, page)
		}
		before = page
	}
}

func TestTheDialShowsOnTheListAlone(t *testing.T) {
	doc := framedDoc(nil, nil)
	f := listFrame(t, 160, 37, logOver(views.LengthThirtyDays.Now()))
	f = f.over(views.LengthThirtyDays.Now())
	if got := textOf(f.Draw(doc, routedAt))[f.headingY()]; !strings.HasSuffix(got, "─   - 30 days +  < now >") {
		t.Errorf("on the List, the heading reads %q, want it to end with the readout", got)
	}
	f.SessionsTab.Shown = SessionsSwitchboard
	if got := textOf(f.Draw(doc, routedAt))[f.headingY()]; strings.Contains(got, "<") {
		t.Errorf("on the Switchboard, the heading reads %q, want no dial", got)
	}
}
