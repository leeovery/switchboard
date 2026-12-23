package dashboard

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/theme"
	"github.com/leeovery/switchboard/internal/views"
)

func TestAccountsChoicesAreKeptByNameAndReadBack(t *testing.T) {
	tests := []struct {
		name  string
		shown AccountsShown
		kept  theme.AccountsPrefs
	}{
		{name: "as Accounts opens", kept: theme.AccountsPrefs{View: "compare", Split: "account"}},
		{name: "Detail", shown: AccountsShown{Shown: AccountsDetail}, kept: theme.AccountsPrefs{View: "detail", Split: "account"}},
		{name: "Tokens, by model", shown: AccountsShown{Shown: AccountsTokens, TokensSplit: TokensByModel}, kept: theme.AccountsPrefs{View: "tokens", Split: "model"}},
		{name: "Tokens, by who asked", shown: AccountsShown{Shown: AccountsTokens, TokensSplit: TokensByAsker}, kept: theme.AccountsPrefs{View: "tokens", Split: "asker"}},
		{name: "Compare, not split", shown: AccountsShown{TokensSplit: TokensUnsplit}, kept: theme.AccountsPrefs{View: "compare", Split: "none"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			chosen := tt.shown
			chosen.Accounts, chosen.Focused, chosen.Focus, chosen.First = threeConfigured, true, "side", 1
			chosen.Chosen, chosen.ListScroll, chosen.InSessions, chosen.Selected = "work", 2, true, "d28c"
			if got := chosen.Kept(); got != tt.kept {
				t.Errorf("Kept() = %+v, want %+v", got, tt.kept)
			}
			if got := AccountsKept(tt.kept); !reflect.DeepEqual(got, tt.shown) {
				t.Errorf("AccountsKept(%+v) = %+v, want %+v", tt.kept, got, tt.shown)
			}
		})
	}
}

func TestAccountsChoicesKeptThatNameNothingReadAsItOpens(t *testing.T) {
	for _, kept := range []theme.AccountsPrefs{{View: "chart"}, {View: "Detail"}, {Period: "30-days"}, {Split: "by model"}} {
		if got := AccountsKept(kept); !reflect.DeepEqual(got, AccountsShown{}) {
			t.Errorf("AccountsKept(%+v) = %+v, want Compare", kept, got)
		}
	}
}

func TestOneAccountIsShownInDetailAlone(t *testing.T) {
	tests := []struct {
		name        string
		shown       AccountsShown
		wantView    AccountsView
		wantAccount string
	}{
		{name: "Compare, of three", shown: AccountsShown{Accounts: threeConfigured}, wantView: AccountsCompare},
		{name: "Detail, of three, all accounts", shown: AccountsShown{Shown: AccountsDetail, Accounts: threeConfigured}, wantView: AccountsDetail},
		{name: "Detail, of three, one chosen", shown: AccountsShown{Shown: AccountsDetail, Accounts: threeConfigured, Chosen: "side"}, wantView: AccountsDetail, wantAccount: "side"},
		{name: "Compare kept, of one", shown: AccountsShown{Accounts: threeConfigured[:1]}, wantView: AccountsDetail, wantAccount: "work"},
		{name: "Detail, of one, all accounts chosen", shown: AccountsShown{Shown: AccountsDetail, Accounts: threeConfigured[:1]}, wantView: AccountsDetail, wantAccount: "work"},
		{name: "Tokens, of one", shown: AccountsShown{Shown: AccountsTokens, Accounts: threeConfigured[:1]}, wantView: AccountsTokens, wantAccount: "work"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.shown.View(); got != tt.wantView {
				t.Errorf("View() = %d, want %d", got, tt.wantView)
			}
			if got := tt.shown.Account(); got != tt.wantAccount {
				t.Errorf("Account() = %q, want %q", got, tt.wantAccount)
			}
		})
	}
}

func TestAccountsHeadingRow(t *testing.T) {
	const named = "ACCOUNTS    Compare  Detail  Tokens  [ ]  "
	tests := []struct {
		name   string
		shown  AccountsShown
		period views.Period
		picked int
		other  int
		want   string
	}{
		{name: "Compare, this week", shown: AccountsShown{Accounts: threeConfigured}, picked: 11, other: 20, want: named + rule(92) + "   - week +  < this week >"},
		{name: "Detail, today", shown: AccountsShown{Shown: AccountsDetail, Accounts: threeConfigured}, period: views.LengthToday.Now(), picked: 20, other: 28, want: named + rule(97) + "   - day +  < today >"},
		{name: "Tokens, this week", shown: AccountsShown{Shown: AccountsTokens, Accounts: threeConfigured}, picked: 28, other: 11, want: named + rule(92) + "   - week +  < this week >"},
		{name: "the last 30 days", shown: AccountsShown{Accounts: threeConfigured}, period: views.LengthThirtyDays.Now(), picked: 11, other: 20, want: named + rule(95) + "   - 30 days +  < now >"},
		{name: "the last 12 weeks", shown: AccountsShown{Accounts: threeConfigured}, period: views.LengthTwelveWeeks.Now(), picked: 11, other: 20, want: named + rule(94) + "   - 12 weeks +  < now >"},
		{name: "the last 12 months", shown: AccountsShown{Accounts: threeConfigured}, period: views.LengthTwelveMonths.Now(), picked: 11, other: 20, want: named + rule(93) + "   - 12 months +  < now >"},
		{name: "one account, Compare gone", shown: AccountsShown{Accounts: threeConfigured[:1]}, picked: 11, other: 19, want: "ACCOUNTS    Detail  Tokens  [ ]  " + rule(101) + "   - week +  < this week >"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := frameOf(160, 37)
			f.View, f.Accounts = Accounts, tt.shown
			f = f.over(tt.period)
			c := f.page(threeRouted(), now)
			if got := c.rows(Look{})[4]; got != tt.want {
				t.Errorf("row 5 reads\n%q\nwant\n%q", got, tt.want)
			}
			if got := c.at(tt.picked, 4).ink; got != shownSubTabInk {
				t.Errorf("the sub-tab drawn, at column %d, is in %+v, want it picked out", tt.picked, got)
			}
			if tt.other < 0 {
				return
			}
			if got := c.at(tt.other, 4).ink; got != tabInk {
				t.Errorf("the other sub-tab, at column %d, is in %+v, want %+v", tt.other, got, tabInk)
			}
		})
	}
}

