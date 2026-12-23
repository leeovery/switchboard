package dashboard

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/leeovery/switchboard/internal/dashboard/flex"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/theme"
	"github.com/leeovery/switchboard/internal/views"
)

const (
	sessionApart      = 3
	sessionShortApart = 2
)

const turnsRuleAt = 9

const noTurns = "its requests name no prompt, so it has no turns"

var (
	chosenTurn = hue{token: theme.BgSelection}
	idleInk    = ink{token: theme.TextFaint, bold: true}
)

var accountsOut = outForm{lead: "+", noun: "account", inks: subtleOut}

var turnsOut = outForm{
	noun: "turn", gap: "   ·   ", keys: "j/k", does: " to scroll",
	inks: outInks{mark: keyMarkInk, space: mutedInk, count: mutedInk, gap: mutedInk, keys: keyInk, does: mutedInk},
}

type sessionDrawn struct {
	Frame
	shown        *SessionShown
	page         views.SessionPage
	m            status.Moment
	names        []accountName
	l            sessionLayout
	nowWide      bool
	windowsCells pointsBounds
	stayColumns  []stayColumn
	turnColumns  []turnColumn
	now          time.Time
}

func (f Frame) sessionDrawn(doc status.Document, now time.Time) sessionDrawn {
	m := f.Moment(doc, now)
	names, page := namesOf(m), f.Session.Page.Live(f.Stream)
	points := pointsCells(measuredKeys(f.listedWindows(m), page.PointsKeys()))
	d := sessionDrawn{
		Frame: f, shown: f.Session, page: page, m: m, names: names,
		l:            f.pageLayout(),
		windowsCells: points,
		stayColumns:  stayColumnsOf(f.Width, stayNameCells(names), points),
		turnColumns:  turnColumnsOf(f.Width, turnFactsOf(page, m)),
		now:          now,
	}
	d.nowWide = d.nowFits()
	return d
}

func (f Frame) sessionPage(c *canvas, doc status.Document, now time.Time) {
	f.sessionDrawn(doc, now).draw(c)
}

func (d sessionDrawn) draw(c *canvas) {
	d.heading(c)
	if d.shown.Loading {
		return
	}
	switch {
	case d.l.nowLeft:
	case d.nowWide:
		d.wideNow(c)
	default:
		d.shortNow(c)
	}
	d.sessionStory(c, d.m, d.l, d.shown.Story, d.chosen())
	d.accounts(c)
	d.turns(c)
}

// nowFits measures at the widest each part can say, so the rows switch form
// only with the width or the session's words.
func (d sessionDrawn) nowFits() bool {
	where := d.page.WhereSaidWidest(d.now)
	said := d.saidCells(where) + d.marksSpare(where)
	_, row6 := flex.Lay(d.Width, flex.Part{Least: said, Natural: said}, flex.Part{Least: d.ranWidest(), Gap: sessionApart})
	_, row7 := flex.Lay(d.Width, flex.Part{Least: d.row7Least(), Natural: d.row7Least()})
	return row6 && row7
}

func (d sessionDrawn) row7Least() int {
	if !d.page.Runs() {
		return d.endedModelsKept(views.KeptUntilSaidWidest(d.page.KeptUntil)).width()
	}
	return sessionApart + d.windowsNamed(line{spaces(widestLabel(d.m))}, d.widestSaid).width()
}

// widestSaid holds row 7 still as the session moves between accounts.
func (d sessionDrawn) widestSaid(w shownWindow) line {
	widest := windowFigure(w, line{{prose.PercentWhole(), mutedInk}})
	for _, a := range d.m.Accounts {
		if said := d.windowSaid(a, w); said.width() > widest.width() {
			widest = said
		}
	}
	return widest
}

func (d sessionDrawn) saidCells(where views.WhereSaid) int {
	return d.doingWidest() + sessionApart + slices.Concat(d.onSince(where.OnSince), d.words(where.Why, mutedInk)).width()
}

func (d sessionDrawn) marksSpare(where views.WhereSaid) int {
	spare := 0
	for _, p := range where.OnSince {
		if p.Kind == status.PartAccount {
			spare += everyMark.width() - d.nameOf(p.Text).marks().width()
		}
	}
	return spare
}

var everyMark = accountName{primary: true, best: true}.marks()

func (d sessionDrawn) doingWidest() int {
	return ansi.StringWidth(widestOf(d.page.DoingSaidWidest(d.now)))
}

