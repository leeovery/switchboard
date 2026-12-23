package dashboard

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/dashboard/flex"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/score"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/theme"
	"github.com/leeovery/switchboard/internal/views"
)

func trioConfigured() config.Accounts {
	return config.Accounts{{ID: "work", Label: "work", Reserve: 0.05}, {ID: "personal", Label: "personal", Primary: true}, {ID: "side", Label: "side"}}
}

var trioWeekStart = on(4, 21, 0).AddDate(0, 0, -7)

func trioTrails() Trails {
	week := func(first, then float64) Trail {
		return Trail{Readings: []score.Reading{{At: trioWeekStart, Utilization: first}, {At: trioWeekStart.Add(48 * time.Hour), Utilization: then}}}
	}
	session := func(first, then float64) Trail {
		return Trail{Readings: []score.Reading{{At: on(1, 12, 10), Utilization: first}, {At: on(1, 13, 40), Utilization: then}}}
	}
	return Trails{
		{Account: "work", Window: "7d"}: week(0.1, 0.25), {Account: "personal", Window: "7d"}: week(0.2, 0.45), {Account: "side", Window: "7d"}: week(0.3, 0.6),
		{Account: "work", Window: "5h"}: session(0.5, 0.9), {Account: "personal", Window: "5h"}: session(0.1, 0.3),
	}
}

func glanceOf(doc status.Document, look Look) glance {
	return glanceAcross(doc, look, sparkCells)
}

func glanceAcross(doc status.Document, look Look, columns int) glance {
	m := doc.At(printNow, printPolicy)
	pools := map[views.RunwayWindow]views.PoolSpan{
		GraphsWindow: views.PoolSpan{}.Look(views.PoolRoomFrom{Moment: m, Key: GraphsWindow.KeyIn(m), Columns: columns}),
	}
	return glance{m: m, trails: trioTrails(), pools: pools, look: look}
}

func glanceIn(g glance, accounts config.Accounts, width, extra int) (*canvas, glanceLaid) {
	l := layGlance(accounts, width)
	return glanceDrawnIn(g, l, width, extra), l
}

func glanceDrawnIn(g glance, l glanceLaid, width, extra int) *canvas {
	c := newCanvas(width, l.rows()+extra)
	g.draw(c, l, 0, 0)
	return c
}

func glanceRows(c *canvas) []string {
	rows := make([]string, c.height())
	for y := range rows {
		rows[y] = rowOf(c, y)
	}
	return rows
}

func TestGlanceGrowsItsSparklinesToTheWidth(t *testing.T) {
	// Names 14, sparkline 16, 7 about the figure and words 24, or 14 short.
	if got, want := glancePart(trioConfigured()), (flex.Part{Least: 51, Natural: 61, Grows: true}); got != want {
		t.Errorf("GLANCE's part is %+v, want %+v", got, want)
	}
	if fullWidest() != 24 {
		t.Fatalf("the widest words in full are %d cells, want 24, as the figures above count them", fullWidest())
	}
	for _, width := range []int{61, 62, 113, 160, 220} {
		l := layGlance(trioConfigured(), width)
		if l.width != width || l.column != 14 || l.words != 24 || l.spark != width-45 {
			t.Errorf("at %d columns GLANCE takes %d, its names %d, its words %d, its sparklines %d; want %d, 14, 24 and %d",
				width, l.width, l.column, l.words, l.spark, width, width-45)
		}
	}
}

func TestGlanceNarrowsItsWordsThenItsNames(t *testing.T) {
	// personal-research ◆ is 23 cells with its marks and gap, 14 at its least.
	accounts := config.Accounts{{ID: "work", Label: "work"}, {ID: "personal", Label: "personal-research", Primary: true}, {ID: "side", Label: "side"}}
	tests := []struct {
		name                 string
		width                int
		column, spark, words int
	}{
		{name: "growing", width: 120, column: 23, spark: 66, words: 24},
		{name: "whole", width: 70, column: 23, spark: 16, words: 24},
		{name: "its words narrowing", width: 65, column: 23, spark: 16, words: 19},
		{name: "its words short", width: 60, column: 23, spark: 16, words: 14},
		{name: "its names narrowing", width: 58, column: 21, spark: 16, words: 14},
		{name: "its names at their least", width: 51, column: 14, spark: 16, words: 14},
		{name: "its words cut", width: 50, column: 14, spark: 16, words: 13},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := layGlance(accounts, tt.width)
			if l.column != tt.column || l.spark != tt.spark || l.words != tt.words || l.width != tt.width {
				t.Errorf("at %d columns: names %d, sparklines %d, words %d, across %d; want %d, %d, %d, %d",
					tt.width, l.column, l.spark, l.words, l.width, tt.column, tt.spark, tt.words, tt.width)
			}
		})
	}
}

