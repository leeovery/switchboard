package capture

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/dashboard/watch"
	"github.com/leeovery/switchboard/internal/status"
)

var (
	sweptWidths  = []int{20, 40, 52, 80, 99, 100, 120, 160, 230}
	sweptHeights = []int{8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 28, 30, 33, 36, 37, 41}
	fitGrid      = sweepGrid{widths: sweptWidths, heights: sweptHeights, short: sweptHeights[:1]}
)

const tallest = 60

func TestNoViewDrawsOnThePagesChrome(t *testing.T) {
	full := sweptFully(t, ofAPage)
	for _, name := range Names() {
		f := fixture(t, name)
		if !f.watched() {
			continue
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := withNothingOver(t, f.settle(f.Size), f.Size)
			for _, at := range sweptSizes(f, full[name], fitGrid) {
				atWidth(t, at.width, func(t *testing.T) { holdsItsChromeAt(t, m, at) })
			}
		})
	}
}

func holdsItsChromeAt(t *testing.T, m watch.Model, at swept) {
	t.Helper()
	width := at.width
	tall := plainRows(m, width, tallest)
	chrome := chromeOf(width)
	for _, height := range at.heights {
		// As at 20×8 under a phone's four rows of tabs, there's no room for a view.
		if height <= chrome {
			continue
		}
		sized := deliver(m, tea.WindowSizeMsg{Width: width, Height: height})
		rows := plainOf(sized.View().Content, height)
		for y := range chrome {
			if rows[y] != tall[y] {
				t.Errorf("at %d×%d, row %d reads\n%q\nwant it as at %d rows\n%q", width, height, y+1, rows[y], tallest, tall[y])
			}
		}
		if rows[height-1] != tall[tallest-1] {
			t.Errorf("at %d×%d, the key line reads\n%q\nwant it as at %d rows\n%q", width, height, rows[height-1], tallest, tall[tallest-1])
		}
	}
}

// The page faded behind a card or help draws the title row's name plain, else bold. Behind the
// themes it isn't faded.
func withNothingOver(t *testing.T, m watch.Model, size watch.Size) watch.Model {
	t.Helper()
	for range 3 {
		g, err := parse(deliver(m, tea.WindowSizeMsg{Width: size.Width, Height: size.Height}).View().Content)
		if err != nil {
			t.Fatal(err)
		}
		if g[0][1].glyph == 'S' && g[0][1].bold && !themesOver(g) {
			return m
		}
		m = deliver(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	}
	t.Fatal("after esc three times, the page is still faded behind something open over it")
	return m
}

func themesOver(g grid) bool {
	return slices.ContainsFunc(g.text(), func(row string) bool {
		return strings.Contains(row, "╭─ THEMES ─") || strings.Contains(row, "╭─ PICK YOUR THEME ─")
	})
}

func accountNames(f Fixture) []string {
	names := make([]string, len(f.accounts))
	for i, a := range f.accounts {
		names[i] = cmp.Or(a.Label, a.ID)
	}
	return names
}

func leadsWith(row, name string) bool {
	if rest, ok := strings.CutPrefix(row, name); ok {
		return rest == "" || strings.HasPrefix(rest, "  ") || strings.HasPrefix(rest, " ◆") || strings.HasPrefix(rest, " ▲")
	}
	first, _, _ := strings.Cut(row, " ")
	cut, ok := strings.CutSuffix(first, "…")
	return ok && cut != "" && strings.HasPrefix(name, cut)
}

func plainRows(m watch.Model, width, height int) []string {
	m = deliver(m, tea.WindowSizeMsg{Width: width, Height: height})
	return plainOf(m.View().Content, height)
}

func plainOf(content string, height int) []string {
	rows := strings.Split(ansi.Strip(content), "\n")
	for len(rows) < height {
		rows = append(rows, "")
	}
	return rows
}

var (
	pagedWidths  = []int{52, 80, 120, 160}
	pagedHeights = []int{14, 16, 18, 20, 22, 24, 26, 30, 36}
)

// Each view is paged down to its end and up again: the pages must show every row a view scrolls,
// and a page up every row a page down shows.
func TestNoViewCutsWhatItCantScrollTo(t *testing.T) {
	full := sweptFully(t, ofAPage)
	var walked sync.Map
	for _, name := range Names() {
		f := fixture(t, name)
		if !f.watched() {
			continue
		}
		log := ofTheLog(name)
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := withNothingOver(t, f.settle(f.Size), f.Size)
			for _, at := range sweptSizes(f, full[name], pagingGrid(log)) {
				atWidth(t, at.width, func(t *testing.T) { pagesThroughAt(t, m, f, at, &walked) })
			}
		})
	}
}