func (d sessionDrawn) ranWidest() int {
	return ansi.StringWidth(d.page.RanSaidWidest(d.now))
}

func (d sessionDrawn) chosen() views.Turn {
	if i := d.page.TurnIndex(d.shown.Turn); i >= 0 {
		return d.page.Turns[i]
	}
	return views.Turn{}
}

func (f Frame) sessionTargets(doc status.Document, now time.Time) []Target {
	d := f.sessionDrawn(doc, now)
	rows, _, _ := d.turnsShown()
	targets := make([]Target, 0, len(rows))
	for i, r := range rows {
		if r.click.On == 0 {
			continue
		}
		t := r.click
		t.X, t.Y, t.Width = 0, d.l.turnsAt+i, d.Width
		targets = append(targets, t)
	}
	return targets
}

func (d sessionDrawn) heading(c *canvas) {
	y, apart := d.l.heading, sessionShortApart
	if d.l.wide {
		apart = sessionApart
	}
	back := line{{"esc", keyInk}, {" back", mutedInk}}
	end := c.right(d.Width, y, back) - ruleGap
	loading := d.loadingSaid(apart)
	room := end - loading.width()
	x := c.text(0, y, "SESSION", headingInk) + apart
	x = c.text(x, y, status.ShownID(d.page.Session), titleInk)
	if named := d.named(room - x - apart); len(named) > 0 {
		x = c.line(x+apart, y, named)
	}
	if d.l.wide {
		if path := status.DirPath(d.page.Dir, d.shown.Home, room-x-ruleGap-2); path != "" {
			x = c.text(x+ruleGap, y, path, mutedInk)
		}
	}
	x = c.line(x, y, loading)
	if d.l.wide {
		c.text(x+1, y, rule(end-x-1), borderInk)
	}
}

func (d sessionDrawn) named(cells int) line {
	project, name := d.page.ProjectName, nerdFont(d.NerdFont).marked(d.page.Shown)
	if project == "" && name == "" {
		if dir := status.DirName(d.page.Dir, cells); dir != "" {
			return line{{dir, titleInk}}
		}
		return nil
	}
	if project == "" || name == "" {
		return line{{project + name, titleInk}}.fit(cells)
	}
	named := line{{" · ", mutedInk}, {name, titleInk}}
	if room := cells - named.width(); room > 0 {
		return slices.Concat(line{{project, titleInk}}.fit(room), named)
	}
	return slices.Concat(line{{project, titleInk}}, named).fit(cells)
}

func (d sessionDrawn) loadingSaid(apart int) line {
	if !d.shown.Loading {
		return nil
	}
	return line{spaces(apart), {loadingWord, dimInk}}
}

func (d sessionDrawn) wideNow(c *canvas) {
	y := d.l.now
	where := d.page.Where(d.now)
	said := slices.Concat(d.doing(), line{spaces(sessionApart)}, d.onSince(where.OnSince), d.words(where.Why, mutedInk))
	c.line(0, y, said.fit(d.leftOf(c, y, d.startedFit())))
	if !d.page.Runs() {
		c.line(0, y+1, d.endedModels().fit(d.Width))
		return
	}
	c.line(0, y+1, d.models(d.leftOf(c, y+1, d.windows())))
}

func (d sessionDrawn) shortNow(c *canvas) {
	y := d.l.now
	where := d.page.Where(d.now)
	named := labelCutAt(d.shortNamesCells(where))
	said := []part{wordsPart(d.doing())}
	if len(where.OnSince) > 0 {
		said = slices.Concat(said, []part{wordsPart(line{spaces(sessionShortApart)})}, d.onSinceParts(where.OnSince, named))
	}
	c.line(0, y, fitParts(d.Width, said...))
	ran := line{{d.page.RanSaid(d.now), secondaryInk}}
	room := c.right(d.Width, y+1, ran) - sessionShortApart
	c.line(0, y+1, fitParts(room, d.wordsParts(where.Short, mutedInk, named)...))
}

// The doing and how it has run are measured at their widest, so the names hold
// still as the session asks, answers or idles and as its run goes on.
func (d sessionDrawn) shortNamesCells(where views.WhereSaid) int {
	ran := ansi.StringWidth(d.page.RanSaidWidest(d.now))
	return labelCut(func(cut int) bool {
		named := labelCutAt(cut)
		row7 := d.doingWidest()
		if len(where.OnSince) > 0 {
			row7 += sessionShortApart + d.onSinceAt(where.OnSince, named).width()
		}
		row8 := d.wordsAt(where.Short, mutedInk, named).width() + sessionShortApart + ran
		return max(row7, row8) <= d.Width
	})
}