func TestAccountsHeadingOnAPhone(t *testing.T) {
	f := frameOf(52, 49)
	f.View, f.Accounts = Accounts, AccountsShown{Accounts: threeConfigured}
	rows := f.page(threeRouted(), now).rows(Look{})

	if got, want := rows[7], "ACCOUNTS   Compare  Detail  Tokens"; strings.TrimRight(got, " ") != want {
		t.Errorf("row 8 reads %q, want %q", got, want)
	}
	if got, want := rows[8], blanks(29)+"- week +  < this week >"; got != want {
		t.Errorf("row 9 reads %q, want %q", got, want)
	}
	if top := f.top(); top != 10 {
		t.Errorf("the view starts at row %d, want row 11", top+1)
	}
}

func TestAccountsFormIsBuiltOnceAFrame(t *testing.T) {
	doc, page := phoneDoc(), phonePage(t)
	tests := []struct {
		name string
		f    Frame
	}{
		{name: "Compare", f: compareFrame(t, threeFramed, *page)},
		{name: "Detail", f: detailFrame(Screen(builtin(t, "nord")), threeFramed, "work", "", page, nil)},
		{name: "turned Compare", f: phoneFrame(t, 48, AccountsCompare, "", page)},
		{name: "stacked Detail", f: phoneFrame(t, 41, AccountsDetail, "work", page)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			alone, drawn := namingCounted(tt.f)
			alone.Built(doc, routedAt).Draw(doc, routedAt)
			if *drawn == 0 {
				t.Fatal("the page names no window, so counting tells nothing")
			}
			f, looked := namingCounted(tt.f)
			built := f.Built(doc, routedAt)
			built.Draw(doc, routedAt)
			built.Scrolling(doc, routedAt)
			built.Targets(doc, routedAt)
			built.Filled(doc, routedAt)
			if *looked != *drawn {
				t.Errorf("the frame's looks named windows %d times, want %d, as its page alone does", *looked, *drawn)
			}
			f, filled := namingCounted(tt.f)
			f.Built(doc, routedAt).Filled(doc, routedAt)
			if *filled != 0 {
				t.Errorf("its bars filled named windows %d times, want none: drawing nothing", *filled)
			}
		})
	}
}

func namingCounted(f Frame) (Frame, *int) {
	named := new(int)
	f.WindowName = func(key string) string {
		*named++
		return key
	}
	return f, named
}

func TestAccountsShowNoHeadingWithoutItsFirstRow(t *testing.T) {
	t.Parallel()
	_, sessions, _ := overviewWorld()
	compare, compareDoc := threeCompared(t, 160, 37)
	detail := detailFrame(Look{}, framedAccounts, "side", "", detailsPage(t), sessions)
	tests := []struct {
		name     string
		f        Frame
		doc      status.Document
		cells    func(row string) string
		headings []string
	}{
		{name: "Compare", f: compare, doc: compareDoc, cells: plain, headings: []string{"ACTIVITY", "LIMITS", "VALUE"}},
		{name: "Detail", f: detail, doc: usageWorld(extraOff, happened(onAuto()...)), cells: panelCells, headings: []string{"USAGE", "┄┄ the last six weeks", "SESSIONS"}},
		{
			name: "turned Compare", f: phoneText(t, 52, 37, AccountsCompare, "", phonePage(t), nil), doc: phoneDoc(), cells: plain,
			headings: []string{"WEEK USED", "BY MODEL", "ACTIVITY", "LIMITS", "VALUE"},
		},
		{
			name: "stacked Detail", f: phoneText(t, 52, 37, AccountsDetail, "side", phonePage(t), sessions), doc: phoneDoc(), cells: plain,
			headings: []string{"USAGE", "THIS WEEK", "SESSIONS", "LATELY"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			for height := 14; height <= 37; height++ {
				f := tt.f
				f.Height = height
				for scroll := range f.Scrolling(tt.doc, routedAt).Most + 1 {
					f.Scroll = scroll
					rows := textOf(f.Draw(tt.doc, routedAt))
					view := rows[f.top() : f.top()+f.viewRows()]
					if y := headingAlone(view, tt.cells, tt.headings); y > 0 {
						t.Errorf("at %d rows, scrolled %d, row %d is a heading without its first row:\n%s", height, scroll, f.top()+y+1, strings.Join(rows, "\n"))
					}
				}
			}
		})
	}
}

func plain(row string) string {
	return strings.TrimRight(row, " ")
}

func headingAlone(view []string, cells func(string) string, headings []string) int {
	for y, row := range view {
		text := strings.TrimLeft(cells(row), " ")
		heading := slices.ContainsFunc(headings, func(h string) bool { return strings.HasPrefix(text, h) })
		if heading && !slices.ContainsFunc(view[y+1:], func(r string) bool { return cells(r) != "" }) {
			return y
		}
	}
	return -1
}
