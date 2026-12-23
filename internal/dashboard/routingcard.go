package dashboard

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/leeovery/switchboard/internal/dashboard/flex"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

// The card lays out at least the cursor's row, so on a very short terminal it
// is taller than routingSpare allows, and Card.shown cuts its body.
const routingSpare = 4

// The outcome's rows are kept at their longest, so picking never moves the
// card.
const (
	outcomeRows        = 4
	sessionOutcomeRows = 2
)

const (
	choiceName      = 2
	stateGap        = 4
	choiceUsesApart = 11
	endGap          = 2
)

const sessionRowApart = 2

func stateCells() int {
	return max(RoutingRow{Open: true}.stateWords().width(), RoutingRow{}.stateWords().width())
}

func widestHeld() string {
	var now time.Time
	another := now.AddDate(0, 0, 1)
	return slices.MaxFunc([]string{till(status.AtLimit, another, now), till(status.AtCap, another, now)}, func(a, b string) int {
		return ansi.StringWidth(a) - ansi.StringWidth(b)
	})
}

// The reason names the token, never a family, as the router bars a token on a
// 401 alone.
func tokenRefused(r status.Refusal) string {
	return "token " + r.Answer()
}

// "token refused (401)" fits within it too.
func endLeast() int {
	return ansi.StringWidth(widestHeld())
}

func (r RoutingCard) widestUses() int {
	widest := 0
	for _, row := range r.Rows {
		for i, w := range row.Windows {
			if !w.None {
				row.Windows[i].Figure = Figure{Used: 1, Read: true}
			}
		}
		widest = max(widest, row.windowsWords().width())
	}
	return widest
}

const oneLineNameKept = 11

const narrowGap = 1

type choiceColumns struct {
	name, state, windows, endGap int
	stacked                      bool
}

func (r RoutingCard) rowParts() []flex.Part {
	use := r.widestUses()
	name := labelColumn(r.widestName())
	name.Least = max(name.Least, min(name.Natural, oneLineNameKept))
	return []flex.Part{
		{Least: choiceName, Natural: choiceName},
		name,
		{Least: stateCells(), Natural: stateCells(), Gap: nameGap},
		{Least: use, Natural: use, Gap: stateGap},
		{Least: endLeast(), Natural: endLeast(), Gap: endGap},
	}
}

func (r RoutingCard) widestName() int {
	names := make([]string, len(r.Rows))
	for i, row := range r.Rows {
		names[i] = row.Name
	}
	return widestNamed(names)
}

func (r RoutingCard) natural() int {
	s, _ := flex.Lay(math.MaxInt, r.rowParts()...)
	last := s[len(s)-1]
	return last.At + last.Size + 2*cardInset
}

// The parts are the card's, never what a row says, so every row is laid out
// alike.
func (r RoutingCard) columns(width int) choiceColumns {
	parts := r.rowParts()
	if s, oneLine := flex.Lay(width, parts...); oneLine {
		return choiceColumns{name: s[1].Size, state: s[2].At, windows: s[3].At, endGap: endGap}
	}
	s, gap := r.stackedNames(width, parts[0])
	uses := parts[3]
	uses.Gap = 0
	w, _ := flex.Lay(width, flex.Part{Natural: s[2].At}, uses)
	return choiceColumns{name: s[1].Size, state: s[2].At, windows: w[1].At, endGap: gap, stacked: true}
}

func (r RoutingCard) stackedNames(width int, key flex.Part) ([]flex.Span, int) {
	name := labelColumn(r.widestName())
	whole := name
	whole.Least = min(whole.Natural, whole.Most)
	if s, fits := flex.Lay(width, key, whole, r.afterName(nameGap, endGap)); fits {
		return s, endGap
	}
	s, _ := flex.Lay(width, key, name, r.afterName(narrowGap, narrowGap))
	return s, narrowGap
}

func (r RoutingCard) afterName(gap, end int) flex.Part {
	cells := max(stateCells()+end+endLeast(), r.autoNatural())
	return flex.Part{Least: cells, Natural: cells, Gap: gap}
}

// RoutingCard is built afresh by the watch at each read while the card is
// open.
type RoutingCard struct {
	Mode    RoutingMode
	Session RoutingSession
	Rows    []RoutingRow
	Picked  []string
	// Unsent are picked accounts the sent pin leaves out, as the router refuses a
	// pin to an account with no usable token.
	Unsent []string
	Cursor int
	Move   bool
	Moving int
	// Cost is nil where none is known.
	Cost *ledger.Picodollars
	// Refused is "" while the router hasn't refused.
	Refused string
}