func labelCutAt(most int) func(string) string {
	return func(label string) string { return labelledIn(label, most) }
}

func (d sessionDrawn) leftOf(c *canvas, y int, right line) int {
	if right.width() == 0 {
		return d.Width
	}
	return c.right(d.Width, y, right) - sessionApart
}

func (d sessionDrawn) doing() line {
	a := d.page.Activity
	k := idleInk
	switch a.Doing {
	case views.Asking, views.Answering:
		k = keyInk
	case views.Refused:
		k = exhaustedInk
	case views.Throttled:
		k = labelInk
	case views.Ended:
		k = strongInk
	}
	return line{{a.Said(d.now), asKnown(a, k)}}
}

func (d sessionDrawn) started() line {
	said := d.page.StartedSaid(d.now)
	if said == "" {
		return nil
	}
	day, at := "", said
	if i := strings.LastIndex(said, " "); i >= 0 {
		day, at = said[:i+1], said[i+1:]
	}
	return line{{"started " + day, dimInk}, {at, secondaryInk}, {" · " + d.page.RanSaid(d.now), mutedInk}}
}

func (d sessionDrawn) startedForms() []line {
	full := d.started()
	if full == nil {
		return nil
	}
	return []line{full, {{d.page.RanSaid(d.now), secondaryInk}}}
}

// startedFit measures the doing at its widest, so the form holds as the session
// asks, answers or idles.
func (d sessionDrawn) startedFit() line {
	forms := d.startedForms()
	if len(forms) == 0 {
		return nil
	}
	return firstFit(d.Width-d.saidCells(d.page.Where(d.now))-sessionApart, forms...)
}

func (d sessionDrawn) onSince(w status.Words) line {
	return d.onSinceAt(w, asLabelled)
}

func (d sessionDrawn) onSinceAt(w status.Words, named func(string) string) line {
	return partsSaid(d.onSinceParts(w, named))
}

func (d sessionDrawn) onSinceParts(w status.Words, named func(string) string) []part {
	parts := make([]part, len(w))
	for i, p := range w {
		said := line{{p.Text, mutedInk}}
		if p.Kind == status.PartAccount {
			n := d.nameOf(p.Text)
			said = append(line{{named(n.label), n.inked(titleInk)}}, n.marks()...)
		}
		parts[i] = wordPart(p.Kind, said)
	}
	return parts
}

func (d sessionDrawn) words(w status.Words, k ink) line {
	return d.wordsAt(w, k, asLabelled)
}

func (d sessionDrawn) wordsAt(w status.Words, k ink, name func(string) string) line {
	return partsSaid(d.wordsParts(w, k, name))
}

func (d sessionDrawn) wordsParts(w status.Words, k ink, name func(string) string) []part {
	parts := make([]part, len(w))
	for i, p := range w {
		said := span{p.Text, secondaryInk}
		switch p.Kind {
		case status.PartAccount:
			said.text = name(named(d.m, p.Text))
		case status.PartPlain, status.PartTime:
			said.ink = k
		}
		parts[i] = wordPart(p.Kind, line{said})
	}
	return parts
}

func wordPart(kind status.PartKind, said line) part {
	if kind == status.PartPlain || kind == status.PartAccount {
		return wordsPart(said)
	}
	return figurePart(said, Number{})
}

func partsSaid(parts []part) line {
	var l line
	for _, p := range parts {
		l = append(l, p.said...)
	}
	return l
}

func (d sessionDrawn) windows() line {
	a, ok := d.m.Account(d.page.Account)
	if !ok {
		return nil
	}
	return d.windowsNamed(line{{asLabelled(name(a)), secondaryInk}}, func(w shownWindow) line { return d.windowSaid(a, w) })
}

func (d sessionDrawn) windowSaid(a status.AccountNow, w shownWindow) line {
	g := accountGauge(a, w.key, d.now)
	if g.none {
		return g.words.full
	}
	return windowFigure(w, g.percentage())
}

func windowFigure(w shownWindow, figure line) line {
	return slices.Concat(line{{strings.ToLower(w.name) + " ", mutedInk}}, figure)
}

