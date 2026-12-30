package dashboard

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/switchboard/internal/theme"
)

func themeListing(more ...theme.Entry) theme.Listing {
	var l theme.Listing
	for _, t := range theme.Builtins() {
		l.Entries = append(l.Entries, theme.Entry{Name: t.Slug, Slug: t.Slug, Theme: t})
	}
	l.Entries = append(l.Entries, more...)
	return l
}

var brokenTheme = theme.Entry{Name: "a-lake", Slug: "a-lake", Problem: &theme.Problem{Reason: "bad colour"}}

func themesCardOn(slug string, c theme.Choice, more ...theme.Entry) ThemesCard {
	rows := ThemeRows(themeListing(more...), c)
	return ThemesCard{Rows: rows, Cursor: slices.IndexFunc(rows, func(e theme.Entry) bool { return e.Slug == slug }), Kept: c, Next: c}
}

func (c ThemesCard) reads(width, height int) []string {
	return plains(c.card(Frame{Width: width, Height: height}).body)
}

func unpadded(rows []string) []string {
	var said []string
	for _, row := range rows {
		said = append(said, strings.Join(strings.Fields(row), " "))
	}
	return said
}

func TestTheThemesAreListedUnderTheirModesTheBrokenLast(t *testing.T) {
	c := themesCardOn("nord", theme.Choice{Light: "nord-light", Dark: "nord"}, brokenTheme)
	want := []string{
		"Dark", "amber", "catppuccin-mocha", "exchange", "github-dark", "gitlab-dark-grey", "gruvbox-dark", "horizon", "nord ● dark", "nord-wave", "rose-pine", "tokyo-night", "",
		"Light", "catppuccin-latte", "github-light", "gitlab-light", "gruvbox-light", "nord-light ● light", "rose-pine-dawn", "tokyo-night-day", "",
		"Dark and light", "terminal", "",
		"a-lake ⚠ bad colour",
	}
	if got := unpadded(c.reads(160, 60)); !slices.Equal(got, want) {
		t.Errorf("the card reads\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestTheMarksAreWhatIsKeptAlone(t *testing.T) {
	tests := []struct {
		name string
		kept theme.Choice
		want []string
	}{
		{name: "none picked, so a starter has none"},
		{name: "one half", kept: theme.Choice{Dark: "nord"}, want: []string{"nord ● dark"}},
		{name: "one theme in both halves", kept: theme.Choice{Light: "nord", Dark: "nord"}, want: []string{"nord ● both"}},
		{name: "one fixed over a pair", kept: theme.Choice{Theme: "horizon", Light: "nord-light", Dark: "nord"}, want: []string{"horizon ● fixed"}},
		{name: "a half that doesn't load", kept: theme.Choice{Dark: "a-lake"}, want: []string{"a-lake ⚠ bad colour ● dark"}},
		{name: "a half that's gone", kept: theme.Choice{Dark: "gone"}, want: []string{"gone ⚠ not found ● dark"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var marked []string
			for _, row := range unpadded(themesCardOn("nord", tt.kept, brokenTheme).reads(160, 60)) {
				if strings.Contains(row, "●") {
					marked = append(marked, row)
				}
			}
			if !slices.Equal(marked, tt.want) {
				t.Errorf("marked %q, want %q", marked, tt.want)
			}
		})
	}
}

func TestTheCardSaysWhatEnterWouldDo(t *testing.T) {
	pair := theme.Choice{Light: "nord-light", Dark: "nord"}
	fixed := func(slug string) theme.Choice { return theme.Choice{Theme: slug, Light: "nord-light", Dark: "nord"} }
	tests := []struct {
		on   string
		next theme.Choice
		want string
	}{
		{on: "amber", next: pair, want: "enter use for dark"},
		{on: "github-light", next: pair, want: "enter use for light"},
		{on: "nord", next: pair, want: "enter make fixed"},
		{on: "nord-light", next: pair, want: "enter make fixed"},
		{on: "nord", next: fixed("nord"), want: "enter dark only"},
		{on: "nord-light", next: fixed("nord-light"), want: "enter light only"},
		{on: "amber", next: fixed("nord"), want: "enter make fixed"},
		{on: "terminal", next: pair, want: "enter make fixed"},
		{on: "terminal", next: fixed("terminal"), want: "enter use the pair"},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%s over %+v", tt.on, tt.next), func(t *testing.T) {
			c := themesCardOn(tt.on, tt.next)
			c.Kept = theme.Choice{}
			for width, rest := range map[int]string{160: "   ↑↓ move   esc done", 40: "   esc done", 28: ""} {
				if got := keyRow(c.card(Frame{Width: width, Height: 40}).keys).plain(); got != tt.want+rest {
					t.Errorf("at %d columns, its last row reads %q, want %q", width, got, tt.want+rest)
				}
			}
		})
	}
}

