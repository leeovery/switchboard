package dashboard

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

var chartedPeaks = []struct {
	peaks  []float64
	limits int
	left   float64
}{
	{[]float64{72, 88, 100, 94, 100, 81, 100, 34}, 3, 0.09},
	{[]float64{64, 70, 58, 77, 69, 90, 85, 66}, 0, 0.27},
	{[]float64{22, 35, 41, 30, 52, 47, 60, 78}, 0, 0.59},
	{[]float64{53, 64, 66, 67, 74, 73, 82, 59}, 3, 0.32},
}

var chartedWorth = [][]float64{{40, 90, 148, 60}, {20, 45, 74, 30}, {0, 0, 0, 0}, {60, 135, 222, 90}}

func chartedPage(t *testing.T) views.AccountsPage {
	page := comparedPage(views.LengthThisWeek.Now(), comparedVersions(t), compareWork, comparePersonal, compareSide, compareAll)
	first := time.Date(2026, time.August, 10, 0, 0, 0, 0, time.UTC)
	for i := range 8 {
		week := first.AddDate(0, 0, 7*i)
		b := views.Bucket{Start: week, Label: week.Format("2 Jan")}
		if week.Day() <= 7 || i == 0 {
			b.Axis = week.Format("Jan")
		}
		page.Reach = append(page.Reach, b)
	}
	rows := []*views.AccountsRow{&page.Rows[0], &page.Rows[1], &page.Rows[2], &page.All}
	for i, row := range rows {
		c := chartedPeaks[i]
		for w, p := range c.peaks {
			row.Reached = append(row.Reached, views.WeekPeak{Share: new(p / 100), Open: w == 7, AtCap: p >= 100})
		}
		row.Reaching = views.AccountVerdict{All: row == &page.All, Weeks: 7, Limits: c.limits, LeftAtReset: new(c.left)}
		row.WorthBy = views.WorthCharts{weekByDay(chartedWorth[i])}
	}
	return page
}

func weekByDay(dollars []float64) views.WorthBy {
	by := views.WorthBy{Unit: views.ByDay, Peak: -1, ToCome: 7 - len(dollars)}
	for i := range 7 {
		day := time.Date(2026, time.September, 28+i, 0, 0, 0, 0, time.UTC)
		b := views.WorthBucket{Start: day, Label: day.Format("Mon"), Axis: day.Format("Mon")}
		if i < len(dollars) && dollars[i] > 0 {
			b.Amount = usd(dollars[i])
			if by.Peak < 0 || dollars[i] > dollars[by.Peak] {
				by.Peak = i
			}
		}
		by.Buckets = append(by.Buckets, b)
	}
	return by
}

func chartedCompare(t *testing.T, width, height int, page views.AccountsPage) (Frame, []string) {
	f, doc := threeCompared(t, width, height)
	f.Accounts.Page = &page
	return f, textOf(f.Draw(doc, routedAt))
}

func cut(row string, x int, text string) string {
	return ansi.Cut(row, x, x+ansi.StringWidth(text))
}