func (d sessionDrawn) windowsNamed(named line, said func(w shownWindow) line) line {
	l := append(slices.Clip(named), span{" now  ", dimInk})
	for i, w := range d.listedWindows(d.m) {
		if i > 0 {
			l = append(l, spaces(sessionApart))
		}
		l = append(l, said(w)...)
	}
	return l
}

func (d sessionDrawn) models(room int) line {
	var l line
	for i, g := range d.page.Goes {
		next := slices.Clip(l)
		if i > 0 {
			next = append(next, spaces(sessionApart))
		}
		next = append(next, span{modelNamed(g.Model), secondaryInk}, span{moveArrow, mutedInk}, span{asLabelled(named(d.m, g.Account)), secondaryInk})
		if next.width() > room {
			break
		}
		l = next
	}
	return l
}

func (d sessionDrawn) endedModels() line {
	return d.endedModelsKept(views.KeptUntil(d.page.KeptUntil, d.now))
}

func (d sessionDrawn) endedModelsKept(kept string) line {
	var l line
	for i, g := range d.page.Goes {
		if i > 0 {
			l = append(l, span{" · ", faintInk})
		}
		l = append(l, span{modelNamed(g.Model), secondaryInk})
	}
	return append(l, spaces(sessionApart), span{kept, faintInk})
}

func (d sessionDrawn) nameOf(id string) accountName {
	if i := slices.IndexFunc(d.m.Accounts, func(a status.AccountNow) bool { return a.ID == id }); i >= 0 {
		return d.names[i]
	}
	return accountName{label: prose.Clean(id)}
}

func (d sessionDrawn) accounts(c *canvas) {
	for i, s := range d.page.Stays(d.now)[:d.l.accounts] {
		d.account(c, d.l.accountsAt+i, s)
	}
	if d.l.more > 0 {
		c.line(0, d.l.accountsAt+d.l.accounts, outOfView(0, d.l.more, d.Width, accountsOut))
	}
}

type stayPart int

const (
	stayName stayPart = iota
	stayTime
	stayRequests
	stayPoints
	stayPointsWide
	stayWorth
)

// An account's row keeps its name, points and worth always. Its points' words
// go short first, losing no figure.
const (
	stayWordsNarrow = iota + 1
	stayNameNarrows
	stayRequestsLeave
	stayTimeLeaves
	stayWindowsNarrow
)

var (
	stayTimeCells     = ansi.StringWidth(prose.StintWidest())
	stayRequestsCells = ansi.StringWidth(views.StayRequestsSaidWidest())
	stayWorthCells    = ansi.StringWidth(widestOf(views.StayWorthSaidWidest()))
)

const stayGap = 2

type stayColumn struct {
	part     stayPart
	x, width int
}

type pointsBounds struct{ one, short, wide int }

// Nothing grows, so the spare lies between the points and the worth, which ends
// at the last column.
func stayParts(names partCells, points pointsBounds) []flex.Part {
	return []flex.Part{
		stayName:       {Least: names.least, Natural: names.natural, Narrows: stayNameNarrows},
		stayTime:       {Least: stayTimeCells, Natural: stayTimeCells, Leaves: stayTimeLeaves, Gap: stayGap},
		stayRequests:   {Least: stayRequestsCells, Natural: stayRequestsCells, Leaves: stayRequestsLeave, Gap: stayGap},
		stayPoints:     {Least: points.one, Natural: points.short, Narrows: stayWindowsNarrow, Gap: stayGap},
		stayPointsWide: {Natural: points.wide - points.short, Narrows: stayWordsNarrow},
		stayWorth:      {Least: stayWorthCells, Natural: stayWorthCells, Gap: stayGap},
	}
}

type partCells struct{ least, natural int }

// Where requests or time leave, the rest are laid again without them, so what
// they free goes to the name and points, not beside a cut name.
func stayColumnsOf(width int, names partCells, points pointsBounds) []stayColumn {
	parts := stayParts(names, points)
	spans, _ := flex.Lay(width, parts...)
	if spans[stayRequests].Left || spans[stayTime].Left {
		for p, span := range spans {
			if span.Left {
				parts[p] = flex.Part{}
			}
		}
		spans, _ = flex.Lay(width, parts...)
	}
	var columns []stayColumn
	for p, span := range spans {
		last := len(columns) - 1
		switch {
		case stayPart(p) == stayPointsWide:
			if last >= 0 && columns[last].part == stayPoints {
				columns[last].width += span.Size
			}
		case !span.Left && span.Size > 0:
			columns = append(columns, stayColumn{part: stayPart(p), x: span.At, width: span.Size})
		}
	}
	return shortOfWorth(width, columns)
}