type RoutingMode int

const (
	NewSessions RoutingMode = iota
	ThisSession
)

// RoutingSession's Home "" shows Dir whole, and Auto "" means the router
// can't say where it would go.
type RoutingSession struct {
	ID, Dir, Home, On, Auto string
}

type RoutingRow struct {
	Account  string
	Name     string
	Open     bool
	Reason   string
	Capped   bool
	Windows  [2]RoutingWindow
	Running  int
	Pickable bool
}

// Figure is a window's use, 0 to 1. None means the account has no limit in the
// window, not that it's unread.
type Figure struct {
	Used              float64
	Read, Stale, None bool
}

type RoutingWindow struct {
	Key, Name string
	Figure
}

// RoutingRows counts sessions as ROUTING does. A nil sessions means no listing,
// an empty one a listing of none.
func RoutingRows(m status.Moment, sessions []status.Session, s views.Stream) []RoutingRow {
	rows := []RoutingRow{{Name: "auto", Open: true, Pickable: true}}
	var running map[string]int
	if sessions != nil {
		running = views.RunningCountsOf(m, sessions, s)
	}
	shared := m.SharedWindows()
	for _, a := range m.Accounts {
		row := RoutingRow{Account: a.ID, Name: name(a), Pickable: pickable(a), Running: views.SessionsOn(a, running)}
		for j, key := range shared[:min(len(shared), len(row.Windows))] {
			w, _ := a.Window(key)
			row.Windows[j] = RoutingWindow{Key: key, Name: status.InProse(status.NameOfKey(key)), Figure: figureOf(w)}
		}
		row.Reason, row.Capped = closedBy(a, m.Now)
		row.Open = row.Reason == ""
		rows = append(rows, row)
	}
	return rows
}

func pickable(a status.AccountNow) bool {
	return a.TokenSet && !a.TokenRefused && a.RefusedRead == 0 && !limited(a)
}

// A refused read is said even where a limit holds too: only a clean read lifts
// it.
func closedBy(a status.AccountNow, now time.Time) (reason string, capped bool) {
	switch {
	case !a.TokenSet:
		return prose.Tokenless(a.TokenForeign), false
	case a.RefusedRead != 0:
		said, _ := a.RefusedRead.Said()
		return said, false
	case limited(a):
		return till(status.AtLimit, a.Back, now), false
	case a.TokenRefused:
		return tokenRefused(a.Refusal), false
	case a.CapHolds:
		return till(status.AtCap, a.Back, now), true
	}
	return "", false
}

func till(what string, t time.Time, now time.Time) string {
	if until := status.Till(now, t); until != "" {
		return what + " " + until
	}
	return what
}

func figureOf(w status.WindowNow) Figure {
	if drawsEmpty(w) {
		return Figure{None: w.Without()}
	}
	return Figure{Used: w.Used, Read: true, Stale: w.Kind == status.WindowStale}
}

func sharedWeek(a status.AccountNow) (status.WindowNow, bool) {
	return windowWhere(a, func(w status.WindowNow) bool { return w.Shared && quota.WeekLong(w.Key) })
}

func windowWhere(a status.AccountNow, is func(status.WindowNow) bool) (status.WindowNow, bool) {
	if i := slices.IndexFunc(a.Windows, is); i >= 0 {
		return a.Windows[i], true
	}
	return a.Window("")
}

func (r RoutingCard) card(f Frame) Card {
	width := f.cardWidth(r.natural())
	content := width - 2*cardInset
	at := r.columns(content)
	above := slices.Concat(r.opening(content), []line{nil}, r.sessionRows(at, content))
	below := slices.Concat(r.moveRows(), r.outcome(content))
	rows, lit, scroll := r.inView(at, content, f.bodyRoom(routingSpare, true)-len(above)-len(below))
	lit.first += len(above)
	return Card{title: r.title(), width: width, body: slices.Concat(above, rows, below), keys: r.keys(content), scroll: scroll, lit: lit}
}

func (r RoutingCard) title() string {
	switch {
	case r.Mode == ThisSession:
		return "ROUTING · THIS SESSION"
	case r.Move:
		return "ROUTING · NEW AND RUNNING SESSIONS"
	}
	return "ROUTING · NEW SESSIONS"
}

const (
	pickNew     = "Pick the accounts new sessions go to."
	pickRunning = "Pick the accounts new and running sessions go to."
	pickSession = "Pick the account this session goes to."
)

