package dashboard

import (
	"cmp"
	"slices"

	"github.com/charmbracelet/x/ansi"

	"github.com/leeovery/switchboard/internal/dashboard/flex"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/theme"
)

// ThemesCard leaves the page behind it unfaded, as the page is what a theme is judged by.
type ThemesCard struct {
	Ask ThemesAsk
	// As ThemeRows orders them.
	Rows   []theme.Entry
	Cursor int
	// The first line in view as the card was last Fitted.
	Top int
	// Kept is what the file holds, which the marks tell, and Next what it's to hold once every
	// change on its way is kept, which enter changes.
	Kept, Next theme.Choice
	Note       string
}

// ThemesAsk is what a card that opened by itself asks for.
type ThemesAsk int

const (
	AskNothing ThemesAsk = iota
	AskBoth
	AskDark
	AskLight
)

func AskFor(c theme.Choice, dark bool) ThemesAsk {
	switch {
	case c.Picked(dark):
		return AskNothing
	case !c.Picked(!dark):
		return AskBoth
	case dark:
		return AskDark
	default:
		return AskLight
	}
}

func (a ThemesAsk) title() string {
	if a == AskBoth {
		return "PICK YOUR THEME"
	}
	return "THEMES"
}

func (a ThemesAsk) says() string {
	switch a {
	case AskBoth:
		return "One for dark and one for light."
	case AskDark:
		return "Your terminal is dark now. Pick a theme for it."
	case AskLight:
		return "Your terminal is light now. Pick a theme for it."
	default:
		return ""
	}
}

type themeGroup int

const (
	darkThemes themeGroup = iota
	lightThemes
	anyThemes
	brokenThemes
)

func groupOf(e theme.Entry) themeGroup {
	switch {
	case e.Problem != nil:
		return brokenThemes
	case e.Theme.Mode() == theme.DarkMode:
		return darkThemes
	case e.Theme.Mode() == theme.LightMode:
		return lightThemes
	default:
		return anyThemes
	}
}

func (g themeGroup) heading() string {
	switch g {
	case darkThemes:
		return "Dark"
	case lightThemes:
		return "Light"
	case anyThemes:
		return "Dark and light"
	default:
		return ""
	}
}

func ThemeRows(l theme.Listing, c theme.Choice) []theme.Entry {
	rows := l.Rows(c)
	slices.SortStableFunc(rows, func(a, b theme.Entry) int { return cmp.Compare(groupOf(a), groupOf(b)) })
	return rows
}

// A themeLine with neither a heading nor a row is blank.
type themeLine struct {
	group   themeGroup
	heading bool
	row     int
}

const noTheme = -1

func (c ThemesCard) lines() []themeLine {
	var lines []themeLine
	for i, e := range c.Rows {
		g := groupOf(e)
		if i == 0 || g != groupOf(c.Rows[i-1]) {
			if i > 0 {
				lines = append(lines, themeLine{group: g, row: noTheme})
			}
			if g.heading() != "" {
				lines = append(lines, themeLine{group: g, heading: true, row: noTheme})
			}
		}
		lines = append(lines, themeLine{group: g, row: i})
	}
	return lines
}

func themesIn(lines []themeLine) int {
	n := 0
	for _, l := range lines {
		if l.row != noTheme {
			n++
		}
	}
	return n
}

const (
	leastThemesWidth = 46
	themesSpare      = 2
	themeIndent      = 2
	themeNameLeast   = 4
	themeGap         = 2
	leastThemeNames  = 3
	// The names, and a row for each of what's above and below.
	leastThemeLines = leastThemeNames + 2
)

const brokenMark = "⚠"

var (
	themeMarkCells = ansi.StringWidth("● light")
	// The keys may go as the card narrows, but never what enter does.
	enterLeast = ansi.StringWidth("enter use for light")
)

func (c ThemesCard) natural() int {
	widest := 0
	for _, e := range c.Rows {
		cells := ansi.StringWidth(prose.Clean(e.Name)) + themeGap + themeMarkCells
		if e.Problem != nil {
			cells += ansi.StringWidth(brokenMark) + themeGap
		}
		widest = max(widest, cells)
	}
	return max(leastThemesWidth, themeIndent+widest+2*cardInset)
}

