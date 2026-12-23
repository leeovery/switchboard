package dashboard

import (
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/theme"
	"github.com/leeovery/switchboard/internal/views"
)

var (
	threeShown = AccountsShown{Accounts: config.Accounts{{ID: "work"}, {ID: "personal"}, {ID: "side"}}}
	oneShown   = AccountsShown{Accounts: config.Accounts{{ID: "work"}}}
)

func accountsHelping(width int, shown AccountsShown, look Look, keys ...Key) Card {
	f := frameOf(width, 400)
	f.View, f.Accounts, f.Look = Accounts, shown, look
	f.Card = Help{Keys: keys}
	return f.Card.card(f)
}

func accountsHelpSaid(shown AccountsShown) string {
	return strings.Join(plainLines(accountsHelping(160, shown, Look{}).body), " ")
}

func accountsHelpGlyphs(look Look, heading string) []line {
	parts := Frame{Width: 160, View: Accounts, Accounts: threeShown, Look: look}.accountsHelp()
	var drawn []line
	if i := slices.IndexFunc(parts, func(p helpPart) bool { return p.heading == heading }); i >= 0 {
		for _, g := range parts[i].glyphs {
			drawn = append(drawn, g.drawn)
		}
	}
	return drawn
}

func helpHeadings(card Card) []string {
	var headings []string
	for i, row := range card.body[1:] {
		if len(card.body[i]) == 0 && len(row) == 1 && row[0].ink == headingInk {
			headings = append(headings, row[0].text)
		}
	}
	return headings
}

func TestAccountsHelpListsItsKeysThenEachPartInTheDesignsOrder(t *testing.T) {
	for _, tc := range []struct {
		name  string
		shown AccountsShown
		want  []string
	}{
		{"three accounts", threeShown, []string{"COMPARE", "VALUE", "ALL ACCOUNTS", "DETAIL", "TOKENS"}},
		{"one account, Compare and all accounts gone from the page", oneShown, []string{"VALUE", "DETAIL", "TOKENS"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			card := accountsHelping(160, tc.shown, Look{}, tabViews, helpQuit[0], helpQuit[1])
			if card.title != "HELP · ACCOUNTS" {
				t.Errorf("help is titled %q, want HELP · ACCOUNTS", card.title)
			}
			if got := plainLines(card.body[:2]); !slices.Equal(got, []string{"tab views   ? help   q quit", ""}) {
				t.Errorf("help opens %q, want its keys, then a blank row", got)
			}
			if got := helpHeadings(card); !slices.Equal(got, tc.want) {
				t.Errorf("help explains %q, want %q, each headed in text.muted after a blank row", got, tc.want)
			}
		})
	}
}

func TestAccountsHelpKeysEachStateAsCompareSaysIt(t *testing.T) {
	attention, destructive := ink{token: theme.AccentAttention}, ink{token: theme.StateDestructive}
	want := []line{
		{{"●", ink{token: theme.StatePositive}}, {" open", ink{token: theme.TextSecondary}}},
		{{"● pressure", attention}},
		{{"● at cap", attention}},
		{{"■ limit", destructive}},
		{{"■ refused", destructive}},
		{{"■ lapsed", destructive}},
		{{"○ not read", ink{token: theme.TextSubtle}}},
	}
	if got := accountsHelpGlyphs(Look{}, "COMPARE"); !slices.EqualFunc(got, want, func(a, b line) bool { return slices.Equal(a, b) }) {
		t.Errorf("Compare's help explains the states %v, want %v", got, want)
	}
}

func TestAccountsHelpSaysWhatEachStateMeansAsStatusDoes(t *testing.T) {
	var got, want []string
	for _, g := range statesHelp() {
		got = append(got, g.means)
	}
	for s := status.StateOpen; s <= status.StateNotRead; s++ {
		want = append(want, s.Means())
	}
	if !slices.Equal(got, want) {
		t.Errorf("help says the states mean %q, want %q", got, want)
	}
}

func TestAccountsHelpKeysValuesMarksAsThePageDrawsThem(t *testing.T) {
	want := []line{
		{{"$184", ink{token: theme.TextSecondary}}, {"+", ink{token: theme.TextFaint}}},
		{{"4.0×", ink{token: theme.StatePositive, bold: true}}},
		{{"0.6×", ink{token: theme.AccentAttention, bold: true}}},
		{{"—", ink{token: theme.TextFaint}}},
	}
	if got := accountsHelpGlyphs(Look{}, "VALUE"); !slices.EqualFunc(got, want, func(a, b line) bool { return slices.Equal(a, b) }) {
		t.Errorf("VALUE's help explains %v, want %v", got, want)
	}
}