// The line keeps the rows of its longer form, so ticking m never moves the
// card.
func (r RoutingCard) opening(width int) []line {
	if r.Mode == ThisSession {
		return line{{pickSession, secondaryInk}}.wrap(width)
	}
	said := pickNew
	if r.Move {
		said = pickRunning
	}
	return atLeast(line{{said, secondaryInk}}.wrap(width), len(line{{pickRunning, secondaryInk}}.wrap(width)))
}

func (r RoutingCard) sessionRows(at choiceColumns, width int) []line {
	if r.Mode != ThisSession {
		return nil
	}
	return []line{r.sessionRow(width, !at.stacked), nil}
}

func (r RoutingCard) sessionRow(width int, pathed bool) line {
	s := r.Session
	var on line
	if s.On != "" {
		on = line{{"runs on ", mutedInk}, {asLabelled(r.names([]string{s.On})[0]), titleInk}}
	}
	room := width - on.width() - endGap
	row := line{{status.ShownID(s.ID), titleInk}}
	if name := status.DirName(s.Dir, max(room-row.width()-sessionRowApart, 1)); name != "" {
		row = slices.Concat(row, line{spaces(sessionRowApart), {name, mutedInk}})
	}
	if path := pathIn(s.Dir, s.Home, room-row.width()-sessionRowApart); pathed && path != "" {
		row = slices.Concat(row, line{spaces(sessionRowApart), {path, secondaryInk}})
	}
	return atEnd(row, on, width, endGap)
}

func pathIn(dir, home string, room int) string {
	if room < ansi.StringWidth(status.DirName(dir, math.MaxInt))+2 {
		return ""
	}
	return status.DirPath(dir, home, room)
}

func atLeast(lines []line, rows int) []line {
	return append(lines, make([]line, max(rows-len(lines), 0))...)
}

var cardOut = outForm{inks: subtleOut}

// Once scrolled, inView fills all of room, so stacked rows never move the card
// as the cursor does.
func (r RoutingCard) inView(at choiceColumns, width, room int) ([]line, bodyRows, cardScroll) {
	choices := make([][]line, len(r.Rows))
	heights := make([]int, len(r.Rows))
	for i, row := range r.Rows {
		choices[i] = r.choice(row, at, width)
		heights[i] = len(choices[i])
	}
	cursor := min(max(r.Cursor, 0), len(heights)-1)
	first, end := scrolledTo(heights, cursor, room)
	var lines []line
	var lit bodyRows
	if first > 0 {
		lines = append(lines, outOfView(first, 0, width, cardOut))
	}
	for i := first; i < end; i++ {
		if i == cursor {
			lit = bodyRows{first: len(lines), n: heights[i]}
		}
		lines = append(lines, choices[i]...)
	}
	if end < len(choices) {
		lines = append(lines, outOfView(0, len(choices)-end, width, cardOut))
	}
	if first > 0 || end < len(choices) {
		lines = atLeast(lines, room)
	}
	return lines, lit, cardScroll{above: first, below: len(choices) - end}
}

func scrolledTo(heights []int, cursor, room int) (first, end int) {
	if fitting(heights, room) == len(heights) {
		return 0, len(heights)
	}
	if end = fitting(heights, room-1); cursor < end {
		return 0, end
	}
	end, room = cursor+1, room-1
	if end < len(heights) {
		room--
	}
	for first = end; first > 0 && heights[first-1] <= room; first-- {
		room -= heights[first-1]
	}
	return min(first, cursor), end
}

func fitting(heights []int, room int) int {
	for i, h := range heights {
		if room -= h; room < 0 {
			return i
		}
	}
	return len(heights)
}

func (r RoutingCard) choice(row RoutingRow, at choiceColumns, width int) []line {
	head := line{r.mark(row), spaces(choiceName - 1), {labelledIn(row.Name, at.name), titleInk}}
	if row.Account == "" {
		return []line{padTo(head, at.state, r.autoChooses(width-at.state))}
	}
	named := padTo(head, at.state, row.stateWords())
	windows := row.windowsWords()
	if at.stacked {
		return []line{atEnd(named, row.sideWords(), width, at.endGap), padTo(nil, at.windows, windows).fit(width)}
	}
	return []line{atEnd(padTo(named, at.windows, windows), row.sideWords(), width, at.endGap)}
}

func (row RoutingRow) stateWords() line {
	if row.Open {
		return line{{"open", positiveInk}}
	}
	return line{{"closed", reasonInk(row)}}
}

