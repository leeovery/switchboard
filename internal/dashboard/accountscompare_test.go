package dashboard

import (
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/score"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/theme"
	"github.com/leeovery/switchboard/internal/views"
)

var comparedIDs = []string{"claude-opus-5-5", "claude-opus-5", "claude-sonnet-5-5", "claude-sonnet-5", "claude-fable-5-1", "claude-haiku-4-5"}

func comparedVersions(t *testing.T) []ledger.Version {
	t.Helper()
	versions := make([]ledger.Version, len(comparedIDs))
	for i, id := range comparedIDs {
		v, ok := ledger.Pricing.Version(id)
		if !ok {
			t.Fatalf("the version table names no %s", id)
		}
		versions[i] = v
	}
	return versions
}

// Shares are percentages, -1 where the account used none. A plan left unset is
// Ultra over a week, $46.
type compareFramed struct {
	accountsFramed
	requests, sessions int
	shares             []int
	plan               string
	price, cost        float64
}

func (f compareFramed) row() views.AccountsRow {
	row := f.accountsFramed.row()
	row.Totals.Requests, row.Totals.Sessions = f.requests, f.sessions
	for i, share := range f.shares {
		if share >= 0 {
			row.Totals.ByModel = append(row.Totals.ByModel, views.ModelShare{
				Model: comparedIDs[i], Share: new(float64(share) / 100), Amount: usd(float64(share)),
			})
		}
	}
	if f.plan != "" {
		row.PlanName = f.plan
	}
	if f.price > 0 {
		row.Plan.Price = usd(f.price)
	}
	if f.cost > 0 {
		row.Plan.Cost = usd(f.cost)
	}
	return row
}

func comparedPage(period views.Period, versions []ledger.Version, rows ...compareFramed) views.AccountsPage {
	page := views.AccountsPage{Period: period, Recorded: true, ThisWeek: true, Versions: versions}
	for _, f := range rows[:len(rows)-1] {
		page.Rows = append(page.Rows, f.row())
	}
	page.All = rows[len(rows)-1].row()
	countPlans(&page)
	return page
}

var (
	compareWork     = compareFramed{accountsFramed: framedWork, requests: 1204, sessions: 9, shares: []int{55, 7, 28, 3, 5, 2}}
	comparePersonal = compareFramed{accountsFramed: framedPersonal, requests: 2330, sessions: 6, shares: []int{29, -1, 60, 7, -1, 4}}
	compareSide     = compareFramed{accountsFramed: framedSide, requests: 1876, sessions: 11, shares: []int{82, -1, 16, -1, 1, 1}}
	compareAll      = compareFramed{accountsFramed: framedAll, requests: 5410, sessions: 19, shares: []int{57, 2, 33, 3, 2, 3}}
)

func tenRow(id string, requests, sessions, off int, limits map[string]int, atCap int, left, worth, ratio float64, shares []int) compareFramed {
	return compareFramed{
		id: id, off: off, limits: limits, atCap: atCap, left: new(left), worth: worth, ratio: ratio, planKnown: true,
		requests: requests, sessions: sessions, shares: shares,
	}
}

func tenRows() []compareFramed {
	spare := tenRow("spare", 96, 1, 0, nil, 0, 0.91, 9, 0.4, []int{12, -1, 74, 6, -1, 8})
	spare.plan, spare.price, spare.cost = "Max", 100, 23
	all := compareFramed{
		on: 10, limits: map[string]int{"5h": 7}, atCap: 9*60 + 57, worth: 1342, ratio: 3.4, planKnown: true,
		requests: 12598, sessions: 51, shares: []int{53, 4, 35, 4, 1, 3}, price: 1700, cost: 392,
	}
	return []compareFramed{
		compareWork, comparePersonal, compareSide,
		tenRow("client", 1410, 5, 0, nil, 0, 0.22, 151, 3.3, []int{44, 4, 43, 4, -1, 5}),
		spare,
		tenRow("lab", 1102, 4, 1, map[string]int{"5h": 1}, 35, 0.30, 133, 2.9, []int{64, 6, 25, -1, 3, 2}),
		tenRow("team", 900, 4, 0, nil, 0, 0.1, 100, 2.2, []int{50, -1, 50, -1, -1, -1}),
		tenRow("extra", 400, 3, 0, nil, 0, 0.5, 40, 0.9, []int{50, -1, 50, -1, -1, -1}),
		tenRow("ops", 300, 2, 0, nil, 0, 0.6, 30, 0.7, []int{50, -1, 50, -1, -1, -1}),
		tenRow("studio", 900, 4, 0, nil, 0, 0.4, 95, 2.1, []int{50, -1, 50, -1, -1, -1}),
		all,
	}
}

var tenFramed = config.Accounts{
	{ID: "work"}, {ID: "personal", Primary: true}, {ID: "side"}, {ID: "client"}, {ID: "spare"},
	{ID: "lab"}, {ID: "team"}, {ID: "extra"}, {ID: "ops"}, {ID: "studio"},
}

