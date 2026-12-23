package dashboard

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

var projectsWidths = []int{52, 73, 108, 160, 173}

const projectsTall = 90

func overGone(t *testing.T, f Frame, period views.Period) Frame {
	t.Helper()
	f.Period, f.Dial = period, views.DialOf(period, routedAt, time.Monday, time.Time{})
	if !f.Dial.Gone() {
		t.Fatalf("the dial of %s isn't gone at %s", f.Dial.Name(), routedAt)
	}
	return f
}

func weekBack(t *testing.T) views.Period {
	t.Helper()
	return listStepsBack(t, views.LengthThisWeek, 1)
}

func projectsColumnsOf(f Frame) []projectColumn {
	return projectsListOf(f, len(f.Projects.rows()), true, routedAt).columns
}

func projectsColumn(columns []projectColumn, p projectsPart) (projectColumn, bool) {
	i := slices.IndexFunc(columns, func(c projectColumn) bool { return c.part == p })
	if i < 0 {
		return projectColumn{}, false
	}
	return columns[i], true
}

func TestTheProjectsListOfAPeriodGoneHasNoLiveColumn(t *testing.T) {
	for _, width := range projectsWidths {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			rows := projectRows(3)
			rows[0].Live = 2
			now := projectsFrame(t, width, projectsTall, rows, 0, nil)
			atNow := projectsColumnsOf(now)
			if _, ok := projectsColumn(atNow, listedLive); !ok {
				t.Fatalf("at %d at now, the list has no live column, want one", width)
			}
			rows[0].Live = 0
			gone := projectsColumnsOf(overGone(t, projectsFrame(t, width, projectsTall, rows, 0, nil), weekBack(t)))
			if _, ok := projectsColumn(gone, listedLive); ok {
				t.Errorf("at %d over last week, the list has a live column, want none", width)
			}
			for _, col := range atNow {
				if _, ok := projectsColumn(gone, col.part); col.part != listedLive && !ok {
					t.Errorf("at %d over last week, the list has no column %d, which shows at now", width, col.part)
				}
			}
			if last := gone[len(gone)-1]; last.x+last.width != width {
				t.Errorf("at %d over last week, the list ends at %d, want the frame's edge", width, last.x+last.width)
			}
			heads := textOf(overGone(t, projectsFrame(t, width, projectsTall, rows, 0, nil), weekBack(t)).page(framedDoc(nil, nil), routedAt).rows(Look{}))
			if y := rowWith(heads, "project"); y < 0 || strings.Contains(heads[y], " live ") {
				t.Errorf("at %d over last week, the list's heads read %q, want no live", width, heads[max(y, 0)])
			}
		})
	}
}

// Each time is built in the local zone, as the period's days are.
func TestTheLastOfAPeriodGoneIsATimeOfThePeriod(t *testing.T) {
	const lastFrom = 73
	today := routedAt.Local()
	yesterday := time.Date(today.Year(), today.Month(), today.Day()-1, 21, 40, 0, 0, time.Local)
	tests := []struct {
		name   string
		length views.Length
		last   time.Time
		want   string
	}{
		{name: "yesterday", length: views.LengthToday, last: yesterday, want: "21:40"},
		{name: "last week", length: views.LengthThisWeek, last: time.Date(2026, 9, 27, 21, 40, 0, 0, time.Local), want: "Sun 21:40"},
		{name: "30 days back", length: views.LengthThirtyDays, last: time.Date(2026, 8, 21, 21, 40, 0, 0, time.Local), want: "21 Aug 21:40"},
		{name: "12 months back", length: views.LengthTwelveMonths, last: time.Date(2025, 8, 21, 21, 40, 0, 0, time.Local), want: "21 Aug 2025 21:40"},
	}
	for _, tt := range tests {
		for _, width := range projectsWidths {
			t.Run(fmt.Sprintf("%s at %d", tt.name, width), func(t *testing.T) {
				rows := projectRows(2)
				for i := range rows {
					rows[i].Last = tt.last
				}
				f := overGone(t, projectsFrame(t, width, projectsTall, rows, 0, nil), listStepsBack(t, tt.length, 1))
				col, shown := projectsColumn(projectsColumnsOf(f), listedLast)
				if want := width >= lastFrom; shown != want {
					t.Fatalf("%s at %d, the list shows last %t, want %t", tt.name, width, shown, want)
				}
				if !shown {
					return
				}
				text := textOf(f.page(framedDoc(nil, nil), routedAt).rows(Look{}))
				for _, name := range []string{"agentic", "project-1"} {
					y := rowWith(text, name)
					if got := trimmedCells(text[y], col.x, col.width); got != tt.want {
						t.Errorf("%s at %d, %s's last reads %q, want %q", tt.name, width, name, got, tt.want)
					}
				}
				if col.width != len(tt.want) {
					t.Errorf("%s at %d, last is %d cells, want %d, as wide as it says", tt.name, width, col.width, len(tt.want))
				}
			})
		}
	}
	rows := projectRows(2)
	rows[0].Activity = answering
	f := projectsFrame(t, 173, projectsTall, rows, 0, nil)
	col, _ := projectsColumn(projectsColumnsOf(f), listedLast)
	text := textOf(f.page(framedDoc(nil, nil), routedAt).rows(Look{}))
	if got := trimmedCells(text[rowWith(text, "agentic")], col.x, col.width); got != "now" {
		t.Errorf("at now, a busy project's last reads %q, want now", got)
	}
}

