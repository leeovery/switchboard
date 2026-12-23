package dashboard

import (
	"cmp"
	"slices"

	"github.com/leeovery/switchboard/internal/dashboard/flex"
	"github.com/leeovery/switchboard/internal/views"
)

// looseCells is what a cord let go hangs over, from its jack. lineBeside is
// the line's label, percentage and gaps.
const (
	plugGap        = 2
	looseCells     = 9
	bendClear      = 3
	lineGap        = 2
	lineBar        = 32
	lineWords      = 22
	lineShortWords = 14
	lineBeside     = 20
)

const (
	leastBends   = 9
	leastRoom    = leastBends + looseCells
	leastWideBar = 16
	leastBar     = 8
	bendsApart   = 3
)

// A stub lies between the first bend and the jack, so no cord crosses it.
const stubCells = bendClear - 1

type boardColumns struct {
	callColumns
	plug, room, jacks int
	lines             int
	bar, words        int
	shortWords        bool
}

const (
	barsToLeastWide = iota + 1
	fromDropped
	wordsShortened
	barsToLeast
	accountToLeast
	dirToLeast
)

const (
	boardRoom = iota + callPartsCount
	boardClear
	boardBeside
	boardBarsPast
	boardBars
	boardWords
	boardPartsCount
)

// A part that keeps its cells sets least and natural alike, as flex holds one
// that narrows freely at its least while the turns are taken.
func boardParts(from int) []flex.Part {
	parts := append(callParts(1, from), make([]flex.Part, boardPartsCount-callPartsCount)...)
	parts[boardRoom] = flex.Part{Least: leastRoom, Natural: leastRoom, Grows: true, Gap: plugGap}
	parts[boardClear] = flex.Part{Least: bendClear, Natural: bendClear}
	copy(parts[boardBeside:], lineParts(lineBeside))
	parts[boardBeside].Gap = lineGap
	return parts
}

// Under 100 columns they don't fit. Fit is reckoned with the from column at its
// least, so a move never changes it. Where they don't, the columns past the
// bends' room mean nothing, as the board draws lanes. The plugs', jacks' and
// lines' columns are each read off a neighbour's span.
func boardColumnsOf(width, from int) (boardColumns, bool) {
	s, _ := flex.Lay(width, boardParts(from)...)
	_, fits := flex.Lay(width, boardParts(leastAccount)...)
	return boardColumns{
		callColumns: callColumnsOf(s, 0),
		plug:        s[boardRoom].At,
		room:        s[boardRoom].Size,
		jacks:       s[boardClear].At + s[boardClear].Size,
		lines:       s[boardBeside].At,
		bar:         s[boardBarsPast].Size + s[boardBars].Size,
		words:       s[boardWords].Size,
		shortWords:  s[boardWords].Left,
	}, fits
}

// steadyRoom is the bends' room that no move changes and that never narrows as
// the width grows. Short of the naturals, a turn that gives way can hand the
// room cells that a wider frame takes back, so there it's the room's least.
func steadyRoom(width, labels int) int {
	parts := boardParts(fromOf(labels, true))
	s, _ := flex.Lay(width, parts...)
	for i, p := range parts {
		if s[i].Left || s[i].Size < p.Natural {
			return parts[boardRoom].Least
		}
	}
	return s[boardRoom].Size
}

func (k boardColumns) firstBend() int {
	return k.plug + k.room
}

type boardLines struct {
	accounts []string
	windows  int
	labels   int
	moved    bool
}

func (b boardLines) from() int {
	return fromOf(b.labels, b.moved)
}

type boardLayout struct {
	columns boardColumns
	steady  int
	lanes   bool
	step    int
	lines   []laidLine
	calls   []laidCall
	// keyAt is -1 where the key gives way.
	keyAt int
	rows  int
}

// first is where a line's account scrolls from: its group's first call's row or
// its own, whichever is higher.
type laidLine struct {
	account    string
	patched    views.PatchedLine
	top, rows  int
	first      int
	stubs      []laidStub
	groupStart int
}

func (ln laidLine) end() int {
	return ln.top + ln.rows
}

func (ln laidLine) tall() int {
	return ln.end() - ln.first
}

type laidStub struct {
	row int
}

type laidCall struct {
	session, account string
	cord             cord
}

func (c laidCall) bent() bool {
	return c.cord.from != c.cord.to
}

const (
	boardKeyRows   = 2
	boardKeyGap    = 2
	boardApartMost = 3
)

const compactedStep = 5

// sessionsLaid takes the first compaction step that fits, else step 5, which
// scrolls. Each line sits low enough to meet its group, so every cord runs
// right, then down, and bent cords turn down in the order of their jacks' rows,
// so none cross. Whether it draws lanes never turns on a move.
func sessionsLaid(width, rows int, patched views.Patched, lines boardLines) boardLayout {
	k, fits := boardColumnsOf(width, lines.from())
	l := boardLayout{columns: k, steady: steadyRoom(width, lines.labels), lanes: !fits, keyAt: -1}
	kept, calls := patchedLines(patched, lines.accounts)
	l.calls, l.lines = slices.Grow(l.calls, calls), slices.Grow(l.lines, len(kept))
	for l.step = 1; l.step < compactedStep; l.step++ {
		for apart := boardApartMost; apart >= l.gapAfter(); apart-- {
			l.layLines(kept, lines, boardSpacing{apart: apart, group: 1})
			if l.keyed(rows) {
				return l.bend()
			}
		}
	}
	l.layLines(kept, lines, boardSpacing{group: 1})
	if l.rows > rows {
		l.layLines(kept, lines, boardSpacing{})
	}
	l.keyed(rows)
	return l.bend()
}

