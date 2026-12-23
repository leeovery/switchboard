package dashboard

import (
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/dashboard/flex"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/theme"
	"github.com/leeovery/switchboard/internal/views"
)

var phoneDays = []views.DayUsed{
	{Used: 3, Limits: 1}, {Used: 3, Limits: 1}, {Used: 4, Limits: 1}, {Used: 4}, {Used: 2, Limits: 1}, {Used: 1}, {Used: 1},
	{Used: 4, Limits: 1}, {Used: 3, Limits: 1}, {Used: 3, Limits: 1}, {Used: 4, Limits: 1}, {Used: 4, Limits: 1}, {Used: 1}, {Used: 1},
	{Used: 2}, {Used: 2, Limits: 1}, {Used: 2}, {Used: 2, Limits: 1}, {}, {}, {},
}

func phonePage(t *testing.T) *views.AccountsPage {
	t.Helper()
	page := comparedPage(views.LengthThisWeek.Now(), comparedVersions(t), compareWork, comparePersonal, compareSide, compareAll)
	page.Weeks = []string{"2026-08-24", "2026-08-31", "2026-09-07", "2026-09-14", "2026-09-21", "2026-09-28"}
	page.ToCome, page.Reaches = 3, sixWeeks
	days := slices.Concat(make([]views.DayUsed, 7*len(page.Weeks)-len(phoneDays)), phoneDays)
	var peaks []views.WeekPeak
	for i, p := range []float64{1, 0.94, 1, 0.81, 1, 0.34} {
		peaks = append(peaks, views.WeekPeak{Share: new(p), Open: i == 5, AtCap: p >= 1})
	}
	for i := range page.Rows {
		page.Rows[i].Days, page.Rows[i].Peaks = days, peaks
	}
	page.All.Days, page.All.Peaks = days, peaks
	return &page
}

func phoneFrame(t *testing.T, height int, shown AccountsView, chosen string, page *views.AccountsPage) Frame {
	f := frameOf(52, height)
	f.View, f.Look, f.WeekWindow, f.VersionNameCells = Accounts, Screen(builtin(t, "nord")), "7d", views.VersionNameCells(ledger.Pricing)
	f.Accounts = AccountsShown{Shown: shown, Accounts: threeFramed, Chosen: chosen, Page: page}
	return f
}

func phoneDoc() status.Document {
	return usageWorld(extraOff, func(d *status.Document) { d.Events = onAuto() })
}

func phoneText(t *testing.T, width, height int, shown AccountsView, chosen string, page *views.AccountsPage, sessions []status.Session) Frame {
	f := phoneFrame(t, height, shown, chosen, page)
	f.Width, f.Look, f.Sessions = width, Look{}, sessions
	return f
}

const turnedRows = 110

func rowsFrom(rows []string, first int) []string {
	return trimmed(rows, first, len(rows)-1)
}

func TestTurnedCompareScrollsByRows(t *testing.T) {
	tests := []struct {
		name   string
		scroll int
		want   map[int]string
	}{
		{name: "at the top", want: map[int]string{10: "WEEK USED", 12: " work        ██████▊    ┃       ╎  34%", 30: "▼ 70 more below · j/k"}},
		{name: "part-way", scroll: 4, want: map[int]string{10: " personal  ◆ █████████████┃        66%", 30: "▲ 4 more above · ▼ 66 more below · j/k"}},
		{name: "past the foot, as far as it goes", scroll: 100, want: map[int]string{29: " all         $600/mo      $635         4.6×", 30: "▲ 70 more above · j/k"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := phoneText(t, 52, 32, AccountsCompare, "", phonePage(t), nil)
			f.Scroll = tt.scroll
			rows := textOf(f.Draw(phoneDoc(), routedAt))
			for y, want := range tt.want {
				if rows[y] != want {
					t.Errorf("row %d is %q, want %q", y, rows[y], want)
				}
			}
		})
	}
	f := phoneText(t, 52, 32, AccountsCompare, "", phonePage(t), nil)
	if got, want := f.Scrolling(phoneDoc(), routedAt), (Scrolling{Most: 70, Page: 20}); got != want {
		t.Errorf("turned Compare at 32 rows scrolls %+v, want %+v", got, want)
	}
	f.Height = 101
	if rows := textOf(f.Draw(phoneDoc(), routedAt)); rows[99] != "▼ 1 more below · j/k" {
		t.Errorf("a row short of room for every row, the row over the key line is %q, want it to say one more", rows[99])
	}
	f.Height = 102
	if rows := textOf(f.Draw(phoneDoc(), routedAt)); rows[100] != "" {
		t.Errorf("with room for every row, the row over the key line is %q, want it blank", rows[100])
	}
}

func TestTurnedCompareDrawsWEEKUSEDAloneTillItsDaysAreRead(t *testing.T) {
	f := phoneText(t, 52, 49, AccountsCompare, "", nil, nil)
	f = f.over(views.LengthThirtyDays.Now())
	got := rowsFrom(textOf(f.Draw(phoneDoc(), routedAt)), 10)
	want := []string{"WEEK USED  now", "", " work", "", " personal  ◆", "", " side", "", " all"}
	for i, w := range want {
		if !strings.HasPrefix(got[i], w) {
			t.Errorf("row %d is %q, want it to start %q", 10+i, got[i], w)
		}
	}
	if rest := strings.Join(got[len(want):len(got)-1], ""); rest != "" {
		t.Errorf("under WEEK USED, it draws %q, want nothing till the days are read", rest)
	}
}