func TestWEEKSChartsEachColumnsWeeksOfTheReach(t *testing.T) {
	_, rows := chartedCompare(t, 173, 60, chartedPage(t))
	head := rowWith(rows, "WEEKS  each week at its peak")
	if head < 0 {
		t.Fatalf("no WEEKS heading in\n%s", strings.Join(rows, "\n"))
	}
	work, all := columnOf(rows[6], "work"), columnOf(rows[6], "all accounts")
	column := func(x, week int) string {
		var cells []string
		for r := 1; r <= weeksChartRows; r++ {
			cells = append(cells, ansi.Cut(rows[head+r], x+4*week, x+4*week+3))
		}
		return strings.Join(cells, "|")
	}
	tests := []struct {
		name string
		x    int
		week int
		want string
	}{
		{"work's 100%, full", work, 2, "███|███|███|███|███"},
		{"work's 72%, its top in eighths", work, 0, "┄┄┄|▅▅▅|███|███|███"},
		{"work's this week, so far", work, 7, "┄┄┄|   |   |▆▆▆|███"},
		{"all accounts' 53%", all, 0, "   |   |▅▅▅|███|███"},
	}
	for _, tt := range tests {
		if got := column(tt.x, tt.week); got != tt.want {
			t.Errorf("%s reads %q, want %q", tt.name, got, tt.want)
		}
	}
	axis, facts := rows[head+weeksChartRows+1], rows[head+weeksChartRows+2]
	for _, want := range []struct {
		x    int
		text string
	}{{work, "Aug"}, {work + 4*4, "Sep"}, {work + 4*7, "…"}, {all + 4*7, "…"}} {
		if got := cut(axis, want.x, want.text); got != want.text {
			t.Errorf("the axis reads %q from column %d, want %q", got, want.x, want.text)
		}
	}
	if got, want := strings.TrimSpace(ansi.Cut(facts, work, columnOf(rows[6], "personal"))), "limit hit 3 of 7 · 9% left"; got != want {
		t.Errorf("work's facts read %q, want %q", got, want)
	}
	if got, want := strings.TrimSpace(ansi.Cut(facts, all, 173)), "short on 3 of 7 · 32% left at a reset"; got != want {
		t.Errorf("all accounts' facts read %q, want %q", got, want)
	}
}

func TestWEEKSMarksTheCapWhereAReserveIsKept(t *testing.T) {
	_, rows := chartedCompare(t, 173, 60, chartedPage(t))
	top := rowWith(rows, "WEEKS  each week at its peak") + 1
	work, personal, all := columnOf(rows[6], "work"), columnOf(rows[6], "personal"), columnOf(rows[6], "all accounts")
	if got, want := ansi.Cut(rows[top], work, work+31), "┄┄┄┄▃▃▃┄███┄▆▆▆┄███┄┄┄┄┄███┄┄┄┄"; got != want {
		t.Errorf("work's chart's top row reads %q, want its cap's level marked between the columns, %q", got, want)
	}
	for _, x := range []int{personal, all} {
		if got := ansi.Cut(rows[top], x, x+31); strings.Contains(got, capLevel) {
			t.Errorf("the chart from column %d marks a cap, %q, where no reserve is kept", x, got)
		}
	}
}

func TestWEEKSSaysAMonthIsItsFullestAt12Months(t *testing.T) {
	page := chartedPage(t)
	page.Period = views.LengthTwelveMonths.Now()
	_, rows := chartedCompare(t, 173, 60, page)
	head := rowWith(rows, "WEEKS  each week at its peak, a month its fullest")
	if head < 0 {
		t.Fatalf("no heading naming a month's fullest week in\n%s", strings.Join(rows, "\n"))
	}
	if axis := rows[head+weeksChartRows+1]; strings.Contains(axis, views.PeakSoFar) {
		t.Errorf("the axis reads %q, want no column marked this week's", axis)
	}
}

func TestWEEKSAxisEndsOnTheCurrentMonthAt12Months(t *testing.T) {
	page := chartedPage(t)
	page.Period = views.LengthTwelveMonths.Now()
	first := time.Date(2025, time.October, 1, 0, 0, 0, 0, time.UTC)
	page.Reach = nil
	for i := range 13 {
		month := first.AddDate(0, i, 0)
		page.Reach = append(page.Reach, views.Bucket{Start: month, Label: month.Format("Jan"), Axis: month.Format("Jan")})
	}
	f, doc := threeCompared(t, 173, 60)
	f.Accounts.Page = &page
	cp := f.comparing(doc, routedAt)
	body := cp.rows()
	rows := textOf(body.rows(Look{}))
	head := rowWith(rows, "WEEKS  each week at its peak, a month its fullest")
	if head < 0 {
		t.Fatalf("no WEEKS heading at 12 months in\n%s", strings.Join(rows, "\n"))
	}
	axis := head + weeksChartRows + 1
	for _, col := range cp.columns() {
		slots := compareSlots(col.head, len(page.Reach))
		at := col.x + slots[len(slots)-1].x
		if got := cut(rows[axis], at, "Oct"); got != "Oct" || inkAt(body, at, axis) != strongInk {
			t.Errorf("the axis of the column from %d reads %q at %d, want now's Oct, in bold, from its column's first cell", col.x, got, at)
		}
	}
}