func patchedLines(patched views.Patched, accounts []string) ([]views.PatchedLine, int) {
	kept := make([]views.PatchedLine, len(accounts))
	calls := 0
	for i, account := range accounts {
		kept[i] = patched.Line(account)
		calls += len(kept[i].Calls)
	}
	return kept, calls
}

func (l *boardLayout) keyed(rows int) bool {
	at, ok := keyPlaced(rows, l.rows, boardKeyGap)
	if ok {
		l.keyAt = at
	}
	return ok
}

type boardSpacing struct {
	apart, group int
}

const (
	keyedContentPart = iota
	keyedSparePart
	keyedKeyPart
)

func keyPlaced(rows, content, gap int) (int, bool) {
	// The key's last row is the one over the key line, under the view.
	s, ok := flex.Lay(rows+1, []flex.Part{
		keyedContentPart: {Least: content, Natural: content},
		keyedSparePart:   {Grows: true},
		keyedKeyPart:     {Least: boardKeyRows, Natural: boardKeyRows, Gap: gap},
	}...)
	return s[keyedKeyPart].At, ok
}

// At step 5 a group starts below the line above, so each account's rows start
// below the last's. Each call lays over the last's storage.
func (l *boardLayout) layLines(kept []views.PatchedLine, lines boardLines, spacing boardSpacing) {
	l.calls, l.lines = l.calls[:0], l.lines[:0]
	group, next, end := 0, 0, 0
	for i, account := range lines.accounts {
		p := kept[i]
		if l.step == compactedStep {
			group = max(group, end)
		}
		ln := laidLine{account: account, patched: p, groupStart: group}
		for i, c := range p.Calls {
			l.calls = append(l.calls, laidCall{session: c.Session, account: account, cord: cord{plug: l.columns.plug, from: group + i}})
		}
		if len(p.Calls) > 0 {
			group += len(p.Calls) + spacing.group
		}
		end = ln.laid(l.step, lines.windows, next)
		next = end + spacing.apart
		l.lines = append(l.lines, ln)
	}
	l.rows = end
	l.plugged()
}

func (ln *laidLine) laid(step, windows, next int) int {
	ln.top, ln.rows = next, lineRows(step, windows)
	for i, c := range ln.patched.Calls {
		ln.top = max(ln.top, ln.groupStart+i-c.Jack)
		ln.rows = max(ln.rows, c.Jack+1)
	}
	ln.first = ln.top
	if len(ln.patched.Calls) > 0 {
		ln.first = min(ln.top, ln.groupStart)
	}
	ln.stubs = nil
	for _, jack := range ln.patched.Stubs {
		ln.rows = max(ln.rows, jack+1)
		ln.stubs = append(ln.stubs, laidStub{row: ln.top + jack})
	}
	return ln.top + ln.rows
}

func lineRows(step, windows int) int {
	switch step {
	case 1:
		return max(2*windows, 1)
	case 2:
		return 1 + windows
	case 3:
		return 2
	}
	return 1
}

func (l boardLayout) gapAfter() int {
	switch l.step {
	case 1:
		return 2
	case 2:
		return 1
	}
	return 0
}

func (l *boardLayout) plugged() {
	i := 0
	for _, ln := range l.lines {
		for _, c := range ln.patched.Calls {
			l.calls[i].cord.to = ln.top + c.Jack
			i++
		}
	}
}

// The steady room is never wider than the room laid, so where it holds the
// bends the room laid does.
func (l boardLayout) bend() boardLayout {
	var bent []int
	for i, c := range l.calls {
		if c.bent() {
			bent = append(bent, i)
		}
	}
	slices.SortStableFunc(bent, func(a, b int) int {
		return cmp.Or(cmp.Compare(l.calls[a].cord.to, l.calls[b].cord.to), cmp.Compare(l.calls[a].cord.from, l.calls[b].cord.from))
	})
	if _, ok := bendsApartIn(l.steady, len(bent)); !ok {
		l.lanes = true
		return l
	}
	apart, _ := bendsApartIn(l.columns.room, len(bent))
	for j, i := range bent {
		l.calls[i].cord.bend = l.columns.firstBend() - j*apart
	}
	return l
}

func bendsApartIn(room, n int) (int, bool) {
	for apart := bendsApart; apart >= 1; apart-- {
		if (n-1)*apart <= room-1 {
			return apart, true
		}
	}
	return 0, false
}

func (l boardLayout) line(account string) (laidLine, bool) {
	i := slices.IndexFunc(l.lines, func(ln laidLine) bool { return ln.account == account })
	if i < 0 {
		return laidLine{}, false
	}
	return l.lines[i], true
}

func (l boardLayout) jackRow(account string, jack int) (int, bool) {
	ln, ok := l.line(account)
	return ln.top + jack, ok
}