func TestTurnedComparesWEEKUSEDShowsTheWeekTheFrameNames(t *testing.T) {
	tests := []struct {
		name, week string
		want       []string
	}{
		{name: "the accounts' week", week: "7d", want: []string{"34%", "66%", "78%", "59%"}},
		{name: "Fable's week named so", week: "7d_oi", want: []string{"12%", "0%", "4%", "5%"}},
		{name: "none named", want: []string{"—", "—", "—", "—"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := phoneText(t, 52, 49, AccountsCompare, "", nil, nil)
			f.WeekWindow = tt.week
			week := strings.Join(rowsFrom(textOf(f.Draw(phoneDoc(), routedAt)), 11)[:8], "\n")
			if got := percentages.FindAllString(week, -1); !slices.Equal(got, tt.want) {
				t.Errorf("WEEK USED reads %q, want %q", got, tt.want)
			}
		})
	}
}

func TestTurnedCompareAndStackedDetailSayADashForEachFigureOfAPeriodWithNothingRecorded(t *testing.T) {
	page := phonePage(t)
	page.Recorded = false
	tests := []struct {
		shown AccountsView
		want  map[int]string
	}{
		{shown: AccountsCompare, want: map[int]string{
			84: " work        —            —            —",
			90: " work        —            —            0%",
			96: " work        $200/mo      —            —",
			99: " all         $600/mo      —            —",
		}},
		{shown: AccountsDetail, want: map[int]string{
			21: "requests  —               worth     —",
			22: "limits    —               extra use off",
			23: "plan      Ultra           against   —",
		}},
	}
	for _, tt := range tests {
		f := phoneText(t, 52, turnedRows, tt.shown, "work", page, nil)
		rows := textOf(f.Draw(phoneDoc(), routedAt))
		for y, want := range tt.want {
			if rows[y] != want {
				t.Errorf("row %d is %q, want %q", y, rows[y], want)
			}
		}
	}
}

func TestStackedDetailOfAllAccounts(t *testing.T) {
	rows := textOf(phoneText(t, 52, 61, AccountsDetail, "", phonePage(t), nil).Draw(phoneDoc(), routedAt))
	for y, want := range map[int]string{
		10: "◂ all accounts ▸               ↑↓ an account, or all",
		11: "2 open · 1 at cap",
		16: "5-hour   █████████┃▎            49%  1.5 of 3 left",
		21: "requests  5,410           worth     $635",
		22: "limits    3               extra use off",
		23: "plan      $600/mo         against   4.6×",
		29: "WEEKS",
		30: "‹ 6 more      limits              at a reset",
		31: "all accounts  —",
		33: "work          —",
		37: "WORTH",
		48: "14:41  ▲ c61b started on side, the best",
	} {
		if rows[y] != want {
			t.Errorf("row %d is %q, want %q", y, rows[y], want)
		}
	}
	for _, gone := range []string{"BY DAY", views.RoomToSpare, views.LittleToSpare} {
		if y := rowWith(rows, gone); y >= 0 {
			t.Errorf("row %d reads %q, want no %s", y, rows[y], gone)
		}
	}
}

func TestStackedDetailPagesWORTHWithItsChart(t *testing.T) {
	page := phonePage(t)
	page.All.WorthBy = views.WorthCharts{weekByDay([]float64{90, 140, 212, 30})}
	f := phoneText(t, 80, 60, AccountsDetail, "", page, nil)
	doc := phoneDoc()
	for height := 14; height <= 60; height++ {
		f.Height = height
		for scroll := range f.Scrolling(doc, routedAt).Most + 1 {
			f.Scroll = scroll
			rows := textOf(f.Draw(doc, routedAt))
			view := rows[f.top() : f.top()+f.viewRows()]
			y := slices.Index(view, "WORTH")
			if y < 1 {
				continue
			}
			if axis := y + 1 + detailWorthChart; axis >= len(view) || view[axis] == "" {
				t.Errorf("at %d rows, scrolled %d, WORTH shows without its axis:\n%s", height, scroll, strings.Join(rows, "\n"))
			}
		}
	}
}

func TestAgainstCompactSaysTheRatioOverThePlansKnown(t *testing.T) {
	for _, tt := range []struct {
		name  string
		known views.PlansKnown
		want  string
	}{
		{name: "a plan not known", known: views.PlansKnown{Known: 2, Of: 3}, want: "4.6× · 2/3"},
		{name: "every plan known", known: views.PlansKnown{Known: 3, Of: 3}, want: "4.6×"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			page := phonePage(t)
			page.All.Plan.Plans = tt.known
			compare := textOf(phoneText(t, 52, turnedRows, AccountsCompare, "", page, nil).Draw(phoneDoc(), routedAt))
			if want := " all         $600/mo      $635         " + tt.want; !slices.Contains(compare, want) {
				t.Errorf("Compare reads\n%s\nwant a row %q", strings.Join(compare, "\n"), want)
			}
			detail := textOf(phoneText(t, 52, 61, AccountsDetail, "", page, nil).Draw(phoneDoc(), routedAt))
			if want := "plan      $600/mo         against   " + tt.want; detail[23] != want {
				t.Errorf("Detail's row 23 is %q, want %q", detail[23], want)
			}
		})
	}
}

func TestStackedDetailCountsTheConfiguredAccountsStates(t *testing.T) {
	tests := []struct {
		name       string
		configured config.Accounts
		want       string
	}{
		{name: "one added the document lacks", configured: append(slices.Clone(threeFramed), config.Account{ID: "added"}), want: "2 open · 1 at cap · 1 not read"},
		{name: "one the config no longer holds", configured: threeFramed[1:], want: "2 open"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := phoneText(t, 52, 42, AccountsDetail, "", nil, nil)
			f.Accounts.Accounts = tt.configured
			if got := textOf(f.Draw(phoneDoc(), routedAt))[11]; got != tt.want {
				t.Errorf("all accounts' states read %q, want %q", got, tt.want)
			}
		})
	}
}

func TestStackedDetailOfAnAccountNotReadYet(t *testing.T) {
	f := phoneText(t, 52, 42, AccountsDetail, "added", nil, nil)
	f.Accounts.Accounts = append(slices.Clone(threeFramed), config.Account{ID: "added"})
	rows := textOf(f.Draw(phoneDoc(), routedAt))
	if !strings.HasPrefix(rows[10], "◂ added ▸") || rows[11] != "○ not read" {
		t.Errorf("Detail of an account not read yet heads\n%s\n%s", rows[10], rows[11])
	}
}