func TestAccountsHelpDrawsBYDAYAndWEEKSAsDetailDoes(t *testing.T) {
	day2 := dayInk(2)
	for _, tc := range []struct {
		name    string
		look    Look
		day     func(level int) line
		limited line
	}{
		{
			"a look that blends, each day spaces on its shade", Screen(builtin(t, "nord")),
			func(level int) line { return line{{"  ", ink{on: dayInk(level).hue()}}} },
			line{{"▪", ink{token: theme.StateDestructive, on: day2.hue()}}, {" ", ink{on: day2.hue()}}},
		},
		{
			"no colour, each day its shade's density", NoColour(),
			func(level int) line { return line{{strings.Repeat(shadeGlyph(level), 2), dayInk(level)}} },
			line{{"▪", ink{token: theme.StateDestructive}}, {shadeGlyph(2), day2}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var want []line
			for level := range shadeLevels {
				want = append(want, tc.day(level))
			}
			want = append(want, tc.limited, line{{"··", ink{token: theme.TextFaint}}}, line{{atItsCap, ink{token: theme.StateDestructive, bold: true}}})
			if got := accountsHelpGlyphs(tc.look, "DETAIL"); !slices.EqualFunc(got, want, func(a, b line) bool { return slices.Equal(a, b) }) {
				t.Errorf("Detail's help explains\n%v\nwant\n%v", got, want)
			}
		})
	}
}

func TestAccountsHelpSaysWhatAWeekAtItsCapMeans(t *testing.T) {
	for _, tc := range []struct {
		name  string
		shown AccountsShown
		want  string
	}{
		{"one account", oneShown, "a week it hit its limit"},
		{"several", threeShown, "a week it hit its limit, or of all accounts, a week some account did"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parts := Frame{Width: 160, View: Accounts, Accounts: tc.shown}.accountsHelp()
			i := slices.IndexFunc(parts, func(p helpPart) bool { return p.heading == "DETAIL" })
			if i < 0 {
				t.Fatal("help has no DETAIL")
			}
			glyphs := parts[i].glyphs
			if got := glyphs[len(glyphs)-1].means; got != tc.want {
				t.Errorf("a week at its cap means %q, want %q", got, tc.want)
			}
		})
	}
}

func TestAccountsHelpDrawsADayAsWideAsDetailDrawsItsDays(t *testing.T) {
	look := Screen(builtin(t, "nord"))
	compared := threeShown
	compared.Shown = AccountsCompare
	tests := []struct {
		name   string
		shown  AccountsShown
		period views.Period
		width  int
		cells  int
	}{
		{name: "three accounts, the list beside the panel", shown: threeShown, width: 160, cells: 2},
		{name: "three accounts, from Compare, wider", shown: compared, width: 220, cells: 2},
		{name: "three accounts, on Detail, wider", shown: threeShown, width: 200, cells: 2},
		{name: "one account, wide", shown: oneShown, width: 160, cells: 2},
		{name: "one account, 120 wide", shown: oneShown, width: 120, cells: 2},
		{name: "three accounts at 12 weeks, the list beside the panel", shown: threeShown, period: views.LengthTwelveWeeks.Now(), width: 173, cells: 1},
		{name: "one account at 12 weeks, wider", shown: oneShown, period: views.LengthTwelveWeeks.Now(), width: 220, cells: 2},
		{name: "one account at 100, its period's weeks too many for two-cell days", shown: oneShown, width: 100, cells: 1},
		{name: "three accounts stacked, 105 wide", shown: threeShown, width: 105, cells: 2},
		{name: "one account on a phone", shown: oneShown, width: 52, cells: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var want []line
			for level := range shadeLevels {
				want = append(want, line{{strings.Repeat(" ", tt.cells), ink{on: dayInk(level).hue()}}})
			}
			on := ink{on: dayInk(2).hue()}
			limited := line{{"▪", ink{token: theme.StateDestructive, on: on.on}}, {" ", on}}
			if tt.cells == 1 {
				limited = limited[:1]
			}
			want = append(want, limited, line{{strings.Repeat("·", tt.cells), faintInk}})
			doc := usageWorld(extraOff)
			parts := Frame{Width: tt.width, Height: 37, View: Accounts, Accounts: tt.shown, Look: look, Policy: claudeLike}.over(tt.period).At(doc, routedAt).accountsHelp()
			glyphs := parts[slices.IndexFunc(parts, func(p helpPart) bool { return p.heading == "DETAIL" })].glyphs
			var got []line
			for _, g := range glyphs[:len(glyphs)-1] {
				got = append(got, g.drawn)
			}
			if !slices.EqualFunc(got, want, func(a, b line) bool { return slices.Equal(a, b) }) {
				t.Errorf("Detail's help draws its days\n%v\nwant\n%v", got, want)
			}
		})
	}
}