func TestTheCardIsAsWideAsItsNamesAndMarksNeedAndNeverCutsAMark(t *testing.T) {
	const long = "a-theme-of-the-users-own-with-a-rather-long-name"
	nord, _ := theme.Builtin("nord")
	entry := theme.Entry{Name: long, Slug: long, Theme: nord}
	c := themesCardOn(long, theme.Choice{Light: long}, entry)
	if got := themesCardOn("nord", theme.Choice{}).card(Frame{Width: 160, Height: 40}).width; got != leastThemesWidth {
		t.Errorf("with names to spare, the card is %d cells wide, want its least, %d", got, leastThemesWidth)
	}
	for width := 27; width <= 160; width++ {
		row := ""
		for _, l := range c.reads(width, 60) {
			if strings.Contains(l, "●") {
				row = l
			}
		}
		if !strings.HasSuffix(row, "  ● light") || strings.Contains(row, long) != (width >= 2+2*cardInset+themeIndent+len(long)+themeGap+themeMarkCells) {
			t.Errorf("at %d columns, its row reads %q, want its mark whole, its name cut only where there's no room", width, row)
		}
	}
}

func boxed(c ThemesCard, width, height int) (y, h int) {
	_, y, _, h = c.card(Frame{Width: width, Height: height}).box(width, height)
	return y, h
}

func TestTheCardStandsLowWhereLittleOfThePageShowsBesideIt(t *testing.T) {
	c := themesCardOn("nord", theme.Choice{})
	all := chrome(true) + len(c.lines())
	tests := []struct {
		width, height, y, h int
	}{
		{width: 160, height: 60, y: (60 - all) / 2, h: all},
		{width: 160, height: 20, y: 1, h: 18},
		{width: 92, height: 60, y: (60 - all) / 2, h: all},
		{width: 91, height: 60, y: 59 - all, h: all},
		{width: 73, height: 40, y: 19, h: 20},
		{width: 52, height: 41, y: 20, h: 20},
		{width: 52, height: 16, y: 5, h: 10},
		{width: 52, height: 10, y: 0, h: 10},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%dx%d", tt.width, tt.height), func(t *testing.T) {
			if y, h := boxed(c, tt.width, tt.height); y != tt.y || h != tt.h {
				t.Errorf("the card is %d rows from row %d, want %d from %d", h, y+1, tt.h, tt.y+1)
			}
		})
	}
}

func TestTheCardFitsDownToThreeNames(t *testing.T) {
	tests := []struct {
		ask           ThemesAsk
		width, height int
		want          bool
	}{
		{width: 160, height: 10, want: true},
		{width: 160, height: 9},
		{width: 27, height: 40, want: true},
		{width: 26, height: 40},
		{width: 0, height: 0},
		{ask: AskBoth, width: 160, height: 12, want: true},
		{ask: AskBoth, width: 160, height: 11},
	}
	for _, tt := range tests {
		if got := (ThemesCard{Ask: tt.ask}).Fits(tt.width, tt.height); got != tt.want {
			t.Errorf("asking %d at %d×%d, it fits: %v, want %v", tt.ask, tt.width, tt.height, got, tt.want)
		}
	}
	for _, e := range themeListing().Entries {
		c := themesCardOn(e.Slug, theme.Choice{}).Fitted(160, 10)
		if names := len(c.reads(160, 10)); names != leastThemeLines {
			t.Errorf("on %s, the shortest card's body is %d rows, want %d", e.Slug, names, leastThemeLines)
		}
	}
}