func TestStackedDetailOfOneAccountNamesItAlone(t *testing.T) {
	f := phoneText(t, 52, 41, AccountsDetail, "", nil, nil)
	f.Accounts.Accounts = threeFramed[:1]
	if got := textOf(f.Draw(phoneDoc(), routedAt))[f.top()]; got != "work" {
		t.Errorf("the picker is %q, want %q", got, "work")
	}
}

func TestStackedDetailsPickerSaysItsKeysWhereTheyFit(t *testing.T) {
	tests := []struct {
		width int
		want  string
	}{
		{width: 52, want: "◂ personal ◆ ▸                 ↑↓ an account, or all"},
		{width: 60, want: "◂ personal ◆ ▸                         ↑↓ an account, or all"},
		{width: 36, want: "◂ personal ◆ ▸ ↑↓ an account, or all"},
		{width: 35, want: "◂ personal ◆ ▸"},
	}
	for _, tt := range tests {
		f := phoneText(t, tt.width, 41, AccountsDetail, "personal", nil, nil)
		if got := textOf(f.Draw(phoneDoc(), routedAt))[f.top()]; got != tt.want {
			t.Errorf("at %d columns, the picker is %q, want %q", tt.width, got, tt.want)
		}
	}
}

func TestStackedDetailsPickerNamesALabelPastALabelsMostWhole(t *testing.T) {
	long := "personal-account-of-thirty-cells"
	f := phoneText(t, 52, 41, AccountsDetail, "personal", nil, nil)
	f.Accounts.Accounts = slices.Clone(threeFramed)
	f.Accounts.Accounts[1].Label = long
	doc := usageWorld(extraOff, func(d *status.Document) { d.Events, d.Accounts[1].Label = onAuto(), long })
	if got, want := textOf(f.Draw(doc, routedAt))[f.top()], "◂ "+long+" ◆ ▸"; !strings.HasPrefix(got, want) {
		t.Errorf("the picker is %q, want it to start %q", got, want)
	}
}

func moreOnSide() []status.Session {
	sessions := overviewSessions()
	for _, id := range []string{"e04f2a71-6b3c-4d85-9e10-a2b3c4d5e6f7", "f19b3c82-7c4d-4e96-8f21-b3c4d5e6f7a8"} {
		seat := status.Assignment{Model: opus, Family: "opus", Account: "side", Reason: status.ReasonNew, AssignedAt: routedClock(1, 14, 0), LastSeen: routedAt.Add(-10 * time.Minute)}
		sessions = append(sessions, status.Session{ID: id, Assignments: []status.Assignment{seat}})
	}
	return sessions
}

