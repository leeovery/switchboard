package dashboard

import (
	"cmp"
	"slices"

	"github.com/leeovery/switchboard/internal/dashboard/flex"
	"github.com/leeovery/switchboard/internal/views"
)

// The Switchboard's columns as the design fixes them at their widest: a
// call's parts, as callParts lays them; plugGap cells, then the plugs. The
// bends' room runs from the column after the plugs to the first bend,
// bendClear left of the jacks, over the looseCells a cord let go hangs from
// its jack, a bent cord crossing it drawn over it; and the lines start
// lineGap after the jacks, their bars lineBar and their words lineWords, or
// lineShortWords in usage's short form, besides lineBeside of label,
// percentage and gaps.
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

// The fewest cells each part narrows to, as the narrowing has them: the
// bends' room, leastBends cells besides the looseCells a loose cord hangs in,
// and the lines' bars, first and last. Bent cords turn down bendsApart apart,
// or closer.
const (
	leastBends   = 9
	leastRoom    = leastBends + looseCells
	leastWideBar = 16
	leastBar     = 8
	bendsApart   = 3
)

// stubCells are the cells a limit's stub hangs to its jack's left: those
// between the first bend and the jack, so no cord ever crosses it.
const stubCells = bendClear - 1

// boardColumns are where the Switchboard's parts sit across a frame, as
// boardColumnsOf lays them for its width: a call's parts, its id at the
// first column; the plugs' column, the bends' room's columns after it, the
// jacks' column and the column the lines start at; and the cells of the
// lines' bars and words, the words in usage's short form where shortWords
// says.
type boardColumns struct {
	callColumns
	plug, room, jacks int
	lines             int
	bar, words        int
	shortWords        bool
}

// The turns the Switchboard's parts give way in as it narrows, in this
// order, so a call's names are the last to give: the lines' bars to
// leastWideBar, ▸'s from dropped, the lines' words in usage's short form,
// the lines' bars to leastBar, the account after ▸ to its least, and the
// calls' directory to its least.
const (
	barsToLeastWide = iota + 1
	fromDropped
	wordsShortened
	barsToLeast
	accountToLeast
	dirToLeast
)

// The Switchboard's parts across a frame, in boardParts' order: a call's,
// as callParts has them, then the bends' room and the lines'; and how many
// they are.
const (
	boardRoom = iota + callPartsCount
	boardClear
	boardBeside
	boardBarsPast
	boardBars
	boardWords
	boardPartsCount
)

// boardParts are the Switchboard's parts across a frame, as flex lays them:
// a call's, as callParts has them, what it's doing a cell after its
// directory, ▸'s from from cells at its natural; the bends' room, plugGap
// cells on, which takes what's left, over a loose cord's looseCells; the
// bendClear cells to the jacks; and the lines, lineGap cells on, as
// lineParts has them.
//
// A part that keeps its cells sets its least and natural alike, as flex holds
// a part that narrows freely at its least while the turns are taken.
func boardParts(from int) []flex.Part {
	parts := append(callParts(1, from), make([]flex.Part, boardPartsCount-callPartsCount)...)
	parts[boardRoom] = flex.Part{Least: leastRoom, Natural: leastRoom, Grows: true, Gap: plugGap}
	parts[boardClear] = flex.Part{Least: bendClear, Natural: bendClear}
	copy(parts[boardBeside:], lineParts(lineBeside))
	parts[boardBeside].Gap = lineGap
	return parts
}

// boardColumnsOf are the Switchboard's columns at width, its parts laid as
// boardParts declares them, the from column's natural from cells, and
// whether they fit: with every turn taken, they don't under 100 columns.
// Whether they fit is reckoned with the from column at its least, as though
// a call had moved, so a move never changes whether they fit; steadyRoom
// holds the bent cords' half.
// Three columns are read off a neighbour's span, not their own: the plugs'
// column is where the bends' room starts, the jacks' where the cells clear
// of them end, and the lines' where their label starts. Where the parts don't
// fit, the columns past the bends' room lie as the turns left them; nothing
// reads them, as the Switchboard draws lanes there.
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

// steadyRoom is the bends' room at width that never hangs on a move, nor
// narrows as the width grows: the room laid with the from column at its
// natural, of names labels cells at the widest, where every part stands at
// its natural; else the room's least. Short of the naturals, a turn that
// gives way can pass what it frees beyond what's lacking to the room, which
// a column wider gives back, so the room laid comes and goes as the width
// grows; there, a wider width always lays the room at its least, so no
// steady room that never narrows is wider. Past the naturals, the room laid
// with the from column is the lesser, and grows a column a column.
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