func trimmedCells(row string, x, n int) string {
	r := []rune(row)
	return strings.TrimSpace(string(r[min(x, len(r)):min(x+n, len(r))]))
}

func pastDayPage(sessions []views.PeriodSession) views.ProjectPage {
	page := chosenPage(sessions)
	by := views.WorthBy{Unit: views.ByHour, Peak: 14, Gone: true}
	for hour := range 24 {
		by.Buckets = append(by.Buckets, views.WorthBucket{
			Start: yesterdayClock(hour, 0), Label: fmt.Sprintf("%02d:00", hour), Axis: fmt.Sprintf("%02d", hour),
			Worth: worthOf(100 + min(hour, 28-hour)*10),
		})
	}
	page.WorthBy = views.WorthCharts{by}
	return page
}

func TestTheChosenProjectOverADayGoneMarksNothingAsNow(t *testing.T) {
	doc := framedDoc(nil, nil)
	for _, width := range projectsWidths {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			gone := pastDayPage(chosenSessions()[2:])
			f := overGone(t, projectsFrame(t, width, projectsTall, projectRows(3), 0, &gone), listStepsBack(t, views.LengthToday, 1))
			c := f.page(doc, routedAt)
			text := textOf(c.rows(Look{}))
			head := rowWith(text, "all projects") + 2
			if head < 2 || strings.Contains(text[head], "running") {
				t.Errorf("at %d over yesterday, the head reads %q, want no count running", width, text[max(head, 0)])
			}
			if bold := axisBold(t, c, text); bold != "" {
				t.Errorf("at %d over yesterday, WORTH BY's axis marks %q bold, want none", width, bold)
			}

			atNow := pastDayPage(chosenSessions())
			atNow.Live, atNow.WorthBy[0].Gone, atNow.WorthBy[0].ToCome = 1, false, 9
			f = projectsFrame(t, width, projectsTall, projectRows(3), 0, &atNow).over(views.LengthToday.Now())
			c = f.page(doc, routedAt)
			text = textOf(c.rows(Look{}))
			if head := rowWith(text, "all projects") + 2; !strings.HasSuffix(text[head], "● 1 running") {
				t.Errorf("at %d at now, the head reads %q, want it to end ● 1 running", width, text[head])
			}
			if bold := axisBold(t, c, text); bold != "14" {
				t.Errorf("at %d at now, WORTH BY's axis marks %q bold, want 14, now's hour", width, bold)
			}
		})
	}
}