func TestStackedDetailStacksSESSIONSBeforeLATELY(t *testing.T) {
	_, _, stream := overviewWorld()
	f := phoneText(t, 52, 60, AccountsDetail, "side", phonePage(t), overviewSessions())
	f.Stream = stream
	rows := textOf(f.Draw(phoneDoc(), routedAt))
	at := slices.Index(rows, "SESSIONS  now")
	if at < 0 {
		t.Fatalf("no SESSIONS among\n%s", strings.Join(rows, "\n"))
	}
	want := []string{
		"SESSIONS  now",
		"▸ ● c61b               opus    ↓ ~1.2k  now",
		"  ● d28c               opus    ↑ ask    now",
		"  ○ 7f3a               sonnet  idle      1m",
		"  ○ db8a               opus    idle      4m",
		"",
		"  enter opens c61b's page",
		"",
		"LATELY",
	}
	if got := trimmed(rows, at, at+len(want)-1); !slices.Equal(got, want) {
		t.Errorf("SESSIONS on side is\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	f.Sessions, f.Accounts.Selected = moreOnSide(), idDB8A
	rows = textOf(f.Draw(phoneDoc(), routedAt))
	if got := trimmed(rows, at+1, at+6); got[0] != "  ● d28c               opus    ↑ ask    now" || got[2] != "▸ ○ db8a               opus    idle      4m" || got[3] != "  +2 more" || got[5] != "  enter opens db8a's page" {
		t.Errorf("SESSIONS with db8a selected of six is\n%s", strings.Join(got, "\n"))
	}
	f.Accounts.Selected = moreOnSide()[len(moreOnSide())-1].ID
	rows = textOf(f.Draw(phoneDoc(), routedAt))
	if got := trimmed(rows, at+1, at+4); got[0] != "  ○ 7f3a               sonnet  idle      1m" || !strings.HasPrefix(got[3], "▸ ○ f19b") {
		t.Errorf("SESSIONS with the last of six selected is\n%s\nwant the last four, none more", strings.Join(got, "\n"))
	}

	f.Height, f.Accounts.Selected = 31, idDB8A
	f.Scroll = f.Scrolling(phoneDoc(), routedAt).Most
	var on []Target
	for _, target := range f.Targets(phoneDoc(), routedAt) {
		if target.On == OnSession {
			on = append(on, target)
		}
	}
	if want := at + 1 - f.Scroll; len(on) != 3 || on[0].Session != idD28C || on[0].Y != want || on[0].X != 0 || on[0].Width != sessionLit {
		t.Errorf("the session targets scrolled %d rows are %+v, want d28c's first on row %d, %d wide", f.Scroll, on, want, sessionLit)
	}
}

func TestDetailsStackedBodyFollowsTheWidth(t *testing.T) {
	f := phoneText(t, 120, 50, AccountsDetail, "work", phonePage(t), nil).At(phoneDoc(), routedAt)
	c := newCanvas(f.Width, f.Height)
	top := f.top()
	f.detailStackedBody(phoneDoc(), routedAt).draw(c, top)
	rows := textOf(c.rows(Look{}))
	if want := "◂ work ▸" + strings.Repeat(" ", 91) + "↑↓ an account, or all"; rows[top] != want {
		t.Errorf("the picker at 120 columns is %q, want %q", rows[top], want)
	}
	if !strings.HasPrefix(rows[top+15], "BY MODEL  ") {
		t.Errorf("row %d is %q, want BY MODEL, as stacked", top+15, rows[top+15])
	}
}

func TestStackedDetailLaysItsPartsAcrossTheWidth(t *testing.T) {
	tests := []struct {
		width, bar, byModel int
		weeks               []string
		more                string
	}{
		{width: 52, bar: 21, byModel: 41, weeks: []string{"31 Aug", "7 Sep", "14 Sep", "21 Sep", "28 Sep"}, more: "‹ 1 more"},
		{width: 73, bar: 32, byModel: 62, weeks: []string{"24 Aug", "31 Aug", "7 Sep", "14 Sep", "21 Sep", "28 Sep"}},
		{width: 104, bar: 63, byModel: 93, weeks: []string{"24 Aug", "31 Aug", "7 Sep", "14 Sep", "21 Sep", "28 Sep"}},
		{width: 108, bar: 67, byModel: 97, weeks: []string{"24 Aug", "31 Aug", "7 Sep", "14 Sep", "21 Sep", "28 Sep"}},
		{width: 138, bar: 97, byModel: 127, weeks: []string{"24 Aug", "31 Aug", "7 Sep", "14 Sep", "21 Sep", "28 Sep"}},
	}
	for _, tt := range tests {
		t.Run(strconv.Itoa(tt.width), func(t *testing.T) {
			f, rows := stackRows(t, tt.width)
			for _, name := range []string{"Week", "5-hour"} {
				row := rowStarting(t, rows, name+" ")
				percent := columnOf(row, "%") + 1
				if want := compareNameLeast + 1 + tt.bar + 1 + percentCells; percent != want {
					t.Errorf("%s's percentage ends at column %d, want %d, in %q", name, percent, want, row)
				}
				if words := strings.TrimLeft(ansi.Cut(row, percent, f.Width), " "); columnOf(row, words) != percent+2 || strings.Contains(row, "…") {
					t.Errorf("%s's words are %q, want them whole two cells after its percentage, in %q", name, words, row)
				}
				if end := percent + 2 + (usageBlock{width: f.Width}).widestWords(); end != f.edge() {
					t.Errorf("%s's words' column ends at column %d, want it at the frame's edge, %d, in %q", name, end, f.edge(), row)
				}
			}
			byModel := rowStarting(t, rows, "BY MODEL")
			if at, cells := columnOf(byModel, "█"), strings.Count(byModel, "█"); at != stackAt || cells != tt.byModel {
				t.Errorf("BY MODEL's bar is %d cells from column %d, want %d from %d, in %q", cells, at, tt.byModel, stackAt, byModel)
			}
			byDay := rowStarting(t, rows, "BY DAY")
			heads := rows[slices.Index(rows, byDay)+1]
			if more := strings.TrimSpace(ansi.Cut(heads, 0, stackAt)); more != tt.more {
				t.Errorf("BY DAY's heads read %q before column %d, want %q", more, stackAt, tt.more)
			}
			var got []string
			for head := range strings.SplitSeq(ansi.Cut(heads, stackAt, f.Width), "  ") {
				if head = strings.TrimSpace(head); head != "" {
					got = append(got, head)
				}
			}
			if !slices.Equal(got, tt.weeks) || columnOf(heads, tt.weeks[0]) != stackAt || ansi.StringWidth(byDay) > f.edge() {
				t.Errorf("BY DAY shows\n%s\n%s\nwant the weeks %v from column %d, within the frame's edge", byDay, heads, tt.weeks, stackAt)
			}
			if got := rowStarting(t, rows, "WEEKS"); strings.Count(got, "%") != len(tt.weeks) || !strings.HasSuffix(got, "34%…") {
				t.Errorf("WEEKS is %q, want a peak under each of BY DAY's %d weeks, this week's 34%%… last", got, len(tt.weeks))
			}
		})
	}
}

func TestStackedDetailsWEEKSTakesBYDAYsWeeks(t *testing.T) {
	year := phonePage(t)
	year.Period, year.Reaches = views.LengthTwelveMonths.Now(), yearWeeks
	for _, tt := range []struct {
		name         string
		width        int
		page         *views.AccountsPage
		heads, weeks string
	}{
		{name: "52", width: 52, page: phonePage(t),
			heads: "‹ 1 more  31 Aug  7 Sep   14 Sep  21 Sep  28 Sep", weeks: "WEEKS       94%    100%     81%    100%     34%…"},
		{name: "73", width: 73, page: phonePage(t),
			heads: "          24 Aug  31 Aug  7 Sep   14 Sep  21 Sep  28 Sep", weeks: "WEEKS      100%     94%    100%     81%    100%     34%…"},
		{name: "12 months at 52", width: 52, page: year,
			heads: "‹ 48 more 31 Aug  7 Sep   14 Sep  21 Sep  28 Sep", weeks: "WEEKS       94%    100%     81%    100%     34%…"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := phoneText(t, tt.width, 60, AccountsDetail, "work", tt.page, nil)
			rows := textOf(f.Draw(phoneDoc(), routedAt))
			by := slices.IndexFunc(rows, func(r string) bool { return strings.HasPrefix(r, "BY DAY") })
			weeks := rowStarting(t, rows, "WEEKS")
			if rows[by+1] != tt.heads || weeks != tt.weeks {
				t.Errorf("BY DAY's heads read\n%q\nand WEEKS\n%q\nwant\n%q\n%q", rows[by+1], weeks, tt.heads, tt.weeks)
			}
			d := f.stackedOf(phoneDoc(), routedAt)
			for _, span := range d.daysWeeks() {
				end := d.l.cx() + span.At + stackPeakCells
				if cell := ansi.Cut(weeks, end-1, end); cell != "%" {
					t.Errorf("WEEKS reads %q at column %d, want a peak's %% at the end of the %d cells from its week's first day", cell, end-1, stackPeakCells)
				}
			}
		})
	}
}

func TestTheStacksStretchHasNoCellsPastTheEdge(t *testing.T) {
	for width := 1; width <= stackAt+3; width++ {
		f, _ := stackRows(t, width)
		if got, want := f.stackedOf(phoneDoc(), routedAt).stretch(), (flex.Span{At: stackAt, Size: max(f.edge()-stackAt, 0)}); got != want {
			t.Errorf("at %d columns, the stretch is %+v, want %+v", width, got, want)
		}
	}
}

func TestStackedDetailsUSAGEHoldsStillAsWindowsComeAndGo(t *testing.T) {
	names := map[string]string{"7d": "Week", "5h": "5-hour", "7d_oi": "Sonnet long week"}
	want := "Week           ████████▉"
	for _, used := range []bool{true, false} {
		doc := phoneDoc()
		if !used {
			doc = usageWorld(extraOff, func(d *status.Document) { d.Events = onAuto() }, fableUnused)
		}
		f := phoneText(t, 73, 60, AccountsDetail, "work", phonePage(t), nil)
		f.WindowName = func(key string) string { return names[key] }
		f = f.At(doc, routedAt)
		c := newCanvas(f.Width, f.Height)
		f.detailStackedBody(doc, routedAt).draw(c, 0)
		rows := textOf(c.rows(Look{}))
		if week := rowStarting(t, rows, "Week "); !strings.HasPrefix(week, want) {
			t.Errorf("with Sonnet's week used %v, Week's row is %q, want it to start %q", used, week, want)
		}
		if shown := slices.ContainsFunc(rows, func(r string) bool { return strings.HasPrefix(r, "Sonnet long wk ") }); shown != used {
			t.Errorf("with Sonnet's week used %v, it shows %v", used, shown)
		}
	}
}

func stackRows(t *testing.T, width int) (Frame, []string) {
	t.Helper()
	f := phoneText(t, width, 60, AccountsDetail, "work", phonePage(t), nil).At(phoneDoc(), routedAt)
	c := newCanvas(f.Width, f.Height)
	f.detailStackedBody(phoneDoc(), routedAt).draw(c, 0)
	return f, textOf(c.rows(Look{}))
}

func rowStarting(t *testing.T, rows []string, prefix string) string {
	t.Helper()
	at := slices.IndexFunc(rows, func(r string) bool { return strings.HasPrefix(r, prefix) })
	if at < 0 {
		t.Fatalf("no row starts %q among\n%s", prefix, strings.Join(rows, "\n"))
	}
	return rows[at]
}

func TestDetailsUSAGERowIsLaidByFlex(t *testing.T) {
	const full = 24
	tests := []struct {
		name                           string
		room, bar, least, names, words int
		fits                           bool
		want                           detailUsage
	}{
		{name: "the short words at 52", room: 51, bar: 18, names: 6, words: shortCells, fits: true, want: detailUsage{names: 8, at: 9, bar: 21}},
		{name: "the full words at 73", room: 72, bar: 18, names: 6, words: full, fits: true, want: detailUsage{names: 8, at: 9, bar: 32}},
		{name: "past 40 at 108", room: 107, bar: 18, names: 6, words: full, fits: true, want: detailUsage{names: 8, at: 9, bar: 67}},
		{name: "a long name whole", room: 72, bar: 18, names: 11, words: full, fits: true, want: detailUsage{names: 11, at: 12, bar: 29}},
		{name: "a name past the room, the bars at their least", room: 72, bar: 18, names: 30, words: full, fits: true, want: detailUsage{names: 22, at: 23, bar: 18}},
		{name: "a name past the most", room: 107, bar: 18, names: 30, words: full, fits: true, want: detailUsage{names: 24, at: 25, bar: 51}},
		{name: "a long name before the bars", room: 51, bar: 18, names: 11, words: shortCells, fits: true, want: detailUsage{names: 11, at: 12, bar: 18}},
		{name: "the stack's leasts", room: 58, bar: 18, names: 6, words: full, fits: true, want: detailUsage{names: 8, at: 9, bar: 18}},
		{name: "a cell short of the stack's leasts", room: 57, bar: 18, names: 6, words: full, want: detailUsage{names: 8, at: 9, bar: 18}},
		{name: "wide at 108, before THIS WEEK", room: 56, bar: 16, names: 6, words: full, fits: true, want: detailUsage{names: 8, at: 9, bar: 16}},
		{name: "a cell short of the wide leasts", room: 55, bar: 16, names: 6, words: full, want: detailUsage{names: 8, at: 9, bar: 16}},
		{name: "wide, a name of 9 at its least", room: 57, bar: 16, least: 9, names: 9, words: full, fits: true, want: detailUsage{names: 9, at: 10, bar: 16}},
		{name: "wide, a name of 9 never cut", room: 56, bar: 16, least: 9, names: 9, words: full, want: detailUsage{names: 9, at: 10, bar: 16}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			row := detailUsageRow{bar: tt.bar, least: tt.least, names: tt.names, words: tt.words}
			got, fits := row.laid(tt.room)
			if got != tt.want || fits != tt.fits {
				t.Errorf("%+v laid in %d is %+v, fitting %v, want %+v, fitting %v", row, tt.room, got, fits, tt.want, tt.fits)
			}
			if end := got.at + got.bar + afterBar + tt.words; fits && end != tt.room {
				t.Errorf("%+v laid in %d ends its words at %d, want them at the room's end", row, tt.room, end)
			}
		})
	}
}