// A phone's lanes draw a model's own week only stacked, so only pages that stack them must reach
// it.
func TestALanesModelWeekIsReachedWhereThePagesStackThem(t *testing.T) {
	read := func(rows []string, like [][]string) []string {
		return lanesRead(rows, drawnBeside(slices.Concat(like...), []string{"Week", "5-hour"}))
	}
	tall := []string{
		"1 work          ● at its cap · 17:10", " Week     ▌   ┃   34%  out ~Sat", " 5-hour      ┃ ▎  39%  34% till 16:30",
		" Fable wk  ▉  ┃   12%  25%/day · Sun",
	}
	beside := []string{tall[0], " Week  ▏ ┃  34%   5-hour  ┃ ▍  39%"}
	foot := []string{"  41e0 docs                    idle 34s"}
	for _, tt := range []struct {
		name    string
		pages   [][]string
		missing []string
	}{
		{name: "stacked, the Fable week's row cut off", pages: [][]string{tall[:3]}, missing: []string{"1 Fable 12%"}},
		{name: "side by side", pages: [][]string{beside}},
		{name: "side by side, the foot's page first, with no windows' row", pages: [][]string{foot, beside}},
		{name: "stacked, the Fable week's row cut off, the foot's page first", pages: [][]string{foot, tall[:3]}, missing: []string{"1 Fable 12%"}},
		{name: "stacked, all of it", pages: [][]string{tall}},
	} {
		var pages []paged
		for _, rows := range tt.pages {
			pages = append(pages, paged{rows: rows})
		}
		if got := unreached(read, pages, tall, 52); !slices.Equal(got, tt.missing) {
			t.Errorf("%s, the pages never show %q, want %q", tt.name, got, tt.missing)
		}
	}
}

func ofTheLog(name string) bool {
	return strings.HasPrefix(name, "log-") || strings.HasPrefix(name, "page-log-")
}

func pagesThroughAt(t *testing.T, m watch.Model, f Fixture, at swept, walked *sync.Map) {
	t.Helper()
	name := f.Name
	log, width := ofTheLog(name), at.width
	reached, tall := reachOf(f, width), plainRows(m, width, tallest)
	for _, height := range at.heights {
		top := pagedTop(m, width, height)
		if _, seen := walked.LoadOrStore(sweptAs(name, top, tall), true); seen {
			continue
		}
		w := walkFrom(top, height)
		if missing := unmatched(w.down, w.up); len(missing) > 0 {
			t.Errorf("at %d×%d, paged up from the foot, the view never shows %d rows it shows paged down from the top:\n%s", width, height, len(missing), strings.Join(missing, "\n"))
		}
		if log || !slices.Contains(pagedHeights, height) {
			continue
		}
		for _, p := range slices.Concat(w.down, w.up) {
			if y := headingAlone(p, chromeOf(width)); y >= 0 {
				t.Errorf("at %d×%d, row %d is a heading without its first row:\n%s", width, height, y+1, strings.Join(p.rows, "\n"))
			}
		}
		if beyond := saidBeyond(w.down); beyond != "" {
			t.Errorf("at %d×%d, paged as far as it goes, the view says %q:\n%s", width, height, beyond, strings.Join(w.down[len(w.down)-1].rows, "\n"))
		}
		if reached == nil || len(reached(w.down[0].rows, [][]string{w.down[0].rows})) < 2 {
			continue
		}
		if first := w.down[0]; len(w.down) > 1 && !saysMore(first.rows, "▼") {
			t.Errorf("at %d×%d, the view pages, but its first page doesn't say more lies below:\n%s", width, height, strings.Join(first.rows, "\n"))
		}
		if missing := unreached(reached, w.down, tall, width); len(missing) > 0 {
			t.Errorf("at %d×%d, paged as far as it goes, the view never shows %d of the rows it draws at %d rows:\n%s", width, height, len(missing), tallest, strings.Join(missing, "\n"))
		}
		if missing := unreached(reached, w.up, tall, width); len(missing) > 0 {
			t.Errorf("at %d×%d, paged up from as far down as it goes, the view never shows %d of the rows it draws at %d rows:\n%s", width, height, len(missing), tallest, strings.Join(missing, "\n"))
		}
	}
}