func (row RoutingRow) windowsWords() line {
	var words line
	for i, w := range row.Windows {
		if w.Name != "" {
			words = padTo(words, i*choiceUsesApart, figureWords(w.Name, w.Figure))
		}
	}
	return words
}

func (r RoutingCard) autoChooses(room int) line {
	return firstFit(room, r.autoForms(r.Session.Auto)...)
}

func (r RoutingCard) autoForms(id string) []line {
	chooses := line{{"the router chooses", mutedInk}}
	if r.Mode != ThisSession || id == "" {
		return []line{chooses}
	}
	named := slices.Concat(chooses, line{{": ", mutedInk}, {asLabelled(r.names([]string{id})[0]), titleInk}})
	return []line{slices.Concat(named, line{{" for now", mutedInk}}), named}
}

func (r RoutingCard) autoNatural() int {
	widest := r.autoForms("")[0].width()
	for _, row := range r.Rows {
		if row.Account != "" {
			widest = max(widest, r.autoForms(row.Account)[0].width())
		}
	}
	return widest
}

// A pin set from the command line can pick a row that can't be picked here.
func (r RoutingCard) mark(row RoutingRow) span {
	picked, unpicked := r.Mode.marks()
	switch {
	case r.picks(row):
		return span{picked, keyInk}
	case row.Pickable:
		return span{unpicked, dimInk}
	default:
		return spaces(1)
	}
}

func (m RoutingMode) marks() (picked, unpicked string) {
	if m == ThisSession {
		return "●", "○"
	}
	return "■", "□"
}

func (r RoutingCard) picks(row RoutingRow) bool {
	if row.Account == "" {
		return len(r.Picked) == 0
	}
	return slices.Contains(r.Picked, row.Account)
}

func reasonInk(row RoutingRow) ink {
	if row.Capped {
		return warningInk
	}
	return errorInk
}

func (row RoutingRow) sideWords() line {
	switch {
	case !row.Open:
		return line{{row.Reason, reasonInk(row)}}
	case row.Running > 0:
		return line{{strconv.Itoa(row.Running), strongInk}, {" running", mutedInk}}
	default:
		return nil
	}
}

func figureWords(window string, f Figure) line {
	if f.None {
		return lacked(window).full
	}
	return slices.Concat(line{{window + " ", mutedInk}}, usageBar{used: f.Used, empty: !f.Read, stale: f.Stale}.percentage())
}

func padTo(l line, column int, after line) line {
	return slices.Concat(l, line{spaces(column - l.width())}, after)
}

// A cut can drop the spaces before its ellipsis, so end is placed again to
// reach the edge.
func atEnd(l, end line, width, gap int) line {
	l = l.fit(width)
	at := min(l.width()+gap, width)
	cut := end.fit(width - at)
	if cut.width() == end.width() {
		at = width - cut.width()
	}
	return padTo(l, at, cut)
}

func (r RoutingCard) moveRows() []line {
	if r.Mode == ThisSession {
		return []line{nil}
	}
	return []line{nil, r.moveRow(), nil}
}

func (r RoutingCard) moveRow() line {
	box := span{"□", dimInk}
	if r.Move {
		box = span{"■", keyInk}
	}
	return line{box, spaces(1), {"m", keyInk}, {"  also move the sessions running", secondaryInk}}
}

func (r RoutingCard) outcome(width int) []line {
	said := []line{{{prose.Clean(r.Refused), errorInk}}}
	if r.Refused == "" {
		said = r.sentences()
	}
	var lines []line
	for _, sentence := range said {
		lines = append(lines, sentence.wrap(width)...)
	}
	room := r.outcomeRoom(width)
	return atLeast(cutTo(lines, room, width), room)
}

// Past these the outcome is cut to the room kept.
const (
	widestMoving = "9999"
	widestCost   = "$9999.99"
)

// It measures the longest of what sentences says, so change the two together.
// The room is measured with every account named. Any pick says fewer and
// shorter words, and as wrap fills each row first, never takes more rows.
func (r RoutingCard) outcomeRoom(width int) int {
	if r.Mode == ThisSession {
		return r.sessionRoom(width)
	}
	var names []string
	for _, row := range r.Rows {
		if row.Account != "" {
			names = append(names, "or "+row.Name+",")
		}
	}
	return max(outcomeRows, wrappedRows(width,
		"New sessions go to "+strings.Join(names, " ")+" When both are full, the router chooses.",
		"The "+widestMoving+" sessions running elsewhere moves there too.",
		"Rebuilding their caches costs ≈ "+widestCost+".",
	), wrappedRows(width, autoChooses))
}