func TestAccountsHelpGivesThePriceTablesDate(t *testing.T) {
	read := threeShown
	read.Page = &views.AccountsPage{PricesAsOf: "2026-10-01"}
	for _, tc := range []struct {
		name  string
		shown AccountsShown
		want  string
	}{
		{"the page read", read, "at the price table's prices as of 1 Oct 2026, worked out"},
		{"the page not yet read", threeShown, "at the price table's prices, worked out"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if said := accountsHelpSaid(tc.shown); !strings.Contains(said, tc.want) {
				t.Errorf("help reads\n%s\nwant it to say %q", said, tc.want)
			}
		})
	}
}

func TestAccountsHelpSaysWhatItsFiguresAre(t *testing.T) {
	said := accountsHelpSaid(threeShown)
	for _, tc := range []struct{ what, want string }{
		{"a session served once", "each counted once, however many days and accounts it ran on"},
		{"Compare's keys", "← and → move the focus along the columns"},
		{"esc on Compare", "enter opens the account focused in Detail, and esc ends the focus"},
		{"the time at cap or limit", "the time it spent at its cap or at a limit"},
		{"left at its last reset", "what its week had left as it last reset, 100% less the peak of the week that ended last"},
		{"worth at API prices", "what the same tokens would have cost through the API, each version at its own prices"},
		{"why worth is unpriced", "of a model the price table doesn't know or of requests that went upstream without their usage"},
		{"how a period is priced", "a day 12/365 of a month, a week 12/52, 30 days a month, 12 weeks twelve weeks' and 12 months twelve months'"},
		{"how the periods run", "a period is a length and the day it ends on. Today is that day, this week its week, 30 days and 12 months run back from it, and 12 weeks over its week and the 11 before"},
		{"the periods stepped through", "and n goes back to now, Compare, Detail and Tokens sharing the period, the one Projects and Sessions' List share."},
		{"Tokens' total", "The whole period's row leads, named for it, its figures its rows' summed, but its models, each counted once"},
		{"Tokens' rows", "a day each over this week and 30 days, a week each over 12 weeks and a month each over 12 months"},
		{"a part-way row priced by its days", "but for one that begins part-way through, as the oldest month at 12 months or the one the ledger began in, priced by its days from then"},
		{"Tokens over today", "Today is the period's row alone."},
		{"Tokens' splits", "v splits each row by account, by model, each version at its own price, by both, by who asked, or not at all"},
		{"each asker", "subagents, the agents Claude starts, workflows' among them; conversations, your own turns; side requests, which Claude Code sends by itself, such as to say what a subagent is doing, to check an action in auto mode or to search the web; compactions, which sum up a long conversation to make it shorter"},
		{"who is unknown", "unknown, requests from before mid-October 2026, and any since that didn't say"},
		{"an asker's share", "Under against its price, or under share where that doesn't fit, each asker has its share of the period's worth, counting only what has a price"},
		{"the worth line's place", "Under the whole period's rows, a line says what its worth went on"},
		{"what the cache is", "The cache is the conversation so far, kept so Claude can read it again cheaply"},
		{"the worth line's kinds, by their columns", "Re-reading is the cache read column, the context Claude reads again on each request; cache writes are the cache write column, what's added to the cache; output is what Claude writes back; and new input is the input column, what Claude reads that isn't in the cache"},
		{"Tokens' rows filling the screen", "The rows fill the screen to the footnote, scrolling a row at a time."},
		{"a period priced whole", "a period still running priced whole"},
		{"all accounts' plans", "sums the plans it knows, its ratio counting only their accounts' worth"},
		{"what all accounts counts", "Every configured account, always, whatever is pinned, at its limit or refused"},
		{"all accounts' room", "the sum of what each has left of it, to its limit"},
		{"why it isn't the pool", "It isn't the pool, the accounts new sessions can go to now, each to its cap"},
		{"Detail's windows", "every window read as switchboard usage reads them"},
		{"BY DAY's scale", "in YEAR's five shades, on the account's own scale"},
		{"WEEKS' peaks", "the use read just before the reset that ended it, and this week's, its highest so far"},
		{"the weeks an account's facts count", "how many of the period's whole weeks or those shown, whichever are more, it hit its limit in"},
		{"the weeks all accounts' facts count", "how many of the period's whole weeks or those shown, whichever are more, it hit its limit in, or of all accounts"},
		{"all accounts' table", "Where Detail is stacked, as on a phone, a table gives the same"},
		{"what leaves a past period", "In a past period, what tells now leaves: the accounts' states, the token lines, WEEK USED, USAGE and SESSIONS. LATELY tells each account's events up to the period's end."},
		{"a past Detail's head and THIS WEEK", "In a past period, the head names the account alone, and where Detail is wide, THIS WEEK stands beside BY MODEL."},
		{"a past LATELY", "LATELY tells every event the router has for the account, in a past period those up to its end, newest first, down to the key line"},
	} {
		if !strings.Contains(said, tc.want) {
			t.Errorf("help reads\n%s\nwant it to explain %s, %q", said, tc.what, tc.want)
		}
	}
}