func tenCompared(d *status.Document) {
	more := []struct {
		id    string
		week  float64
		reset time.Time
	}{
		{"client", 0.47, routedClock(4, 18, 0)}, {"spare", 0.05, routedClock(6, 17, 0)}, {"lab", 0.58, routedClock(5, 10, 0)},
		{"team", 0.40, routedClock(5, 10, 0)}, {"extra", 0.40, routedClock(5, 10, 0)}, {"ops", 0.40, routedClock(5, 10, 0)}, {"studio", 0.42, routedClock(5, 10, 0)},
	}
	for _, a := range more {
		d.Accounts = append(d.Accounts, usageAccount(a.id, 0.2, routedClock(1, 18, 0), a.week, 0, a.reset))
	}
	account("lab", func(a *status.Account) {
		runsOut := routedClock(1, 16, 5)
		rate := 0.8 / runsOut.Sub(routedAt).Hours()
		a.Rates = []status.Rate{{Window: "5h", Rate: rate, Since: routedAt.Add(-score.Recent)}}
		a.Pressure = status.Pressure{Window: "5h", Rate: rate, Recent: true, Since: routedAt.Add(-score.Recent), RunsOut: runsOut, Under: true}
	})(d)
	account("team", func(a *status.Account) {
		a.Windows[0] = quota.Window{Key: "5h", Label: "Session", Utilization: 1, Status: quota.StatusRejected, ResetsAt: routedClock(1, 15, 30)}
		a.Limit = status.Limit{Windows: []string{"5h"}, Until: routedClock(1, 15, 30)}
	})(d)
}

var threeFramed = config.Accounts{{ID: "work"}, {ID: "personal", Primary: true}, {ID: "side"}}

func compareFrame(t *testing.T, configured config.Accounts, page views.AccountsPage) Frame {
	f := frameOf(160, 37)
	f.View, f.Look, f.WeekWindow, f.VersionNameCells = Accounts, Screen(builtin(t, "nord")), "7d", views.VersionNameCells(ledger.Pricing)
	f.Accounts = AccountsShown{Accounts: configured, Page: &page}
	return f.over(page.Period)
}

func extraOff(d *status.Document) {
	for i := range d.Accounts {
		d.Accounts[i].Extra = quota.ExtraUsage{Status: quota.StatusRejected}
	}
}

func threeCompared(t *testing.T, width, height int) (Frame, status.Document) {
	f := compareFrame(t, threeFramed, comparedPage(views.LengthThisWeek.Now(), comparedVersions(t), compareWork, comparePersonal, compareSide, compareAll))
	f.Width, f.Height, f.Look = width, height, Look{}
	return f, usageWorld(extraOff)
}

func tenOnCompare(t *testing.T, width, height, first int) (Frame, status.Document) {
	f := compareFrame(t, tenFramed, comparedPage(views.LengthThisWeek.Now(), comparedVersions(t), tenRows()...))
	f.Width, f.Height, f.Look = width, height, Look{}
	f.Accounts.First = first
	return f, usageWorld(tenCompared, extraOff)
}

func columnOf(row, text string) int {
	before, _, found := strings.Cut(row, text)
	if !found {
		return -1
	}
	return ansi.StringWidth(before)
}

func TestCompareShowsAColumnAnAccountAsManyAsFitAllAccountsLast(t *testing.T) {
	three := func(width int) func(t *testing.T) (Frame, status.Document) {
		return func(t *testing.T) (Frame, status.Document) { return threeCompared(t, width, 37) }
	}
	ten := func(width, first int) func(t *testing.T) (Frame, status.Document) {
		return func(t *testing.T) (Frame, status.Document) { return tenOnCompare(t, width, 37, first) }
	}
	tests := []struct {
		name  string
		frame func(t *testing.T) (Frame, status.Document)
		want  map[string]int
	}{
		{name: "three at 200, 43 each, 2 over", frame: three(200), want: map[string]int{"work": 26, "personal": 70, "side": 113, "all accounts": 156}},
		{name: "three at 122, 24 each", frame: three(122), want: map[string]int{"work": 26, "personal": 50, "side": 74, "all accounts": 98}},
		{name: "three at 100: two shown, 24 each, 2 over", frame: three(100), want: map[string]int{"work": 26, "personal": 51, "side": -1, "all accounts": 75}},
		{name: "ten at 200: eight shown, 19 each, 3 over", frame: ten(200, 0), want: map[string]int{"work": 26, "personal": 46, "side": 66, "extra": 161, "ops": -1, "all accounts": 180}},
		{name: "ten at 160, from the fourth", frame: ten(160, 3), want: map[string]int{"side": -1, "client": 26, "ops": 121, "studio": -1, "all accounts": 140}},
		{name: "ten at 160, from further than leaves six", frame: ten(160, 8), want: map[string]int{"client": -1, "spare": 26, "studio": 121, "all accounts": 140}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, doc := tt.frame(t)
			heads := f.Draw(doc, routedAt)[6]
			for text, want := range tt.want {
				if got := columnOf(heads, text); got != want {
					t.Errorf("%q is at column %d, want %d, in %q", text, got, want, heads)
				}
			}
		})
	}
}

