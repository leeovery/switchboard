package capture

import (
	"cmp"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/leeovery/switchboard/internal/dashboard/watch"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

var ownersSizes = []watch.Size{
	{Width: 73, Height: 61}, {Width: 73, Height: 36}, {Width: 138, Height: 30}, {Width: 138, Height: 15},
	{Width: 108, Height: 44}, {Width: 108, Height: 24}, {Width: 173, Height: 53}, {Width: 109, Height: 53},
	{Width: 104, Height: 58},
}

var longNamesViews = []page{
	{name: "long-names-overview", world: accountWorlds.longNames, keys: keysOf("s")},
	{name: "long-names-accounts-compare", world: accountWorlds.longNames, keys: toAccounts()},
	{name: "long-names-accounts-detail", world: accountWorlds.longNames, keys: toDetail(downKey)},
	{name: "long-names-accounts-tokens", world: accountWorlds.longNames, keys: toAccounts("]", "]")},
	{name: "long-names-projects", world: accountWorlds.longNames, keys: toProjects()},
	{name: "long-names-project-sessions", world: accountWorlds.longNames, keys: append(toProjects(), downKey, rightKey)},
	{name: "long-names-runway", world: accountWorlds.longNames, keys: toRunway()},
	{name: "long-names-graphs", world: accountWorlds.longNames, keys: toGraphs()},
	{name: "long-names-log-events", world: accountWorlds.longNames, keys: toLog("]")},
	{name: "long-names-session", world: accountWorlds.longNames, keys: toSession("d28c"), scale: storyScale},
}

type fluidRule string

const (
	cutWithRoom       fluidRule = "a cut name with room"
	foldWithRowsSpare fluidRule = "a fold with rows spare"
	nothingDrawn      fluidRule = "nothing drawn"
	wastedThird       fluidRule = "a wasted third"
)

const foldSpare = 3

// In rows, from the view's heading to the key line.
const leastView = 6

// Views at their natural widths, where short of two thirds is no waste. Adding one here
// with its reason is no loosening.
var natural = map[string]string{
	"Sessions List": "its columns at their most from 138 on, laid out of the whole log, never the rows shown, so they " +
		"hold still as it scrolls, routing growing to the edge and blank on a row whose session wasn't moved: " +
		"a page of the log with none moved, as scrolled into the days gone, reaches its worth alone",
}

// Without cuts, a known break is a fold with rows spare.
type known struct {
	byDesign string
	cuts     []string
	rule     fluidRule
	sizes    []string
	fixtures []string
}

func (k known) drawnByDesign() bool {
	switch {
	case k.byDesign == "":
		return false
	case k.rule == cutWithRoom:
		return len(k.cuts) > 0
	}
	return k.rule == foldWithRowsSpare && len(k.cuts) == 0
}

func (k known) breaking() []string {
	if len(k.cuts) == 0 {
		return []string{"the rule of " + string(k.rule)}
	}
	return k.cuts
}

// A break listed at a size that no longer draws it fails the sweep.
var knownBreaks = []known{
	// At 104, 108 and 109 the cells past the leasts go to the directory alone: 10, 14 and 15.
	{
		byDesign: "the Switchboard's directories at their most", cuts: dirCuts(views.SessionDirMost), rule: cutWithRoom,
		sizes:    []string{"73x61", "73x36", "138x30", "138x15", "173x53"},
		fixtures: []string{"sessions-switchboard-long-names-108x44"},
	},
	{
		byDesign: "the Switchboard's names past its leasts at 104", cuts: append(dirCuts(10), "work-…"), rule: cutWithRoom,
		sizes: []string{"104x58"}, fixtures: []string{"sessions-switchboard-long-names-108x44"},
	},
	{
		byDesign: "the Switchboard's directory past its leasts at 104", cuts: []string{"switchboa…"}, rule: cutWithRoom,
		sizes: []string{"104x58"}, fixtures: []string{
			"page-sessions-120x30", "page-sessions-chosen", "page-sessions-not-answering", "page-sessions-short",
			"sessions-108x44", "sessions-moved-108x44", "sessions-moved-160", "sessions-phone-52", "sessions-pinned-160",
			"sessions-refused-160", "sessions-switchboard-160", "sessions-switchboard-fable-160",
			"sessions-switchboard-fable-73x61", "sessions-switchboard-mixed-160", "sessions-ten-accounts-160",
		},
	},
	{
		byDesign: "the Switchboard's names past its leasts at 108", cuts: append(dirCuts(14), "work-…"), rule: cutWithRoom,
		sizes: []string{"108x44", "108x24"}, fixtures: []string{"sessions-switchboard-long-names-108x44"},
	},
	{
		byDesign: "the Switchboard's names past its leasts at 109", cuts: append(dirCuts(15), "work-…"), rule: cutWithRoom,
		sizes: []string{"109x53"}, fixtures: []string{"sessions-switchboard-long-names-108x44"},
	},
	{
		byDesign: "the account a call came from at its least", cuts: []string{"perso…"}, rule: cutWithRoom,
		sizes: []string{"104x58", "108x44", "109x53"}, fixtures: []string{"sessions-moved-160", "sessions-moved-108x44", "sessions-pinned-160"},
	},
	{
		byDesign: "the account a call came from at its least", cuts: []string{"perso…"}, rule: cutWithRoom,
		sizes: []string{"108x24"}, fixtures: []string{"sessions-pinned-160"},
	},
	// on's share of the cells past the leasts is as designed: at 104 it's cut before out leaves, so
	// it has fewer cells than at 73.
	{
		byDesign: "the Log's directories at their most", cuts: logDirCuts(), rule: cutWithRoom,
		sizes:    []string{"138x30", "138x15", "108x44", "108x24", "173x53", "109x53", "104x58"},
		fixtures: []string{"log-requests-long-names-108x44"},
	},
	{
		byDesign: "the Log's directories at their most", cuts: logDirCuts(), rule: cutWithRoom,
		sizes: []string{"138x30", "138x15", "173x53"}, fixtures: []string{"long-names-log-events"},
	},
	{
		byDesign: "on's share at 73", cuts: []string{"personal-res…"}, rule: cutWithRoom,
		sizes: []string{"73x61", "73x36"}, fixtures: []string{"log-requests-long-names-108x44"},
	},
	{
		byDesign: "on's share at 104", cuts: []string{"personal-…", "side-hust…"}, rule: cutWithRoom,
		sizes: []string{"104x58"}, fixtures: []string{"log-requests-long-names-108x44"},
	},
	{
		byDesign: "on's share at 108", cuts: []string{"personal-rese…", "side-hustle-c…"}, rule: cutWithRoom,
		sizes: []string{"108x44", "108x24"}, fixtures: []string{"log-requests-long-names-108x44"},
	},
	{
		byDesign: "on's share at 109", cuts: []string{"personal-resea…", "side-hustle-co…"}, rule: cutWithRoom,
		sizes: []string{"109x53"}, fixtures: []string{"log-requests-long-names-108x44"},
	},
	{
		byDesign: "LATELY's directories, as the Log cuts them", cuts: logDirCuts(), rule: cutWithRoom,
		sizes: []string{"73x61", "73x36", "173x53"}, fixtures: []string{"long-names-overview"},
	},
	{
		byDesign: "Detail's LATELY's directories, as the Log cuts them", cuts: logDirCuts(), rule: cutWithRoom,
		sizes:    []string{"73x61", "108x44", "173x53", "109x53", "104x58"},
		fixtures: []string{"long-names-accounts-detail"},
	},
	// Detail's list gives way first, its names down to 14 cells, before its weeks narrow: the
	// owner's call, 15 October 2026.
	{
		byDesign: "Detail's list giving way at 108", cuts: []string{"work-team-pl…"}, rule: cutWithRoom,
		sizes: []string{"108x44", "108x24"}, fixtures: []string{"long-names-accounts-detail"},
	},
	// Rows left blank, short of every folded section's least: at 138x30, 2, where ROUTING takes 6,
	// COMING UP and LATELY 5, and their short form 3. At 73x36, 2, where ROUTING takes 6 and COMING
	// UP's short form 4.
	{
		byDesign: "2 rows under USAGE by account, short of every folded section's least and the short form side by side", rule: foldWithRowsSpare,
		sizes: []string{"138x30"}, fixtures: []string{"overview-by-account-160", "overview-mixed-by-account-160"},
	},
	{
		byDesign: "2 rows under USAGE by account with a model's week, short of every folded section's least and either short form", rule: foldWithRowsSpare,
		sizes: []string{"73x36"}, fixtures: []string{"overview-fable-by-account-160"},
	},
	{
		byDesign: "the project list at its third, or at 5 rows while the sections stay, whatever the chosen project's sessions leave at the foot",
		rule:     foldWithRowsSpare, sizes: []string{"73x61", "138x30", "173x53", "109x53", "104x58"}, fixtures: []string{"projects-many-114x40"},
	},
}

func TestEveryViewIsFluidAtTheOwnersSizes(t *testing.T) {
	for _, f := range sweptFixtures(t) {
		t.Run(f.Name, func(t *testing.T) {
			t.Parallel()
			m := withNothingOver(t, f.settle(f.Size), f.Size)
			view := viewOf(t, m, f.Size)
			names := knownNames(f)
			for _, size := range ownersSizes {
				d, at := fluidAt(m, size), sizeName(size)
				d.emptyPool = f.pool.Empty()
				designed := designedAt(knownBreaks, f.Name, at)
				unknown, cleared := judged(d.breaks(view, names, cutsOf(designed)), brokenAt(knownBreaks, f.Name, at))
				for _, b := range unknown {
					t.Errorf("%s at %s breaks the rule of %s, as %s:\n%s", view, at, b.rule, b.shown, strings.Join(d.rows, "\n"))
				}
				for _, rule := range cleared {
					t.Errorf("%s at %s no longer breaks the rule of %s: delete it from knownBreaks", view, at, rule)
				}
				for _, k := range undrawn(designed, d.cutsWithRoom(names)) {
					t.Errorf("%s at %s no longer draws %s, any of %q, with room: delete it from knownBreaks", view, at, k.byDesign, k.cuts)
				}
			}
		})
	}
}

func designedAt(breaks []known, name, at string) []known {
	var designed []known
	for _, k := range breaks {
		if len(k.cuts) > 0 && slices.Contains(k.fixtures, name) && slices.Contains(k.sizes, at) {
			designed = append(designed, k)
		}
	}
	return designed
}

func cutsOf(designed []known) []string {
	var cuts []string
	for _, k := range designed {
		cuts = append(cuts, k.cuts...)
	}
	return cuts
}

func undrawn(designed []known, drawn []fluidCut) []known {
	return slices.DeleteFunc(slices.Clone(designed), func(k known) bool {
		return slices.ContainsFunc(drawn, func(d fluidCut) bool { return slices.Contains(k.cuts, d.cut) })
	})
}

func logDirCuts() []string {
	var cuts []string
	for _, dir := range longDirs {
		cuts = append(cuts, views.SessionDirName(dir))
	}
	slices.Sort(cuts)
	return cuts
}

func dirCuts(cells int) []string {
	var cuts []string
	for _, dir := range longDirs {
		if cut := status.DirName(dir, cells); cut != path.Base(dir) {
			cuts = append(cuts, cut)
		}
	}
	slices.Sort(cuts)
	return cuts
}

func brokenAt(known []known, name, at string) []fluidRule {
	var rules []fluidRule
	for _, k := range known {
		if len(k.cuts) == 0 && slices.Contains(k.fixtures, name) && slices.Contains(k.sizes, at) {
			rules = append(rules, k.rule)
		}
	}
	return rules
}

func judged(breaks []fluidBreak, known []fluidRule) (unknown []fluidBreak, cleared []fluidRule) {
	for _, b := range breaks {
		if !slices.Contains(known, b.rule) {
			unknown = append(unknown, b)
		}
	}
	for _, rule := range known {
		if !slices.ContainsFunc(breaks, func(b fluidBreak) bool { return b.rule == rule }) {
			cleared = append(cleared, rule)
		}
	}
	return unknown, cleared
}

func TestEveryKnownBreakIsOfAViewTheSweepDraws(t *testing.T) {
	swept := make(map[string]bool)
	for _, f := range sweptFixtures(t) {
		swept[f.Name] = true
	}
	sizes := make([]string, len(ownersSizes))
	for i, s := range ownersSizes {
		sizes[i] = sizeName(s)
	}
	named := make(map[string]bool)
	for _, k := range knownBreaks {
		if !k.drawnByDesign() {
			t.Errorf("knownBreaks names %q, the cuts %q, as %s: want the design's cuts, or its fold", k.byDesign, k.cuts, k.rule)
		}
		for _, name := range k.fixtures {
			if !swept[name] {
				t.Errorf("%q names %s, which the sweep doesn't draw", k.byDesign, name)
			}
			for _, at := range k.sizes {
				if !slices.Contains(sizes, at) {
					t.Errorf("%q names %s at %s, not one of the owner's sizes", k.byDesign, name, at)
				}
				for _, what := range k.breaking() {
					if once := name + " " + what + " " + at; named[once] {
						t.Errorf("knownBreaks name %s at %s breaking %s twice", name, at, what)
					} else {
						named[once] = true
					}
				}
			}
		}
	}
}

func sizeName(s watch.Size) string {
	return fmt.Sprintf("%dx%d", s.Width, s.Height)
}

func sweptFixtures(t *testing.T) []Fixture {
	t.Helper()
	var swept []Fixture
	for _, name := range Names() {
		if f := fixture(t, name); f.watched() {
			swept = append(swept, f)
		}
	}
	for _, p := range longNamesViews {
		p.size = wide(37)
		swept = append(swept, p.fixture(worldsNow()))
	}
	return swept
}

func knownNames(f Fixture) []string {
	names := accountNames(f)
	for _, s := range f.router.sessions {
		for _, a := range s.Assignments {
			names = append(names, path.Base(a.Dir))
		}
	}
	for _, l := range f.records.lines {
		names = append(names, path.Base(l.Dir))
	}
	names = slices.DeleteFunc(names, func(n string) bool { return n == "." || n == "" })
	slices.Sort(names)
	return slices.Compact(names)
}

type fluidFrame struct {
	size      watch.Size
	rows      []string
	chrome    int
	emptyPool bool
}

func fluidAt(m watch.Model, size watch.Size) fluidFrame {
	return fluidFrame{size: size, rows: plainRows(m, size.Width, size.Height)[:size.Height], chrome: chromeOf(size.Width)}
}

func (d fluidFrame) view() []string {
	return d.rows[d.chrome+1 : d.size.Height-1]
}

func (d fluidFrame) body() []string {
	view := d.view()
	if len(view) == 0 {
		return nil
	}
	return view[1:]
}

type fluidBreak struct {
	rule  fluidRule
	shown string
}

// A loading view has nothing to draw, and the empty pool's words keep the design's measure, about
// 90 columns, so neither is held to width.
func (d fluidFrame) breaks(view string, names, excused []string) []fluidBreak {
	var breaks []fluidBreak
	cuts := slices.DeleteFunc(d.cutsWithRoom(names), func(c fluidCut) bool { return slices.Contains(excused, c.cut) })
	if len(cuts) > 0 {
		breaks = append(breaks, fluidBreak{cutWithRoom, cuts[0].shown})
	}
	if out := d.outOfView(); out != "" && d.footBlank() >= foldSpare {
		breaks = append(breaks, fluidBreak{foldWithRowsSpare, fmt.Sprintf("%q over %d blank rows", out, d.footBlank())})
	}
	if d.loading() || d.emptyPool {
		return breaks
	}
	if len(d.view()) >= leastView && !d.drawsWhatItsFor(view, names) {
		breaks = append(breaks, fluidBreak{nothingDrawn, fmt.Sprintf("none in %d rows of view", len(d.view()))})
	}
	if _, ok := natural[view]; !ok && d.reach()*3 < d.size.Width*2 {
		breaks = append(breaks, fluidBreak{wastedThird, fmt.Sprintf("its content reaches %d of %d columns", d.reach(), d.size.Width)})
	}
	return breaks
}

func (d fluidFrame) loading() bool {
	return strings.Contains(d.view()[0], "loading…")
}

type fluidCut struct {
	cut   string
	shown string
}

func (d fluidFrame) cutsWithRoom(names []string) []fluidCut {
	var cuts []fluidCut
	for _, row := range d.view() {
		spare := d.size.Width - ansi.StringWidth(strings.TrimRight(row, " "))
		for _, cut := range cutsIn(row) {
			took := 0
			for _, name := range names {
				if len(name) > len(cut) && strings.HasPrefix(name, cut) {
					took = max(took, utf8.RuneCountInString(name)-utf8.RuneCountInString(cut))
				}
			}
			if took > 0 && spare > took {
				cuts = append(cuts, fluidCut{cut + "…", fmt.Sprintf("%q, %d cells cut, with %d blank at its row's end", cut+"…", took, spare)})
			}
		}
	}
	return cuts
}

// Two cells or more: one can't be told from a word of prose cut short, as "its p…" is.
var cutText = regexp.MustCompile(`([\p{L}\p{N}._-]{2,})…`)

func cutsIn(row string) []string {
	var cuts []string
	for _, m := range cutText.FindAllStringSubmatch(row, -1) {
		cuts = append(cuts, m[1])
	}
	return cuts
}

func (d fluidFrame) footBlank() int {
	view := d.view()
	n := 0
	for n < len(view) && strings.TrimSpace(view[len(view)-1-n]) == "" {
		n++
	}
	return n
}

var (
	noRoom = regexp.MustCompile(`no room at [0-9]+ rows`)
	// A folded section holds its first line then an ellipsis, or in its short form the ellipsis
	// alone. A week still running, as "34%…", ends in one of its own.
	foldedHeading = regexp.MustCompile(`^[A-Z][A-Z0-9-]*[A-Z]( [A-Z0-9-]+)* {2,}.*(  …( ─+ \S)?|… ─+ \S)( {2,}|$)`)
)

func (d fluidFrame) outOfView() string {
	for _, row := range d.body() {
		if row = strings.TrimSpace(row); noRoom.MatchString(row) || foldedHeading.MatchString(row) || outLine.MatchString(row) {
			return row
		}
	}
	return ""
}

var (
	laneShown = regexp.MustCompile(`^[^█▒━│]*[█▒━│ ]*[█▒][█▒━│ ]*$`)
	turnShown = regexp.MustCompile(`^ *[0-9]+ +[0-9]{1,2}:[0-9]{2} `)
	named     = regexp.MustCompile(`^ *(\S.*)$`)
	pastShown = regexp.MustCompile(`■ ■|^requests +[0-9]|^ {1,2}[A-Z][a-z]{2}(?: [0-9]{4})?  +\S|[0-9]% of use$`)
)

func (d fluidFrame) drawsWhatItsFor(view string, names []string) bool {
	account := func(row string) bool {
		m := named.FindStringSubmatch(row)
		return m != nil && slices.ContainsFunc(names, func(name string) bool { return leadsWith(m[1], name) })
	}
	switch view {
	case "Runway":
		return slices.ContainsFunc(d.body(), laneShown.MatchString)
	case sessionPage:
		return slices.ContainsFunc(d.body(), turnShown.MatchString)
	case "Overview":
		return slices.ContainsFunc(d.body(), account)
	case "Trends":
		return slices.ContainsFunc(d.body(), func(row string) bool { return account(row) || pastShown.MatchString(row) })
	}
	return true
}

const ruleGlyphs = "─━┄┅┈┉╌╍═│┃┆┊╎┬┴┼├┤╵╷╴╶"

var ruledKey = regexp.MustCompile(`─ \S( |$)`)

func (d fluidFrame) reach() int {
	most := 0
	for _, row := range d.body() {
		cells := []rune(row)
		for _, at := range ruledKey.FindAllStringIndex(row, -1) {
			cells[utf8.RuneCountInString(row[:at[0]])+2] = ' '
		}
		end := len(cells)
		for end > 0 && (cells[end-1] == ' ' || strings.ContainsRune(ruleGlyphs, cells[end-1])) {
			end--
		}
		most = max(most, end)
	}
	return most
}

var tabs = map[string][]string{
	"Overview": nil,
	"Accounts": {"Compare", "Detail", "Tokens"},
	"Projects": nil,
	"Sessions": {"Switchboard", "List"},
	"Runway":   nil,
	"Trends":   nil,
	"Log":      {"Requests", "Events"},
}

const sessionPage = "a session's page"

func viewOf(t *testing.T, m watch.Model, size watch.Size) string {
	t.Helper()
	g, err := parse(deliver(m, tea.WindowSizeMsg{Width: size.Width, Height: size.Height}).View().Content)
	if err != nil {
		t.Fatal(err)
	}
	chrome := chromeOf(size.Width)
	heading := chrome + 1
	if strings.HasPrefix(g.text()[heading], "SESSION ") {
		return sessionPage
	}
	var tab string
	for _, row := range g[:chrome-1] {
		tab = cmp.Or(tab, boldOf(row, tabNames()))
	}
	if tab == "" {
		t.Fatalf("no tab is bold in the title:\n%s", strings.Join(g.text(), "\n"))
	}
	if views := tabs[tab]; views != nil {
		return tab + " " + boldOf(g[heading], views)
	}
	return tab
}

func tabNames() []string {
	names := make([]string, 0, len(tabs))
	for name := range tabs {
		names = append(names, name)
	}
	return names
}

func boldOf(row []cell, words []string) string {
	var bold strings.Builder
	for _, c := range row {
		if c.bold {
			bold.WriteRune(c.glyph)
		} else {
			bold.WriteRune(' ')
		}
	}
	for word := range strings.FieldsSeq(bold.String()) {
		if slices.Contains(words, word) {
			return word
		}
	}
	return ""
}

func TestTheFluidSweepFindsWhatItSweepsFor(t *testing.T) {
	names := []string{"personal", "side", "work", "work-team-plan"}
	across := strings.Repeat("■", 120)
	emptyPage := []string{"● healthy · no accounts", "", "  Acme has no accounts, so a session started in ~/Code/acme doesn't start.", "", "", ""}
	for _, tt := range []struct {
		name      string
		view      string
		rows      []string
		emptyPool bool
		excused   []string
		want      []fluidRule
	}{
		{name: "a view across the width", view: "Log Requests", rows: []string{"LOG", "", across}},
		{
			name: "a name cut with more blank cells than the cut took", view: "Log Requests",
			rows: []string{"LOG", "", across, "14:40  d28c  work-tea…"}, want: []fluidRule{cutWithRoom},
		},
		{
			name: "a name cut with room as the design draws it", view: "Log Requests",
			rows: []string{"LOG", "", across, "14:40  d28c  work-tea…"}, excused: []string{"work-tea…"},
		},
		{
			name: "a name cut with room beside one the design draws", view: "Log Requests",
			rows: []string{"LOG", "", across, "14:40  d28c  work-tea…  perso…"}, excused: []string{"work-tea…"}, want: []fluidRule{cutWithRoom},
		},
		{
			name: "a name cut with room, where the design draws another", view: "Log Requests",
			rows: []string{"LOG", "", across, "14:40  d28c  work-te…"}, excused: []string{"work-tea…"}, want: []fluidRule{cutWithRoom},
		},
		{
			name: "a name cut with no more blank cells than the cut took", view: "Log Requests",
			rows: []string{"LOG", "", across, "work-tea…" + strings.Repeat(" ", 104) + "x     "},
		},
		{name: "a word cut to a letter", view: "Log Requests", rows: []string{"LOG", "", across, "runs out at its p…"}},
		{name: "a turn still running", view: "Log Requests", rows: []string{"LOG", "", across, "13 14:40   3m…   6 req"}},
		{
			name: "no room at the frame's height over blank rows", view: "Log Requests",
			rows: []string{"LOG", across, "SESSIONS   6 running   no room at 13 rows ── s", "", "", ""}, want: []fluidRule{foldWithRowsSpare},
		},
		{
			name: "no room at the frame's height over two blank rows", view: "Log Requests",
			rows: []string{"LOG", across, "SESSIONS   6 running   no room at 13 rows ── s", "", ""},
		},
		{
			name: "a section folded to its heading over blank rows", view: "Log Requests",
			rows: []string{"LOG", across, "COMING UP   16:30  personal's 5-hour resets  …", "", "", ""}, want: []fluidRule{foldWithRowsSpare},
		},
		{
			name: "a section folded and ruled over blank rows", view: "Log Requests",
			rows: []string{"LOG", across, "COMING UP   16:30  personal's 5-hour resets… ── c", "", "", ""}, want: []fluidRule{foldWithRowsSpare},
		},
		{
			name: "more below over blank rows", view: "Log Requests",
			rows: []string{"LOG", across, "▼ 5 more below · j/k", "", "", ""}, want: []fluidRule{foldWithRowsSpare},
		},
		{name: "a week still running over blank rows", view: "Log Requests", rows: []string{"LOG", across, "WEEKS       74%   73%   59%…", "", "", ""}},
		{name: "Runway with a lane", view: "Runway", rows: []string{"RUNWAY", "", "work          ━" + strings.Repeat("█", 105)}},
		{name: "Runway without a lane", view: "Runway", rows: []string{"RUNWAY", "", across, "", "", ""}, want: []fluidRule{nothingDrawn}},
		{name: "Runway without a lane in five rows of view", view: "Runway", rows: []string{"RUNWAY", "", across, "", ""}},
		{name: "a session's page with a turn", view: sessionPage, rows: []string{"SESSION  d28c", across, "13 14:40   3m…   6 req"}},
		{name: "a session's page without a turn", view: sessionPage, rows: []string{"SESSION  d28c", across, "", "", "", ""}, want: []fluidRule{nothingDrawn}},
		{
			name: "a session's page loading", view: sessionPage,
			rows: []string{"SESSION  d28c  switchboard  loading…", "", "", "", "", ""},
		},
		{name: "the Overview with an account", view: "Overview", rows: []string{"USAGE", across, " personal ◆   ┃   66%"}},
		{name: "the Overview with an account cut", view: "Overview", rows: []string{"USAGE", " work-team-…" + strings.Repeat(" ", 105) + "34%"}},
		{name: "the Overview without an account", view: "Overview", rows: []string{"USAGE", across, "WEEK", "", "", ""}, want: []fluidRule{nothingDrawn}},
		{name: "Trends with an account", view: "Trends", rows: []string{"WEEK", across, "work ◆", "", "", ""}},
		{name: "Trends with a family's strip", view: "Trends", rows: []string{"MODELS BY DAY", across, "● Opus" + strings.Repeat(" ", 36) + "55% of use", "", "", ""}},
		{name: "Trends with a month", view: "Trends", rows: []string{"BY MONTH", across, " Oct 2025   $1,180    2.0×", "", "", ""}},
		{name: "Trends with YEAR's days", view: "Trends", rows: []string{"YEAR", across, "M   ■ ■ ■ ■", "", "", ""}},
		{name: "Trends with YEAR's totals", view: "Trends", rows: []string{"LAST 12 MONTHS", across, "requests     212,885", "", "", ""}},
		{name: "Trends with nothing under its heading", view: "Trends", rows: []string{"YEAR", across, "", "", "", ""}, want: []fluidRule{nothingDrawn}},
		{name: "the empty pool's page", view: "Overview", rows: emptyPage, emptyPool: true},
		{name: "the empty pool's words where its pool isn't empty", view: "Overview", rows: emptyPage, want: []fluidRule{nothingDrawn, wastedThird}},
		{
			name: "the empty pool's page folded over blank rows", view: "Overview",
			rows: []string{"● healthy · no accounts", "▼ 2 more below · j/k", "", "", ""}, emptyPool: true, want: []fluidRule{foldWithRowsSpare},
		},
		{
			name: "the empty pool's page cutting a name with room", view: "Overview",
			rows: []string{"● healthy · no accounts", "", "  Move work-tea… in"}, emptyPool: true, want: []fluidRule{cutWithRoom},
		},
		{
			name: "content short of two thirds, but for a rule and its key", view: "Log Requests",
			rows: []string{"LOG", strings.Repeat("■", 79), "ROUTING   auto " + strings.Repeat("─", 103) + " r", strings.Repeat("┄", 120)},
			want: []fluidRule{wastedThird},
		},
		{name: "content at two thirds", view: "Log Requests", rows: []string{"LOG", strings.Repeat("■", 80)}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var got []fluidRule
			d := sweptView(120, tt.rows...)
			d.emptyPool = tt.emptyPool
			for _, b := range d.breaks(tt.view, names, tt.excused) {
				got = append(got, b.rule)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("breaks %q, want %q", got, tt.want)
			}
		})
	}
}