// Below the row's leasts the other columns give way, never the worth.
func shortOfWorth(width int, columns []stayColumn) []stayColumn {
	worthAt := width - stayWorthCells
	for i, col := range columns {
		if col.part == stayWorth {
			columns[i].x = worthAt
			continue
		}
		columns[i].width = max(0, min(col.width, worthAt-stayGap-col.x))
	}
	return columns
}

// A session may have run on an account no longer configured.
func stayNameCells(names []accountName) partCells {
	column := recordedAccounts(0, names)
	return partCells{least: column.Least, natural: column.Natural}
}

func measuredKeys(listed []shownWindow, used []string) []string {
	var keys []string
	for _, w := range listed {
		keys = append(keys, w.key)
	}
	for _, key := range used {
		if !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
	}
	return keys
}

// Points are bounded at their most, so the row holds still as figures change.
func pointsCells(keys []string) pointsBounds {
	var bounds pointsBounds
	for _, key := range keys {
		bounds.one = max(bounds.one, wordsCells(views.PointsWordsWidest([]string{key}, views.PointsShort)))
	}
	bounds.short = wordsCells(views.PointsWordsWidest(keys, views.PointsShort))
	bounds.wide = wordsCells(views.PointsWordsWidest(keys, views.PointsWide))
	return bounds
}

func wordsCells(words []status.Words) int {
	return ansi.StringWidth(slices.Concat(words...).String())
}

func (d sessionDrawn) account(c *canvas, y int, s views.Stay) {
	c.right(d.Width, y, line{{s.WorthSaid(), secondaryInk}})
	for _, col := range d.stayColumns {
		switch col.part {
		case stayName:
			n := d.nameOf(s.Account)
			n.label = asLabelled(n.label)
			c.line(col.x, y, n.filled(col.width+nameGap))
		case stayTime:
			c.text(col.x, y, prose.Cut(s.Said, col.width), secondaryInk)
		case stayRequests:
			c.text(col.x, y, prose.Cut(s.RequestsSaid(), col.width), mutedInk)
		case stayPoints:
			form := views.PointsWide
			if col.width < d.windowsCells.wide {
				form = views.PointsShort
			}
			c.line(col.x, y, d.points(s.SessionAccount, form, col.width))
		}
	}
}

// How many windows show is counted at their most, so figures never move it.
func (d sessionDrawn) points(a views.SessionAccount, form views.PointsForm, room int) line {
	var l line
	keys := a.PointsKeys()
	for i, w := range a.PointsWords(form)[:windowsFit(keys, form, room)] {
		for _, p := range w {
			k := mutedInk
			if p.Kind == status.PartFigure {
				k = titleInk.numbered(Number{Kind: NumberPoints, Account: a.Account, Of: keys[i]})
			}
			l = append(l, span{p.Text, k})
		}
	}
	return l
}

func windowsFit(keys []string, form views.PointsForm, room int) int {
	widest := views.PointsWordsWidest(keys, form)
	for n := len(widest); n > 0; n-- {
		if wordsCells(widest[:n]) <= room {
			return n
		}
	}
	return 0
}

func (d sessionDrawn) turns(c *canvas) {
	d.turnsHeading(c)
	if len(d.page.Turns) == 0 {
		if d.page.Totals.Requests > 0 {
			c.line(0, d.l.heads, line{{noTurns, faintInk}}.fit(d.Width))
		}
		return
	}
	for _, col := range d.turnColumns {
		col.draw(c, d.l.heads, col.head())
	}
	rows, above, below := d.turnsShown()
	for i, r := range rows {
		r.draw(c, d.l.turnsAt+i)
	}
	c.line(0, d.l.moreTurns, outOfView(above, below, d.Width, turnsOut))
}