func TestComparesHeadingSaysWhichAccountsItShowsOfMoreThanFit(t *testing.T) {
	tests := []struct {
		name  string
		frame func(t *testing.T) (Frame, status.Document)
		want  string
	}{
		{name: "every account shown", frame: func(t *testing.T) (Frame, status.Document) { return threeCompared(t, 160, 37) }},
		{
			name:  "ten from the fourth",
			frame: func(t *testing.T) (Frame, status.Document) { return tenOnCompare(t, 160, 37, 3) },
			want:  "accounts 4–9 of 10  ·  ←→ moves along them; all accounts stays put",
		},
		{
			name:  "three at 100, which alone",
			frame: func(t *testing.T) (Frame, status.Document) { return threeCompared(t, 100, 37) },
			want:  "accounts 1–2 of 3",
		},
		{
			name:  "ten at 100 from the ninth, which alone",
			frame: func(t *testing.T) (Frame, status.Document) { return tenOnCompare(t, 100, 37, 8) },
			want:  "accounts 9–10 of 10",
		},
		{
			name:  "ten at 115 from the ninth, three shown, its last clause dropped",
			frame: func(t *testing.T) (Frame, status.Document) { return tenOnCompare(t, 115, 37, 8) },
			want:  "accounts 8–10 of 10  ·  ←→ moves along them",
		},
		{
			name:  "ten at 83, the narrowest wide, from the ninth",
			frame: func(t *testing.T) (Frame, status.Document) { return tenOnCompare(t, 83, 37, 8) },
			want:  "accounts 9–10 of 10  ·  ←→ moves along them",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, doc := tt.frame(t)
			heading := f.Draw(doc, routedAt)[f.headingY()]
			_, state, _ := strings.Cut(heading, "Tokens")
			state, _, _ = strings.Cut(state, "   - ")
			if got := strings.Trim(state, "─ []"); got != tt.want {
				t.Errorf("the heading's state is %q, want %q, in %q", got, tt.want, heading)
			}
		})
	}
}

func TestComparesColumnsScrollToShowTheFocusNoFurtherThanTheyMust(t *testing.T) {
	tests := []struct {
		name  string
		first int
		id    string
		want  int
	}{
		{name: "one shown", id: "lab", want: 0},
		{name: "one past the last shown", id: "team", want: 1},
		{name: "the last", id: "studio", want: 4},
		{name: "one before the first shown", first: 4, id: "work", want: 0},
		{name: "all accounts", first: 2, id: "", want: 2},
		{name: "one the config doesn't hold", first: 2, id: "gone", want: 2},
		{name: "from further than they go", first: 9, id: "side", want: 2},
		{name: "all accounts, from further than they go", first: 9, id: "", want: 4},
		{name: "the last, from further than they go", first: 9, id: "studio", want: 4},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, _ := tenOnCompare(t, 160, 37, tt.first)
			if got := f.CompareFirst(tt.id); got != tt.want {
				t.Errorf("CompareFirst(%q) from %d = %d, want %d", tt.id, tt.first, got, tt.want)
			}
		})
	}
}

func TestComparesHeadsKeepToTheirColumns(t *testing.T) {
	configured := append(slices.Clone(tenFramed[:9]), config.Account{ID: "added"})
	f, doc := tenOnCompare(t, 160, 54, 4)
	f.Accounts.Accounts = configured
	rows := f.Draw(doc.WorkedOut(claudeLike), routedAt)
	tests := []struct {
		row, column int
		want        string
	}{
		{row: 6, column: 121, want: "added              "},
		{row: 7, column: 121, want: "○ not read         "},
		{row: 9, column: 121, want: "              —    "},
		{row: 48, column: 121, want: "—                  "},
	}
	for _, tt := range tests {
		if got := ansi.Cut(rows[tt.row], tt.column, tt.column+ansi.StringWidth(tt.want)); got != tt.want {
			t.Errorf("row %d from column %d reads %q, want %q", tt.row, tt.column, got, tt.want)
		}
	}
}