func TestAStacksBarsEaseAndItsLookReadNumbersBrighten(t *testing.T) {
	compare := phoneText(t, 52, turnedRows, AccountsCompare, "", phonePage(t), nil)
	all := compare.Moment(phoneDoc(), routedAt).All().Windows
	week := all[slices.IndexFunc(all, func(w status.AllWindowNow) bool { return w.Key == "7d" })].Used
	want := map[Ref]float64{{Account: "work", Window: "7d"}: 0.34, {Account: "personal", Window: "7d"}: 0.66, {Account: "side", Window: "7d"}: 0.78, {Window: "7d"}: week}
	if got := compare.Filled(phoneDoc(), routedAt); !maps.Equal(got, want) {
		t.Errorf("turned Compare's bars fill %v, want %v", got, want)
	}
	got := compare.Numbers(phoneDoc(), routedAt)
	delete(got, Number{Kind: NumberRouted})
	if said := got[Number{Kind: NumberPeriod, Account: "work", Of: "reqs"}]; said != "1,204" {
		t.Errorf("turned Compare numbers work's requests %q, want 1,204", said)
	}
	maps.DeleteFunc(got, func(n Number, _ string) bool { return n.Kind == NumberPeriod })
	wantNumbers := map[Number]string{
		{Kind: NumberUsed, Account: "work", Of: "7d"}: "34%", {Kind: NumberUsed, Account: "personal", Of: "7d"}: "66%",
		{Kind: NumberUsed, Account: "side", Of: "7d"}: "78%", {Kind: NumberAllUsed, Of: "7d"}: "59%",
	}
	if !maps.Equal(got, wantNumbers) {
		t.Errorf("turned Compare's numbers are %v, want %v", got, wantNumbers)
	}

	detail := phoneText(t, 52, 60, AccountsDetail, "", phonePage(t), nil)
	got = detail.Numbers(phoneDoc(), routedAt)
	for _, n := range []Number{
		{Kind: NumberAllUsed, Of: "7d"}, {Kind: NumberAllRoom, Of: "7d"}, {Kind: NumberAllUsed, Of: "5h"},
		{Kind: NumberAccountStates, Of: "open"}, {Kind: NumberPeriod, Of: "requests"},
	} {
		if _, ok := got[n]; !ok {
			t.Errorf("stacked Detail of all accounts numbers no %+v among %v", n, got)
		}
	}
	for n := range got {
		if n.Kind == NumberUsed || n.Kind == NumberRoom {
			t.Errorf("stacked Detail of all accounts numbers %+v, the pool's kind", n)
		}
	}
	if filled := detail.Filled(phoneDoc(), routedAt); filled[Ref{Window: "7d"}] != week || filled[Ref{Account: "work", Window: "7d"}] != 0.34 {
		t.Errorf("stacked Detail of all accounts fills %v, want all accounts' week, %v, and every account's", filled, week)
	}
}