// themesSized is the card as a screen has room for it. low stands it at the screen's foot, half
// as tall, where it would leave less than half the width beside it.
type themesSized struct {
	width, content int
	said           []line
	room, least    int
	low            bool
}

func (c ThemesCard) sized(width, height int) themesSized {
	card, _ := cardAcross(width, c.natural())
	beside := flex.Part{Least: card, Natural: card}
	_, roomy := flex.Lay(width, beside, beside)
	s := themesSized{width: card, content: card - 2*cardInset, low: !roomy}
	if says := c.Ask.says(); says != "" {
		s.said = append(line{{says, secondaryInk}}.wrap(s.content), nil)
	}
	rows := height - themesSpare
	if s.low {
		rows = height / 2
	}
	s.least = chrome(true) + len(s.said) + leastThemeLines
	s.room = min(max(rows, s.least), height) - chrome(true) - len(s.said)
	return s
}

func (c ThemesCard) Fits(width, height int) bool {
	s := c.sized(width, height)
	return height >= s.least && s.content >= enterLeast
}

// Fitted scrolls no further than keeps the highlight in view.
func (c ThemesCard) Fitted(width, height int) ThemesCard {
	lines := c.lines()
	c.Top = themesShown{lines: lines, room: c.sized(width, height).room}.reaching(c.Top, c.cursorLine(lines)).from
	return c
}

func (c ThemesCard) cursorLine(lines []themeLine) int {
	return max(slices.IndexFunc(lines, func(l themeLine) bool { return l.row == c.Cursor }), 0)
}

// themesShown is the lines in view. Scrolled into a group, its heading stays on top.
type themesShown struct {
	lines        []themeLine
	room         int
	from, to     int
	above, below int
	kept         bool
}

func (s themesShown) at(from int) themesShown {
	n := len(s.lines)
	if n <= s.room || themesIn(s.lines[:from]) == 0 {
		from = 0
	}
	if from < n && !s.lines[from].heading && s.lines[from].row == noTheme {
		from++
	}
	s.from, s.kept = from, false
	rows := s.room
	if from > 0 {
		rows--
		first := s.lines[from]
		_, headed := flex.Lay(s.room, flex.Part{Least: leastThemeLines, Natural: leastThemeLines}, flex.Part{Least: 1, Natural: 1})
		s.kept = headed && !first.heading && first.group.heading() != ""
	}
	if s.kept {
		rows--
	}
	s.to = min(from+rows, n)
	if s.to < n {
		s.to--
	}
	s.above, s.below = themesIn(s.lines[:s.from]), themesIn(s.lines[s.to:])
	return s
}

func (s themesShown) reaching(from, i int) themesShown {
	last := max(len(s.lines)-1, 0)
	shown := s.at(min(max(from, 0), last))
	for from = shown.from; shown.from > i && from > 0; {
		from--
		shown = s.at(from)
	}
	for from = shown.from; shown.to <= i && from < last; {
		from++
		shown = s.at(from)
	}
	// A taller screen, or fewer themes, leaves no rows blank at the foot.
	for from = shown.from - 1; from >= 0 && s.at(from).to == len(s.lines); from-- {
		shown = s.at(from)
	}
	return shown
}

func (c ThemesCard) card(f Frame) Card {
	s := c.sized(f.Width, f.Height)
	drawn := c.drawn(s)
	k := Card{title: c.Ask.title(), width: s.width, keys: c.keys(s.content), live: true, low: s.low, body: s.said}
	for _, d := range drawn {
		if d.row == c.Cursor {
			k.lit = bodyRows{first: len(k.body), n: 1}
		}
		k.body = append(k.body, d.said)
	}
	if c.Note != "" {
		k.note = line{{"⚠ " + c.Note, warningInk}}
	}
	return k
}

type drawnTheme struct {
	said line
	row  int
}

