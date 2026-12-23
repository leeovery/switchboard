package dashboard

import (
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/leeovery/switchboard/internal/dashboard/flex"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/theme"
	"github.com/leeovery/switchboard/internal/views"
)

const (
	dirGap        = 1
	dirCells      = views.SessionDirCells
	afterNamed    = 2
	dirRoom       = dirGap + dirCells
	idDirCells    = status.IDShown + dirRoom
	familyGap     = 1
	seenCells     = 4
	beforeDoing   = 3
	doingCells    = 9
	whyLeast      = 12
	beforeTraceAt = 2
)

const (
	runID = iota
	runDir
	runFamily
	runSeen
	runDoing
	runWhy
)

var doingInk = ink{token: theme.AccentKey}

func (f Frame) sessionsSection(doc status.Document, now time.Time) section {
	m := f.Moment(doc, now)
	running := views.BusiestFirst(m, f.running(doc, now), f.Traces)
	form := f.runningForm(f.routingColumns(m))
	base := section{
		Section: SectionSessions,
		description: oneForm(func() line {
			if !f.Loading {
				return nil
			}
			return line{{loadingWord, dimInk}}
		}),
		folded: oneForm(func() line {
			return line{{runningCount(m, running), mutedInk}}
		}),
		order: views.RowsOf(running),
	}
	base.least, base.most, base.between = sessionsRows(len(running), form.rows)
	listing := func(listed []views.Running) section {
		s := base.namedFrom(func(bounds) int { return form.columns.nameStart() }, func(c *canvas, body bounds, at int) {
			f.drawRunning(c, m, form, listed, body, at)
		})
		s.targets = func(body bounds) []Target { return form.targets(listed, body) }
		return s
	}
	s := listing(running)
	s.steady = func(kept []views.RunningRow) section { return listing(views.Steady(kept, running)) }
	return s
}

func sessionsRows(n, rows int) (least, most int, between []int) {
	most = sectionHead + max(n*rows, 1)
	least = min(sectionHead+rows+1, most)
	for k := 2; sectionHead+k*rows+1 < most; k++ {
		between = append(between, sectionHead+k*rows+1)
	}
	return least, most, between
}

func (f Frame) running(doc status.Document, now time.Time) []views.Running {
	if f.runs != nil && f.runs.at.Of(doc, now, f.Policy) {
		return f.runs.list()
	}
	return views.RunningOf(f.Moment(doc, now), f.listLive(now), f.Held)
}

func (f Frame) listLive(now time.Time) views.ListLive {
	return views.ListLive{Running: f.Sessions, Unlisted: f.Unlisted, Stream: f.Stream, Now: now}
}

type runningHeld struct {
	at   *status.HeldMoment
	list func() []views.Running
}

// holdRunning lists them once for SESSIONS to list and ROUTING to count, so the stream is heard
// once a frame and the two never disagree.
func (f Frame) holdRunning(doc status.Document, now time.Time) Frame {
	f = f.At(doc, now)
	of := f
	f.runs = &runningHeld{at: f.held, list: sync.OnceValue(func() []views.Running { return of.running(doc, now) })}
	return f
}

type runningForm struct {
	rows       int
	columns    routingColumns
	namedOnTwo int
}

func (f Frame) runningForm(columns routingColumns) runningForm {
	if !columns.oneRow {
		return runningForm{rows: 2, columns: columns, namedOnTwo: namedOnTwoIn(f.Width - columns.names)}
	}
	return runningForm{rows: 1, columns: columns}
}

func namedOnTwoIn(room int) int {
	s, _ := flex.Lay(room,
		flex.Part{Least: status.IDShown, Natural: status.IDShown},
		dirPart(dirNarrows, dirLeaves),
		flex.Part{Least: doingCells, Natural: doingCells, Gap: afterNamed},
	)
	return s[1].At + s[1].Size
}

const (
	whyLeaves = 1 + iota
	dirNarrows
	dirLeaves
)

func dirPart(narrows, leaves int) flex.Part {
	return flex.Part{Least: listDirLeast, Natural: dirCells, Narrows: narrows, Leaves: leaves, Gap: dirGap}
}

func (f Frame) drawSession(c *canvas, m status.Moment, r views.Running, at runningColumns, y int) {
	if at.oneRow {
		f.wideRunning(c, m, r, at, y)
		return
	}
	f.narrowRunning(c, m, r, at, y)
}

type runningColumns struct {
	routingColumns
	named         int
	family        int
	why, whyCells int
}

func (form runningForm) laid() runningColumns {
	at := runningColumns{routingColumns: form.columns}
	if !at.oneRow {
		at.named = form.namedOnTwo
		return at
	}
	s, _ := flex.Lay(at.trace-beforeTraceAt-at.names, runningParts()...)
	at.named = s[runDir].At + s[runDir].Size
	at.family, at.why, at.whyCells = s[runFamily].Size, at.names+s[runWhy].At, s[runWhy].Size
	return at
}