func TestStackedDetailCuesTheStateAsItsWordChanges(t *testing.T) {
	tests := []struct {
		name          string
		changed, word map[string]float64
		cued          bool
	}{
		{name: "its word changed", word: map[string]float64{"work": 0.25}, cued: true},
		{name: "ROUTING's state alone changed", changed: map[string]float64{"work": 0.25}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := phoneFrame(t, 42, AccountsDetail, "work", phonePage(t))
			f.Changed, f.StateChanged = tt.changed, tt.word
			c := f.At(phoneDoc(), routedAt).page(phoneDoc(), routedAt)
			for x := range 20 {
				cued := c.at(x, 11).ink.on.token == theme.BgAttention
				if want := tt.cued && x < ansi.StringWidth("● at its cap"); cued != want {
					t.Errorf("column %d of the state cued: %v, want %v", x, cued, want)
				}
			}
		})
	}
}

func TestStackedDetailsBYMODELNamesTheVersionsOverTwoRows(t *testing.T) {
	versions := comparedVersions(t)
	tests := []struct {
		name   string
		shares []int
		width  int
		want   []string
	}{
		{name: "one row", shares: []int{82, -1, 16, -1, -1, -1}, width: 51, want: []string{"● Opus 5.5 82%  ● Sonnet 5.5 16%"}},
		{
			name: "two rows", shares: []int{55, 7, 28, 3, 5, 2}, width: 51,
			want: []string{"● Opus 5.5 55%  ● Opus 5 7%  ● Sonnet 5.5 28%", "● Sonnet 5 3%  ● Fable 5.1 5%  ● Haiku 4.5 2%"},
		},
		{
			name: "the smallest left out", shares: []int{55, 7, 28, 3, 5, 2}, width: 30,
			want: []string{"● Opus 5.5 55%  ● Opus 5 7%", "● Sonnet 5.5 28%  +3 more"},
		},
		{
			name: "each row as wide as the width", shares: []int{55, 7, 28, 3, 5, 2}, width: 45,
			want: []string{"● Opus 5.5 55%  ● Opus 5 7%  ● Sonnet 5.5 28%", "● Sonnet 5 3%  ● Fable 5.1 5%  ● Haiku 4.5 2%"},
		},
		{name: "none", shares: []int{-1, -1, -1, -1, -1, -1}, width: 51},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			for _, l := range versionsOver(versionsUsed(compareFramed{shares: tt.shares}.row(), versions), tt.width) {
				got = append(got, l.plain())
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("the versions read %q, want %q", got, tt.want)
			}
		})
	}
}

func TestTheVersionARowUsedMostIsItsLargestShares(t *testing.T) {
	versions := comparedVersions(t)
	unknown := compareWork.row()
	unknown.Totals.ByModel = unknown.Totals.ByModel[:1]
	unknown.Totals.ByModel[0].Share = nil
	if most, ok := largestVersion(versionsUsed(unknown, versions)); ok {
		t.Errorf("of one used, its share not known, the most used is %q, want none", most.version.Name)
	}
	if most, ok := largestVersion(versionsUsed(compareFramed{shares: []int{40, -1, 40, 20, -1, -1}}.row(), versions)); !ok || most.version.Name != "Opus 5.5" {
		t.Errorf("of two alike, the most used is %q, want Opus 5.5, the first", most.version.Name)
	}
	if most, ok := largestVersion(versionsUsed(compareFramed{shares: []int{-1, -1, -1, -1, -1, -1}}.row(), versions)); ok {
		t.Errorf("of none used, the most used is %q, want none", most.version.Name)
	}
}