func TestWEEKSFactsTakeTheFullestFormTheyHold(t *testing.T) {
	v := views.AccountVerdict{Weeks: 51, Limits: 3, LeftAtReset: new(0.21)}
	for _, tt := range []struct {
		cells int
		want  string
	}{{40, "limit hit 3 of 51 · 21% left at a reset"}, {35, "limit hit 3 of 51 · 21% left"}, {20, "limit hit 3 of 51"}} {
		if got := fitParts(tt.cells, weeksFacts(v).fitting(tt.cells)...).plain(); got != tt.want {
			t.Errorf("in %d cells the facts read %q, want %q", tt.cells, got, tt.want)
		}
	}
	if got := fitParts(40, weeksFacts(views.AccountVerdict{}).fitting(40)...).plain(); got != "—" {
		t.Errorf("with no whole week the facts read %q, want a dash", got)
	}
}

func TestWORTHChartsTheAccountsOnOneScaleAllAccountsOnItsOwn(t *testing.T) {
	_, rows := chartedCompare(t, 173, 60, chartedPage(t))
	head := rowWith(rows, "WORTH  at API prices, by day")
	if head < 0 {
		t.Fatalf("no WORTH heading by day in\n%s", strings.Join(rows, "\n"))
	}
	work, personal, all := columnOf(rows[6], "work"), columnOf(rows[6], "personal"), columnOf(rows[6], "all accounts")
	day := func(x, i int) string {
		var cells []string
		for r := 1; r <= worthChartRows; r++ {
			cells = append(cells, ansi.Cut(rows[head+r], x+5*i, x+5*i+4))
		}
		return strings.Join(cells, "|")
	}
	tests := []struct {
		name string
		x, i int
		want string
	}{
		{"work's Wednesday, the highest of any account's", work, 2, "████|████|████|████"},
		{"personal's Wednesday, half of work's", personal, 2, "    |    |████|████"},
		{"work's Tuesday", work, 1, "    |▃▃▃▃|████|████"},
		{"personal's Tuesday, half of work's", personal, 1, "    |    |▂▂▂▂|████"},
		{"all accounts' Wednesday, its own highest", all, 2, "████|████|████|████"},
		{"all accounts' Tuesday, on its own scale", all, 1, "    |▃▃▃▃|████|████"},
	}
	for _, tt := range tests {
		if got := day(tt.x, tt.i); got != tt.want {
			t.Errorf("%s reads %q, want %q", tt.name, got, tt.want)
		}
	}
	if got, want := strings.TrimSpace(ansi.Cut(rows[head+worthChartRows+1], work, personal)), "Mon  Tue  Wed  Thu  Fri  Sat  Sun"; got != want {
		t.Errorf("work's axis reads %q, want %q", got, want)
	}
	peaks := rows[head+worthChartRows+2]
	if got, want := strings.TrimSpace(ansi.Cut(peaks, work, personal)), "peak Wed $148"; got != want {
		t.Errorf("work's peak reads %q, want %q", got, want)
	}
	if got, want := strings.TrimSpace(ansi.Cut(peaks, all, 173)), "peak Wed $222 · its own scale"; got != want {
		t.Errorf("all accounts' peak reads %q, want %q", got, want)
	}
}

func TestWORTHsPeakTakesTheFullestFormItHolds(t *testing.T) {
	by := views.WorthBy{Unit: views.ByWeek, Peak: 0, Buckets: []views.WorthBucket{{Label: "24 Aug", Amount: usd(710)}}}
	for _, tt := range []struct {
		cells int
		all   bool
		want  string
	}{
		{40, true, "peak week of 24 Aug $710 · its own scale"},
		{37, true, "peak week of 24 Aug $710"},
		{37, false, "peak week of 24 Aug $710"},
		{18, false, "$710"},
	} {
		if got := fitParts(tt.cells, peakForms(by, tt.all).fitting(tt.cells)...).plain(); got != tt.want {
			t.Errorf("in %d cells, all accounts' %v, the peak reads %q, want %q", tt.cells, tt.all, got, tt.want)
		}
	}
	if got := fitParts(40, peakForms(views.WorthBy{Peak: -1}, true).fitting(40)...).plain(); got != "" {
		t.Errorf("with nothing worth anything the peak reads %q, want nothing", got)
	}
}