func saidBeyond(pages []paged) string {
	first, last := pages[0].rows, pages[len(pages)-1].rows
	for _, end := range []struct {
		rows, other []string
		mark        string
	}{{rows: last, other: first, mark: "▼"}, {rows: first, other: last, mark: "▲"}} {
		for _, said := range outLine.FindAllString(strings.Join(end.rows, "\n"), -1) {
			if strings.HasPrefix(said, end.mark) && !strings.Contains(strings.Join(end.other, "\n"), said) {
				return said
			}
		}
	}
	return ""
}

type paged struct {
	content string
	rows    []string
}

const mostPages = 400

type walk struct {
	down, up []paged
}

func sweptAs(name string, top watch.Model, tall []string) string {
	kind, _, _ := strings.Cut(name, "-")
	return strings.Join(append([]string{kind, top.View().Content}, tall...), "\n")
}

func pagedTop(m watch.Model, width, height int) watch.Model {
	_, top := pagedTo(deliver(m, tea.WindowSizeMsg{Width: width, Height: height}), height, tea.KeyPgUp)
	return top
}

func walkFrom(top watch.Model, height int) walk {
	down, foot := pagedTo(top, height, tea.KeyPgDown)
	up, _ := pagedTo(foot, height, tea.KeyPgUp)
	return walk{down: down, up: up}
}

func pagedTo(m watch.Model, height int, key rune) ([]paged, watch.Model) {
	content := m.View().Content
	pages := []paged{{content: content, rows: plainOf(content, height)}}
	for range mostPages {
		next := deliver(m, tea.KeyPressMsg{Code: key})
		if content = next.View().Content; content == pages[len(pages)-1].content {
			break
		}
		m = next
		pages = append(pages, paged{content: content, rows: plainOf(content, height)})
	}
	return pages, m
}

// At 44 the Log's heading takes two rows, as only a narrow phone's does.
func pagingWidths(log bool) []int {
	if log {
		return append([]int{44}, pagedWidths...)
	}
	return pagedWidths
}

// The Log's tables run past a thousand lines, so it's paged at three heights only.
func pagingHeights(log bool) []int {
	if log {
		return []int{12, 24, 36}
	}
	var heights []int
	for height := 12; height <= 36; height++ {
		if height <= 20 || height%2 == 0 {
			heights = append(heights, height)
		}
	}
	return heights
}

func pagingGrid(log bool) sweepGrid {
	heights := pagingHeights(log)
	g := sweepGrid{widths: pagingWidths(log), heights: heights, short: []int{heights[0], pagedHeights[0]}}
	if log {
		g.short = heights[:1]
	}
	return g
}

func unmatched(seen, lookedFor []paged) []string {
	fixed := fixedRows(slices.Concat(seen, lookedFor))
	looked := make(map[string][]shownRow)
	for _, r := range rowsShown(lookedFor, fixed) {
		looked[r.text] = append(looked[r.text], r)
	}
	var missing []string
	for _, r := range rowsShown(seen, fixed) {
		if !slices.ContainsFunc(looked[r.text], r.same) {
			missing = append(missing, r.text)
		}
	}
	return slices.Compact(slices.Sorted(slices.Values(missing)))
}

// A neighbour is "" where it's a row every page shows, so where the row stands isn't known.
type shownRow struct {
	text, over, under string
}

func (r shownRow) same(o shownRow) bool {
	if r.over != "" && r.over == o.over || r.under != "" && r.under == o.under {
		return true
	}
	return (r.over == "" || o.over == "" || r.over == o.over) && (r.under == "" || o.under == "" || r.under == o.under)
}

func rowsShown(pages []paged, fixed map[string]bool) []shownRow {
	seen := make(map[shownRow]bool)
	var rows []shownRow
	for _, p := range pages {
		var texts []string
		for _, row := range p.rows {
			if text := scrolledOf(row); text != "" {
				texts = append(texts, text)
			}
		}
		for i, text := range texts {
			r := shownRow{text: text}
			if !isHeading(text) {
				r.over, r.under = besideOf(texts, i-1, fixed), besideOf(texts, i+1, fixed)
			}
			if !fixed[text] && !seen[r] {
				seen[r] = true
				rows = append(rows, r)
			}
		}
	}
	return rows
}