func TestTurnedCompareLaysItsPartsAcrossTheWidth(t *testing.T) {
	long := map[string]string{"work": "work-team-plan", "personal": "personal-research", "side": "side-hustle-consulting"}
	tests := []struct {
		name    string
		width   int
		labels  map[string]string
		at, bar int
		groups  []int
		named   string
	}{
		{name: "at 52, its bars at their least", width: 52, at: 13, bar: 20, groups: []int{13, 26, 39}, named: " side        "},
		{name: "at 73, its bars at their most", width: 73, at: 13, bar: 40, groups: []int{13, 33, 53}, named: " side        "},
		{name: "at 82, the widest turned, its bars held at their most", width: 82, at: 13, bar: 40, groups: []int{13, 36, 59}, named: " side        "},
		{name: "at 73, long names whole", width: 73, labels: long, at: 25, bar: 28, groups: []int{25, 41, 57}, named: " side-hustle-consulting  "},
		{name: "at 52, long names cut, the figures whole", width: 52, labels: long, at: 13, bar: 20, groups: []int{13, 26, 39}, named: " side-hust…  "},
		{name: "at 60, long names cut, the figures whole", width: 60, labels: long, at: 21, bar: 20, groups: []int{21, 34, 47}, named: " side-hustle-consu…  "},
		{name: "at 66, long names whole, the figures whole", width: 66, labels: long, at: 25, bar: 21, groups: []int{25, 39, 52}, named: " side-hustle-consulting  "},
		{
			name: "at 73, a name past the most cut to it", width: 73,
			labels: map[string]string{"side": "a-label-well-past-the-most-of-them"}, at: 27, bar: 26, groups: []int{27, 42, 57},
			named: " a-label-well-past-the-m…  ",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := phoneText(t, tt.width, turnedRows, AccountsCompare, "", phonePage(t), nil)
			f.Accounts.Accounts = slices.Clone(threeFramed)
			doc := phoneDoc()
			for i, a := range f.Accounts.Accounts {
				if label, ok := tt.labels[a.ID]; ok {
					f.Accounts.Accounts[i].Label = label
					account(a.ID, func(a *status.Account) { a.Label = label })(&doc)
				}
			}
			rows := textOf(f.Draw(doc, routedAt))[f.top():]
			week, byModel := rows[2], rows[12]
			if got := columnOf(week, "34%") + len("34%"); got != tt.at+tt.bar+1+percentCells {
				t.Errorf("WEEK USED's percentage ends at column %d, want %d, in %q", got, tt.at+tt.bar+1+percentCells, week)
			}
			if got := columnOf(byModel, "█"); got != tt.at {
				t.Errorf("BY MODEL's bar starts at column %d, want %d, in %q", got, tt.at, byModel)
			}
			if got := strings.Count(byModel, "█"); got != tt.bar {
				t.Errorf("BY MODEL's bar is %d cells, want %d, in %q", got, tt.bar, byModel)
			}
			if got := columnOf(byModel, "●"); got != tt.at+tt.bar+2 {
				t.Errorf("BY MODEL's largest version is at column %d, want %d, in %q", got, tt.at+tt.bar+2, byModel)
			}
			for y, want := range map[int]string{12: "● Opus 5.5 55%", 14: "● Sonnet 5.5 60%"} {
				if !strings.HasSuffix(rows[y], want) {
					t.Errorf("row %d is %q, want its largest version whole, %q", y, rows[y], want)
				}
			}
			if got := ansi.Cut(rows[6], 0, ansi.StringWidth(tt.named)); got != tt.named {
				t.Errorf("side's row starts %q, want %q", got, tt.named)
			}
			for _, group := range []struct {
				name  string
				heads []string
			}{{"ACTIVITY", []string{"reqs", "sessions", "moved"}}, {"LIMITS", []string{"hit", "at cap", "left"}}, {"VALUE", []string{"plan", "worth", "against it"}}} {
				row := rowStarting(t, rows, group.name)
				for i, head := range group.heads {
					if got := columnOf(row, head); got != tt.groups[i] {
						t.Errorf("%s is at column %d, want %d, in %q", head, got, tt.groups[i], row)
					}
				}
			}
		})
	}
}

func TestTurnedCompareHoldsStillAsItsPageIsRead(t *testing.T) {
	long := map[string]string{"work": "work-team-plan", "personal": "personal-research", "side": "side-hustle-consulting"}
	for _, width := range []int{52, 60, 66, 73} {
		for _, labels := range []map[string]string{nil, long} {
			f := phoneText(t, width, 60, AccountsCompare, "", nil, nil)
			f.Accounts.Accounts = slices.Clone(threeFramed)
			doc := phoneDoc()
			for i, a := range f.Accounts.Accounts {
				if label, ok := labels[a.ID]; ok {
					f.Accounts.Accounts[i].Label = label
					account(a.ID, func(a *status.Account) { a.Label = label })(&doc)
				}
			}
			before := textOf(f.Draw(doc, routedAt))
			f.Accounts.Page = phonePage(t)
			after := textOf(f.Draw(doc, routedAt))
			for _, y := range []int{10, 12, 14, 16} {
				if before[y] != after[y] {
					t.Errorf("at %d, long names %v, row %d reads %q before the page and %q after", width, labels != nil, y, before[y], after[y])
				}
			}
		}
	}
}