// Every height, both ways through the list, as a user would go.
func TestAScrolledCardKeepsTheHighlightInViewAndCountsTheRest(t *testing.T) {
	c := themesCardOn("amber", theme.Choice{}, brokenTheme)
	themes, last := len(c.Rows), len(c.Rows)-2
	for height := 10; height <= 34; height++ {
		walk := func(by int) {
			for i := c.Cursor; 0 <= i && i <= last; i += by {
				c.Cursor = i
				c = c.Fitted(160, height)
				rows, k := c.reads(160, height), c.card(Frame{Width: 160, Height: height})
				if lit := unpadded(rows)[k.lit.first]; k.lit.n != 1 || lit != c.Rows[i].Name {
					t.Fatalf("at %d rows on %s, the row lit reads %q", height, c.Rows[i].Name, lit)
				}
				shown, above, below := 0, 0, 0
				for _, row := range unpadded(rows) {
					switch {
					case strings.HasPrefix(row, "▲"):
						_, _ = fmt.Sscanf(row, "▲ %d more", &above)
					case strings.HasPrefix(row, "▼"):
						_, _ = fmt.Sscanf(row, "▼ %d more", &below)
					case row != "" && row != "Dark" && row != "Light" && row != "Dark and light":
						shown++
					}
				}
				if above+shown+below != themes {
					t.Fatalf("at %d rows on %s, %d above, %d shown and %d below, want %d in all:\n%s", height, c.Rows[i].Name, above, shown, below, themes, strings.Join(rows, "\n"))
				}
			}
		}
		walk(1)
		walk(-1)
		if c.Top != 0 {
			t.Errorf("at %d rows, back on the first theme, the card is scrolled to line %d, want its top", height, c.Top)
		}
	}
}

func TestAScrolledCardKeepsItsGroupsHeading(t *testing.T) {
	c := themesCardOn("nord-light", theme.Choice{}).Fitted(52, 24)
	want := []string{"▲ 12 more", "Light", "github-light", "gitlab-light", "gruvbox-light", "nord-light", "▼ 3 more"}
	rows := unpadded(c.reads(52, 24))
	if !slices.Equal(rows, want) {
		t.Errorf("scrolled into the light themes, the card reads\n%s\nwant\n%s", strings.Join(rows, "\n"), strings.Join(want, "\n"))
	}
	c = themesCardOn("amber", theme.Choice{}).Fitted(52, 41)
	rows = unpadded(c.reads(52, 41))
	if foot := rows[len(rows)-2:]; !slices.Equal(foot, []string{"Light", "▼ 8 more"}) {
		t.Errorf("on the dark themes, the card ends\n%s\nwant Light named, then its 8 counted", strings.Join(foot, "\n"))
	}
}

func TestAHighlightMovedWithinViewScrollsNothing(t *testing.T) {
	c := themesCardOn("terminal", theme.Choice{}).Fitted(52, 36)
	top := c.Top
	c.Cursor--
	if c = c.Fitted(52, 36); c.Top != top || top == 0 {
		t.Errorf("moved up a theme in view, the card is scrolled to line %d, want %d still, past the top", c.Top, top)
	}
}