func axisBold(t *testing.T, c *canvas, text []string) string {
	t.Helper()
	from, to := rowWith(text, "WORTH BY HOUR"), rowWith(text, "peak ")
	if from < 0 || to < from {
		t.Fatalf("no WORTH BY HOUR drawn:\n%s", strings.Join(text, "\n"))
	}
	var bold strings.Builder
	for y := from + 1; y < to; y++ {
		for x := range c.width {
			if here := c.at(x, y); here != nil && here.ink == strongInk {
				bold.WriteString(here.glyph)
			}
		}
	}
	return bold.String()
}

func projectSessionsDrawn(f Frame) ([]string, []listColumn, *canvas, int) {
	doc := framedDoc(nil, nil)
	s := f.projectsLaying(doc, routedAt).sessions
	c := f.page(doc, routedAt)
	var lines []string
	for y := s.top + 2; y < s.top+s.rows; y++ {
		lines = append(lines, rowOf(c, y))
	}
	return lines, s.columns, c, s.top + 2
}

func TestSessionsOfAPeriodGoneListAsTheListDoes(t *testing.T) {
	type row struct {
		line, state, started string
	}
	want := []row{
		{line: "  7e2a", state: "went on", started: "Fri 09:30"},
		{line: "  ended Sun  ─"},
		{line: "  ae31", state: "ended 11:21", started: "10:02"},
		{line: "  ended Sat  ─"},
		{line: "  9c04", state: "ended 16:05", started: "Fri 15:00"},
		{line: "  3b17", state: "ended 12:48", started: "23 Sep 23:47"},
		{line: unkeptSaid},
	}
	for _, width := range projectsWidths {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			page := pastDayPage(lastWeeksLog().Sessions)
			page.Unkept = views.UnkeptDays{KeptFrom: civilDay(9, 24)}
			f := overGone(t, projectsFrame(t, width, projectsTall, projectRows(3), 0, &page), weekBack(t))
			lines, columns, c, top := projectSessionsDrawn(f)
			if len(lines) <= len(want) || lines[len(want)] != "" {
				t.Fatalf("at %d, SESSIONS reads\n%s\nwant %d lines, nothing after", width, strings.Join(lines, "\n"), len(want))
			}
			for i, tt := range want {
				if !strings.HasPrefix(lines[i], tt.line) {
					t.Fatalf("at %d, SESSIONS' line %d reads %q, want it to start %q", width, i+1, lines[i], tt.line)
				}
				for _, col := range columns {
					said := strings.TrimSpace(glyphsAt(c, col.x, top+i, col.width))
					switch {
					case tt.state == "":
					case col.part == listState && (said != tt.state || c.at(col.x, top+i).ink != mutedInk):
						t.Errorf("at %d, %s's state reads %q in %+v, want %q in %+v", width, tt.line, said, c.at(col.x, top+i).ink, tt.state, mutedInk)
					case col.part == listStarted && said != tt.started:
						t.Errorf("at %d, %s started %q, want %q", width, tt.line, said, tt.started)
					}
				}
			}
			if got := c.at(listFrom, top+len(want)-1).ink; got != dimInk {
				t.Errorf("at %d, %q is in %+v, want %+v", width, unkeptSaid, got, dimInk)
			}
			if width >= 108 && !hasColumn(columns, listStarted) {
				t.Errorf("at %d, SESSIONS shows no started, want it", width)
			}
		})
	}
}

func TestSessionsOfAPeriodGoneWithNoSessionSaysSoAsTheListDoes(t *testing.T) {
	tests := []struct {
		name   string
		unkept views.UnkeptDays
		want   []string
	}{
		{name: "none", want: []string{"  no sessions last week"}},
		{name: "some days no longer kept", unkept: views.UnkeptDays{KeptFrom: civilDay(9, 24)}, want: []string{"  no sessions last week", unkeptSaid}},
		{name: "every day no longer kept", unkept: views.UnkeptDays{KeptFrom: civilDay(9, 28), Every: true}, want: []string{"  sessions no longer kept"}},
	}
	for _, tt := range tests {
		for _, width := range projectsWidths {
			t.Run(fmt.Sprintf("%s at %d", tt.name, width), func(t *testing.T) {
				page := pastDayPage(nil)
				page.Unkept = tt.unkept
				f := overGone(t, projectsFrame(t, width, projectsTall, projectRows(3), 0, &page), weekBack(t))
				lines, _, c, top := projectSessionsDrawn(f)
				if got := lines[:len(tt.want)+1]; !slices.Equal(got, append(slices.Clone(tt.want), "")) {
					t.Errorf("%s at %d, SESSIONS reads %q, want %q", tt.name, width, got, tt.want)
				}
				for i := range tt.want {
					if got := c.at(listFrom, top+i).ink; got != dimInk {
						t.Errorf("%s at %d, %q is in %+v, want %+v", tt.name, width, tt.want[i], got, dimInk)
					}
				}
			})
		}
	}
}