func TestGlanceDrawsEveryAccountAndThePoolAsItsWidthLaysThemOut(t *testing.T) {
	tests := []struct {
		name  string
		width int
		want  []string
	}{
		{name: "at its natural", width: 61, want: []string{
			"              WEEK",
			"",
			"work          ▇▇▇▇▇▆▆▆▆▅▅▄▄▄▃▃  66%  19%/day till Sun 21:00",
			"",
			"personal    ◆ ▆▆▆▆▆▄▄▄▄▂▂▁✕     34%  out ~Sat",
			"",
			"side        ▲ ▆▆▆▆▆▃▃▃▃▁✕       22%  out ~Fri",
			strings.Repeat("─", 61),
			"Σ pool                ▃▃▂▂▁▁▁▁ 1.2 of 3 left",
			"",
			"▆ room left, start to reset    ▆ heading    ✕ runs out",
			"66% room left now",
		}},
		{name: "on the narrowest phone", width: 52, want: []string{
			"              WEEK",
			"",
			"work          ▇▇▇▇▇▆▆▆▆▅▅▄▄▄▃▃  66%  19%/day · Sun",
			"",
			"personal    ◆ ▆▆▆▆▆▄▄▄▄▂▂▁✕     34%  out ~Sat",
			"",
			"side        ▲ ▆▆▆▆▆▃▃▃▃▁✕       22%  out ~Fri",
			strings.Repeat("─", 52),
			"Σ pool                ▃▃▂▂▁▁▁▁ 1.2 of 3 left",
			"",
			"▆ room left, start to reset    ▆ heading",
			"✕ runs out    66% room left now",
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, _ := glanceIn(glanceOf(trio(), Look{}), trioConfigured(), tt.width, 0)
			if got := glanceRows(c); !slices.Equal(got, tt.want) {
				t.Errorf("GLANCE at %d columns is\n%s\nwant\n%s", tt.width, strings.Join(got, "\n"), strings.Join(tt.want, "\n"))
			}
		})
	}
}

func TestGlancesSparklinesGrowWithTheWidthTheirWordsLinedUp(t *testing.T) {
	for _, width := range []int{61, 80, 113, 160, 220} {
		l := layGlance(trioConfigured(), width)
		g := glanceAcross(trio(), Look{}, l.spark)
		c := glanceDrawnIn(g, l, width, 0)
		accounts, pool := g.lines(l)
		rows := map[int]glanceLine{8: *pool}
		for i, a := range accounts {
			rows[2+2*i] = a
		}
		for y, r := range rows {
			want := newCanvas(l.spark, 1)
			r.gauge.spark.spark(want, Look{}, 0, 0, l.spark)
			cells := []rune(rowOf(c, y) + strings.Repeat(" ", width))
			if got := strings.TrimRight(string(cells[l.column:l.column+l.spark]), " "); got != rowOf(want, 0) {
				t.Errorf("at %d columns, row %d's sparkline reads %q, want %q, its gauge's %d cells wide", width, y, got, rowOf(want, 0), l.spark)
			}
		}
		figure, words := l.column+l.spark+1, l.column+l.spark+afterBar
		for y, want := range map[int][2]string{2: {"66%", "19%/day till Sun 21:00"}, 4: {"34%", "out ~Sat"}, 6: {"22%", "out ~Fri"}} {
			cells := []rune(rowOf(c, y) + strings.Repeat(" ", width))
			if got := [2]string{strings.TrimSpace(string(cells[figure : figure+percentCells])), strings.TrimSpace(string(cells[words:]))}; got != want {
				t.Errorf("at %d columns, row %d's figure and words read %q, want %q, from %d and %d", width, y, got, want, figure, words)
			}
		}
	}
}

func TestGlanceLabelsItsAccountsAsRunwayDoes(t *testing.T) {
	for _, tt := range disagreements() {
		t.Run(tt.name, func(t *testing.T) {
			c, _ := glanceIn(glanceOf(tt.doc, Look{}), tt.config(), 113, 0)
			for i, id := range tt.ids {
				row := rowOf(c, 2+2*i)
				if want, _ := tt.want(id); !labelledAs(row, want) {
					t.Errorf("%s's row is %q, want it to start %q", id, row, want)
				}
			}
		})
	}
}