// firstBend is the column the first bent cord turns down at: the bends'
// room's last.
func (k boardColumns) firstBend() int {
	return k.plug + k.room
}

// boardLines are the Switchboard's lines as its layout reads them: the
// accounts', by their ids, in the config's order; how many windows each
// draws a row of, as usage --by account draws them; the cells of the widest
// name configured, as widestLabel has them; and whether any call has moved.
type boardLines struct {
	accounts []string
	windows  int
	labels   int
	moved    bool
}

// from is the from column's natural, as fromOf has it.
func (b boardLines) from() int {
	return fromOf(b.labels, b.moved)
}

// boardLayout is the Switchboard laid out at a frame's size, as sessionsLaid
// lays it: its columns; the bends' room that decides whether its bent cords
// fit, as steadyRoom has it; whether it draws lanes in place of cords; the
// compaction step its lines take, 1 to 5; its lines, in the config's order;
// its calls, top to bottom; the row its key starts on, its last the row
// over the key line, -1 where it gives way, as at step 5 where the lines
// leave it no room; and the rows its calls and lines take. Rows count from
// the view's top.
type boardLayout struct {
	columns boardColumns
	steady  int
	lanes   bool
	step    int
	lines   []laidLine
	calls   []laidCall
	keyAt   int
	rows    int
}

// laidLine is an account's line laid out: its account, by its id, and its
// line as the patch keeps it; its first row and how many it takes, a jack a
// row, grown a row for each jack plugged past its own; the first of its
// account's rows, its group's first call's or its own, whichever is higher,
// which it scrolls from; and the stubs hanging from its jacks. Its group
// starts on groupStart, where it has one. Its account's rows run from first
// to its own last, as end has it, as each of its calls sits on its jack's
// row or above it.
type laidLine struct {
	account    string
	patched    views.PatchedLine
	top, rows  int
	first      int
	stubs      []laidStub
	groupStart int
}

// end is the row after its account's last: its own last's.
func (ln laidLine) end() int {
	return ln.top + ln.rows
}

// tall is how many rows its account takes, from its first to its last.
func (ln laidLine) tall() int {
	return ln.end() - ln.first
}

// laidStub is a cord a limit let go, hanging from the jack on row,
// stubCells long, to the jack's left.
type laidStub struct {
	row int
}

// laidCall is a call laid out: its session, by its id, and the account its
// row is on, by its; and its cord, from its plug on its row to its jack's
// row, bent where those differ.
type laidCall struct {
	session, account string
	cord             cord
}

// bent reports whether the call's cord turns down to its jack.
func (c laidCall) bent() bool {
	return c.cord.from != c.cord.to
}

// The board's rows down the view: the key takes boardKeyRows over the key
// line, boardKeyGap blank rows at the least over it; and the lines are their
// step's gap apart at the least, as gapAfter has it, boardApartMost at the
// most, where rows are free.
const (
	boardKeyRows   = 2
	boardKeyGap    = 2
	boardApartMost = 3
)

// compactedStep is the compaction step whose lines scroll with their calls,
// the key giving way where they pass the view.
const compactedStep = 5

// sessionsLaid lays the Switchboard out width columns wide, in a view rows
// tall, with who sits where as patched keeps it, on the lines given. Its
// calls are grouped by the account they're on, in the lines' order, a blank
// row after each group, an empty group taking none. It takes the first
// compaction step whose parts down the view fit, as keyed has them, its
// lines as far apart as fits, from boardApartMost down to the step's gap;
// else step 5, step 4's lines scrolling, each account's group starting below
// the line above, as layLines has it, and where the board's rows pass the
// view's, the blank row after each group giving way, so it shows every
// account it can; its key where it still fits. Each line follows the one
// before at the spacing's rows, or lower, to meet its group, so every cord
// runs right, then down; and grows a row for each jack its calls and stubs
// plug past its rows. Bent cords turn down in the order of their jacks'
// rows, then their calls', the first at the bends' room's last column, each
// next bendsApart further left, or 2, or 1, where the room holds them no
// further apart. It draws lanes in place of cords where its parts don't fit,
// as under 100 columns, and wherever the bent cords outnumber the columns of
// the steady room, as steadyRoom has it, so neither turns on a move.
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