func TestWORTHTakesTheFinestBucketTheNarrowestColumnHolds(t *testing.T) {
	page := chartedPage(t)
	page.Period = views.LengthTwelveWeeks.Now()
	days, weeks := views.WorthBy{Unit: views.ByDay, Peak: -1}, views.WorthBy{Unit: views.ByWeek, Peak: -1}
	days.Buckets, weeks.Buckets = make([]views.WorthBucket, 84), make([]views.WorthBucket, 12)
	for _, row := range []*views.AccountsRow{&page.Rows[0], &page.Rows[1], &page.Rows[2], &page.All} {
		row.WorthBy = views.WorthCharts{days, weeks}
	}
	for _, tt := range []struct {
		width int
		said  string
	}{{173, "WORTH  at API prices, by week"}, {400, "WORTH  at API prices, by day"}} {
		if _, rows := chartedCompare(t, tt.width, 60, page); rowWith(rows, tt.said) < 0 {
			t.Errorf("at %d columns no heading reads %q", tt.width, tt.said)
		}
	}
}

func TestAt12MonthsAgainstItsPriceNamesThe12Months(t *testing.T) {
	page := chartedPage(t)
	page.Period = views.LengthTwelveMonths.Now()
	for _, row := range []*views.AccountsRow{&page.Rows[0], &page.Rows[1], &page.Rows[2]} {
		row.Plan.Cost, row.Plan.Ratio = usd(2400), new(3.4)
	}
	page.All.Plan.Cost, page.All.Plan.Ratio = usd(7200), new(3.4)
	_, rows := chartedCompare(t, 173, 60, page)
	said := rows[rowWith(rows, "against its price")]
	for _, want := range []string{"3.4× its $2,400 12 months", "3.4× its $7,200 12 months"} {
		if !strings.Contains(said, want) {
			t.Errorf("against its price reads %q, want it to say %q", said, want)
		}
	}
}

func TestWEEKSAndWORTHScrollWhereTheyDontFit(t *testing.T) {
	page := chartedPage(t)
	f, doc := threeCompared(t, 160, 29)
	f.Accounts.Page = &page
	if rows := textOf(f.Draw(doc, routedAt)); rowWith(rows, "peak Wed $148") >= 0 {
		t.Errorf("at the top WORTH's peaks show, want them out of view:\n%s", strings.Join(rows, "\n"))
	}
	f.Scroll = 12
	rows := textOf(f.Draw(doc, routedAt))
	if rowWith(rows, "peak Wed $148") < 0 || !strings.HasPrefix(rows[6], "                          work") {
		t.Errorf("scrolled down, WORTH's peaks don't show under the heads held:\n%s", strings.Join(rows, "\n"))
	}
}

func TestWEEKSMarksTheCapOnTheRowItFallsIn(t *testing.T) {
	page := chartedPage(t)
	f, doc := threeCompared(t, 173, 60)
	account("work", func(a *status.Account) { a.Reserve = 0.3 })(&doc)
	f.Accounts.Page = &page
	rows := textOf(f.Draw(doc, routedAt))
	head, work := rowWith(rows, "WEEKS  each week at its peak"), columnOf(rows[6], "work")
	for r := 1; r <= weeksChartRows; r++ {
		marked := strings.Contains(ansi.Cut(rows[head+r], work, work+31), capLevel)
		if want := r == weeksChartRows-3; marked != want {
			t.Errorf("work's chart's row %d up marks the cap %v, want %v", weeksChartRows+1-r, marked, want)
		}
	}
}