func TestTheCardThatAsksSaysWhatFor(t *testing.T) {
	tests := []struct {
		choice theme.Choice
		dark   bool
		title  string
		says   string
	}{
		{dark: true, title: "PICK YOUR THEME", says: "One for dark and one for light."},
		{title: "PICK YOUR THEME", says: "One for dark and one for light."},
		{choice: theme.Choice{Light: "nord-light"}, dark: true, title: "THEMES", says: "Your terminal is dark now. Pick a theme for it."},
		{choice: theme.Choice{Dark: "nord"}, title: "THEMES", says: "Your terminal is light now. Pick a theme for it."},
		{choice: theme.Choice{Dark: "nord"}, dark: true, title: "THEMES", says: "Dark"},
		{choice: theme.One("nord"), title: "THEMES", says: "Dark"},
	}
	for _, tt := range tests {
		c := themesCardOn("nord", tt.choice)
		c.Ask = AskFor(tt.choice, tt.dark)
		k := c.card(Frame{Width: 160, Height: 60})
		want := plains(line{{tt.says, secondaryInk}}.wrap(k.width - 2*cardInset))
		if got := plains(k.body[:len(want)]); k.title != tt.title || !slices.Equal(got, want) {
			t.Errorf("with %+v kept, dark %v, it's titled %q and starts %q, want %q and %q", tt.choice, tt.dark, k.title, got, tt.title, want)
		}
	}
}

func TestTheThemesNoteTakesTheRowOverTheKeysAndMovesNothing(t *testing.T) {
	c := themesCardOn("nord", theme.Choice{})
	f := frameOf(160, 37)
	f.Card = c
	was := f.Draw(threeRouted(), now)
	c.Note = "couldn't keep the theme: see the log"
	f.Card = c
	is := f.Draw(threeRouted(), now)

	y, h := boxed(c, 160, 37)
	for i := range is {
		if note := i == y+h-3; (is[i] != was[i]) != note || note && !strings.Contains(is[i], "│  ⚠ couldn't keep the theme: see the log") {
			t.Errorf("row %d reads\n%q\nwas\n%q\nwant the note on row %d alone", i+1, is[i], was[i], y+h-2)
		}
	}
}

func TestThePageBehindTheThemesIsNeverFaded(t *testing.T) {
	f := frameOf(160, 37)
	page := f.finish(f.page(threeRouted(), now))
	f.Card = themesCardOn("nord", theme.Choice{})
	over := f.finish(f.page(threeRouted(), now))
	left := (160 - leastThemesWidth) / 2
	for y := range page.cells {
		if !slices.Equal(over.cells[y][:left], page.cells[y][:left]) {
			t.Errorf("row %d left of the card is drawn otherwise than on the page alone:\n%q", y+1, over.row(y, Look{}))
		}
	}
}

func TestTheThemeAtACellIsTheOneDrawnThere(t *testing.T) {
	c := themesCardOn("nord", theme.Choice{}, brokenTheme).Fitted(52, 24)
	k := c.card(Frame{Width: 52, Height: 24})
	left, top, width, height := k.box(52, 24)
	hits := 0
	for y := range 24 {
		for x := range 52 {
			row, ok := c.At(52, 24, x, y)
			within := left < x && x < left+width-1 && top < y && y < top+height-1
			if !ok {
				continue
			}
			hits++
			if said := unpadded([]string{k.body[y-top-2].plain()})[0]; !within || said != c.Rows[row].Name {
				t.Fatalf("at %d,%d the theme is %s, where the card reads %q", x, y, c.Rows[row].Name, said)
			}
		}
	}
	if want := 4 * (width - 2); hits < want {
		t.Errorf("%d cells are a theme's, want at least 4 rows of them, %d", hits, want)
	}
	c.Cursor = slices.IndexFunc(c.Rows, func(e theme.Entry) bool { return e.Slug == "terminal" })
	c = c.Fitted(160, 60)
	y, h := boxed(c, 160, 60)
	if row, ok := c.At(160, 60, 80, y+h-4); ok {
		t.Errorf("a cell of the theme that doesn't load gives %s, want none", c.Rows[row].Name)
	}
}