func TestGlancesNamesNarrowOnceItsWordsAreShort(t *testing.T) {
	long := func(a *status.Account) { a.Label = "personal-research" }
	accounts := trioConfigured()
	accounts[1].Label = "personal-research"
	c, l := glanceIn(glanceOf(trio(account("personal", long)), Look{}), accounts, 57, 0)
	if l.column != 20 || l.words != shortCells {
		t.Fatalf("at 57 columns the names take %d and the words %d, want 20 and %d", l.column, l.words, shortCells)
	}
	want := "personal-rese…    ◆ ▆▆▆▆▆▄▄▄▄▂▂▁✕     34%  out ~Sat"
	if got := rowOf(c, 4); !strings.HasPrefix(got, want) {
		t.Errorf("personal's row is %q, want it to start %q", got, want)
	}
}

func TestGlanceInksItsPartsAsUsageDoes(t *testing.T) {
	c, l := glanceIn(glanceOf(trio(), Look{}), trioConfigured(), 113, 0)
	figure := l.column + l.spark + 1
	tests := []struct {
		name string
		x, y int
		want ink
	}{
		{name: "WEEK", x: 14, y: 0, want: dimInk},
		{name: "work's label", x: 0, y: 2, want: titleInk},
		{name: "personal's ◆", x: 11, y: 4, want: primaryInk},
		{name: "side's ▲", x: 11, y: 6, want: accentInk},
		{name: "work's week's room, 66%", x: figure + 1, y: 2, want: ink{token: theme.VizRamp1, bold: true}},
		{name: "work's week's words", x: figure + 6, y: 2, want: mutedInk},
		{name: "the rule", x: 0, y: 7, want: borderInk},
		{name: "Σ", x: 0, y: 8, want: dimInk},
		{name: "pool", x: 2, y: 8, want: noteInk},
		{name: "the pool's room", x: figure, y: 8, want: strongInk},
		{name: "of 3 left", x: figure + 4, y: 8, want: mutedInk},
	}
	for _, tt := range tests {
		if got := c.at(tt.x, tt.y).ink; got != tt.want {
			t.Errorf("%s, %q at %d along row %d, is in %+v, want %+v", tt.name, c.at(tt.x, tt.y).glyph, tt.x, tt.y, got, tt.want)
		}
	}
}

func TestASparklineIsTheCardsRoomInARowOfEighths(t *testing.T) {
	// A column an hour, 12:40 in column 5. Half used is 4 eighths, a quarter ahead 2,
	// and 15:30 is column 7.
	cd := burnCardAt(clockOn(12, 40), readOn(8, 0, 0.5))
	cd.ink, cd.out = warningInk, clockOn(15, 30)
	cd.ahead = func(at time.Time) (float64, bool) {
		if at.Before(cd.out) {
			return 0.25, true
		}
		return 0, true
	}
	c := newCanvas(10, 1)
	cd.spark(c, Look{}, 0, 0, 10)
	if got, want := rowOf(c, 0), "▄▄▄▄▄▂▂✕"; got != want {
		t.Errorf("the sparkline is %q, want %q", got, want)
	}
	before, ahead := ink{token: theme.AccentAttention}, ink{token: theme.AccentAttention, fade: aheadFade, dim: true}
	for x, want := range []ink{before, before, before, before, before, ahead, ahead, outInk} {
		if got := c.at(x, 0).ink; got != want {
			t.Errorf("column %d is in %+v, want %+v", x, got, want)
		}
	}
}

func TestGlancesSparklinesAgreeWithTheMoment(t *testing.T) {
	g := glanceOf(trio(), Look{})
	for _, a := range g.m.Accounts {
		for _, cells := range []int{sparkCells, 40} {
			key := GraphsWindow.KeyIn(g.m)
			w, _ := a.Window(key)
			c := newCanvas(cells, 1)
			g.accountGauge(a, true).spark.spark(c, Look{}, 0, 0, cells)
			x, _, crossed := crossOn(c, cells, 1)
			if crossed != w.RunsOut {
				t.Errorf("%s's week, %d cells, has ✕ %v, want %v", a.ID, cells, crossed, w.RunsOut)
				continue
			}
			tl := views.Timeline{Start: w.Start, End: w.Start.Add(w.Length), Columns: cells}
			if want := tl.Column(w.Out.At); crossed && x != want {
				t.Errorf("%s's week, %d cells, has ✕ in column %d, want %d, where Out.At falls", a.ID, cells, x, want)
			}
		}
	}
}

