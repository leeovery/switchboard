package dashboard

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/views"
)

func pastPeriodTokens() *views.TokensPage {
	page := periodTokens()
	for i := range page.Periods {
		page.Periods[i].SoFar = false
	}
	total := *page.Total
	total.SoFar = false
	page.Total = &total
	return page
}

func stepsBack(t *testing.T, length views.Length, steps int) views.Period {
	t.Helper()
	p := length.Now()
	for range steps {
		back, ok := p.Back(now, time.Monday, time.Time{})
		if !ok {
			t.Fatalf("%s can't step back %d from now", length, steps)
		}
		p = back
	}
	return p
}

var tokensPastWidths = []int{52, 73, 104, 160}

func TestTokensOverAPastPeriodBrightenNothing(t *testing.T) {
	period := stepsBack(t, views.LengthThirtyDays, 1)
	for _, width := range tokensPastWidths {
		for split := range TokensSplit(len(tokensSplitNames)) {
			t.Run(fmt.Sprintf("%d columns split %s", width, tokensSplitNames[split]), func(t *testing.T) {
				f := accountsTokensFrame(width, 61, period, split, pastPeriodTokens())
				for n, v := range f.Numbers(threeRouted(), now) {
					if tokensNumber(n) {
						t.Errorf("%+v reads %q, want no figure of a past period numbered", n, v)
					}
				}
			})
		}
	}
	at := accountsTokensFrame(160, 61, views.LengthThirtyDays.Now(), TokensByAccount, periodTokens()).Numbers(threeRouted(), now)
	if got := at[Number{Kind: NumberPeriod, Of: "tokens total"}]; got != "660M" {
		t.Errorf("at now, the total's total reads %q as a number, want 660M", got)
	}
}

func tokensNumber(n Number) bool {
	return n.Kind == NumberTokens || n.Kind == NumberTokensSplit ||
		n.Kind == NumberPeriod && strings.HasPrefix(n.Of, "tokens ")
}

func TestTokensOverAPastPeriodNameTheTotalByTheDial(t *testing.T) {
	tests := []struct {
		length views.Length
		back   int
		short  string
		dialed map[int]bool
	}{
		{length: views.LengthThirtyDays, back: 1, short: "30 days", dialed: map[int]bool{52: true, 73: true, 104: true}},
		{length: views.LengthTwelveWeeks, back: 1, short: "12 weeks", dialed: map[int]bool{52: true, 73: true}},
		{length: views.LengthTwelveMonths, back: 1, short: "12 months"},
		{length: views.LengthThisWeek, back: 2, short: "the week", dialed: map[int]bool{52: true, 73: true, 104: true}},
		{length: views.LengthToday, back: 271, short: "31 Dec 2025", dialed: map[int]bool{52: true, 73: true, 104: true}},
	}
	for _, tt := range tests {
		period := stepsBack(t, tt.length, tt.back)
		for _, width := range tokensPastWidths {
			for split := range TokensSplit(len(tokensSplitNames)) {
				t.Run(fmt.Sprintf("%s %d back at %d columns split %s", tt.length, tt.back, width, tokensSplitNames[split]), func(t *testing.T) {
					f := accountsTokensFrame(width, 61, period, split, pastPeriodTokens())
					rows := accountsTokensRows(f)
					name := tt.short
					if strings.HasPrefix(rows[2], f.Dial.Name()+" ") {
						name = f.Dial.Name()
					}
					if !strings.HasPrefix(rows[2], name+" ") {
						t.Fatalf("the total's row reads %q, want it named %q or %q whole, a cell clear of what follows", rows[2], f.Dial.Name(), tt.short)
					}
					if dialed := name == f.Dial.Name(); split == TokensByAccount && dialed != tt.dialed[width] {
						t.Errorf("the total's row reads %q, named by the dial: %t, want %t", rows[2], dialed, tt.dialed[width])
					}
					at := accountsTokensFrame(width, 61, tt.length.Now(), split, periodTokens())
					nowRows := accountsTokensRows(at)
					if got, want := figuresOf(rows[2], name), figuresOf(nowRows[2], at.Dial.Name()); got != want {
						t.Errorf("past its name, the total's row reads %q, want %q, where it stands at now", got, want)
					}
					for _, y := range []int{0, 3} {
						if rows[y] != nowRows[y] {
							t.Errorf("row %d reads %q, want %q, as at now", y, rows[y], nowRows[y])
						}
					}
				})
			}
		}
	}
}

// At 104 columns by account a past 30 days' name fills its room to the cell; a
// past 12 weeks' is one longer.
func TestTokensPastTotalKeepsACellBeforeTheFigure(t *testing.T) {
	tests := []struct {
		length views.Length
		over   int
		named  func(views.Dial) string
	}{
		{length: views.LengthThirtyDays, over: 0, named: views.Dial.Name},
		{length: views.LengthTwelveWeeks, over: 1, named: views.Dial.Short},
	}
	for _, tt := range tests {
		t.Run(string(tt.length), func(t *testing.T) {
			f := accountsTokensFrame(104, 61, stepsBack(t, tt.length, 1), TokensByAccount, pastPeriodTokens())
			room := f.accountsTokens().columns().nameCells(tokensRow{total: true, tokens: pastPeriodTokens().Total.Tokens})
			if over := len(f.Dial.Name()) - room; over != tt.over {
				t.Fatalf("%q is %d cells over its room of %d, want %d", f.Dial.Name(), over, room, tt.over)
			}
			if rows, want := accountsTokensRows(f), tt.named(f.Dial)+" "; !strings.HasPrefix(rows[2], want) {
				t.Errorf("the total's row reads %q, want it named %q", rows[2], want)
			}
		})
	}
}

func figuresOf(row, name string) string {
	return strings.Repeat(" ", len(name)) + strings.TrimPrefix(row, name)
}