func (d sessionDrawn) turnsHeading(c *canvas) {
	y, t := d.l.turnsHeading, d.page.Totals
	all := line{
		{prose.Counted(t.Turns, "turn"), secondaryInk},
		{" · " + prose.Counted(t.Requests, "request") + " · " + prose.Percent(t.FromCache) + " from cache · ", mutedInk},
		{t.Cents(), strongInk}, {" at API prices", mutedInk},
	}
	totals := firstFit(d.Width-turnsRuleAt-1-ruleGap, all, line{{t.Cents(), strongInk}})
	end := c.right(d.Width, y, totals) - ruleGap
	c.text(0, y, "TURNS", headingInk)
	c.text(turnsRuleAt, y, rule(end-turnsRuleAt), borderInk)
}

type pageRow struct {
	turnsRow
	click Target
	draw  func(c *canvas, y int)
}

func (d sessionDrawn) turnsShown() (rows []pageRow, above, below int) {
	laid, from, to := d.shown.turnsInView(d.l)
	rows = make([]pageRow, 0, to-from)
	for i := from; i < to; i++ {
		rows = append(rows, d.pageRow(laid.row(i)))
	}
	return rows, laid.turnsBefore(from), laid.turns - laid.turnsBefore(to)
}

func (d sessionDrawn) turn(c *canvas, y int, t views.Turn, newest bool) {
	lit := 0
	for _, col := range d.turnColumns {
		col.draw(c, y, d.turnSaid(col, t, newest))
		if col.part != turnAsking {
			lit = col.end()
		}
	}
	if t.Turn == d.shown.Turn {
		c.surface(0, y, lit, chosenTurn)
		c.emboldened(0, y, lit)
	}
}

func (d sessionDrawn) turnSaid(col turnColumn, t views.Turn, newest bool) line {
	muted := func(s string) line { return line{{s, mutedInk}} }
	switch col.part {
	case turnNumber:
		return line{{strconv.Itoa(t.Turn), titleInk}}
	case turnStarted:
		return muted(prose.TimeOfDay(d.now, t.Started))
	case turnTook:
		return muted(t.TookSaid(d.now))
	case turnRequests:
		return muted(t.RequestsSaid())
	case turnTools:
		return muted(toolsWhole(t, col.width))
	case turnRead:
		return muted(prose.Tokens(t.Read))
	case turnWritten:
		if len(t.Accounts) > 1 {
			return line{{prose.Tokens(t.Written), warningInk}}
		}
		return muted(prose.Tokens(t.Written))
	case turnOut:
		return muted(prose.Tokens(t.Out))
	case turnWorth:
		return muted(t.WorthSaid())
	case turnOn:
		return d.turnOn(t.Accounts, col.width)
	case turnAsking:
		if said := d.page.Activity.WaitingSaid(); newest && said != "" {
			return line{{said, asKnown(d.page.Activity, keyInk)}}
		}
	}
	return nil
}

func toolsWhole(t views.Turn, cells int) string {
	for n := views.ToolsNamed; n > 1; n-- {
		if said := t.ToolsSaidFirst(n); ansi.StringWidth(said) <= cells {
			return said
		}
	}
	return prose.Cut(t.ToolsSaidFirst(1), cells)
}

// turnOn tries whole names with arrows, then narrowed, then first and last;
// then cuts, keeping the first name whole as long as that shows as much.
func (d sessionDrawn) turnOn(accounts []string, cells int) line {
	names := make([]string, len(accounts))
	for i, id := range accounts {
		names[i] = asLabelled(named(d.m, id))
	}
	first, last := names[0], names[len(names)-1]
	via := moveArrowTight
	if len(names) > 2 {
		via = moveArrowTight + prose.Ellipsis + moveArrowTight
	}
	forms := []string{strings.Join(names, moveArrow), strings.Join(names, moveArrowTight), first + via + last}
	if i := slices.IndexFunc(forms, func(form string) bool { return ansi.StringWidth(form) <= cells }); len(names) < 2 || i >= 0 {
		return line{{forms[max(i, 0)], secondaryInk}}.fit(cells)
	}
	room := cells - ansi.StringWidth(via)
	from, to := ansi.StringWidth(first), ansi.StringWidth(last)
	f, t := movedCells(from, to, room)
	if len(names) == 2 && from+moveToLeast <= room && min(from, room-from) >= min(f, t) {
		return line{{first + via + prose.Cut(last, room-from), secondaryInk}}
	}
	if f < 2 {
		alone := moveArrowTight + prose.Ellipsis
		return line{{prose.Cut(first, cells-ansi.StringWidth(alone)) + alone, secondaryInk}}
	}
	return line{{prose.Cut(first, f) + via + prose.Cut(last, t), secondaryInk}}.fit(cells)
}