// patchedLines are the lines of the accounts given, by their ids, as patched
// keeps them, in their order, and how many calls they hold between them.
func patchedLines(patched views.Patched, accounts []string) ([]views.PatchedLine, int) {
	kept := make([]views.PatchedLine, len(accounts))
	calls := 0
	for i, account := range accounts {
		kept[i] = patched.Line(account)
		calls += len(kept[i].Calls)
	}
	return kept, calls
}

// keyed has l's key where its lines and calls and the key under them fit a
// view rows tall, as keyPlaced has them, boardKeyGap rows apart at the
// least, reporting whether they do.
func (l *boardLayout) keyed(rows int) bool {
	at, ok := keyPlaced(rows, l.rows, boardKeyGap)
	if ok {
		l.keyAt = at
	}
	return ok
}

// boardSpacing is how far apart the board's rows are laid: the blank rows
// after each line but the last, and after each group of calls.
type boardSpacing struct {
	apart, group int
}

// The Switchboard's parts down the view, in keyPlaced's order.
const (
	keyedContentPart = iota
	keyedSparePart
	keyedKeyPart
)

// keyPlaced is the row of a view rows tall the Switchboard's key starts on,
// under content rows of its board or lanes, as flex lays them: the content;
// the rows spare, which take what's left; and the key, boardKeyRows, gap
// rows on at the least. It reports whether they fit.
func keyPlaced(rows, content, gap int) (int, bool) {
	// The key's last row is the one over the key line, under the view.
	s, ok := flex.Lay(rows+1, []flex.Part{
		keyedContentPart: {Least: content, Natural: content},
		keyedSparePart:   {Grows: true},
		keyedKeyPart:     {Least: boardKeyRows, Natural: boardKeyRows, Gap: gap},
	}...)
	return s[keyedKeyPart].At, ok
}

// layLines lays out the calls and the lines at l's step, set apart as
// spacing has it, and the rows they take: each group of calls from the row
// after the group above's blank rows, and each line from the spacing's rows
// after the line above, or lower, as laid has it. At step 5, where the lines
// scroll an account at a time, a group starts no higher than the row after
// the line above, so each account's rows, from its first to its line's
// last, as laidLine has them, start below the account above's. The lines
// are kept, as patchedLines has them, in the order of lines' accounts; and
// each laying out lays the calls and lines over the last's, in the same
// storage, as the layout tries one spacing after another.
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

// laid lays the line out at the step given, of windows windows, from row next
// or lower, so each of its calls is on its jack's row or above it, and
// returns the row after it.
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

// lineRows are the rows a line of windows windows takes at a step, before it
// grows: at step 1, its name row and a row a window, a blank row between
// windows; at step 2, without those blank rows; at step 3, two rows; and at
// steps 4 and 5, one.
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

// gapAfter is the blank rows after each line at l's step at the least: two
// at step 1, one at step 2, and none from step 3.
func (l boardLayout) gapAfter() int {
	switch l.step {
	case 1:
		return 2
	case 2:
		return 1
	}
	return 0
}

// plugged has each call's cord end on its jack's row, on its line.
func (l *boardLayout) plugged() {
	i := 0
	for _, ln := range l.lines {
		for _, c := range ln.patched.Calls {
			l.calls[i].cord.to = ln.top + c.Jack
			i++
		}
	}
}

// bend is l with its bent cords' bends set in its bends' room, as
// sessionsLaid has them, or drawing lanes, where its steady room can't hold
// them a column apart. The steady room is never wider than the room laid,
// so where it holds them, the room laid does.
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

// bendsApartIn is how far apart n bent cords turn down in a bends' room of
// room columns: bendsApart, or closer, a column at the least, reporting
// false where even that doesn't hold them.
func bendsApartIn(room, n int) (int, bool) {
	for apart := bendsApart; apart >= 1; apart-- {
		if (n-1)*apart <= room-1 {
			return apart, true
		}
	}
	return 0, false
}

// line is the line of the account with the given id, reporting false where
// the layout has none.
func (l boardLayout) line(account string) (laidLine, bool) {
	i := slices.IndexFunc(l.lines, func(ln laidLine) bool { return ln.account == account })
	if i < 0 {
		return laidLine{}, false
	}
	return l.lines[i], true
}

// jackRow is the row of the jack given of the line of the account with the
// given id, reporting false where the layout has no such line.
func (l boardLayout) jackRow(account string, jack int) (int, bool) {
	ln, ok := l.line(account)
	return ln.top + jack, ok
}
