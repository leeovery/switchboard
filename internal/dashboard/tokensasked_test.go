package dashboard

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/theme"
	"github.com/leeovery/switchboard/internal/views"
)

func askerTokens(asker ledger.Asker, versions int, t views.Tokens, w views.Worth, share float64) views.AskerTokens {
	return views.AskerTokens{Asker: asker, Versions: versions, Tokens: t, Worth: w, Share: &share}
}

func kindsWorth(shares map[views.WorthKind]float64) []views.KindWorth {
	var kinds []views.KindWorth
	for _, k := range append(slices.Clone(worthAlways), views.WorthOfWebSearches) {
		if share, ok := shares[k]; ok {
			kinds = append(kinds, views.KindWorth{Kind: k, Worth: worthIn(share * 100), Share: &share})
		}
	}
	return kinds
}

var usualKinds = map[views.WorthKind]float64{
	views.WorthOfCacheReads: 0.49, views.WorthOfCacheWrites: 0.35, views.WorthOfOutput: 0.13, views.WorthOfInput: 0.03,
}

// The second day's ratio is over 10, and it's from before askers were kept.
func askedTokens() *views.TokensPage {
	page := periodTokens()
	asked := []views.AskerTokens{
		askerTokens(ledger.AskerSubagents, 2, byKind(100_000, 2_700_000, 24_400_000, 415_000_000), worthIn(419, "claude-opus-9"), 0.66),
		askerTokens(ledger.AskerConversations, 1, byKind(0, 600_000, 9_500_000, 154_000_000), worthIn(152), 0.24),
		askerTokens(ledger.AskerSideRequests, 1, byKind(3_300_000, 0, 0, 45_400_000), worthIn(51), 0.08),
		askerTokens(ledger.AskerCompactions, 1, byKind(0, 0, 0, 4_100_000), worthIn(0.2), 0.0004),
	}
	unknown := askerTokens(ledger.AskerUnknown, 1, byKind(6_700_000, 4_600_000, 60_500_000, 985_000_000), worthIn(998), 1)
	page.Total.ByAsker, page.Total.ByKind = append(slices.Clone(asked), unknown), kindsWorth(usualKinds)
	page.Periods[0].ByAsker, page.Periods[0].ByKind = asked, kindsWorth(usualKinds)
	page.Periods[1].ByAsker, page.Periods[1].Against = []views.AskerTokens{unknown}, againstAt(10.7, 20)
	page.Periods = page.Periods[:2]
	return page
}

func askedRows(width int, page *views.TokensPage) []string {
	return accountsTokensRows(accountsTokensFrame(width, 53, views.LengthThisWeek.Now(), TokensByAsker, page))
}

func TestTokensSplitByWhoAskedGivesEachAskerItsShare(t *testing.T) {
	tests := []struct {
		width int
		want  []string
	}{
		{width: 173, want: []string{
			"day              models                 input      output cache write    cache read         total  worth     against its price",
			"",
			"this week        2 models                4.2M        2.9M       38.0M          615M          660M  $635+     4.6× its $138 week",
			"└ subagents      2 models                0.1M        2.7M       24.4M          415M          442M  $419+      66%",
			"└ conversations  1 model                 0.0M        0.6M        9.5M          154M          164M  $152       24%",
			"└ side requests  1 model                 3.3M        0.0M        0.0M         45.4M         48.7M  $51         8%",
			"└ compactions    1 model                 0.0M        0.0M        0.0M          4.1M          4.1M  $0         <1%",
			"└ unknown        1 model                 6.7M        4.6M       60.5M          985M         1.06B  $998      100%",
			"",
			"worth  re-reading 49% · cache writes 35% · output 13% · new input 3%",
			rule(126),
			"",
			"Thu 1 Oct        2 models                4.2M        2.9M       38.0M          615M          660M  $635+     2.0× its $20 day",
			"└ subagents      2 models                0.1M        2.7M       24.4M          415M          442M  $419+      66%",
			"└ conversations  1 model                 0.0M        0.6M        9.5M          154M          164M  $152       24%",
			"└ side requests  1 model                 3.3M        0.0M        0.0M         45.4M         48.7M  $51         8%",
			"└ compactions    1 model                 0.0M        0.0M        0.0M          4.1M          4.1M  $0         <1%",
			"",
			"Wed 30 Sep       1 model                 6.7M        4.6M       60.5M          985M         1.06B  $998      10.7× its $20 day",
			"└ unknown        1 model                 6.7M        4.6M       60.5M          985M         1.06B  $998      100%",
			"",
		}},
		{width: 73, want: []string{
			"day             cache read         total  worth     against its price",
			"",
			"this week             615M          660M  $635+     4.6× its $138 week",
			"└ subagents           415M          442M  $419+      66%",
			"└ conversations       154M          164M  $152       24%",
		}},
		{width: 52, want: []string{
			"day             cache read         total  worth",
			"",
			"this week             615M          660M  $635+",
			"└ subagents           415M          442M  $419+",
			"└ conversations       154M          164M  $152",
		}},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%d columns", tt.width), func(t *testing.T) {
			if got := askedRows(tt.width, askedTokens())[:len(tt.want)]; !slices.Equal(got, tt.want) {
				t.Errorf("Tokens reads\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(tt.want, "\n"))
			}
		})
	}
}