func TestGlanceSaysEachAccountsStateAsItsCardDoes(t *testing.T) {
	unread := trio(account("work", func(a *status.Account) { a.FetchedAt = time.Time{} }))
	weekless := trio(account("work", func(a *status.Account) {
		a.Windows = slices.DeleteFunc(a.Windows, func(w quota.Window) bool { return w.Key == "7d" })
	}))
	tokenless := trio(account("work", func(a *status.Account) { a.TokenSet = false }))
	stale := trio(account("work", func(a *status.Account) { a.Error = "usage endpoint answered 500" }))
	out := trio(pinnedTo("personal", "side"))
	added := append(trioConfigured(), config.Account{ID: "spare", Label: "spare"})
	faded := ink{token: theme.VizRamp1, fade: staleFade, dim: true}
	tests := []struct {
		name     string
		doc      status.Document
		accounts config.Accounts
		row      int
		want     string
		spark    *ink
		figure   ink
		words    ink
		label    ink
	}{
		{name: "not read", doc: unread, row: 2, want: "work                              —  not read yet", figure: faintInk, words: dimInk, label: titleInk},
		{name: "without a usable token", doc: tokenless, row: 2, want: "work                              —  no token", figure: faintInk, words: errorInk, label: titleInk},
		{name: "lacking the week", doc: weekless, row: 2, want: "work                              —  no week limit", figure: faintInk, words: dimInk, label: titleInk},
		{name: "stale", doc: stale, row: 2, want: "work          ▇▇▇▇▇▆▆▆▆         66%  not read since 14:42", spark: &faded, figure: dimInk, words: dimInk, label: titleInk},
		{name: "out of the pool", doc: out, row: 2, want: "work          ▇▇▇▇▇▆▆▆▆▅▅▄▄▄▃▃  66%  19%/day till Sun 21:00", spark: &faded, figure: ink{token: theme.TextFaint, bold: true}, words: faintInk, label: ink{token: theme.TextFaint, bold: true}},
		{name: "not in the document yet", doc: trio(), accounts: added, row: 8, want: "spare                             —  not read yet", figure: faintInk, words: dimInk, label: titleInk},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			accounts := tt.accounts
			if accounts == nil {
				accounts = trioConfigured()
			}
			c, _ := glanceIn(glanceOf(tt.doc, Look{}), accounts, 61, 0)
			if row := rowOf(c, tt.row); !strings.HasPrefix(row, tt.want) {
				t.Fatalf("the row is %q, want it to start %q", row, tt.want)
			}
			if tt.spark != nil {
				if got := c.at(14, tt.row).ink; !sameFade(got, *tt.spark) {
					t.Errorf("its sparkline is in %+v, want %+v", got, *tt.spark)
				}
			}
			for _, at := range []struct {
				what string
				x    int
				want ink
			}{{"its label", 0, tt.label}, {"its figure", 34, tt.figure}, {"its words", 37, tt.words}} {
				if got := c.at(at.x, tt.row).ink; got != at.want {
					t.Errorf("%s, %q, is in %+v, want %+v", at.what, c.at(at.x, tt.row).glyph, got, at.want)
				}
			}
		})
	}
}