// As outcomeRoom, any pick says no more words than the move to the widest name.
func (r RoutingCard) sessionRoom(width int) int {
	widest := ""
	for _, row := range r.Rows {
		if row.Account != "" && ansi.StringWidth(row.Name) > ansi.StringWidth(widest) {
			widest = row.Name
		}
	}
	return max(sessionOutcomeRows, wrappedRows(width,
		"This session moves to "+widest+" on its next request.",
		"Rebuilding its cache costs ≈ "+widestCost+".",
	), wrappedRows(width, sessionFollows))
}

func wrappedRows(width int, sentences ...string) int {
	rows := 0
	for _, said := range sentences {
		rows += len(line{{said, secondaryInk}}.wrap(width))
	}
	return rows
}

func cutTo(lines []line, rows, width int) []line {
	if len(lines) <= rows {
		return lines
	}
	last := lines[rows-1]
	for _, l := range lines[rows:] {
		last = slices.Concat(last, line{spaces(1)}, l)
	}
	return append(lines[:rows-1:rows-1], last.fit(width))
}

const (
	autoChooses    = "The router chooses an account for each new session."
	sessionFollows = "This session follows the router."
)

func (r RoutingCard) sentences() []line {
	if r.Mode == ThisSession {
		return r.sessionSentences()
	}
	sends := r.sends()
	if len(sends) == 0 {
		return []line{{{autoChooses, secondaryInk}}}
	}
	said := []line{slices.Concat(
		line{{"New sessions go to ", secondaryInk}}, either(r.names(sends), titleInk, secondaryInk),
		line{{". When " + whenFull(len(sends)) + " full, the router chooses.", secondaryInk}},
	)}
	if !r.Move || r.Moving == 0 {
		return said
	}
	sessions, caches := " sessions running elsewhere move there too.", "Rebuilding their caches costs "
	if r.Moving == 1 {
		sessions, caches = " session running elsewhere moves there too.", "Rebuilding its cache costs "
	}
	said = append(said, line{{"The ", secondaryInk}, {strconv.Itoa(r.Moving), titleInk}, {sessions, secondaryInk}})
	return append(said, r.costs(caches)...)
}

func (r RoutingCard) sessionSentences() []line {
	sends := r.sends()
	if len(sends) == 0 {
		return []line{{{sessionFollows, secondaryInk}}}
	}
	named := span{r.names(sends[:1])[0], titleInk}
	if sends[0] == r.Session.On {
		return []line{{{"This session stays on ", secondaryInk}, named, {".", secondaryInk}}}
	}
	moves := line{{"This session moves to ", secondaryInk}, named, {" on its next request.", secondaryInk}}
	return append([]line{moves}, r.costs("Rebuilding its cache costs ")...)
}

func (r RoutingCard) costs(opening string) []line {
	if r.Cost == nil || *r.Cost <= 0 {
		return nil
	}
	return []line{{{opening, secondaryInk}, {"≈ " + r.Cost.Cents(), alertInk}, {".", secondaryInk}}}
}

func (r RoutingCard) sends() []string {
	return slices.DeleteFunc(slices.Clone(r.Picked), func(id string) bool { return slices.Contains(r.Unsent, id) })
}

func whenFull(picked int) string {
	switch picked {
	case 1:
		return "it's"
	case 2:
		return "both are"
	default:
		return "all are"
	}
}

func (r RoutingCard) names(ids []string) []string {
	names := make([]string, len(ids))
	for i, id := range ids {
		names[i] = prose.Clean(id)
		if j := slices.IndexFunc(r.Rows, func(row RoutingRow) bool { return row.Account == id }); j >= 0 {
			names[i] = r.Rows[j].Name
		}
	}
	return names
}

func (r RoutingCard) keys(width int) []Key {
	picking := []Key{{Key: "↑↓", Does: "move"}, {Key: "space", Does: "tick"}}
	running := []Key{{Key: "m", Does: "move running"}}
	if r.Mode == ThisSession {
		picking[1].Does, running = "pick", nil
	}
	kept := []Key{{Key: "enter", Does: "apply"}, {Key: "esc", Does: "cancel"}}
	for _, keys := range [][]Key{slices.Concat(picking, running, kept), slices.Concat(picking, kept), slices.Concat(picking[1:], kept)} {
		if keyRow(keys).width() <= width {
			return keys
		}
	}
	return kept
}