func TestTokensNamesEveryAskerWholeAtEveryWidth(t *testing.T) {
	for width := 40; width <= 200; width++ {
		rows := askedRows(width, askedTokens())
		for i, name := range []string{"subagents", "conversations", "side requests", "compactions", "unknown"} {
			if want := "└ " + name + " "; !strings.HasPrefix(rows[3+i], want) {
				t.Errorf("at %d columns, row %d reads %q, want it to start %q", width, 3+i, rows[3+i], want)
			}
		}
	}
}

func TestTokensAskerWithNothingPricedSharesADash(t *testing.T) {
	page := askedTokens()
	page.Total.ByAsker = slices.Clone(page.Total.ByAsker)
	page.Total.ByAsker[0].Share, page.Total.ByAsker[0].Worth = nil, views.Worth{Unpriced: []string{"claude-opus-9"}}
	rows := askedRows(173, page)
	if want := "442M  unpriced     —"; !strings.HasSuffix(rows[3], want) {
		t.Errorf("an asker with nothing priced reads %q, want it to end %q", rows[3], want)
	}
}

func TestTokensSayWhatThePeriodsWorthWentOnInEverySplit(t *testing.T) {
	for _, split := range tokensSplits {
		for _, period := range []views.Period{views.LengthThisWeek.Now(), views.LengthToday.Now()} {
			t.Run(tokensSplitWords[split]+" over "+period.Length().Name(), func(t *testing.T) {
				page := askedTokens()
				if period == views.LengthToday.Now() {
					page.Periods = nil
				}
				rows := accountsTokensRows(accountsTokensFrame(173, 70, period, split, page))
				var at []int
				for i, r := range rows {
					if strings.HasPrefix(r, "worth  ") {
						at = append(at, i)
					}
				}
				if want := 2 + tokensHeight(*page.Total, split) + 1; !slices.Equal(at, []int{want}) || rows[want-1] != "" {
					t.Fatalf("what the worth went on is on rows %v, want it on %d alone, a blank row over it, in\n%s", at, want, strings.Join(rows, "\n"))
				}
				if got := strings.HasPrefix(rows[at[0]+1], "─"); got != (len(page.Periods) > 0) {
					t.Errorf("the row under it reads %q, of %d days", rows[at[0]+1], len(page.Periods))
				}
			})
		}
	}
}

func worthLineRows(t *testing.T, width int, shares map[views.WorthKind]float64) []string {
	t.Helper()
	c := newCanvas(width, 10)
	for i, l := range worthWentOn(kindsWorth(shares), false, width) {
		c.line(0, i, l)
	}
	rows := c.rows(Look{})
	end := slices.IndexFunc(rows, func(r string) bool { return strings.TrimSpace(r) == "" })
	return rows[:end]
}

func TestWhatTheWorthWentOnIsNeverCut(t *testing.T) {
	with := func(web float64) map[views.WorthKind]float64 {
		return map[views.WorthKind]float64{views.WorthOfCacheReads: 0.48, views.WorthOfCacheWrites: 0.35, views.WorthOfOutput: 0.10,
			views.WorthOfInput: 0.0001, views.WorthOfWebSearches: web}
	}
	tests := []struct {
		name   string
		shares map[views.WorthKind]float64
		want   string
	}{
		{name: "the four", shares: usualKinds, want: "re-reading 49% cache writes 35% output 13% new input 3%"},
		{name: "one worth all", shares: map[views.WorthKind]float64{views.WorthOfCacheWrites: 1}, want: "cache writes 100%"},
		{name: "an input under 1%", shares: with(0), want: "re-reading 48% cache writes 35% output 10% new input <1%"},
		{name: "web searches under 1% left out", shares: with(0.004), want: "re-reading 48% cache writes 35% output 10% new input <1%"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for width := 40; width <= 200; width++ {
				rows := worthLineRows(t, width, tt.shares)
				said := strings.Join(strings.Fields(strings.ReplaceAll(strings.Join(rows, " "), "·", " ")), " ")
				if said != "worth "+tt.want {
					t.Errorf("at %d columns, it reads\n%s\nwant worth %s, whole", width, strings.Join(rows, "\n"), tt.want)
				}
			}
		})
	}
}