func TestSessionsAreMeasuredAsTheDialsPeriodSaysTheirStarts(t *testing.T) {
	page := pastDayPage(lastWeeksLog().Sessions)
	m := frameOf(173, 53).Moment(framedDoc(nil, nil), routedAt)
	started := slices.Index(projectColumns, listStarted)
	for _, tt := range []struct {
		name string
		dial views.Dial
		want int
	}{
		{name: "gone", dial: views.DialOf(weekBack(t), routedAt, time.Monday, time.Time{}), want: len("23 Sep 23:47")},
		{name: "at now", dial: views.DialOf(views.LengthThisWeek.Now(), routedAt, time.Monday, time.Time{}), want: len("Wed 23 Sep 23:47")},
	} {
		if got := MeasureSessions(&page, m, routedAt, tt.dial).widest[started]; got != tt.want {
			t.Errorf("%s, SESSIONS' starts measure %d cells, want %d", tt.name, got, tt.want)
		}
	}
}

func TestTheEmptyListOfAPeriodGoneSaysWhatTheListSays(t *testing.T) {
	tests := []struct {
		name   string
		unkept views.UnkeptDays
		want   []string
	}{
		{name: "none", want: []string{"  no sessions last week"}},
		{name: "some days no longer kept", unkept: views.UnkeptDays{KeptFrom: civilDay(9, 24)}, want: []string{"  no sessions last week", unkeptSaid}},
		{name: "every day no longer kept", unkept: views.UnkeptDays{KeptFrom: civilDay(9, 28), Every: true}, want: []string{"  sessions no longer kept"}},
	}
	for _, tt := range tests {
		for _, width := range projectsWidths {
			t.Run(fmt.Sprintf("%s at %d", tt.name, width), func(t *testing.T) {
				f := frameOf(width, projectsTall)
				f.View, f.Projects = Projects, ProjectsShown{Page: &views.ProjectsPage{Period: weekBack(t), Unkept: tt.unkept}}
				f = overGone(t, f, weekBack(t))
				c := f.page(framedDoc(nil, nil), routedAt)
				top := f.top()
				for i, want := range append(slices.Clone(tt.want), "") {
					if got := rowOf(c, top+i); got != want {
						t.Errorf("%s at %d, the list's line %d reads %q, want %q", tt.name, width, i+1, got, want)
					}
					if want != "" && c.at(listFrom, top+i).ink != dimInk {
						t.Errorf("%s at %d, %q is in %+v, want %+v", tt.name, width, want, c.at(listFrom, top+i).ink, dimInk)
					}
				}
			})
		}
	}
}

func TestOnAccountsOverAPeriodGoneNamesNoMarkOfNow(t *testing.T) {
	m := status.Moment{Accounts: []status.AccountNow{{ID: "side", Label: "side", Primary: true, Next: true, OutOfPool: true}}}
	share := views.AccountShare{Account: "side"}
	f := projectsFrame(t, 160, projectsTall, projectRows(3), 0, nil)
	tests := []struct {
		name string
		f    Frame
		want accountName
	}{
		{name: "at now", f: f, want: accountName{label: "side", primary: true, best: true, out: true}},
		{name: "gone", f: overGone(t, f, weekBack(t)), want: accountName{label: "side", primary: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := (projectDrawn{f: tt.f, m: m}).accountNamed(share); got != tt.want {
				t.Errorf("ON ACCOUNTS names side %+v, want %+v", got, tt.want)
			}
		})
	}
}
