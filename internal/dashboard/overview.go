package dashboard

import (
	"math"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/leeovery/switchboard/internal/dashboard/flex"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

type Section int

const (
	SectionUsage Section = iota
	SectionRouting
	SectionSessions
	SectionComing
	SectionLately
)

const sectionCount = int(SectionLately) + 1

var overviewSections = sectionList{
	words: []sectionWording{
		SectionUsage:    {key: "u", word: "usage", heading: "USAGE", name: "usage"},
		SectionRouting:  {key: "r", word: "routing", heading: "ROUTING", name: "routing"},
		SectionSessions: {key: "s", word: "sessions", heading: "SESSIONS", name: "sessions"},
		SectionComing:   {key: "c", word: "coming up", heading: "COMING UP", name: "coming"},
		SectionLately:   {key: "l", word: "lately", heading: "LATELY", name: "lately"},
	},
	first: 1<<SectionUsage | 1<<SectionRouting | 1<<SectionComing | 1<<SectionLately,
}

func (Section) list() sectionList { return overviewSections }

func EverySection() []Section {
	return everyOf[Section]()
}

func SectionKeyed(key string) (Section, bool) {
	return keyedOf[Section](key)
}

func (s Section) Key() string {
	return wordingOf(s).key
}

func (s Section) Word() string {
	return wordingOf(s).word
}

func (s Section) heading() string {
	return wordingOf(s).heading
}

// The zero value shows the sections shown at first.
type Sections = shown[Section]

func SectionsNamed(names []string) Sections {
	return shownNamed[Section](names)
}

func (s Section) lists() bool {
	return s == SectionComing || s == SectionLately
}

type bounds struct {
	x, y, width, rows int
}

func (b bounds) holds(x, y int) bool {
	return b.x <= x && x < b.x+b.width && b.y <= y && y < b.y+b.rows
}

func (b bounds) and(o bounds) bounds {
	x, y := max(b.x, o.x), max(b.y, o.y)
	return bounds{x: x, y: y, width: max(min(b.x+b.width, o.x+o.width)-x, 0), rows: max(min(b.y+b.rows, o.y+o.rows)-y, 0)}
}

const sectionHead = 2

type section struct {
	Section
	// most is unused by a section that lists lines: see mostRows.
	least, most int
	between     []int
	leaner      []int
	accounts    func(given giving, rows int) int
	leaned      func(given giving) section
	// 0 means sectionHead.
	heads int
	// 0 where none can be.
	aside int
	// Costly: only a fresh layout or a folded heading asks.
	lines        func() int
	readIn       int
	description  headingWords
	keyed        bool
	draw         func(c *canvas, body bounds)
	ownNameStart func(body bounds) int
	drawNamed    func(c *canvas, body bounds, at int)
	folded       headingWords
	targets      func(body bounds) []Target
	scrolling    func(rows, offset int) Scrolling
	scrollForm   func(rows int) usageForm
	order        []views.RunningRow
	steady       func(kept []views.RunningRow) section
}

func (s section) mostRows() int {
	if s.lists() {
		return linesRows(s.lines())
	}
	return s.most
}

type viewsBuilt struct {
	at       *status.HeldMoment
	sections func() []section
	accounts func() accountsForm
	pastOf   pastKey
	past     func() pastLaid
}

// Built is the frame building the Overview's sections and Accounts' form of doc at now once, shared
// by every look at them after. A copy whose Layout, KeyLine, Brightened, Card or View change still
// draws them right; one changed otherwise draws them as built.
func (f Frame) Built(doc status.Document, now time.Time) Frame {
	f = f.At(doc, now)
	of := f
	f.built = &viewsBuilt{
		at:       f.held,
		sections: sync.OnceValue(func() []section { return of.buildSections(doc, now) }),
		accounts: sync.OnceValue(func() accountsForm { return of.buildAccountsForm(doc, now) }),
		pastOf:   of.pastKey(),
		past:     sync.OnceValue(of.layPast),
	}
	return f
}

func (f Frame) sectionsOf(doc status.Document, now time.Time) []section {
	if f.built != nil && f.built.at.Of(doc, now, f.Policy) {
		return f.built.sections()
	}
	return f.buildSections(doc, now)
}

func (f Frame) buildSections(doc status.Document, now time.Time) []section {
	f = f.At(doc, now).holdRunning(doc, now)
	builds := [...]func(status.Document, time.Time) section{
		SectionUsage:    f.usageSection,
		SectionRouting:  f.routingSection,
		SectionSessions: f.sessionsSection,
		SectionComing:   f.comingSection,
		SectionLately:   f.latelySection,
	}
	var shown []section
	for _, s := range EverySection() {
		if f.Sections.Has(s) {
			shown = append(shown, builds[s](doc, now))
		}
	}
	return shown
}

type planned struct {
	section
	head bounds
	fold bool
	body bounds
}

var foldOrder = [][]Section{{SectionUsage}, {SectionSessions}, {SectionComing, SectionLately}, {SectionRouting}}

var forms = []Section{SectionSessions, SectionUsage, SectionRouting}

type unit struct {
	sections    []section
	least, rows int
	fold        bool
	lean        giving
}

func (u *unit) join(s section) {
	u.sections = append(u.sections, s)
	u.least = max(u.least, s.least)
}

func (u unit) most() int {
	most := 0
	for _, s := range u.sections {
		most = max(most, s.mostRows())
	}
	return most
}

func (u unit) ledBy(sections ...Section) bool {
	return slices.Contains(sections, u.sections[0].Section)
}

func (u *unit) giveWay() {
	if !u.ledBy(SectionUsage) {
		u.fold = true
		return
	}
	u.leanTo(givenApart)
}

func (u *unit) leanTo(given giving) {
	switch s := u.sections[0]; {
	case given == givenNone:
		u.rows, u.lean = u.least, givenNone
	case int(given) <= len(s.leaner):
		u.rows, u.lean = s.rowsAt(given), given
	}
}

// The step, the least far of those that tie, at which USAGE shows the most accounts and its key
// still shows. A key scrolled out of view says nothing, so giving it way loses nothing.
func (u unit) showsMost(rows int) giving {
	s := u.sections[0]
	if s.accounts == nil {
		return givenNone
	}
	last, most := giving(len(s.leaner)), 0
	for given := givenNone; given <= last; given++ {
		most = max(most, s.accounts(given, rows))
	}
	for given := range last {
		if s.keyShows(given, rows) && s.accounts(given, rows) == most {
			return given
		}
	}
	return last
}

func (s section) rowsAt(given giving) int {
	if given == givenNone {
		return s.least
	}
	return s.leaner[given-1]
}

func (s section) keyShows(given giving, rows int) bool {
	if given >= givenKey || len(s.leaner) < int(givenKey) {
		return true
	}
	return s.rowsAt(given) <= rows
}

func (u unit) apart() bool {
	return u.ledBy(SectionUsage) && u.lean > givenNone
}

func (u unit) opensShort() bool {
	return u.fold && u.ledBy(SectionComing, SectionLately) && len(u.sections[0].leaner) > 0
}

func (u unit) gaveWay() bool {
	return u.fold || u.apart()
}

func (u *unit) regain() {
	u.fold = false
	u.leanTo(givenNone)
}

func (u unit) formed() []section {
	formed := slices.Clone(u.sections)
	for i, s := range formed {
		if s.leaned != nil && u.lean > givenNone {
			formed[i] = s.leaned(u.lean)
		}
	}
	return formed
}

func (s section) headRows() int {
	if s.heads > 0 {
		return s.heads
	}
	return sectionHead
}

func (u unit) taken() int {
	if u.fold {
		return 1
	}
	return u.rows
}

func blankBetween(before, after unit) bool {
	return !before.fold || !after.fold
}

func layUnits(units []unit, room int) (spans []flex.Span, taken int, fits bool) {
	parts := make([]flex.Part, len(units))
	for i, u := range units {
		parts[i] = flex.Part{Least: u.taken(), Natural: u.taken()}
		if i > 0 && blankBetween(units[i-1], u) {
			parts[i].Gap = 1
		}
	}
	spans, fits = flex.Lay(room, parts...)
	if len(spans) > 0 {
		last := spans[len(spans)-1]
		taken = last.At + last.Size
	}
	return spans, taken, fits
}

func unitsFit(units []unit, room int) bool {
	_, _, fits := layUnits(units, room)
	return fits
}

func (f Frame) unitsOf(sections []section) []unit {
	var units []unit
	for _, s := range sections {
		i, joins := f.joins(units, s)
		switch {
		case joins:
			units[i].join(s)
		case s.least > 0:
			units = append(units, unit{sections: []section{s}, least: s.least})
		}
	}
	return units
}

func (f Frame) joins(units []unit, s section) (int, bool) {
	if s.least == 0 {
		i := slices.IndexFunc(units, func(u unit) bool { return u.sections[0].aside > 0 })
		return i, i >= 0
	}
	last := len(units) - 1
	return last, s.lists() && last >= 0 && units[last].sections[0].lists() && f.listsBeside(units[last].sections[0], s)
}

func (f Frame) listsBeside(coming, lately section) bool {
	return coming.readIn <= comingWidth(f.Width) && lately.readIn <= f.Width-latelyAt(f.Width)
}

// Each unit starts at its least. Where they don't fit, USAGE's blank rows give way and then
// sections fold, in foldOrder; what then fits takes back what it gave; failing that, USAGE scrolls.
// Spare rows go to the fuller forms, then to the lists, and folded lists open in any rows still
// blank.
func allot(units []unit, room int) []unit {
	fresh := slices.Clone(units)
	arrange(units, room)
	if _, taken, fits := layUnits(units, room); fits {
		grow(units, room-taken, blankRowsWait(fresh, units, room))
	} else {
		squeeze(units, taken-room)
	}
	shorten(units, room)
	return units
}

func shorten(units []unit, room int) {
	for i := range units {
		if !units[i].opensShort() {
			continue
		}
		folded := units[i]
		units[i].fold = false
		units[i].leanTo(givenShort)
		if !unitsFit(units, room) {
			units[i] = folded
		}
	}
}

func arrange(units []unit, room int) {
	for i := range units {
		units[i].rows = units[i].least
	}
	unfold(units, room, fold(units, room))
}

func blankRowsWait(fresh, arranged []unit, room int) bool {
	if !blankRowsGivenWay(arranged) {
		return false
	}
	for taller := room + 1; ; taller++ {
		units := slices.Clone(fresh)
		arrange(units, taller)
		if !slices.EqualFunc(units, arranged, func(u, a unit) bool { return u.fold == a.fold }) {
			return false
		}
		if !blankRowsGivenWay(units) {
			return true
		}
	}
}

func blankRowsGivenWay(units []unit) bool {
	return slices.ContainsFunc(units, unit.apart)
}

func fold(units []unit, room int) [][]Section {
	var folded [][]Section
	for _, group := range foldOrder {
		if unitsFit(units, room) {
			break
		}
		folded = append(folded, group)
		for i := range units {
			if units[i].ledBy(group...) {
				units[i].giveWay()
			}
		}
	}
	return folded
}

func unfold(units []unit, room int, folded [][]Section) {
	for _, group := range slices.Backward(folded) {
		for i := range units {
			if units[i].gaveWay() && units[i].ledBy(group...) {
				units[i].regain()
				if !keeps(units, i, room) {
					units[i].giveWay()
				}
			}
		}
	}
}

// USAGE takes its blank rows back though it doesn't fit, when no other section is open: squeeze
// settles it.
func keeps(units []unit, i, room int) bool {
	if unitsFit(units, room) {
		return true
	}
	return units[i].ledBy(SectionUsage) && !slices.ContainsFunc(units, func(u unit) bool { return !u.fold && !u.ledBy(SectionUsage) })
}

func squeeze(units []unit, over int) {
	i := slices.IndexFunc(units, func(u unit) bool { return u.ledBy(SectionUsage) })
	if i < 0 {
		return
	}
	u := &units[i]
	left := max(u.rows-over, sectionHead)
	u.leanTo(u.showsMost(left))
	u.rows = min(u.rows, left)
}

// A form switches on once down the height: forms go on a spare row at a time, and none off, so a
// row more keeps every form a row less had. held means USAGE's blank rows come back a few rows
// taller, which would turn a form off, so none goes on.
func grow(units []unit, spare int, held bool) {
	used := 0
	if !held {
		for free := range spare + 1 {
			for _, form := range forms {
				for i := range units {
					if !units[i].fold && units[i].ledBy(form) {
						used += units[i].switchOn(free - used)
					}
				}
			}
		}
	}
	var lists []*unit
	for i := range units {
		if !units[i].fold && units[i].ledBy(SectionComing, SectionLately) {
			lists = append(lists, &units[i])
		}
	}
	rowByRow(lists, spare-used)
}

func (u *unit) switchOn(free int) int {
	to := u.rows
	for _, step := range wholeSteps(*u) {
		if step > to && step-u.rows <= free {
			to = step
		}
	}
	took := to - u.rows
	u.rows = to
	return took
}

func wholeSteps(u unit) []int {
	var steps []int
	for _, s := range u.sections {
		steps = append(steps, s.between...)
	}
	return append(steps, u.most())
}

func rowByRow(units []*unit, spare int) int {
	for grew := true; grew && spare > 0; {
		grew = false
		for _, u := range units {
			if u.rows < u.most() && spare > 0 {
				u.rows, spare, grew = u.rows+1, spare-1, true
			}
		}
	}
	return spare
}

func (f Frame) place(units []unit, top int) []planned {
	var laid []planned
	spans, _, _ := layUnits(units, f.viewRows())
	for i, u := range units {
		y := top + spans[i].At
		formed := u.formed()
		heads := formed[0].headRows()
		for j, s := range formed {
			head, body := f.columns(u, j)
			head.y, head.rows = y, 1
			p := planned{section: s, head: head, fold: u.fold}
			if !u.fold {
				body.y, body.rows = y+heads, u.rows-heads
				p.body = body
			}
			laid = append(laid, p)
		}
	}
	return laid
}

func (f Frame) columns(u unit, j int) (head, body bounds) {
	whole := bounds{width: f.Width}
	aside := u.sections[0].aside
	switch {
	case len(u.sections) == 1:
		return whole, whole
	case aside > 0 && j == 0:
		return bounds{width: aside - headingGap}, whole
	case aside > 0:
		beside := bounds{x: aside, width: f.Width - aside}
		return beside, beside
	case j == 0:
		coming := bounds{width: comingWidth(f.Width)}
		return coming, coming
	}
	at := latelyAt(f.Width)
	lately := bounds{x: at, width: f.Width - at}
	return lately, lately
}

func comingWidth(width int) int {
	return int(math.Round(float64(width) * 0.45))
}

func latelyAt(width int) int {
	return width/2 + 2
}

// Layout is the Overview's layout as made. The watch keeps it from look to look, so it changes only
// on a key, a resize or a section changing shape, never as sessions and lines come. The zero Layout
// lays out afresh.
type Layout struct {
	made     layoutFor
	allotted [sectionCount]allotment
	running  []views.RunningRow
	usage    usageForm
}

type layoutFor struct {
	width, height int
	sections      Sections
	by            By
	shapes        [sectionCount]shape
}

type shape struct {
	least, most int
}

type allotment struct {
	rows int
	fold bool
	lean giving
}

func (s Section) fills() bool {
	return s == SectionSessions || s.lists()
}

func (f Frame) LayoutOf(doc status.Document, now time.Time) Layout {
	if f.Shown() != Overview {
		return Layout{}
	}
	f = f.At(doc, now)
	units := f.unitsOf(f.sectionsOf(doc, now))
	made := f.layoutFor(units)
	if f.keeps(made) {
		return f.Layout
	}
	units = allot(units, f.viewRows())
	l := Layout{made: made, usage: f.usageFormOf(units)}
	for _, u := range units {
		l.allotted[u.sections[0].Section] = allotment{rows: u.rows, fold: u.fold, lean: u.lean}
		for _, s := range u.sections {
			if s.steady != nil {
				l.running = s.order
			}
		}
	}
	return l
}

func (f Frame) layoutFor(units []unit) layoutFor {
	made := layoutFor{width: f.Width, height: f.Height, sections: f.Sections, by: f.By}
	for _, u := range units {
		for _, s := range u.sections {
			if !s.fills() {
				made.shapes[s.Section] = shape{least: s.least, most: s.mostRows()}
			}
		}
	}
	return made
}

func (f Frame) keeps(made layoutFor) bool {
	return f.Layout.made != (layoutFor{}) && f.Layout.made == made
}

func (f Frame) allotted(doc status.Document, now time.Time) []unit {
	units := f.unitsOf(f.sectionsOf(doc, now))
	if f.keeps(f.layoutFor(units)) {
		return f.Layout.give(units)
	}
	return allot(units, f.viewRows())
}

func (l Layout) give(units []unit) []unit {
	for i := range units {
		a := l.allotted[units[i].sections[0].Section]
		units[i].rows, units[i].fold, units[i].lean = a.rows, a.fold, a.lean
		for j, s := range units[i].sections {
			if s.steady != nil {
				units[i].sections[j] = s.steady(l.running)
			}
		}
	}
	return units
}

func (f Frame) laidOut(doc status.Document, now time.Time, top int) []planned {
	return f.place(f.allotted(doc, now), top)
}

func (f Frame) overview(c *canvas, doc status.Document, now time.Time, top int) {
	view := f.overviewDrawn(doc, now)
	c.paste(view, 0, top, view.height())
}

// The traces are painted once every section is drawn, as they share a scale.
func (f Frame) overviewDrawn(doc status.Document, now time.Time) *canvas {
	view := holdingTraces(newCanvas(f.Width, f.viewRows()))
	if f.Sections.none() {
		everythingHidden(view, f.Width, f.Sections.Toggles())
	}
	f.drawSections(view, f.laidOut(doc, now, 0))
	f.paintTraces(view)
	return view
}

func (f Frame) drawSections(c *canvas, laid []planned) {
	at := pageNamesAt(laid)
	for _, p := range laid {
		f.sectionHeading(c, p)
		switch {
		case p.fold:
		case p.drawNamed != nil:
			p.drawNamed(c.within(p.body), p.body, at)
		default:
			p.draw(c.within(p.body), p.body)
		}
	}
}

// A section folded counts as it would draw, so the names hold still as the frame's height folds and
// unfolds it.
func pageNamesAt(laid []planned) int {
	at := 0
	for _, p := range laid {
		if p.ownNameStart != nil {
			at = max(at, p.ownNameStart(p.body))
		}
	}
	return at
}

func (s section) namedFrom(own func(body bounds) int, draw func(c *canvas, body bounds, at int)) section {
	s.ownNameStart, s.drawNamed = own, draw
	s.draw = func(c *canvas, body bounds) { draw(c, body, own(body)) }
	return s
}

const leastRule = 1

func (f Frame) sectionHeading(c *canvas, p planned) {
	headSection(c, p.head, p.heading(), p.Key(), func(cells int) line { return p.fitted(f.says(p, cells), cells) })
}

func headSection(c *canvas, h bounds, name, key string, says headingWords) {
	last := h.x + h.width - 1
	x := c.line(h.x, h.y, line{{name, headingInk}})
	ruled, at := x+ruleGap, x+headingGap
	if said := says(last - at - leastRule - 2); len(said) > 0 {
		ruled = c.line(at, h.y, said) + 1
	}
	c.text(ruled, h.y, rule(last-1-ruled), borderInk)
	c.text(last, h.y, key, keyInk)
}

func (p planned) fitted(says line, width int) line {
	if p.keyed && !p.fold {
		return says.fitItems(width)
	}
	return says.fit(width)
}

func (f Frame) says(p planned, cells int) line {
	if !p.fold {
		return saying(p.description, cells)
	}
	switch {
	case p.lists() && p.lines() > 1:
		more := line{{"  " + moreMark.text, moreMark.ink}}
		return slices.Concat(saying(p.folded, cells-more.width()), more)
	case p.lists():
		return saying(p.folded, cells)
	}
	noRoom := f.noRoom()
	holds := saying(p.folded, cells-headingGap-noRoom.width())
	if len(holds) == 0 {
		return noRoom
	}
	return slices.Concat(holds, line{spaces(headingGap)}, noRoom)
}

var moreMark = span{prose.Ellipsis, dimInk}

func (f Frame) noRoom() line {
	return line{{"no room at " + strconv.Itoa(f.Height) + " rows", dimInk}}
}

type headingWords func(cells int) line

func oneForm(words func() line) headingWords {
	return func(int) line { return words() }
}

func saying(words headingWords, cells int) line {
	if words == nil {
		return nil
	}
	return words(cells)
}

func everythingHidden(c *canvas, width int, toggles []Key) {
	x, y := c.line(0, 0, line{{"every section is hidden:", faintInk}}), 0
	for _, k := range toggles {
		words, gap := k.words(), keysInGroup
		if x+gap+words.width() > width {
			x, y, gap = 0, y+1, 0
		}
		x = c.line(x+gap, y, words)
	}
}

func (f Frame) overviewTargets(doc status.Document, now time.Time) []Target {
	return f.targetsOf(f.laidOut(doc, now, f.top()))
}

func (f Frame) targetsOf(laid []planned) []Target {
	var targets []Target
	for _, p := range laid {
		targets = append(targets, Target{X: p.head.x, Y: p.head.y, Width: p.head.width, On: OnSection, Section: p.Section})
		if p.targets != nil && !p.fold {
			targets = append(targets, p.targets(p.body)...)
		}
	}
	end := f.top() + f.viewRows()
	return slices.DeleteFunc(targets, func(t Target) bool { return t.Y >= end })
}

func (f Frame) overviewScrolling(doc status.Document, now time.Time) func(offset int) Scrolling {
	laid := f.laidOut(doc, now, f.top())
	return func(offset int) Scrolling { return scrollingOf(laid, offset) }
}

func scrollingOf(laid []planned, offset int) Scrolling {
	usage := usageOf(laid)
	if usage.scrolling == nil {
		return Scrolling{}
	}
	return usage.scrolling(usage.body.rows, offset)
}

// An offset read in one ScrollForm means nothing in another.
type ScrollForm struct {
	rows  bool
	usage usageForm
}

func (f Frame) ScrollForm(doc status.Document, now time.Time) ScrollForm {
	return ScrollForm{rows: f.ScrollsRows(doc, now), usage: f.Layout.usage}
}

func (f Frame) usageFormOf(units []unit) usageForm {
	usage := usageOf(f.place(units, 0))
	if f.cramped() || usage.scrollForm == nil {
		return usageForm{}
	}
	return usage.scrollForm(usage.body.rows)
}

func (f Frame) overviewScrolls(doc status.Document, now time.Time) (x, y, width, rows int) {
	body := usageOf(f.laidOut(doc, now, f.top())).body
	return body.x, body.y, body.width, body.rows
}

func usageOf(laid []planned) planned {
	for _, p := range laid {
		if p.Section == SectionUsage {
			return p
		}
	}
	return planned{}
}
