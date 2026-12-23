package dashboard

import (
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/theme"
	"github.com/leeovery/switchboard/internal/views"
)

// GraphsSection is a section of the Trends tab, once called Graphs.
type GraphsSection int

const (
	GraphsWeek GraphsSection = iota
	GraphsPool
	GraphsGlance
	GraphsWhen
	GraphsYear
	GraphsMonths
	GraphsModels
)

var graphsSections = sectionList{
	words: []sectionWording{
		GraphsWeek:   {key: "w", word: "week", heading: "WEEK", name: "week"},
		GraphsPool:   {key: "o", word: "pool", heading: "POOL", name: "pool"},
		GraphsGlance: {key: "g", word: "glance", heading: "GLANCE", name: "glance"},
		GraphsWhen:   {key: "h", word: "when", heading: "WHEN YOU WORK", name: "when"},
		GraphsYear:   {key: "y", word: "year", heading: "YEAR", name: "year"},
		GraphsMonths: {key: "m", word: "months", heading: "BY MONTH", name: "months"},
		GraphsModels: {key: "d", word: "models", heading: "MODELS BY DAY", name: "models"},
	},
	first: 1 << GraphsWeek,
}

func (GraphsSection) list() sectionList { return graphsSections }

func EveryGraphsSection() []GraphsSection {
	return everyOf[GraphsSection]()
}

func GraphsSectionKeyed(key string) (GraphsSection, bool) {
	return keyedOf[GraphsSection](key)
}

func (s GraphsSection) Key() string {
	return wordingOf(s).key
}

func (s GraphsSection) Word() string {
	return wordingOf(s).word
}

func (s GraphsSection) heading() string {
	return wordingOf(s).heading
}

// The zero value shows the sections shown at first.
type GraphsSections = shown[GraphsSection]

func GraphsSectionsNamed(names []string) GraphsSections {
	return shownNamed[GraphsSection](names)
}

// GraphsKept reads the kept sections of Trends. It reports true if the kept tab was History, which
// Trends replaced: YEAR is then shown too, for the watch to keep so.
func GraphsKept(kept theme.Prefs) (GraphsSections, bool) {
	sections := GraphsSectionsNamed(kept.GraphsTab.Sections)
	if View(kept.Tab) != historyView {
		return sections, false
	}
	if !sections.Has(GraphsYear) {
		sections = sections.Toggled(GraphsYear)
	}
	return sections, true
}

const GraphsWindow = views.RunwayWeek

// GLANCE needs the week's lanes too, to place its ✕.
func GraphsWindows(sections GraphsSections) []views.RunwayWindow {
	if sections.Has(GraphsWeek) || sections.Has(GraphsGlance) {
		return []views.RunwayWindow{GraphsWindow}
	}
	return nil
}

// GraphsShown is what Trends shows. Hours, Year and Days are nil until the watch builds them from
// the ledger's days, and Hours while WHEN YOU WORK is hidden. Pool and Spans are as last built,
// held while their sections hide.
type GraphsShown struct {
	Sections GraphsSections
	Accounts config.Accounts
	Hours    *views.HoursPage
	Lanes    map[views.RunwayWindow]WindowLanes
	Pool     views.PoolStack
	Spans    map[views.RunwayWindow]views.PoolSpan
	Split    views.YearAsk
	Year     *views.YearPage
	Days     *views.DaysPage
	Read     bool
}

func graphsNamed(m status.Moment, configured config.Accounts) ([]status.AccountNow, []accountName) {
	accounts := m.Configured(configured)
	return accounts, namesAt(accounts)
}

// pooled counts the configured accounts, whatever a pin leaves in the pool.
func pooled(accounts config.Accounts) bool {
	return len(accounts) > 1
}

func (f Frame) graphsTab(c *canvas, doc status.Document, now time.Time, top int) {
	if f.Graphs.Sections.none() {
		view := newCanvas(f.Width, f.viewRows())
		everythingHidden(view, f.Width, f.Graphs.Sections.Toggles())
		c.paste(view, 0, top, view.height())
		return
	}
	laid := f.graphsLaid()
	whole := newCanvas(f.Width, laid.rows)
	f.graphsDrawn(whole, f.Moment(doc, now), laid)
	laid.paged().paste(c, whole, top, f.Scroll, f.Width)
	for i, l := range laid.legend {
		c.line(0, top+laid.room+i, l)
	}
}

func (f Frame) graphsDrawn(c *canvas, m status.Moment, laid graphsLaid) {
	for i, s := range laid.sections {
		headSection(c, s.head(), s.section.heading(), s.section.Key(), func(cells int) line { return f.graphsSays(s.section, i == 0, cells) })
		switch s.section {
		case GraphsWeek:
			f.burnCards(c, m, laid, s)
		case GraphsPool:
			f.poolDrawn(c, m.Now, laid, s)
		case GraphsGlance:
			f.glanceDrawn(c, m, laid, s)
		case GraphsWhen:
			f.whenDrawn(c, s)
		default:
			f.pastDrawn(c, s)
		}
	}
	if laid.poolLine >= 0 {
		c.line(0, laid.poolLine, f.poolLine(m, f.Width))
	}
}

func (f Frame) graphsSays(s GraphsSection, first bool, cells int) line {
	switch {
	case first && f.Loading:
		return line{{loadingWord, dimInk}}.fit(cells)
	case s == GraphsWhen && f.Graphs.Hours != nil && f.Graphs.Hours.Description != "":
		return line{{f.Graphs.Hours.Description, faintInk}}.fit(cells)
	}
	return f.pastSays(s, cells)
}

var graphsOut = outForm{above: " above", below: " below", gap: " · ", inks: subtleOut}

func (f Frame) graphsState(c *canvas) {
	if f.Graphs.Sections.none() {
		return
	}
	paged := f.graphsLaid().paged()
	from, to := paged.shown(f.Scroll)
	c.line(0, f.stateRow(), outOfView(from, paged.content-to, f.Width, graphsOut))
}

func (f Frame) graphsScrolling() func(offset int) Scrolling {
	if f.Graphs.Sections.none() {
		return func(int) Scrolling { return Scrolling{} }
	}
	return f.graphsLaid().paged().scrolling
}

func (f Frame) graphsTargets() []Target {
	if f.Graphs.Sections.none() {
		return nil
	}
	laid := f.graphsLaid()
	paged := laid.paged()
	from, _ := paged.shown(f.Scroll)
	var targets []Target
	for _, s := range laid.sections {
		if paged.shows(f.Scroll, s.at) {
			head := s.head()
			targets = append(targets, Target{X: head.x, Y: f.top() + head.y - from, Width: head.width, On: OnPress, Key: s.section.Key()})
		}
	}
	return targets
}