func TestComparesHeadingSaysWhichAccountsItShowsByTheirPlaces(t *testing.T) {
	ten, four := usageWorld(tenCompared, extraOff), usageWorld(tenCompared, extraOff, heldFirst(4))
	tests := []struct {
		name       string
		configured config.Accounts
		doc        status.Document
		width      int
	}{
		{name: "ten, the config and the router agreeing", configured: tenFramed, doc: ten, width: 160},
		{name: "four, one added at the end", configured: slices.Concat(tenFramed[:3], configured("added")), doc: usageWorld(extraOff), width: 90},
		{name: "nine of ten, the last removed", configured: tenFramed[:9], doc: ten, width: 160},
		{name: "three of four, the first removed", configured: tenFramed[1:4], doc: four, width: 90},
		{name: "nine of ten, the first removed", configured: tenFramed[1:], doc: ten, width: 160},
		{name: "nine of ten, the fifth removed", configured: slices.Concat(tenFramed[:4], tenFramed[5:]), doc: ten, width: 160},
		{name: "four, reordered", configured: slices.Concat(tenFramed[2:4], tenFramed[:2]), doc: four, width: 90},
		{name: "ten, the last two swapped", configured: slices.Concat(tenFramed[:8], tenFramed[9:], tenFramed[8:9]), doc: ten, width: 160},
		{name: "three, one removed and one added", configured: configured("work", "side", "client"), doc: usageWorld(extraOff), width: 90},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			n := len(tt.configured)
			f := frameOf(tt.width, 37)
			f.View, f.WeekWindow, f.Accounts = Accounts, "7d", AccountsShown{Accounts: tt.configured}
			shown := f.At(tt.doc, routedAt).compareShows()
			if shown < 2 || shown >= n {
				t.Fatalf("Compare shows %d of %d accounts at %d columns; want some, not all, for its heading to say which", shown, n, tt.width)
			}
			for first := range n - shown + 1 {
				f.Accounts.First = first
				want := fmt.Sprintf("accounts %d–%d of %d", first+1, first+shown, n)
				if rowWith(textOf(f.Draw(tt.doc, routedAt)), want+"  ·  ") < 0 {
					t.Errorf("scrolled to the %d-th, no row says %q", first+1, want)
				}
			}
		})
	}
}

func heldFirst(n int) func(*status.Document) {
	return func(d *status.Document) { d.Accounts = d.Accounts[:n] }
}

func TestComparesNamesAreCutToTheMostHoweverWideTheirColumn(t *testing.T) {
	const long = "personal-account-of-mine-and-then-some"
	tests := []struct {
		name  string
		frame func(t *testing.T) (Frame, status.Document)
	}{
		{name: "ten at 160", frame: func(t *testing.T) (Frame, status.Document) { return tenOnCompare(t, 160, 37, 0) }},
		{name: "three at 220", frame: func(t *testing.T) (Frame, status.Document) { return threeCompared(t, 220, 37) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, doc := tt.frame(t)
			f.Accounts.Accounts = slices.Clone(f.Accounts.Accounts)
			f.Accounts.Accounts[1].Label = long
			account("personal", func(a *status.Account) { a.Label = long })(&doc)
			heads := f.Draw(doc.WorkedOut(claudeLike), routedAt)[6]
			if at := columnOf(heads, "personal-account-of-m… ◆ "); at < 0 {
				t.Errorf("personal's head isn't cut to 24 cells with its marks, in %q", heads)
			}
		})
	}
}

func TestComparesColumnsHoldTheWidestNameWhole(t *testing.T) {
	long := map[string]string{"work": "work-team-plan", "personal": "personal-research", "side": "side-hustle-consulting"}
	tests := []struct {
		name  string
		width int
		want  map[string]int
	}{
		{name: "at 108, two shown", width: 108, want: map[string]int{"work-team-plan": 26, "personal-research ◆": 53, "side": -1, "all accounts": 80}},
		{name: "at 138, every one shown", width: 138, want: map[string]int{"work-team-plan": 26, "personal-research ◆": 54, "side-hustle-consulting": 82, "all accounts": 110}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, doc := threeCompared(t, tt.width, 37)
			f.Accounts.Accounts = slices.Clone(threeFramed)
			for i, a := range f.Accounts.Accounts {
				f.Accounts.Accounts[i].Label = long[a.ID]
				account(a.ID, func(s *status.Account) { s.Label = long[s.ID] })(&doc)
			}
			heads := f.Draw(doc, routedAt)[6]
			for text, want := range tt.want {
				if got := columnOf(heads, text); got != want {
					t.Errorf("%q is at column %d, want %d, in %q", text, got, want, heads)
				}
			}
		})
	}
}

func TestAllAccountsCountsTheConfiguredAccountsStates(t *testing.T) {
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
			f, doc := threeCompared(t, 200, 37)
			f.Accounts.Accounts = tt.configured
			rows := f.Draw(doc, routedAt)
			x := columnOf(rows[6], "all accounts")
			if got := strings.TrimSpace(ansi.Cut(rows[7], x, f.Width)); got != tt.want {
				t.Errorf("all accounts' states read %q, want %q", got, tt.want)
			}
		})
	}
}