func notLoading(n int) []theme.Entry {
	var broken []theme.Entry
	for i := range n {
		slug := fmt.Sprintf("a-lake-%d", i)
		broken = append(broken, theme.Entry{Name: slug, Slug: slug, Problem: &theme.Problem{Reason: "bad colour"}})
	}
	return broken
}

func TestEveryRowOfAScrolledCardCanBeBroughtIntoView(t *testing.T) {
	for _, broken := range []int{0, 3, 30} {
		for height := 10; height <= 60; height++ {
			c := themesCardOn("amber", theme.Choice{}, notLoading(broken)...)
			rowsOf := func(c ThemesCard) int { return len(c.card(Frame{Width: 52, Height: height}).body) }
			seen, tall := make(map[string]bool), rowsOf(c)
			look := func() {
				inView := make(map[string]bool)
				rows := unpadded(c.reads(52, height))
				if got := rowsOf(c); got != tall {
					t.Fatalf("with %d broken at %d rows on %s, the card is %d rows tall, want %d as when it opened:\n%s", broken, height, c.Rows[c.Cursor].Name, got, tall, strings.Join(rows, "\n"))
				}
				for _, row := range rows {
					name, _, _ := strings.Cut(row, " ")
					seen[name], inView[name] = true, true
				}
				if on := c.Rows[c.Cursor].Name; inView[on] == c.Past {
					t.Fatalf("with %d broken at %d rows on %s, scrolled past it: %v, it's in view: %v", broken, height, on, c.Past, inView[on])
				}
			}
			last := len(c.Rows) - broken - 1
			for ; c.Cursor <= last; c.Cursor++ {
				c = c.Fitted(52, height)
				look()
			}
			c.Cursor = last
			for range broken + 1 {
				c = c.ScrolledOn(52, height)
				look()
			}
			for _, e := range c.Rows {
				if !seen[e.Name] {
					t.Fatalf("with %d broken at %d rows, going down never shows %s; the last reads\n%s", broken, height, e.Name, strings.Join(c.reads(52, height), "\n"))
				}
			}
			for c.Past = false; c.Cursor >= 0; c.Cursor-- {
				c = c.Fitted(52, height)
				look()
			}
		}
	}
}

func TestOnTheLastThemeThatLoadsTheCardScrollsToItsEnd(t *testing.T) {
	c := themesCardOn("terminal", theme.Choice{}, notLoading(3)...)
	for _, size := range [][2]int{{160, 28}, {52, 41}} {
		rows := unpadded(c.Fitted(size[0], size[1]).reads(size[0], size[1]))
		if got := strings.Join(rows, "\n"); strings.Contains(got, "▼") || !strings.Contains(got, "terminal") || !strings.HasSuffix(got, "a-lake-2 ⚠ bad colour") {
			t.Errorf("at %v on terminal, the card reads\n%s\nwant it scrolled to its end", size, got)
		}
	}
}

func TestTheReasonAThemeDoesntLoadIsCutOnlyWithoutRoom(t *testing.T) {
	const long = "a-theme-of-the-users-own-with-a-rather-long-name"
	entry := theme.Entry{Name: long, Slug: long, Problem: &theme.Problem{Reason: "missing tokens"}}
	for mark, kept := range map[string]theme.Choice{"": {}, "  ● light": {Light: long}} {
		c := themesCardOn("nord", kept, entry)
		rows := c.reads(160, 120)
		if got, want := rows[len(rows)-1], long+"  ⚠ missing tokens"+mark; !strings.HasSuffix(got, want) {
			t.Errorf("at 160 columns, its row reads %q, want it to end %q", got, want)
		}
		rows = c.reads(52, 120)
		if got, want := rows[len(rows)-1], "  ⚠"+mark; !strings.HasSuffix(got, want) {
			t.Errorf("at 52 columns, its row reads %q, want it to end %q", got, want)
		}
	}
}