// The family takes the widest the version table names, so the columns never move with the sessions
// shown.
func runningParts() []flex.Part {
	family := familiesCells()
	return []flex.Part{
		runID:     {Least: status.IDShown, Natural: status.IDShown},
		runDir:    dirPart(dirNarrows, dirLeaves),
		runFamily: {Least: family, Natural: family, Gap: afterNamed},
		runSeen:   {Least: seenCells, Natural: seenCells, Gap: familyGap},
		runDoing:  {Least: doingCells, Natural: doingCells, Gap: beforeDoing},
		runWhy:    {Least: whyLeast, Natural: whyLeast, Grows: true, Leaves: whyLeaves},
	}
}

func familiesCells() int {
	widest := 0
	for _, family := range ledger.Families() {
		widest = max(widest, ansi.StringWidth(family))
	}
	return widest
}

func (f Frame) drawRunning(c *canvas, m status.Moment, form runningForm, listed []views.Running, body bounds, namesFrom int) {
	if runningIn(listed) == 0 {
		c.line(0, body.y, line{{noSessionsRunning, faintInk}})
		return
	}
	shown := form.shown(len(listed), body.rows)
	at := form.laid()
	names, named := namesOf(m), ""
	for i, r := range listed[:shown] {
		if r.Blank() {
			continue
		}
		y := body.y + i*form.rows
		if r.Account != named {
			c.line(namesFrom, y, names[place(m, r.Account)-1].lineFrom(at.names, namesFrom))
			named = r.Account
		}
		f.drawSession(c, m, r, at, y)
	}
	if more := runningIn(listed[shown:]); more > 0 {
		c.line(at.names, body.y+shown*form.rows, outOfView(0, more, body.x+body.width-at.names, runningOut))
	}
}

func runningIn(listed []views.Running) int {
	n := 0
	for _, r := range listed {
		if !r.Blank() {
			n++
		}
	}
	return n
}

func (form runningForm) shown(n, rows int) int {
	if n*form.rows > rows {
		return max(rows-1, 0) / form.rows
	}
	return n
}

func (form runningForm) targets(listed []views.Running, body bounds) []Target {
	var targets []Target
	for i, r := range listed[:form.shown(len(listed), body.rows)] {
		if r.Blank() {
			continue
		}
		for row := range form.rows {
			targets = append(targets, Target{X: body.x, Y: body.y + i*form.rows + row, Width: body.width, On: OnSession, Session: r.Session})
		}
	}
	return targets
}

var runningOut = outForm{lead: "+", inks: subtleOut}

func (f Frame) wideRunning(c *canvas, m status.Moment, r views.Running, at runningColumns, y int) {
	now := m.Now
	seen := runningSeen(r.Activity.LastSeen, now)
	doing := runningDoing(r.Activity)
	c.line(at.names, y, slices.Concat(runningNamed(r, now, at.named), line{
		spaces(afterNamed),
		{padded(prose.Cut(r.Family, at.family), at.family+familyGap), mutedInk},
		{strings.Repeat(" ", max(seenCells-len(seen), 0)) + seen, dimInk},
		spaces(beforeDoing),
		{padded(doing.text, doingCells), doing.ink},
	}))
	c.line(at.why, y, line{{namedSaid(r.Why, m), dimInk}}.fit(at.whyCells))
	faded, t := outOfPool(m, r.Account), f.Traces.Sessions[r.Session]
	trace := bounds{x: at.trace, y: y, width: at.traceCells, rows: 1}
	f.drawTrace(c, t, now, trace, faded)
	c.right(f.rateEdge(trace), y, line{traceRate(t, now, faded).numbered(Number{Kind: NumberRate, Account: r.Account, Of: r.Session})})
}

func (f Frame) narrowRunning(c *canvas, m status.Moment, r views.Running, at runningColumns, y int) {
	column := at.names
	c.line(column, y, runningNamed(r, m.Now, at.named))
	c.right(f.Width, y, line{runningDoing(r.Activity)})
	c.line(column, y+1, line{{namedSaid(r.Why, m), dimInk}}.fit(f.Width-column))
}

func runningNamed(r views.Running, now time.Time, cells int) line {
	id := mutedInk
	if r.Activity.Busy(now) {
		id = titleInk
	}
	named := sessionIn(r.Session, r.Dir, id, cells)
	return append(named, spaces(cells-named.width()))
}

func runningSeen(seen, now time.Time) string {
	if now.Sub(seen) < time.Minute {
		return "now"
	}
	return prose.SeenAgo(now, seen)
}

func runningDoing(a views.Activity) span {
	k := faintInk
	if a.Underway() {
		k = doingInk
	}
	return span{a.Short(), asKnown(a, k)}
}

func runningCount(m status.Moment, running []views.Running) string {
	sessions, byAccount := map[string]bool{}, map[string]int{}
	for _, r := range running {
		sessions[r.Session] = true
		byAccount[r.Account]++
	}
	if len(sessions) == 0 {
		return noSessionsRunning
	}
	var on []string
	for _, a := range m.Accounts {
		if n := byAccount[a.ID]; n > 0 {
			on = append(on, strconv.Itoa(n)+" on "+name(a))
		}
	}
	return strconv.Itoa(len(sessions)) + " running: " + strings.Join(on, ", ")
}

func outOfPool(m status.Moment, id string) bool {
	a, _ := m.Account(id)
	return a.OutOfPool
}