func TestAllAccountsExtraUsageCountsTheConfiguredAccounts(t *testing.T) {
	added := append(slices.Clone(threeFramed), config.Account{ID: "added"})
	workOn := func(d *status.Document) { d.Accounts[0].Extra = quota.ExtraUsage{Status: quota.StatusAllowed} }
	after := func(row, label string) string {
		_, said, _ := strings.Cut(row, label)
		return strings.TrimSpace(said)
	}
	const want = "on for 1 of 4"

	compare, _ := threeCompared(t, 200, 52)
	compare.Accounts.Accounts = added
	rows := textOf(compare.Draw(usageWorld(extraOff, workOn), routedAt))
	x := columnOf(rows[6], "all accounts")
	if got := strings.TrimSpace(ansi.Cut(rows[rowWith(rows, "extra usage")], x, compare.Width)); got != want {
		t.Errorf("Compare's all accounts' extra usage reads %q, want %q", got, want)
	}

	detail := detailFrame(Look{}, added, "", "", detailsPage(t), nil)
	rows = textOf(detail.Draw(usageWorld(extraOff, workOn), routedAt))
	if got := after(rows[rowWith(rows, "extra use")], "extra use"); got != want {
		t.Errorf("Detail's all accounts' extra use reads %q, want %q", got, want)
	}

	phone := phoneText(t, 52, 60, AccountsDetail, "", phonePage(t), nil)
	phone.Accounts.Accounts = added
	doc := phoneDoc()
	workOn(&doc)
	rows = textOf(phone.Draw(doc, routedAt))
	if got := after(rows[rowWith(rows, "extra use")], "extra use"); got != want {
		t.Errorf("a phone's all accounts' extra use reads %q, want %q", got, want)
	}
}

func TestComparesFocusedColumnsHeadsAreSelected(t *testing.T) {
	tests := []struct {
		name          string
		focused       bool
		focus         string
		first, length int
	}{
		{name: "none focused"},
		{name: "personal", focused: true, focus: "personal", first: 60, length: 32},
		{name: "all accounts", focused: true, focus: "", first: 126, length: 33},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, doc := threeCompared(t, 160, 37)
			f.Accounts.Focused, f.Accounts.Focus = tt.focused, tt.focus
			c := f.At(doc, routedAt).page(doc, routedAt)
			for y := 5; y <= 8; y++ {
				for x := range f.Width {
					selected := c.at(x, y).ink.on.token == theme.BgSelection
					if want := (y == 6 || y == 7) && x >= tt.first && x < tt.first+tt.length; selected != want {
						t.Errorf("row %d, column %d on bg.selection: %v, want %v", y, x, selected, want)
					}
				}
			}
		})
	}
}

func TestComparesValuesTakeTheFullestFormTheirColumnsHold(t *testing.T) {
	f, doc := tenOnCompare(t, 122, 54, 0)
	account("work", func(a *status.Account) { a.Extra = quota.ExtraUsage{Status: quota.StatusAllowed} })(&doc)
	f.Accounts.Page.Rows[0].Totals.Limits = map[string]int{"5h": 2, "7d": 1}
	rows := f.Draw(doc.WorkedOut(claudeLike), routedAt)
	tests := []struct {
		row, column int
		want        string
	}{
		{row: 42, column: 26, want: "week ×1 · 5h ×2    n"},
		{row: 48, column: 26, want: "on                 o"},
		{row: 48, column: 102, want: "on for 1 of 10"},
		{row: 47, column: 102, want: "$1,700/mo · 10 plans"},
		{row: 50, column: 26, want: "4.0× its $46 week  "},
		{row: 50, column: 102, want: "3.4× its $392 week"},
	}
	for _, tt := range tests {
		if got := ansi.Cut(rows[tt.row], tt.column, tt.column+ansi.StringWidth(tt.want)); got != tt.want {
			t.Errorf("row %d from column %d reads %q, want %q", tt.row, tt.column, got, tt.want)
		}
	}
}

func trimmed(rows []string, first, last int) []string {
	shown := make([]string, 0, last-first+1)
	for _, row := range rows[first : last+1] {
		shown = append(shown, strings.TrimRight(row, " "))
	}
	return shown
}

func TestCompareScrollsItsRowsUnderItsHeadsHeld(t *testing.T) {
	tests := []struct {
		name   string
		scroll int
		want   map[int]string
	}{
		{
			name: "at the top",
			want: map[int]string{6: "                          work", 9: "WEEK USED", 19: "WEEKS", 27: "▼ 24 more below · j/k"},
		},
		{
			name: "scrolled to the foot", scroll: 24,
			want: map[int]string{6: "                          work", 26: "  against its price", 27: "▲ 24 more above · j/k"},
		},
		{
			name: "past the foot, as far as it goes", scroll: 30,
			want: map[int]string{26: "  against its price", 27: "▲ 24 more above · j/k"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, doc := threeCompared(t, 160, 29)
			f.Scroll = tt.scroll
			rows := f.Draw(doc, routedAt)
			for y, want := range tt.want {
				if !strings.HasPrefix(rows[y], want) {
					t.Errorf("row %d is %q, want it to start %q", y, rows[y], want)
				}
			}
		})
	}
	f, doc := threeCompared(t, 160, 29)
	if got, want := f.Scrolling(doc, routedAt), (Scrolling{Most: 24, Page: 18}); got != want {
		t.Errorf("Compare at 29 rows scrolls %+v, want %+v", got, want)
	}
	if x, y, width, rows := f.At(doc, routedAt).scrolls(doc, routedAt); x != 0 || y != 9 || width != 160 || rows != 18 {
		t.Errorf("what scrolls is %d rows from column %d along row %d, %d wide, want 18 from column 0 along row 9, 160 wide", rows, x, y, width)
	}
	f.Height = 54
	if rows := f.Draw(doc, routedAt); strings.TrimSpace(rows[52]) != "" {
		t.Errorf("with room for every row, the row over the key line is %q, want it blank", rows[52])
	}
}