func (c ThemesCard) drawn(s themesSized) []drawnTheme {
	lines := c.lines()
	shown := themesShown{lines: lines, room: s.room}.reaching(c.Top, c.cursorLine(lines))
	var drawn []drawnTheme
	says := func(said line) { drawn = append(drawn, drawnTheme{said: said, row: noTheme}) }
	if shown.above > 0 {
		says(outOfView(shown.above, 0, s.content, cardOut))
	}
	if shown.kept {
		says(sectionHeading(lines[shown.from].group.heading()))
	}
	for i, l := range lines[shown.from:shown.to] {
		switch {
		// A heading with none of its themes in view.
		case l.heading && shown.from+i == shown.to-1:
			says(nil)
		case l.heading:
			says(sectionHeading(l.group.heading()))
		case l.row == noTheme:
			says(nil)
		default:
			drawn = append(drawn, drawnTheme{said: c.themeRow(l.row, s.content), row: l.row})
		}
	}
	if shown.below > 0 {
		says(outOfView(0, shown.below, s.content, cardOut))
	}
	return drawn
}

func (c ThemesCard) themeRow(i, width int) line {
	e := c.Rows[i]
	name, k := prose.Clean(e.Name), ink{token: theme.TextPrimary}
	switch {
	case i == c.Cursor:
		k = ink{token: theme.TextOnSelection, bold: true}
	case e.Problem != nil:
		k.token = theme.TextSubtle
	}
	end := c.themeEnd(e, width-themeIndent-ansi.StringWidth(name)-themeGap)
	room := width - themeIndent
	if end != nil {
		room -= themeGap + end.width()
	}
	said := line{spaces(themeIndent), {prose.Cut(name, max(room, themeNameLeast)), k}}
	return padTo(said, width-end.width(), end)
}

func (c ThemesCard) themeEnd(e theme.Entry, room int) line {
	var mark line
	if badge := c.Kept.Badge(e.Slug); badge != "" {
		mark = line{{badge, ink{token: theme.AccentPrimary}}}
	}
	if e.Problem == nil {
		return mark
	}
	if mark != nil {
		mark = append(line{spaces(themeGap)}, mark...)
	}
	why := slices.Concat(line{{brokenMark + " " + e.Problem.Reason, warningInk}}, mark)
	if why.width() <= room {
		return why
	}
	return slices.Concat(line{{brokenMark, warningInk}}, mark)
}

func (c ThemesCard) keys(width int) []Key {
	done := Key{Key: "esc", Does: "done"}
	does := c.enterDoes()
	if does == "" {
		return []Key{done}
	}
	enter := Key{Key: "enter", Does: does}
	for _, keys := range [][]Key{{enter, {Key: "↑↓", Does: "move"}, done}, {enter, done}} {
		if keyRow(keys).width() <= width {
			return keys
		}
	}
	return []Key{enter}
}

func (c ThemesCard) enterDoes() string {
	if c.Cursor >= len(c.Rows) || c.Rows[c.Cursor].Problem != nil {
		return ""
	}
	t := c.Rows[c.Cursor].Theme
	mode := "dark"
	if t.Mode() == theme.LightMode {
		mode = "light"
	}
	switch c.Next.ChangeFor(t) {
	case theme.Pick:
		return "use for " + mode
	case theme.Fix:
		return "make fixed"
	case theme.Unfix:
		if t.Mode() == theme.AnyMode {
			return "use the pair"
		}
		return mode + " only"
	default:
		return ""
	}
}

// At is the theme drawn at a cell, none for one that doesn't load.
func (c ThemesCard) At(width, height, x, y int) (int, bool) {
	f := Frame{Width: width, Height: height}
	k, s := c.card(f), c.sized(width, height)
	left, top, w, _ := k.box(width, height)
	drawn, i := c.drawn(s), y-top-2-len(s.said)
	if x <= left || x >= left+w-1 || i < 0 || i >= len(drawn) || drawn[i].row == noTheme || c.Rows[drawn[i].row].Problem != nil {
		return 0, false
	}
	return drawn[i].row, true
}