func besideOf(texts []string, i int, fixed map[string]bool) string {
	if i < 0 || i >= len(texts) || fixed[texts[i]] || isHeading(texts[i]) {
		return ""
	}
	return texts[i]
}

func isHeading(text string) bool {
	text = strings.TrimSpace(text)
	return headingText.MatchString(text) || ruledText.MatchString(text)
}

func fixedRows(pages []paged) map[string]bool {
	counts := make(map[string]int)
	for _, p := range pages {
		page := make(map[string]bool)
		for _, row := range p.rows {
			page[scrolledOf(row)] = true
		}
		for text := range page {
			counts[text]++
		}
	}
	fixed := make(map[string]bool)
	for text, n := range counts {
		if n == len(pages) {
			fixed[text] = true
		}
	}
	return fixed
}

func scrolledOf(row string) string {
	row = panelOf(row)
	if strings.HasPrefix(row, "‖ paused at ") {
		return ""
	}
	if at := outLine.FindStringIndex(row); at != nil {
		row = row[:at[0]]
	}
	return strings.TrimRight(row, " ")
}

func chromeOf(width int) int {
	title := 1
	for _, t := range (dashboard.Frame{Width: width}).Targets(status.Document{}, time.Time{}) {
		if t.On == dashboard.OnTab {
			title = max(title, t.Y+1)
		}
	}
	return title + 2
}

var (
	headingText    = regexp.MustCompile(`^[A-Z0-9-]*[A-Z]{2}[A-Z0-9-]*( +[A-Z0-9][A-Z0-9-]*)*( {2,}[a-z(].*)?$`)
	ruledText      = regexp.MustCompile(`^(┄+ )?[a-z][A-Za-z0-9 ]*[A-Za-z0-9] +(─+|┄+)$`)
	periodLineText = regexp.MustCompile(`^(today|this week|30 days|12 weeks|12 months)  `)
	outLine        = regexp.MustCompile(`[▲▼] [0-9,]+ more`)
)

func beforeFootnote(view []string) []string {
	if i := slices.IndexFunc(view, func(r string) bool { return strings.HasPrefix(r, "worth: ") }); i >= 0 {
		return view[:i]
	}
	return view
}

func panelOf(row string) string {
	if boxed, ok := strings.CutSuffix(strings.TrimRight(row, " "), "│"); ok && strings.Contains(boxed, "│") {
		row = boxed
	}
	if _, after, found := strings.Cut(row, "│"); found {
		return panelOf(after)
	}
	return row
}

// A heading drawn on a bar, as BY MODEL's is, heads the bar, so it isn't alone.
func headingAlone(p paged, chrome int) int {
	for y := chrome + 2; y < len(p.rows)-1; y++ {
		text := strings.TrimSpace(panelOf(p.rows[y]))
		if !ruledText.MatchString(text) && (!headingText.MatchString(text) || strings.Contains(text, "─")) {
			continue
		}
		if viewsFirst(p.rows, y, chrome) || headsARow(p.rows, y) || onABar(p, y) {
			continue
		}
		return y
	}
	return -1
}

func viewsFirst(rows []string, y, chrome int) bool {
	for r := y - 1; r > chrome+1; r-- {
		text := strings.TrimSpace(panelOf(rows[r]))
		if strings.Contains(text, "─") || outLine.MatchString(text) {
			return true
		}
		if text != "" {
			return false
		}
	}
	return true
}

func headsARow(rows []string, y int) bool {
	for _, row := range rows[y+1 : len(rows)-1] {
		text := strings.TrimSpace(panelOf(row))
		switch {
		case text == "":
			continue
		case strings.Contains(outLine.FindString(text), "▼"), strings.Contains(text, "─"), strings.HasPrefix(text, "┃ even pace"), periodLineText.MatchString(text):
			return false
		}
		return true
	}
	return false
}

func onABar(p paged, y int) bool {
	g, err := parse(p.content)
	if err != nil || y >= len(g) {
		return false
	}
	grounds := make(map[colour]bool)
	for _, c := range g[y] {
		grounds[c.bg] = true
	}
	return len(grounds) > 1
}

func saysMore(rows []string, mark string) bool {
	return slices.ContainsFunc(rows, func(row string) bool {
		return slices.ContainsFunc(outLine.FindAllString(row, -1), func(said string) bool { return strings.HasPrefix(said, mark) })
	})
}

type reach func(rows []string, like [][]string) []string