func TestWebSearchesAreNamedOnlyWhereTheyNeverTakeARowMore(t *testing.T) {
	with := func(web float64) map[views.WorthKind]float64 {
		shares := maps.Clone(usualKinds)
		shares[views.WorthOfWebSearches] = web
		return shares
	}
	height := func(width int, web float64) int {
		f := accountsTokensFrame(width, 53, views.LengthThisWeek.Now(), TokensByAsker, askedTokens())
		f.Accounts.Tokens.Total.ByKind = kindsWorth(with(web))
		t := f.accountsTokens()
		return t.height(t.blocks()[0])
	}
	const fitsFrom = 93
	for width := 40; width <= 200; width++ {
		for _, web := range []float64{0, 0.01, 0.3} {
			if got, want := height(width, web), height(width, 0); got != want {
				t.Errorf("at %d columns, web searches at %v make the period %d rows, want %d as without them", width, web, got, want)
			}
			said := strings.Join(worthLineRows(t, width, with(web)), " ")
			if got, want := strings.Contains(said, "web searches"), web > 0 && width >= fitsFrom; got != want {
				t.Errorf("at %d columns, web searches at %v are named: %t, want %t, in %q", width, web, got, want, said)
			}
		}
	}
	want := []string{"worth  re-reading 49% · cache writes 35% · output 13% · new input 3% · web searches 30%"}
	if got := worthLineRows(t, fitsFrom, with(0.3)); !slices.Equal(got, want) {
		t.Errorf("at %d columns, it reads %q, want %q", fitsFrom, got, want)
	}
}

func TestWhatTheWorthWentOnFoldsByTheWidth(t *testing.T) {
	tests := []struct {
		width int
		want  []string
	}{
		{width: 73, want: []string{"worth  re-reading 49% · cache writes 35% · output 13% · new input 3%"}},
		{width: 72, want: []string{"worth  re-reading 49% · cache writes 35% · output 13%", "       new input 3%"}},
		{width: 52, want: []string{"worth  re-reading 49% · cache writes 35%", "       output 13% · new input 3%"}},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%d columns", tt.width), func(t *testing.T) {
			if got := worthLineRows(t, tt.width, usualKinds); !slices.Equal(got, tt.want) {
				t.Errorf("it reads %q, want %q", got, tt.want)
			}
		})
	}
}

func TestNothingMovesAsWhatTheWorthWentOnChanges(t *testing.T) {
	reads, writes, out, in := views.WorthOfCacheReads, views.WorthOfCacheWrites, views.WorthOfOutput, views.WorthOfInput
	changed := []map[views.WorthKind]float64{
		{reads: 1, writes: 0.001, out: 0.001, in: 0.001}, {reads: 0.02, writes: 0.03, out: 0.05, in: 0.9}, {reads: 0.9, writes: 0.1},
	}
	below := func(width int, shares map[views.WorthKind]float64) (folds []string, under []string) {
		page := askedTokens()
		page.Total.ByKind = kindsWorth(shares)
		rows := askedRows(width, page)
		from := slices.IndexFunc(rows, func(r string) bool { return strings.HasPrefix(r, "worth  ") })
		to := slices.IndexFunc(rows, func(r string) bool { return strings.HasPrefix(r, "─") })
		return rows[from:to], rows[to:]
	}
	for width := 40; width <= 200; width++ {
		folds, under := below(width, usualKinds)
		for _, shares := range changed {
			if got, rows := below(width, shares); len(got) != len(folds) || !slices.Equal(rows, under) {
				t.Errorf("at %d columns, shares of %v take\n%s\nwant %d rows, as\n%s", width, shares, strings.Join(got, "\n"), len(folds), strings.Join(folds, "\n"))
			}
		}
	}
}

func TestWithNoShareKnownThereIsNoWorthLine(t *testing.T) {
	for name, kinds := range map[string][]views.KindWorth{
		"nothing priced": nil,
		"no share given": {{Kind: views.WorthOfOutput, Worth: worthIn(0)}},
	} {
		t.Run(name, func(t *testing.T) {
			page := askedTokens()
			page.Total.ByKind = kinds
			rows := askedRows(173, page)
			if want := rule(126); rows[8] != want {
				t.Errorf("under the period's rows reads %q, want the rule straight under them", rows[8])
			}
		})
	}
}