func sweptView(width int, view ...string) fluidFrame {
	chrome := chromeOf(width)
	rows := slices.Concat(make([]string, chrome+1), view, []string{"tab views   q quit"})
	return fluidFrame{size: watch.Size{Width: width, Height: len(rows)}, rows: rows, chrome: chrome}
}

func TestAKnownBreakPassesWhereItBreaksAndFailsWhereItsCleared(t *testing.T) {
	known := []known{
		{byDesign: "3 rows, short of LATELY's least", rule: foldWithRowsSpare, sizes: []string{"138x15"}, fixtures: []string{"runway-week-160", "runway-phone-52"}},
		{byDesign: "4 rows, short of ROUTING's least", rule: foldWithRowsSpare, sizes: []string{"138x30"}, fixtures: []string{"runway-week-160"}},
		{byDesign: "work at its most", cuts: []string{"work-tea…"}, rule: cutWithRoom, sizes: []string{"138x30"}, fixtures: []string{"runway-week-160"}},
		{byDesign: "2 rows, short of SESSIONS' least", rule: foldWithRowsSpare, sizes: []string{"73x61"}, fixtures: []string{"runway-phone-52"}},
	}
	cut, fold, none := fluidBreak{rule: cutWithRoom}, fluidBreak{rule: foldWithRowsSpare}, fluidBreak{rule: nothingDrawn}
	for _, tt := range []struct {
		name, fixture, at string
		breaks            []fluidBreak
		unknown           []fluidBreak
		cleared           []fluidRule
	}{
		{name: "breaking what's known", fixture: "runway-phone-52", at: "138x15", breaks: []fluidBreak{fold}},
		{name: "breaking what's known and more", fixture: "runway-week-160", at: "138x30", breaks: []fluidBreak{cut, fold}, unknown: []fluidBreak{cut}},
		{name: "breaking what's known elsewhere", fixture: "runway-phone-52", at: "138x30", breaks: []fluidBreak{fold}, unknown: []fluidBreak{fold}},
		{name: "breaking another rule than what's known", fixture: "runway-phone-52", at: "138x15", breaks: []fluidBreak{none}, unknown: []fluidBreak{none}, cleared: []fluidRule{foldWithRowsSpare}},
		{name: "no longer breaking what's known", fixture: "runway-week-160", at: "138x15", cleared: []fluidRule{foldWithRowsSpare}},
		{name: "breaking nothing, with nothing known", fixture: "runway-week-160", at: "73x61"},
		{name: "folding as the design leaves it", fixture: "runway-phone-52", at: "73x61", breaks: []fluidBreak{fold}},
		{name: "no longer folding as the design leaves it", fixture: "runway-phone-52", at: "73x61", cleared: []fluidRule{foldWithRowsSpare}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			unknown, cleared := judged(tt.breaks, brokenAt(known, tt.fixture, tt.at))
			if !slices.Equal(unknown, tt.unknown) || !slices.Equal(cleared, tt.cleared) {
				t.Errorf("judged %v unknown and %q cleared, want %v and %q", unknown, cleared, tt.unknown, tt.cleared)
			}
		})
	}
}

