package dashboard

import (
	"slices"

	"github.com/charmbracelet/x/ansi"
	"github.com/leeovery/switchboard/internal/dashboard/flex"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

type LogColumn int

// The table's order. logShownAtFirst and extra rely on the extras running from LogWorth to
// LogRequestID.
const (
	LogAt LogColumn = iota
	LogSession
	LogModel
	LogOn
	LogStatus
	LogFirst
	LogTook
	LogRead
	LogWritten
	LogOut
	LogWorth
	LogInput
	LogAttempts
	LogSize
	LogMessages
	LogTools
	LogThinking
	LogAgent
	LogRequestID
	LogStopped
	LogRouting
)

type alignment int

const (
	alignLeft alignment = iota
	alignRight
)

// width is 0 for on, which takes its names', and routing's is its natural, not its least.
var logColumnFacts = [...]struct {
	name    string
	width   int
	aligned alignment
}{
	LogAt:        {"at", 8, alignLeft},
	LogSession:   {"session", sessionColumnCells, alignLeft},
	LogModel:     {"model", 9, alignLeft},
	LogOn:        {"on", 0, alignLeft},
	LogStatus:    {"status", 6, alignLeft},
	LogFirst:     {"first", 5, alignRight},
	LogTook:      {"took", 6, alignRight},
	LogRead:      {"read", 6, alignRight},
	LogWritten:   {"written", 7, alignRight},
	LogOut:       {"out", 5, alignRight},
	LogWorth:     {"worth", 6, alignRight},
	LogInput:     {"input", 6, alignRight},
	LogAttempts:  {"attempts", 8, alignRight},
	LogSize:      {"size", 6, alignRight},
	LogMessages:  {"messages", 8, alignRight},
	LogTools:     {"tools", 5, alignRight},
	LogThinking:  {"thinking", 8, alignRight},
	LogAgent:     {"agent", 16, alignLeft},
	LogRequestID: {"request id", 10, alignLeft},
	LogStopped:   {"stopped", 27, alignLeft},
	LogRouting:   {"routing", 30, alignLeft},
}

func EveryLogColumn() []LogColumn {
	columns := make([]LogColumn, len(logColumnFacts))
	for i := range columns {
		columns[i] = LogColumn(i)
	}
	return columns
}

func (c LogColumn) Name() string {
	return logColumnFacts[c].name
}

func (c LogColumn) extra() bool {
	return LogWorth <= c && c <= LogRequestID
}

func (c LogColumn) least() int {
	if c == LogRouting {
		return routingLeast
	}
	return logColumnFacts[c].width
}

func (c LogColumn) headCells() int {
	return ansi.StringWidth(c.Name())
}

func (c LogColumn) placed(x, width int) logPlace {
	return logPlace{column: c, x: x, width: width, aligned: logColumnFacts[c].aligned}
}

const (
	logLeft      = 2
	logColumnGap = 2
	routingLeast = 24
	routingShort = 2
	tailLeast    = 11
)

type requestsSpread struct {
	left, short int
}

var (
	logSpread  = requestsSpread{left: logLeft, short: routingShort}
	turnSpread = requestsSpread{left: 5, short: 18}
)

// folded means routing has folded into stopped, brief that stopped says its words briefly, and
// named that the session shows its directory.
type logLayout struct {
	places               []logPlace
	folded, brief, named bool
}

type logPlace struct {
	column   LogColumn
	x, width int
	aligned  alignment
}

func logColumns(width int, ticked LogTicks, on int) logLayout {
	return logSpread.laid(width, ticked.shown(), on)
}

// Two passes of flex: the first decides what shows, and the second lays out only that. A column in
// two parts takes the cells of both.
func (s requestsSpread) laid(width int, shown []LogColumn, on int) logLayout {
	layout, kept := s.decided(width, shown, on)
	spans, _ := flex.Lay(width-s.left, flexed(kept)...)
	for i, p := range kept {
		if p.role == routingMargin {
			continue
		}
		if last := len(layout.places) - 1; last >= 0 && layout.places[last].column == p.column {
			layout.places[last].width += spans[i].Size
			continue
		}
		layout.places = append(layout.places, p.column.placed(s.left+spans[i].At, spans[i].Size))
	}
	return layout
}

func (s requestsSpread) decided(width int, shown []LogColumn, on int) (logLayout, []logPart) {
	parts := logParts(shown, on, s.short)
	spans, _ := flex.Lay(width-s.left, flexed(parts)...)
	layout := logLayout{named: true}
	var kept []logPart
	for i, p := range parts {
		if spans[i].Left {
			layout = layout.gaveWay(p)
		}
		if k, ok := p.secondPass(spans[i]); ok {
			kept = append(kept, k)
		}
	}
	return layout, kept
}

func (p logPart) secondPass(span flex.Span) (logPart, bool) {
	part, shown := p.Decided(span)
	p.Part = part
	return p, shown
}

func flexed(parts []logPart) []flex.Part {
	flexed := make([]flex.Part, len(parts))
	for i, p := range parts {
		flexed[i] = p.Part
	}
	return flexed
}

func (l logLayout) gaveWay(p logPart) logLayout {
	switch {
	case p.column == LogRouting && p.role == wholeColumn:
		l.folded = true
	case p.column == LogStopped && p.role == tailPast:
		l.brief = true
	case p.column == LogSession:
		l.named = false
	}
	return l
}

type logRole int

const (
	wholeColumn logRole = iota
	tailWords
	tailPast
	routingMargin
)

type logPart struct {
	column LogColumn
	role   logRole
	flex.Part
}

func logParts(shown []LogColumn, on, short int) []logPart {
	turns := logNarrowing(shown)
	turn := func(c LogColumn) int { return slices.Index(turns, c) + 1 }
	tail := LogStopped
	if !slices.Contains(shown, tail) {
		tail = LogRouting
	}
	var parts []logPart
	for _, c := range shown {
		cells := logColumnFacts[c].width
		switch c {
		case tail:
			past := c.least() - tailLeast
			parts = append(parts,
				logPart{c, tailWords, flex.Part{Least: tailLeast, Natural: tailLeast, Grows: true, Gap: logColumnGap}},
				logPart{c, tailPast, flex.Part{Least: past, Natural: past, Leaves: turn(c)}},
			)
		case LogRouting:
			parts = append(parts,
				logPart{c, wholeColumn, flex.Part{Least: c.least(), Natural: cells, Grows: true, Odd: true, Leaves: turn(c), Gap: logColumnGap}},
				logPart{c, routingMargin, flex.Part{Natural: short, Leaves: turn(c)}},
			)
		case LogOn:
			named := recordedNames(on)
			named.Narrows, named.Gap = turn(c), logColumnGap
			parts = append(parts, logPart{c, wholeColumn, named})
		default:
			parts = append(parts, logPart{c, wholeColumn, flex.Part{Least: cells, Natural: cells, Leaves: turn(c), Kept: c.keeps(), Gap: logColumnGap}})
		}
	}
	return parts
}

const sessionColumnCells = status.IDShown + 1 + views.SessionDirCells

func (c LogColumn) keeps() int {
	if c == LogSession {
		return max(status.IDShown, c.headCells())
	}
	return 0
}

func logNarrowing(shown []LogColumn) []LogColumn {
	var order []LogColumn
	for _, c := range slices.Backward(shown) {
		if c.extra() {
			order = append(order, c)
		}
	}
	stopped, routing := slices.Contains(shown, LogStopped), slices.Contains(shown, LogRouting)
	if stopped && routing {
		order = append(order, LogRouting)
	}
	order = append(order, LogFirst, LogRead, LogWritten, LogOn, LogOut)
	switch {
	case stopped:
		order = append(order, LogStopped)
	case routing:
		order = append(order, LogRouting)
	}
	order = append(order, LogModel, LogStatus, LogSession)
	return slices.DeleteFunc(order, func(c LogColumn) bool { return !slices.Contains(shown, c) })
}
