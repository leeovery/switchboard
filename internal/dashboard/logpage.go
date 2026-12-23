package dashboard

import (
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

type LogView int

const (
	LogRequests LogView = iota
	LogEvents
)

var logViews = []string{"Requests", "Events"}

type LogPage struct {
	Shown    LogView
	Read     bool
	Requests views.LogTable
	Events   views.EventsTable
	Totals   []views.DayTotals
	From     views.LedgerDay
	Today    views.LedgerDay
	Columns  LogTicks
	Filter   views.LogFilter
	Shows    views.EventFilter
	Stands   [2]LogStand
	Live     bool
	Stream   views.Stream
	Written  time.Time
	// AtReach is set once the tables span back as far as lines of Reach's filter go, so there's
	// nothing to read further back.
	AtReach bool
	Finding LogFinding
	lined   *heldLines
}

// The zero LogStand follows. filledAt is the rows of the tallest view the table has filled, or
// given up filling; 0 till then. After that it reads back only as its top is reached, or, where it
// refills, as a following view grows.
type LogStand struct {
	paused    bool
	top, foot LogKey
	chosen    LogKey
	choosing  bool
	mark      views.LogMark
	filledAt  int
}

// LogKey names a line across rebuilds of its table.
type LogKey struct {
	request views.LineKey
	event   views.EventKey
	other   string
}

func (k LogKey) is(o LogKey) bool {
	return k.event.Run.Equal(o.event.Run) && k.event.ID == o.event.ID && k.other == o.other
}

const (
	oldestKey = "oldest"
	emptyKey  = "empty"
	ruleKey   = "rule "
)

type logLine struct {
	key    LogKey
	at     time.Time
	row    *views.RequestRow
	event  *views.LogEvent
	rule   *views.DayRule
	oldest *views.OldestDay
	empty  line
}

func (l logLine) choosable() bool {
	return l.row != nil || l.event != nil
}

type logLines interface {
	len() int
	at(i int) logLine
}

type madeLines []logLine

func (l madeLines) len() int         { return len(l) }
func (l madeLines) at(i int) logLine { return l[i] }

func (p LogPage) lines() logLines {
	if p.Shown == LogEvents {
		if h := p.lined; h != nil && h.of(p.Events.Lines, p.eventsEmpty()) {
			// A pointer, as a slice put in an interface allocates.
			return &h.lines
		}
		return p.eventLines()
	}
	return requestLines{table: p.Requests, empty: p.requestsEmpty()}
}

// Lined holds the Events' lines, so they're made once a build of the table, not at each read.
func (p LogPage) Lined() LogPage {
	if empty := p.eventsEmpty(); p.lined == nil || !p.lined.of(p.Events.Lines, empty) {
		p.lined = &heldLines{made: p.Events.Lines, empty: empty, lines: p.eventLines()}
	}
	return p
}

type heldLines struct {
	made  []views.EventsLine
	empty bool
	lines madeLines
}

// The very slice, by its first element, not one equal to it.
func (h heldLines) of(lines []views.EventsLine, empty bool) bool {
	return h.empty == empty && len(h.made) == len(lines) && (len(lines) == 0 || &h.made[0] == &lines[0])
}

func (p LogPage) stand() LogStand {
	return p.Stands[p.Shown]
}

func (p LogPage) standing(s LogStand) LogPage {
	p.Stands[p.Shown] = s
	return p
}

func (p LogPage) find(lines logLines, k LogKey) (int, bool) {
	if p.Shown == LogRequests && k.other == "" {
		return p.Requests.Find(k.request)
	}
	for i := range lines.len() {
		if lines.at(i).key.is(k) {
			return i, true
		}
	}
	return 0, false
}

func (p LogPage) window(lines logLines, s LogStand, rows int) (first, last int) {
	last = lines.len() - 1
	if !s.paused {
		return max(lines.len()-rows, 0), last
	}
	if foot, ok := p.find(lines, s.foot); ok {
		last = foot
		if last+1 < lines.len() && lines.at(last+1).empty != nil {
			last++
		}
	}
	top, ok := p.find(lines, s.top)
	if !ok {
		top = max(last-rows+1, 0)
		if at, chosen := p.lit(lines, s); chosen {
			top = min(top, at)
		}
	}
	first = min(top, last)
	return first, min(last, first+rows-1)
}

func (p LogPage) lit(lines logLines, s LogStand) (int, bool) {
	if !s.choosing {
		return 0, false
	}
	return p.find(lines, s.chosen)
}

// A view with no rows is placed as one a row tall, so it shows what's chosen as the terminal grows.
func placedRows(rows int) int {
	return max(rows, 1)
}

func (p LogPage) Turned(by int) LogPage {
	n := len(logViews)
	p.Shown = LogView(((int(p.Shown)+by)%n + n) % n)
	return p
}

func (p LogPage) Followed() LogPage {
	return p.standing(LogStand{filledAt: p.stand().filledAt})
}

func (p LogPage) Paused() bool {
	return p.stand().Paused()
}

func (s LogStand) Paused() bool {
	return s.paused
}

func (p LogPage) Chosen() (views.RequestRow, *views.LogEvent, bool) {
	lines := p.lines()
	i, ok := p.lit(lines, p.stand())
	if !ok {
		return views.RequestRow{}, nil, false
	}
	l := lines.at(i)
	if r := l.row; r != nil {
		return *r, nil, true
	}
	return views.RequestRow{}, l.event, true
}

func (p LogPage) Chose(by, rows int) LogPage {
	lines, s, rows := p.lines(), p.stand(), placedRows(rows)
	if !s.paused && (by > 0 || !holdsRow(lines)) {
		return p
	}
	if !s.paused {
		s = p.pausedAt(lines, rows)
	}
	_, last := p.window(lines, s, rows)
	at, chosen := p.lit(lines, s)
	switch {
	case !chosen:
		at = newestRow(lines, 0, last)
	default:
		at = nextRow(lines, at, by, p.footOf(lines, s))
	}
	if at < 0 {
		return p.standing(s)
	}
	return p.standing(p.choosing(lines, s, at, rows))
}

func (p LogPage) choosing(lines logLines, s LogStand, at, rows int) LogStand {
	s.chosen, s.choosing = lines.at(at).key, true
	switch first, last := p.window(lines, s, rows); {
	case at < first:
		s.top = lines.at(at).key
	case at > last:
		s.top = lines.at(max(at-rows+1, 0)).key
	}
	return s
}

func (p LogPage) Landed(at time.Time, rows int) LogPage {
	p.Shown = LogRequests
	i, ok := p.Requests.At(at)
	if !ok {
		return p
	}
	lines, rows := p.Followed().lines(), placedRows(rows)
	return p.standing(p.choosing(lines, p.Followed().pausedAt(lines, rows), i, rows))
}

func (p LogPage) Scrolled(by, rows int) LogPage {
	lines, s, rows := p.lines(), p.stand(), placedRows(rows)
	if lines.len() == 0 || !s.paused && (by >= 0 || !holdsRow(lines)) {
		return p
	}
	if !s.paused {
		s = p.pausedAt(lines, rows)
	}
	first, _ := p.window(lines, s, rows)
	foot := p.footOf(lines, s)
	to := min(max(first+by, 0), max(foot-rows+1, 0))
	s.top = lines.at(to).key
	return p.standing(s)
}

// The words saying there's nothing today are never the foot: they go once today's first line comes.
func (p LogPage) pausedAt(lines logLines, rows int) LogStand {
	s := p.stand()
	first, last := p.window(lines, s, rows)
	if lines.at(last).empty != nil && last > 0 {
		last--
	}
	s.paused, s.top, s.foot, s.mark = true, lines.at(first).key, lines.at(last).key, p.Requests.Mark()
	return s
}

func (p LogPage) footOf(lines logLines, s LogStand) int {
	if foot, ok := p.find(lines, s.foot); ok {
		return foot
	}
	return lines.len() - 1
}

func holdsRow(lines logLines) bool {
	return newestRow(lines, 0, lines.len()-1) >= 0
}

func newestRow(lines logLines, first, last int) int {
	for i := last; i >= first; i-- {
		if lines.at(i).choosable() {
			return i
		}
	}
	return -1
}

func nextRow(lines logLines, at, by, foot int) int {
	for i := at + by; i >= 0 && i <= foot; i += by {
		if lines.at(i).choosable() {
			return i
		}
	}
	return -1
}

func (p LogPage) Filling(rows int) LogPage {
	s := p.stand()
	if s.filledAt >= rows || !p.Read {
		return p
	}
	if p.lines().len() >= rows || p.reached() || p.AtReach {
		s.filledAt = rows
	}
	return p.standing(s)
}

func (p LogPage) WantsDayBefore(rows int) bool {
	if !p.Read || p.reached() {
		return false
	}
	lines, s := p.lines(), p.stand()
	if s.filledAt == 0 || !s.paused && rows > s.filledAt && p.refills(p.Shown) {
		return !p.AtReach && lines.len() < rows
	}
	first, _ := p.window(lines, s, rows)
	return s.paused && first == 0
}

func (p LogPage) reached() bool {
	return p.oldest() != nil || p.Shown == LogEvents && p.Events.Reached() || p.Shown == LogRequests && p.AtReach
}

func (p LogPage) oldest() *views.OldestDay {
	if p.Requests.Len() > 0 {
		return p.Requests.Line(0).Oldest
	}
	return nil
}

func (p LogPage) heading(width int, name func(id string) string) heading {
	h := heading{name: strings.ToUpper(Log.Title()), subTabs: logViews, shown: int(p.Shown)}
	if !p.Read {
		return h
	}
	count := p.headingCount()
	h.state, h.free = p.filterNames(name).said(), true
	h.right = logHeadingRight(count.forms(), h.state, width-h.named(new(laying), 0, false))
	h.compactRight = count.phone()
	return h
}

func (p LogPage) headingCount() logHeadingCount {
	if p.Shown == LogEvents {
		return todayCount(p.Events.Today.Shown, p.Events.Today.All)
	}
	count := p.today()
	return hiddenCount(count.Hidden(), kindsNamed(count.HiddenBy()))
}

func (p LogPage) today() views.LogCount {
	return p.Requests.Count(p.Today.Date)
}

var rowKindNames = map[views.RowKind]string{views.RowRequest: "requests", views.RowCheck: "checks", views.RowCount: "counts"}

func kindsNamed(kinds []views.RowKind) string {
	names := make([]string, len(kinds))
	for i, k := range kinds {
		names[i] = rowKindNames[k]
	}
	return strings.Join(names, " and ")
}

func (p LogPage) filterNames(name func(id string) string) logFilterNames {
	if p.Shown == LogEvents {
		return logFilterNames{sessions: namedEach(p.Shows.Sessions, p.namedSession), accounts: namedEach(p.Shows.Accounts, name)}
	}
	f := p.Filter
	return logFilterNames{
		sessions: namedEach(f.Sessions, p.namedSession), accounts: namedEach(f.Accounts, name), models: namedEach(f.Models, modelNamed), failed: f.Failed,
	}
}

func namedEach(ids []string, name func(id string) string) []string {
	var named []string
	for _, id := range ids {
		named = append(named, name(id))
	}
	return named
}

func (p LogPage) namedSession(id string) string {
	return sessionNamed(id, p.dirOf(id))
}

func (p LogPage) dirOf(id string) string {
	for _, l := range p.Requests.All() {
		if l.IsRow() && l.Row.Session == id && l.Row.Dir != "" {
			return l.Row.Dir
		}
	}
	for _, e := range p.Events.Rows {
		if e.Session == id && e.Dir != "" {
			return e.Dir
		}
	}
	return ""
}

func sessionNamed(id, dir string) string {
	return sessionIn(id, dir, secondaryInk, sessionColumnCells).plain()
}

func (p LogPage) state(rows int) logState {
	lines, s := p.lines(), p.stand()
	st := logState{shown: p.today().Shown, noun: "line", of: p.sessionAlone()}
	if p.Shown == LogEvents {
		st = logState{shown: p.Events.Today.Shown, noun: "event"}
	}
	switch {
	case s.paused:
		st.standing, st.at, st.fresh = logPaused, p.pausedTime(lines, s, rows), p.fresh(lines, s)
	case !p.Live:
		st.standing, st.at = logNotLive, p.Written
	}
	return st
}

func (p LogPage) pausedTime(lines logLines, s LogStand, rows int) time.Time {
	if at, ok := p.lit(lines, s); ok {
		return lines.at(at).at
	}
	_, last := p.window(lines, s, rows)
	if at := newestRow(lines, 0, last); at >= 0 {
		return lines.at(at).at
	}
	return time.Time{}
}

func (p LogPage) fresh(lines logLines, s LogStand) int {
	if p.Shown == LogRequests {
		n, _ := p.RequestsNew()
		return n
	}
	n := 0
	for i := p.footOf(lines, s) + 1; i < lines.len(); i++ {
		if lines.at(i).choosable() {
			n++
		}
	}
	return n
}

func (p LogPage) RequestsNew() (int, bool) {
	s := p.Stands[LogRequests]
	if !s.Paused() {
		return 0, false
	}
	return p.Requests.NewSince(s.mark), true
}

func (p LogPage) sessionAlone() string {
	if len(p.Filter.Sessions) != 1 {
		return ""
	}
	return status.ShownID(p.Filter.Sessions[0])
}

const logAroundTable = 2

func (f Frame) LogRows() int {
	return max(f.viewRows()-logAroundTable, 0)
}

// KeptFrom is the latest day the tables could span from and still fill what each has filled, and
// rows for the one shown. It's false if that's no later than From, or a table can't fill from any
// day.
func (p LogPage) KeptFrom(rows int) (views.LedgerDay, bool) {
	kept := p.Today
	for v, s := range p.Stands {
		need := s.filledAt
		if LogView(v) == p.Shown {
			need = max(need, rows)
		}
		if need == 0 {
			continue
		}
		day, ok := p.filledFrom(LogView(v), need)
		if !ok {
			return views.LedgerDay{}, false
		}
		if day.Date < kept.Date {
			kept = day
		}
	}
	return kept, kept.Date > p.From.Date
}

// Unfilled marks unfilled each table that can't fill its view from the days left once those
// before from are let go, so it reads back again once shown. It changes nothing drawn.
func (p LogPage) Unfilled(from views.LedgerDay) LogPage {
	for v, s := range p.Stands {
		if s.filledAt > 0 && !p.fillsFrom(LogView(v), s.filledAt, from) {
			p.Stands[v].filledAt = 0
		}
	}
	return p
}

// Requests built through another filter than the page's will be built again, so what they'd fill
// now says nothing.
func (p LogPage) fillsFrom(v LogView, rows int, from views.LedgerDay) bool {
	if v == LogRequests && !p.Requests.Filter().Equal(p.Filter) {
		return false
	}
	day, ok := p.filledFrom(v, rows)
	return ok && day.Date >= from.Date
}

func (p LogPage) filledFrom(v LogView, rows int) (views.LedgerDay, bool) {
	if v == LogEvents {
		return p.Events.FilledFrom(rows)
	}
	if p.requestsEmpty() {
		rows--
	}
	return p.Requests.FilledFrom(rows)
}