var percentages = regexp.MustCompile(`\d+%|—`)

func TestWEEKUSEDShowsTheWeekTheFrameNames(t *testing.T) {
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
			f, doc := threeCompared(t, 160, 37)
			f.WeekWindow = tt.week
			if got := percentages.FindAllString(f.Draw(doc, routedAt)[9], -1); !slices.Equal(got, tt.want) {
				t.Errorf("WEEK USED reads %q, want %q", got, tt.want)
			}
		})
	}
}

func TestCompareDrawsItsHeadsAndWEEKUSEDTillItsDaysAreRead(t *testing.T) {
	f, doc := threeCompared(t, 160, 37)
	f.Accounts.Page = nil
	rows := f.Draw(doc, routedAt)
	if got := trimmed(rows, 6, 12); !strings.HasPrefix(got[3], "WEEK USED") || got[1] == "" || got[5] != "" || got[6] != "" {
		t.Errorf("Compare before its days are read is\n%s\nwant its heads and WEEK USED alone", strings.Join(got, "\n"))
	}
}

func TestAPeriodWithNothingRecordedSaysADashForEachOfItsFigures(t *testing.T) {
	dashes := map[int]string{
		37: "  requests                —                                 —                                —                                —",
		38: "  sessions served         —                                 —                                —                                —",
		39: "  sessions moved          —                                 —                                —                                —",
		42: "  limits hit              —                                 —                                —                                —",
		43: "  at cap or limit         —                                 —                                —                                —",
		49: "  worth at API prices     —                                 —                                —                                —",
		50: "  against its price       —                                 —                                —                                —",
	}
	theirOwn := map[int]string{
		47: "  plan                    Ultra · $200/mo                   Ultra · $200/mo                  Ultra · $200/mo                  $600/mo · 3 plans",
		48: "  extra usage             off                               off                              off                              off on all",
	}
	tests := []struct {
		name string
		page func(*views.AccountsPage)
		left string
	}{
		{name: "a week's first morning", page: func(*views.AccountsPage) {},
			left: "  left at its last reset  0% (limit Fri)                    15%                              40%                              —"},
		{name: "a fresh install", page: func(p *views.AccountsPage) {
			for i := range p.Rows {
				p.Rows[i].WeekLeft, p.Rows[i].RanOutOn = nil, ""
			}
		}, left: "  left at its last reset  —                                 —                                —                                —"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, doc := threeCompared(t, 160, 54)
			f.Accounts.Page.Recorded = false
			tt.page(f.Accounts.Page)
			rows := f.Draw(doc, routedAt)
			want := maps.Clone(dashes)
			maps.Copy(want, theirOwn)
			want[44] = tt.left
			for y, want := range want {
				if got := strings.TrimRight(rows[y], " "); got != want {
					t.Errorf("row %d is\n%q, want\n%q", y, got, want)
				}
			}
		})
	}
}