func TestWORTHsScaleIsEveryAccountsShownOrNot(t *testing.T) {
	page := chartedPage(t)
	page.Rows[2].WorthBy = views.WorthCharts{weekByDay([]float64{0, 0, 296, 0})}
	_, rows := chartedCompare(t, 100, 60, page)
	if x := columnOf(rows[6], "side"); x >= 0 {
		t.Fatalf("side shows at column %d at 100 columns, want it scrolled out of view", x)
	}
	head, work := rowWith(rows, "WORTH  at API prices, by day"), columnOf(rows[6], "work")
	var cells []string
	for r := 1; r <= worthChartRows; r++ {
		cells = append(cells, ansi.Cut(rows[head+r], work+3*2, work+3*2+2))
	}
	if got, want := strings.Join(cells, "|"), "  |  |██|██"; got != want {
		t.Errorf("work's Wednesday reads %q, want half the chart, against side's, %q", got, want)
	}
}

func TestWORTHFitsEveryPeriodInTheNarrowestColumn(t *testing.T) {
	in := views.HistoryInput{Ledger: ledger.Empty{}, Now: routedAt, Prices: ledger.Pricing, Accounts: tenFramed[:4], WeekStarts: time.Monday, WeekWindow: "7d"}
	fed := views.ReadSessionDays(ledger.Empty{}, routedAt, routedAt, views.PoolRead{}).Tailed(nil, true, nil, nil, routedAt, views.PoolRead{}).TodayFold()
	ten := tenRows()
	tests := []struct {
		width int
		units map[views.Period]views.BucketUnit
	}{
		{83, map[views.Period]views.BucketUnit{
			views.LengthToday.Now(): views.ByTwoHours, views.LengthThisWeek.Now(): views.ByDay, views.LengthThirtyDays.Now(): views.ByWeek,
			views.LengthTwelveWeeks.Now(): views.ByWeek, views.LengthTwelveMonths.Now(): views.ByMonth,
		}},
		{173, map[views.Period]views.BucketUnit{
			views.LengthToday.Now(): views.ByHour, views.LengthThisWeek.Now(): views.ByDay, views.LengthThirtyDays.Now(): views.ByWeek,
			views.LengthTwelveWeeks.Now(): views.ByWeek, views.LengthTwelveMonths.Now(): views.ByMonth,
		}},
	}
	for _, tt := range tests {
		for period, unit := range tt.units {
			charted := views.NewPast(in, nil).Accounts(period).Hourly(fed)
			page := comparedPage(period, comparedVersions(t), append(slices.Clone(ten[:4]), ten[len(ten)-1])...)
			for x := range page.Rows {
				page.Rows[x].WorthBy = charted.Rows[x].WorthBy
			}
			page.All.WorthBy = charted.All.WorthBy
			f := compareFrame(t, tenFramed[:4], page)
			f.Width, f.Height, f.Look = tt.width, 60, Look{}
			head := f.compareLaid().narrowest()
			if tt.width == 83 && head != f.leastCompared()-1 {
				t.Fatalf("at 83 columns the narrowest head is %d cells, want the least, %d", head, f.leastCompared()-1)
			}
			if !chartFits(head)(views.BucketsMost) {
				t.Errorf("at %d columns a head of %d cells doesn't hold %d buckets, the most a period's coarsest chart has", tt.width, head, views.BucketsMost)
			}
			by := page.All.WorthBy.Fitting(chartFits(head))
			if by.Unit != unit || !chartFits(head)(len(by.Buckets)) {
				t.Errorf("%s at %d columns, its head %d cells, WORTH is by %s in %d buckets, want by %s, fitting", period.Length().Name(), tt.width, head, bucketWord[by.Unit], len(by.Buckets), bucketWord[unit])
			}
			rows := textOf(f.Draw(usageWorld(tenCompared, extraOff, heldFirst(4)), routedAt))
			if said := "WORTH  at API prices, by " + bucketWord[unit]; rowWith(rows, said) < 0 {
				t.Errorf("%s at %d columns, no heading reads %q", period.Length().Name(), tt.width, said)
			}
		}
	}
}