func TestAccountsHelpOfOneAccountSaysItsViewsShareThePeriod(t *testing.T) {
	if said, want := accountsHelpSaid(oneShown), "and n goes back to now, Detail and Tokens sharing the period, the one Projects and Sessions' List share."; !strings.Contains(said, want) {
		t.Errorf("help reads\n%s\nwant it to say %q", said, want)
	}
}

func TestAccountsHelpSaysNoVerdict(t *testing.T) {
	for _, shown := range []AccountsShown{threeShown, oneShown} {
		said := accountsHelpSaid(shown)
		for _, verdict := range []string{views.HitsItsLimit, views.PlentyToSpare, views.EndsWithRoom, views.RoomToSpare, views.LittleToSpare} {
			if strings.Contains(said, verdict) {
				t.Errorf("Accounts' help reads\n%s\nwant no verdict, but it says %q", said, verdict)
			}
		}
	}
}

func TestAccountsHelpOfOneAccountExplainsWhatItDraws(t *testing.T) {
	said := accountsHelpSaid(oneShown)
	for _, want := range []string{
		"the limits it hit, by window",
		"Extra usage is on where Claude bills past the plan's limit",
		"In a past period, what tells now leaves: the account's state, its token line, USAGE and SESSIONS. LATELY tells its events up to the period's end.",
	} {
		if !strings.Contains(said, want) {
			t.Errorf("help of one account reads\n%s\nwant it to say %q", said, want)
		}
	}
	if strings.Contains(said, "WEEK USED") {
		t.Errorf("help of one account reads\n%s\nwant nothing of WEEK USED, which only Compare draws", said)
	}
	if strings.Contains(said, "all accounts") {
		t.Errorf("help of one account reads\n%s\nwant nothing of all accounts", said)
	}
}

func TestAccountsHelpExplainsComparesFocusWhereItsDrawn(t *testing.T) {
	const focus = "← and → move the focus along the columns"
	for _, tc := range []struct {
		width int
		want  bool
	}{{160, true}, {83, true}, {82, false}, {52, false}} {
		said := strings.Join(plainLines(accountsHelping(tc.width, threeShown, Look{}).body), " ")
		if got := strings.Contains(said, focus); got != tc.want {
			t.Errorf("at %d columns, help reads\n%s\nwant %q said %v", tc.width, said, focus, tc.want)
		}
	}
}

func TestAccountsHelpExplainsComparesChartsWhereTheyreDrawn(t *testing.T) {
	charts := []string{"WEEKS is how full each of its weeks got", "WORTH is what its use was worth"}
	for _, width := range []int{160, 83, 82, 52} {
		said := strings.Join(plainLines(accountsHelping(width, threeShown, Look{}).body), " ")
		for _, chart := range charts {
			if !strings.Contains(said, chart) {
				t.Errorf("at %d columns, help reads\n%s\nwant %q said", width, said, chart)
			}
		}
	}
}

func TestAccountsHelpExplainsTheListWhereThereIsOne(t *testing.T) {
	const list, between = "The list chooses the account the panel shows", "→ takes the choice into them"
	for _, tc := range []struct {
		name     string
		shown    AccountsShown
		wantList bool
	}{
		{"three accounts", threeShown, true},
		{"one account", oneShown, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			said := accountsHelpSaid(tc.shown)
			for _, explained := range []string{list, between} {
				if got := strings.Contains(said, explained); got != tc.wantList {
					t.Errorf("help reads\n%s\nwant %q said %v", said, explained, tc.wantList)
				}
			}
			if !strings.Contains(said, "and enter opens its page") {
				t.Errorf("help reads\n%s\nwant enter on a session explained", said)
			}
		})
	}
}

func TestAccountsHelpFitsTheCardAtEveryWidth(t *testing.T) {
	for _, shown := range []AccountsShown{threeShown, oneShown} {
		for _, width := range []int{216, 160, 100, 52} {
			card := accountsHelping(width, shown, Look{}, tabViews, helpQuit[0], helpQuit[1])
			inside := card.width - 2*cardInset
			for i, row := range card.body {
				if row.width() > inside || strings.Contains(row.plain(), prose.Ellipsis) {
					t.Errorf("at %d columns of %d accounts, help's row %d is %q, %d cells; want it whole within %d",
						width, len(shown.Accounts), i+1, row.plain(), row.width(), inside)
				}
			}
		}
	}
}