func TestAClickOnAColumnsHeadsMovesTheFocusThere(t *testing.T) {
	f, doc := threeCompared(t, 160, 37)
	var got []Target
	for _, target := range f.Targets(doc, routedAt) {
		if target.On == OnColumn {
			got = append(got, target)
		}
	}
	var want []Target
	for _, col := range []struct {
		id        string
		at, cells int
	}{{"work", 26, 34}, {"personal", 60, 33}, {"side", 93, 33}, {"", 126, 34}} {
		for y := 6; y <= 7; y++ {
			want = append(want, Target{X: col.at, Y: y, Width: col.cells - 1, On: OnColumn, Account: col.id})
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("Compare's columns' targets are\n%+v\nwant\n%+v", got, want)
	}
}

func TestWEEKUSEDsBarsEaseAsFarAsTheyHaveEased(t *testing.T) {
	f, doc := threeCompared(t, 160, 37)
	account("side", func(a *status.Account) { a.TokenSet = false })(&doc)
	doc = doc.WorkedOut(claudeLike)
	all := f.Moment(doc, routedAt).All().Windows[0].Used
	want := map[Ref]float64{{Account: "work", Window: "7d"}: 0.34, {Account: "personal", Window: "7d"}: 0.66, {Window: "7d"}: all}
	if got := f.Filled(doc, routedAt); !maps.Equal(got, want) {
		t.Errorf("Compare's bars fill %v, want %v", got, want)
	}
	f.Eased = map[Ref]float64{{Account: "work", Window: "7d"}: 0}
	if row := f.Draw(doc, routedAt)[9]; strings.Join(strings.Fields(ansi.Cut(row, 26, 50)), " ") != "┃ ╎" || !strings.Contains(row, "34%") {
		t.Errorf("work's week eased to nothing reads %q, want its bar empty but for its pace and its cap, its percentage as read", ansi.Cut(row, 26, 55))
	}
}

func TestWEEKUSEDFillsEveryAccountsWeekShownOrNot(t *testing.T) {
	f, doc := tenOnCompare(t, 160, 37, 0)
	filled := f.Filled(doc, routedAt)
	for _, a := range tenFramed {
		if _, ok := filled[Ref{Account: a.ID, Window: "7d"}]; !ok {
			t.Errorf("%s's week isn't filled, want every account's, shown or not", a.ID)
		}
	}
	if _, ok := filled[Ref{Window: "7d"}]; !ok || len(filled) != len(tenFramed)+1 {
		t.Errorf("Compare fills %v, want each account's week and all accounts'", filled)
	}
}

func TestComparesNumbersAreWhatALookReads(t *testing.T) {
	f, doc := threeCompared(t, 160, 54)
	got := f.Numbers(doc, routedAt)
	delete(got, Number{Kind: NumberRouted})
	period := make(map[Number]string)
	maps.Copy(period, got)
	maps.DeleteFunc(got, func(n Number, _ string) bool { return n.Kind == NumberPeriod })
	want := map[Number]string{
		{Kind: NumberUsed, Account: "work", Of: "7d"}:     "34%",
		{Kind: NumberUsed, Account: "personal", Of: "7d"}: "66%",
		{Kind: NumberUsed, Account: "side", Of: "7d"}:     "78%",
		{Kind: NumberAllUsed, Of: "7d"}:                   "59%",
		{Kind: NumberAccountStates, Of: "open"}:           "2 open",
		{Kind: NumberAccountStates, Of: "at cap"}:         "1 at cap",
	}
	if !maps.Equal(got, want) {
		t.Errorf("Compare's numbers but the period's are %v, want %v", got, want)
	}
	for n, want := range map[Number]string{
		{Kind: NumberPeriod, Account: "work", Of: "requests"}:               "1,204",
		{Kind: NumberPeriod, Of: "requests"}:                                "5,410",
		{Kind: NumberPeriod, Account: "side", Of: "sessions moved"}:         "4",
		{Kind: NumberPeriod, Account: "work", Of: "limits hit"}:             "5-hour ×2",
		{Kind: NumberPeriod, Account: "side", Of: "at cap or limit"}:        "52m",
		{Kind: NumberPeriod, Account: "work", Of: "left at its last reset"}: "0%",
		{Kind: NumberPeriod, Account: "work", Of: "worth at API prices"}:    "$184",
		{Kind: NumberPeriod, Of: "against its price"}:                       "4.6×$138",
		{Kind: NumberPeriod, Account: "work", Of: "Opus 5.5 share"}:         "55%",
	} {
		if period[n] != want {
			t.Errorf("%+v reads %q, want %q", n, period[n], want)
		}
	}
	for _, n := range []Number{
		{Kind: NumberPeriod, Account: "personal", Of: "limits hit"},
		{Kind: NumberPeriod, Account: "personal", Of: "at cap or limit"},
		{Kind: NumberPeriod, Of: "left at its last reset"},
		{Kind: NumberPeriod, Account: "personal", Of: "Opus 5 share"},
	} {
		if said, ok := period[n]; ok {
			t.Errorf("%+v is numbered, reading %q, where it says there's none", n, said)
		}
	}

	f.Accounts.Page.Recorded, f.Accounts.Page.Versions = false, nil
	for n, said := range f.Numbers(doc, routedAt) {
		if n.Kind == NumberPeriod && n.Of != "plan" && n.Of != "left at its last reset" {
			t.Errorf("a period with nothing recorded numbers %+v, reading %q, its dash", n, said)
		}
	}
}

func TestAnAccountsStateIsCuedAsItsWordChanges(t *testing.T) {
	tests := []struct {
		name          string
		changed, word map[string]float64
		focused       bool
		cued          bool
	}{
		{name: "its word changed", word: map[string]float64{"work": 0.25}, cued: true},
		{name: "its word changed, its column focused", word: map[string]float64{"work": 0}, focused: true, cued: true},
		{name: "ROUTING's state alone changed", changed: map[string]float64{"work": 0.25}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, doc := threeCompared(t, 160, 37)
			f.Look = Screen(builtin(t, "nord"))
			f.Changed, f.StateChanged = tt.changed, tt.word
			f.Accounts.Focused, f.Accounts.Focus = tt.focused, "work"
			c := f.At(doc, routedAt).page(doc, routedAt)
			for x := 24; x < 60; x++ {
				cued := c.at(x, 7).ink.on.token == theme.BgAttention
				if want := tt.cued && x >= 26 && x < 26+ansi.StringWidth("● at cap"); cued != want {
					t.Errorf("column %d of the states cued: %v, want %v", x, cued, want)
				}
			}
			if settles := f.MaySettle(); settles != (len(tt.changed)+len(tt.word) > 0) {
				t.Errorf("the page may settle: %v, want it to while a cue fades", settles)
			}
		})
	}
}