func TestADesignedCutPassesWhereItsDrawnAndFailsWhereItsNot(t *testing.T) {
	designed := known{byDesign: "names at their most", cuts: []string{"work-tea…", "perso…"}, rule: cutWithRoom, sizes: []string{"138x30"}, fixtures: []string{"log-requests-160"}}
	known := []known{designed, {byDesign: "2 rows left", rule: foldWithRowsSpare, sizes: []string{"138x30"}, fixtures: []string{"log-requests-160"}}}
	drawn := func(cuts ...string) []fluidCut {
		var drawn []fluidCut
		for _, c := range cuts {
			drawn = append(drawn, fluidCut{cut: c})
		}
		return drawn
	}
	for _, tt := range []struct {
		name, at string
		drawn    []fluidCut
		excused  []string
		cleared  int
	}{
		{name: "both drawn", at: "138x30", drawn: drawn("perso…", "work-tea…"), excused: designed.cuts},
		{name: "one drawn", at: "138x30", drawn: drawn("work-tea…", "side…"), excused: designed.cuts},
		{name: "neither drawn", at: "138x30", drawn: drawn("side…"), excused: designed.cuts, cleared: 1},
		{name: "at a size it names none", at: "73x61", drawn: drawn("work-tea…")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			at := designedAt(known, "log-requests-160", tt.at)
			if got, cleared := cutsOf(at), undrawn(at, tt.drawn); !slices.Equal(got, tt.excused) || len(cleared) != tt.cleared {
				t.Errorf("excused %q and %d cleared, want %q and %d", got, len(cleared), tt.excused, tt.cleared)
			}
		})
	}
}