func TestGlancesPoolRowIsThePoolsRoomOverTheWeeksSpan(t *testing.T) {
	start := printNow.Add(-8 * time.Hour)
	used := []float64{1, 0.5, 0.5, 0.5, 0.5, 0.5, 0.5, 0.5, 0.75, 0.75, 1, 1, 1, 1, 1, 1}
	span := views.PoolSpan{Timeline: views.Timeline{Start: start, End: start.Add(16 * time.Hour), Columns: sparkCells, Now: printNow}, Of: 3}
	for i, u := range used {
		span.Columns = append(span.Columns, views.PoolRoomColumn{Room: 3 * (1 - u), Used: u, Known: i > 0})
	}
	c := newCanvas(sparkCells, 1)
	poolSpark{span: span}.spark(c, Look{}, 0, 0, sparkCells)
	if got, want := rowOf(c, 0), " ▄▄▄▄▄▄▄▂▂"; got != want {
		t.Errorf("the pool's sparkline is %q, want %q: none where not known, round(room × 8) eighths of all its accounts'", got, want)
	}
	if got, want := c.at(1, 0).ink, lastingInk; got != want {
		t.Errorf("before now it's in %+v, want %+v", got, want)
	}
	if got, want := c.at(8, 0).ink, aheadInk(lastingInk); got != want {
		t.Errorf("from now it's in %+v, want %+v", got, want)
	}

	pinned, _ := glanceIn(glanceOf(trio(pinnedTo("personal", "side")), Look{}), trioConfigured(), 61, 0)
	if got, want := rowOf(pinned, 8), "Σ pool                ▂▂▁▁▁    0.6 of 2 left · pinned"; !strings.HasPrefix(got, want) || strings.Count(got, "pinned") != 1 {
		t.Errorf("pinned, the pool's row is %q, want it to start %q, pinned once", got, want)
	}

	tests := []struct {
		name     string
		doc      status.Document
		accounts config.Accounts
		rows     int
		pooled   bool
	}{
		{name: "a pool", doc: trio(), accounts: trioConfigured(), rows: 11, pooled: true},
		{name: "one account", doc: trio(func(d *status.Document) { d.Accounts = d.Accounts[:1] }), accounts: trioConfigured()[:1], rows: 5},
		{name: "a pool not read yet", doc: status.Document{GeneratedAt: printNow, Source: status.SourceRouter}, accounts: trioConfigured(), rows: 11},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, l := glanceIn(glanceOf(tt.doc, Look{}), tt.accounts, 113, 0)
			rows := glanceRows(c)
			if l.rows() != tt.rows {
				t.Errorf("GLANCE takes %d rows, want %d", l.rows(), tt.rows)
			}
			ruled := slices.ContainsFunc(rows, func(r string) bool { return strings.HasPrefix(r, "───") })
			named := slices.ContainsFunc(rows, func(r string) bool { return strings.HasPrefix(r, "Σ pool") })
			if ruled != tt.pooled || named != tt.pooled {
				t.Errorf("the pool's rule is drawn %v and its row %v, want %v:\n%s", ruled, named, tt.pooled, strings.Join(rows, "\n"))
			}
		})
	}
}

func TestGlancesKeySaysWhatItsMarksMean(t *testing.T) {
	want := line{
		{sparkTile, lastingInk}, {" room left, start to reset", mutedInk}, {"    ", ink{}},
		{sparkTile, aheadInk(lastingInk)}, {" heading", mutedInk}, {"    ", ink{}},
		{outMark, outInk}, {" runs out", mutedInk}, {"    ", ink{}},
		{"66%", strongInk}, {" room left now", mutedInk},
	}
	if got := layGlance(trioConfigured(), 113).key; len(got) != 1 || got[0].width() != want.width() || got[0].plain() != want.plain() {
		t.Fatalf("the key is %v, want one row, %q", got, want.plain())
	}
	c, l := glanceIn(glanceOf(trio(), Look{}), trioConfigured(), 113, 0)
	x := 0
	for _, s := range want {
		for range []rune(s.text) {
			if s.ink != (ink{}) {
				if got := c.at(x, l.rows()-1).ink; got != s.ink {
					t.Errorf("%q is in %+v, want %+v", s.text, got, s.ink)
					break
				}
			}
			x++
		}
	}
	if got := len(layGlance(trioConfigured(), 52).key); got != 2 {
		t.Errorf("at 52 columns the key takes %d rows, want 2", got)
	}
}

func TestGlanceTakesTheRowsThePlannerCountsAtEveryWidth(t *testing.T) {
	four := append(trioConfigured(), config.Account{ID: "lab", Label: "research-lab-and-consult"})
	for _, accounts := range []config.Accounts{trioConfigured(), trioConfigured()[:1], four} {
		for width := 28; width <= 220; width++ {
			given := graphsGiven{width: width, rows: 200, shown: GraphsSectionsNamed([]string{"glance"}), accounts: accounts}
			l := given.shape().glance
			counted := l.rows()
			rows := glanceRows(glanceDrawnIn(glanceOf(trio(), Look{}), l, width, 3))
			key := rows[counted-len(l.key) : counted]
			for i, k := range l.key {
				if key[i] != strings.TrimRight(k.plain(), " ") {
					t.Fatalf("of %d accounts, at %d columns, the key's row %d is %q, want %q, on the last of the %d rows counted", len(accounts), width, i, key[i], k.plain(), counted)
				}
			}
			if rows[counted-len(l.key)-1] != "" || slices.ContainsFunc(rows[counted:], func(r string) bool { return r != "" }) {
				t.Fatalf("of %d accounts, at %d columns, GLANCE is\n%s\nwant its key on the last of %d rows, under a blank row", len(accounts), width, strings.Join(rows, "\n"), counted)
			}
		}
	}
}