func TestComparesBarsGrowWithTheirColumnsToTheMost(t *testing.T) {
	tests := []struct {
		name         string
		width, share int
	}{
		{name: "at 138, 28 each", width: 138, share: 24},
		{name: "at 160, 33 at the narrowest", width: 160, share: 29},
		{name: "at 220, 48 at the narrowest, held at the most", width: 220, share: 40},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, doc := threeCompared(t, tt.width, 37)
			rows := f.Draw(doc, routedAt)
			if got := strings.TrimRight(ansi.Cut(rows[11], 26, 26+tt.share+shareSpare), " "); got != strings.Repeat("█", tt.share) {
				t.Errorf("work's BY MODEL bar is %q, want %d cells", got, tt.share)
			}
			if got := columnOf(rows[9], "34%") + len("34%"); got != 26+tt.share {
				t.Errorf("work's week ends at column %d, want %d, with its BY MODEL bar, in %q", got, 26+tt.share, rows[9])
			}
		})
	}
}

func TestComparesLabelsColumnHoldsItsLabelsAndCutsAVersionsName(t *testing.T) {
	f, doc := threeCompared(t, 160, 60)
	f = f.over(views.LengthThirtyDays.Now())
	f.Accounts.Page.Versions[0].Name = "Opus 5.5 with a name long past the most"
	rows := f.Draw(doc, routedAt)
	labels := compareLabels()
	drawn := make([]string, len(rows))
	for i, row := range rows {
		drawn[i] = strings.TrimRight(ansi.Cut(row, 0, labels), " ")
	}
	want := []string{"WEEK USED  now", "BY MODEL  " + compareByModelSays}
	for _, g := range (compared{page: f.Accounts.Page}).groups() {
		want = append(want, g.name)
		for _, r := range g.rows {
			want = append(want, "  "+r.label)
		}
	}
	widest := 0
	for _, label := range want {
		widest = max(widest, ansi.StringWidth(label))
		if !slices.Contains(drawn, label) {
			t.Errorf("%q isn't drawn whole in the labels' column, %d cells", label, labels)
		}
	}
	if labels != widest {
		t.Errorf("the labels' column is %d cells, want %d, its widest label's", labels, widest)
	}
	if got, want := drawn[12], "  ● "+prose.Cut("Opus 5.5 with a name long past the most", labels-versionAt); got != want {
		t.Errorf("the version's name reads %q, want %q", got, want)
	}
	if got := columnOf(rows[6], "work"); got != labels+labelsGap {
		t.Errorf("work's column starts at %d, want %d, 2 cells after the labels'", got, labels+labelsGap)
	}
}

func TestBYMODELsBarsAreEachVersionsShareOfUse(t *testing.T) {
	f, doc := threeCompared(t, 160, 37)
	row := f.Draw(doc, routedAt)[11]
	for i, x := range []int{26, 60, 93, 126} {
		if got := strings.TrimRight(ansi.Cut(row, x, x+30), " "); got != strings.Repeat("█", 29) {
			t.Errorf("column %d's bar is %q, want 29 cells", i, got)
		}
	}
	if got, want := splitCells([]ledger.Picodollars{29, 0, 60, 7, 0, 4}, 24), []int{7, 0, 14, 2, 0, 1}; !slices.Equal(got, want) {
		t.Errorf("personal's shares split 24 cells %v, want %v", got, want)
	}
	if got := splitCells([]ledger.Picodollars{0, 0}, 24); !slices.Equal(got, []int{0, 0}) {
		t.Errorf("shares worth nothing split 24 cells %v, want none", got)
	}
	if got := splitCells([]ledger.Picodollars{math.MaxInt64 - 1, 2}, 24); !slices.Equal(got, []int{0, 0}) {
		t.Errorf("shares worth more together than Picodollars hold split 24 cells %v, want none, never wrapped round", got)
	}
}

func TestAVersionsShareOfUseSaysEachForm(t *testing.T) {
	tests := []struct {
		name  string
		share *float64
		k     ink
		want  line
	}{
		{name: "a share", share: new(0.55), k: secondaryInk, want: line{{"55%", secondaryInk}}},
		{name: "a half percent, to the even", share: new(0.005), k: secondaryInk, want: line{{"<1%", secondaryInk}}},
		{name: "rounding to one", share: new(0.006), k: secondaryInk, want: line{{"1%", secondaryInk}}},
		{name: "none", k: secondaryInk, want: line{noFigure}},
		{name: "all accounts' none", k: strongInk, want: line{{"—", ink{token: theme.TextFaint, bold: true}}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := fitParts(4, shareParts(tt.share, tt.k)...).inked(); !slices.Equal(got, tt.want) {
				t.Errorf("said %+v, want %+v", got, tt.want)
			}
		})
	}
}