func TestALargestVersionThatDoesntFitCutsItsNameNeverItsShare(t *testing.T) {
	sonnet, ok := ledger.Pricing.Version("claude-sonnet-5-5")
	if !ok {
		t.Fatal("the version table names no claude-sonnet-5-5")
	}
	unnamed := ledger.Version{IDs: []string{"claude-sonnet-4-20250514"}, Name: ledger.ShortModelID("claude-sonnet-4-20250514"), Family: "sonnet"}
	tests := []struct {
		name    string
		version ledger.Version
		share   float64
		cells   int
		want    string
	}{
		{name: "whole where it fits", version: sonnet, share: 1, cells: 17, want: "● Sonnet 5.5 100%"},
		{name: "a share of 100% a cell over", version: sonnet, share: 1, cells: 16, want: "● Sonnet 5… 100%"},
		{name: "a model the table doesn't name", version: unnamed, share: 0.55, cells: 16, want: "● sonnet-4-… 55%"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got strings.Builder
			for _, s := range largestIn(versionUsed{version: tt.version, share: &tt.share}, tt.cells) {
				got.WriteString(s.text)
			}
			if got.String() != tt.want {
				t.Errorf("it reads %q in %d cells, want %q", got.String(), tt.cells, tt.want)
			}
		})
	}
}

func TestTurnedCompareCutsALargestVersionsNameNeverItsShare(t *testing.T) {
	const unnamed = "claude-sonnet-4-20250514"
	configured := ledger.Pricing
	configured.Models = append(slices.Clone(ledger.Pricing.Models), ledger.Model{IDs: []string{unnamed}})
	type shown struct {
		share     float64
		end, said string
	}
	tests := []struct {
		name  string
		table ledger.Table
		model string
		barAt int
		shown []shown
	}{
		{
			name: "the widest version, at 99% and 100%", table: ledger.Pricing, model: "claude-sonnet-5-5", barAt: 13,
			shown: []shown{{0.99, "● Sonnet 5.5 99%", "99%"}, {1, "● Sonnet 5… 100%", "100%"}},
		},
		{
			name: "a model the config prices, at 9% and 10%", table: configured, model: unnamed, barAt: 11,
			shown: []shown{{0.09, "● sonnet-4-202… 9%", "9%"}, {0.1, "● sonnet-4-20… 10%", "10%"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			version, named := tt.table.Version(tt.model)
			if !named {
				version = ledger.Version{IDs: []string{tt.model}, Name: ledger.ShortModelID(tt.model), Family: "sonnet"}
			}
			key := Number{Kind: NumberPeriod, Account: "work", Of: shareNamed(version)}
			for _, s := range tt.shown {
				page := phonePage(t)
				if !named {
					page.Versions = append(slices.Clone(page.Versions), version)
				}
				page.Rows[0].Totals.ByModel = []views.ModelShare{{Model: tt.model, Share: new(s.share), Amount: usd(100 * s.share)}}
				f := phoneText(t, 52, 61, AccountsCompare, "", page, nil)
				f.VersionNameCells = views.VersionNameCells(tt.table)
				rows := textOf(f.Draw(phoneDoc(), routedAt))
				if got := columnOf(rows[22], "█"); got != tt.barAt {
					t.Errorf("at %v, work's bar starts at column %d, want %d, in %q", s.share, got, tt.barAt, rows[22])
				}
				if !strings.HasSuffix(rows[22], s.end) {
					t.Errorf("at %v, work's BY MODEL row is %q, want it to end %q", s.share, rows[22], s.end)
				}
				if said := f.Numbers(phoneDoc(), routedAt)[key]; said != s.said {
					t.Errorf("at %v, %+v reads %q, want %q", s.share, key, said, s.said)
				}
			}
		})
	}
}

func TestTurnedCompareCutsEachFigureACellShortOfTheNext(t *testing.T) {
	page := phonePage(t)
	page.Rows[0].Totals.Requests = 1234567890
	rows := textOf(phoneText(t, 52, turnedRows, AccountsCompare, "", page, nil).Draw(phoneDoc(), routedAt))
	if got, want := rows[slices.Index(rows, rowStarting(t, rows, "ACTIVITY"))+1], " work        …            9            3 out"; got != want {
		t.Errorf("work's requests are %q, want %q, 1,234,567,890 a cell too wide", got, want)
	}
}

func TestStackedDetailTellsLATELYInFullToTheEdge(t *testing.T) {
	doc := eventsOf(
		status.Event{At: now.Add(-time.Minute).UTC(), Kind: status.EventMoved, Session: "d28c0b1e", From: "work", To: "side", Reason: "moved: work is at its reserve", ForcedBy: 1},
		status.Event{At: now.Add(-time.Minute).UTC(), Kind: status.EventMoved, Session: "9e21d4a8", From: "work", To: "personal", Reason: "moved: work is at its reserve", ForcedBy: 1},
		status.Event{At: now.Add(-time.Minute).UTC(), Kind: status.EventCap, Account: "work", Count: 2},
	)
	tests := []struct {
		width int
		want  string
	}{
		{width: 52, want: "13:11  ╎ reached its cap: 2 sessions moved to othe…"},
		{width: 60, want: "13:11  ╎ reached its cap: 2 sessions moved to other accoun…"},
		{width: 73, want: "13:11  ╎ reached its cap: 2 sessions moved to other accounts"},
	}
	for _, tt := range tests {
		rows := textOf(phoneText(t, tt.width, 60, AccountsDetail, "work", phonePage(t), nil).Draw(doc, now))
		if !slices.Contains(rows, tt.want) {
			t.Errorf("at %d columns, stacked Detail doesn't tell %q in LATELY:\n%s", tt.width, tt.want, strings.Join(rows, "\n"))
		}
	}
}

func TestStackedDetailPicksOutAFreshEvent(t *testing.T) {
	f := phoneFrame(t, 60, AccountsDetail, "work", phonePage(t))
	newest := views.AccountLately(f.Moment(phoneDoc(), routedAt), "work", 1, f.sessionDirs())[0]
	f.Fresh = map[int]float64{newest.ID: 0.25}
	c := f.At(phoneDoc(), routedAt).page(phoneDoc(), routedAt)
	first := rowWith(textOf(c.rows(Look{})), "LATELY") + 1
	if c.at(0, first).ink.on.token != theme.BgAttention || c.at(0, first+1).ink.on.token == theme.BgAttention {
		t.Errorf("the fresh event's row, %d, isn't picked out alone", first)
	}
}