// Nil for the rest: they fold and drop what they show by the room they have, as designed.
func reachOf(f Fixture, width int) reach {
	name, chrome := f.Name, chromeOf(width)
	switch {
	case strings.HasPrefix(name, "overview-") && width < 150:
		return func(rows []string, _ [][]string) []string {
			from := slices.IndexFunc(rows, func(r string) bool { return strings.HasPrefix(r, "USAGE ") })
			if from < 0 {
				return nil
			}
			view := rows[from+1:]
			if to := slices.IndexFunc(view, func(r string) bool {
				return sectionHeading.MatchString(r) || strings.HasPrefix(strings.TrimLeft(r, " "), "┃ even pace")
			}); to >= 0 {
				view = view[:to]
			}
			if sideBySide(view) {
				return nil
			}
			return shownRows(view)
		}
	case strings.HasPrefix(name, "accounts-"):
		return func(rows []string, _ [][]string) []string {
			view := make([]string, 0, len(rows))
			for _, r := range rows[chrome+2 : len(rows)-1] {
				view = append(view, panelOf(r))
			}
			return shownRows(beforeFootnote(view))
		}
	case strings.HasPrefix(name, "sessions-") && !strings.Contains(name, "-list") && dashboard.Phone(width):
		lanes := func(rows []string) []string {
			view := rows[chrome+2 : len(rows)-1]
			if to := slices.IndexFunc(view, func(r string) bool { return strings.HasPrefix(r, "┃ even pace") }); to >= 0 {
				view = view[:to]
			}
			return shownRows(view)
		}
		return func(rows []string, like [][]string) []string {
			var drawn []string
			for _, page := range like {
				drawn = append(drawn, lanes(page)...)
			}
			return lanesRead(lanes(rows), drawnBeside(drawn, besideLabels(f)))
		}
	}
	return nil
}

var (
	laneName     = regexp.MustCompile(`^ ?([0-9]+) `)
	laneWindows  = regexp.MustCompile(`^ [^ ]`)
	shownPercent = regexp.MustCompile(`^([0-9]+%|—)$`)
)

func lanesRead(rows, only []string) []string {
	var read []string
	account := ""
	for _, r := range rows {
		m := laneName.FindStringSubmatch(r)
		if m != nil {
			account = m[1]
		}
		if m != nil || !laneWindows.MatchString(r) {
			read = append(read, r)
			continue
		}
		fields := strings.Fields(r)
		label := fields[0]
		for i, f := range fields[1:] {
			if shownPercent.MatchString(f) && (only == nil || slices.Contains(only, label)) {
				read = append(read, account+" "+label+" "+f)
				if i+2 < len(fields) {
					label = fields[i+2]
				}
			}
		}
	}
	return read
}

func drawnBeside(rows, beside []string) []string {
	for _, r := range rows {
		if laneName.MatchString(r) || !laneWindows.MatchString(r) {
			continue
		}
		if len(slices.DeleteFunc(strings.Fields(r), func(f string) bool { return !slices.Contains(beside, f) })) > 1 {
			return beside
		}
	}
	return nil
}

func besideLabels(f Fixture) []string {
	doc := f.router.doc
	var labels []string
	for _, key := range dashboard.BesideKeys(doc.At(doc.GeneratedAt, claude.Policy())) {
		labels = append(labels, strings.Fields(status.Short(status.NameOfKey(key)))[0])
	}
	return labels
}

func sideBySide(rows []string) bool {
	i := slices.IndexFunc(rows, func(r string) bool { return strings.TrimSpace(r) != "" })
	return i >= 0 && strings.HasPrefix(rows[i], " ") && strings.ToUpper(rows[i]) == rows[i]
}

func shownRows(rows []string) []string {
	var shown []string
	for _, r := range rows {
		if r = strings.TrimRight(r, " "); r != "" && !outLine.MatchString(r) {
			shown = append(shown, r)
		}
	}
	return shown
}

func unreached(reached reach, pages []paged, tall []string, width int) []string {
	var like [][]string
	for _, p := range pages {
		like = append(like, p.rows)
	}
	seen := make(map[string]bool)
	for _, p := range pages {
		for _, r := range reached(p.rows, like) {
			seen[r] = true
		}
	}
	var missing []string
	for _, r := range reached(tall, like) {
		if !seen[r] {
			missing = append(missing, ansi.Truncate(r, width, ""))
		}
	}
	return missing
}