func TestTokensByWhoAskedScrollsEveryRow(t *testing.T) {
	for _, width := range []int{52, 173} {
		t.Run(fmt.Sprintf("%d columns", width), func(t *testing.T) {
			whole := accountsTokensFrame(width, 80, views.LengthThisWeek.Now(), TokensByAsker, askedTokens())
			all := accountsTokensRows(whole)[2:]
			f := whole
			f.Height = 24
			s := f.Scrolling(threeRouted(), now)
			if s.Most == 0 {
				t.Fatalf("Tokens scrolls %+v, want it to scroll", s)
			}
			for f.Scroll = 0; f.Scroll <= s.Most; f.Scroll++ {
				rows := accountsTokensRows(f)
				if !strings.HasPrefix(rows[0], "day ") {
					t.Fatalf("scrolled %d, the first row reads %q, want the heads held", f.Scroll, rows[0])
				}
				says := slices.IndexFunc(rows, func(r string) bool { return strings.HasPrefix(r, "▲ ") || strings.HasPrefix(r, "▼ ") })
				shown := rows[2:says]
				for len(shown) > 0 && shown[len(shown)-1] == "" {
					shown = shown[:len(shown)-1]
				}
				if want := all[f.Scroll : f.Scroll+len(shown)]; len(shown) == 0 || !slices.Equal(shown, want) {
					t.Errorf("scrolled %d, it shows\n%s\nwant\n%s", f.Scroll, strings.Join(shown, "\n"), strings.Join(want, "\n"))
				}
				if last := shown[len(shown)-1]; strings.HasPrefix(last, "Thu ") || strings.HasPrefix(last, "Wed ") {
					t.Errorf("scrolled %d, a day is left at the foot without its first asker: %q", f.Scroll, last)
				}
			}
		})
	}
}

func TestTokensByWhoAskedNumbersThePeriodSoFar(t *testing.T) {
	want := map[Number]string{
		{Kind: NumberPeriod, Of: "tokens split subagents against"}:   "66%",
		{Kind: NumberPeriod, Of: "tokens split side_requests worth"}: "$51",
		{Kind: NumberPeriod, Of: "tokens worth of cache_read"}:       "49%",
		{Kind: NumberTokensSplit, Of: "conversations total"}:         "164M",
		{Kind: NumberTokensSplit, Of: "conversations against"}:       "24%",
	}
	got := accountsTokensFrame(173, 53, views.LengthThisWeek.Now(), TokensByAsker, askedTokens()).Numbers(threeRouted(), now)
	for n, said := range want {
		if got[n] != said {
			t.Errorf("%+v reads %q, want %q", n, got[n], said)
		}
	}
	past := askedTokens()
	past.Total.SoFar, past.Periods[0].SoFar = false, false
	for n, said := range accountsTokensFrame(173, 53, stepsBack(t, views.LengthThisWeek, 1), TokensByAsker, past).Numbers(threeRouted(), now) {
		if tokensNumber(n) {
			t.Errorf("%+v reads %q, want no figure of a past period numbered", n, said)
		}
	}
}

func TestTokensByWhoAskedInks(t *testing.T) {
	f := accountsTokensFrame(173, 53, views.LengthThisWeek.Now(), TokensByAsker, askedTokens())
	c := f.page(threeRouted(), now)
	top := f.top()
	for _, tt := range []struct {
		name string
		x, y int
		want theme.Token
	}{
		{name: "the branch", x: 0, y: 3, want: theme.TextFaint},
		{name: "an asker", x: 2, y: 3, want: theme.TextSecondary},
		{name: "its versions", x: 17, y: 3, want: theme.TextSubtle},
		{name: "its share", x: 110, y: 3, want: theme.TextMuted},
		{name: "the line's head", x: 0, y: 9, want: theme.TextSubtle},
		{name: "a kind", x: 7, y: 9, want: theme.TextMuted},
		{name: "a kind's share", x: 18, y: 9, want: theme.TextSecondary},
		{name: "what parts two", x: 22, y: 9, want: theme.TextFaint},
	} {
		t.Run(tt.name, func(t *testing.T) {
			here := c.at(tt.x, top+tt.y)
			if got := here.ink.unnumbered(); here.glyph == " " || got != (ink{token: tt.want}) {
				t.Errorf("%q at %d is in %+v, want %v", here.glyph, tt.x, got, tt.want)
			}
		})
	}
}