func TestAKnownBreakIsDrawnByDesign(t *testing.T) {
	cuts := []string{"work-tea…"}
	for _, tt := range []struct {
		name string
		k    known
		want bool
	}{
		{name: "the design's cuts", k: known{byDesign: "at its most", cuts: cuts, rule: cutWithRoom}, want: true},
		{name: "cuts, unsaid", k: known{cuts: cuts, rule: cutWithRoom}},
		{name: "the design's, without cuts", k: known{byDesign: "at its most", rule: cutWithRoom}},
		{name: "the design's, of another rule", k: known{byDesign: "at its most", cuts: cuts, rule: nothingDrawn}},
		{name: "the design's fold", k: known{byDesign: "2 rows left", rule: foldWithRowsSpare}, want: true},
		{name: "a fold, unsaid", k: known{rule: foldWithRowsSpare}},
		{name: "the design's fold, with cuts", k: known{byDesign: "2 rows left", cuts: cuts, rule: foldWithRowsSpare}},
		{name: "the design's, of another rule, without cuts", k: known{byDesign: "at its most", rule: nothingDrawn}},
		{name: "neither", k: known{rule: nothingDrawn}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.k.drawnByDesign(); got != tt.want {
				t.Errorf("drawnByDesign = %t, want %t", got, tt.want)
			}
		})
	}
}
