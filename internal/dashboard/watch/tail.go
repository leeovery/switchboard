package watch

import (
	"maps"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/views"
)

// ledgerTail is today's lines. One mark serves every reader, so each read has to feed
// them all. day is zero before the first read, and owed is set by the stream opening.
// whole counts reads of today that a page or the List makes for itself. No read of the
// tail runs beside one: the mark would pass where it ends, and lines would be missed.
type ledgerTail struct {
	tailRead
	due     bool
	owed    bool
	reading bool
	whole   int
}

type tailRead struct {
	mark ledger.Mark
	day  views.LedgerDay
	at   time.Time
}

// Each reader is as the read grew it, nil if it wasn't read for it. retells is set if
// the store now tells otherwise of a request it held.
type tailedMsg struct {
	tailRead
	lines   tailLines
	days    views.SessionDays
	log     *logGrown
	page    *pageTaken
	held    *views.HeldSessions
	retells bool
}

// afresh means gained is every line of today, not only those since the mark. days are
// earlier days read again whole, by date, each read once for every reader.
type tailLines struct {
	gained []ledger.Held
	afresh bool
	days   map[string][]ledger.Held
}

func (r tailLines) all() [][]ledger.Held {
	return append([][]ledger.Held{r.gained}, slices.Collect(maps.Values(r.days))...)
}

func (t ledgerTail) unread() bool {
	return t.day.Date == ""
}

func (t ledgerTail) readOn(today views.LedgerDay) bool {
	return t.day.Date == today.Date
}

func (t ledgerTail) turned(today views.LedgerDay) bool {
	return !t.unread() && t.day.Date != today.Date
}

// The day the tail was last read on is among them, as its lines after the mark were
// never read.
func (t ledgerTail) missed(today views.LedgerDay) []string {
	if !t.turned(today) {
		return nil
	}
	return dayfile.Span(t.day.Start, dayfile.DayStart(today.Start, -1))
}

func (t ledgerTail) busy() bool {
	return t.reading || t.whole > 0
}

func (t ledgerTail) asking() ledgerTail {
	t.reading, t.due, t.owed = true, false, false
	return t
}

// A read under way may have read the files before the stream opened, and the stream
// never tells of a request that ended between the two. So only a read asked from now
// on pays what's owed.
func (t ledgerTail) streamOpened() ledgerTail {
	t.due, t.owed = true, true
	return t
}

func (t ledgerTail) read(r tailRead) ledgerTail {
	t.reading, t.tailRead = false, r
	return t
}

func (t ledgerTail) wholeAsked() ledgerTail {
	t.whole++
	return t
}

func (t ledgerTail) wholeLanded() ledgerTail {
	t.whole--
	return t
}

// Runs off the event loop, so it works on the readers as they stood when it was asked.
// tailed joins what changed since.
func (m Model) readTail(now time.Time) (Model, tea.Cmd) {
	m, t := m.askingTail(now, false)
	return m, func() tea.Msg {
		read, next := readLines(t.r.ledger, t.mark, t.late)
		logged := t.log.logged(t.r, read)
		msg, gains := t.took(read, next, t.log.wants(logged))
		if msg.held != nil && t.log != nil {
			msg.log = t.log.grown(t.r, logged, views.LogTaking{Held: *msg.held, Gains: gains, Stream: t.log.stream, Now: now})
		}
		return msg
	}
}

type tailReading struct {
	r     logReaders
	mark  ledger.Mark
	today views.LedgerDay
	now   time.Time
	days  daysFeed
	log   *logFold
	page  *pageFold
	held  *heldFold
	late  []string
}

// Every reader takes in every late day read, even one it didn't ask for: once a line
// is read, the stream lets its request go, so a reader the line passed by would lose
// the request. Readers are fed whether or not they show, as the mark moves on for all.
// If the read opens the Log, it reads all of today from no mark.
func (m Model) askingTail(now time.Time, opens bool) (Model, tailReading) {
	t := tailReading{r: m.logReaders(), mark: m.tail.mark, today: views.Today(now), now: now, days: m.daysFeed(now)}
	if opens {
		t.mark = ledger.Mark{}
	}
	if m.log.opened {
		m = m.requestsBuilt(now)
		f := m.logFold(now)
		t.log, m.log.reading, m.log.awaited = &f, true, f.awaited
	}
	t.page = m.pageFold(now)
	if opens {
		t.held = m.storeFold(now, true)
	} else {
		t.held = m.heldFold(now)
	}
	m = m.pageAwaiting(t.page).heldAwaiting(t.held)
	t.late = lateDays(t.days.owed, t.log, t.page, t.held)
	if t.log != nil {
		t.log.late = m.log.spanned(t.late)
	}
	if t.held != nil {
		t.held.late = t.late
	}
	m.tail = m.tail.asking()
	return m, t
}

// logged are the sessions of the Log's lines, which the store has to hold.
func (t tailReading) took(read tailLines, next ledger.Mark, logged []string) (tailedMsg, views.SessionGains) {
	msg := tailedMsg{mark: next, day: t.today, at: t.now, lines: read, days: t.days.fed(read, t.now)}
	var gains views.SessionGains
	if t.held != nil {
		fed, g := t.held.fed(t.r, read, logged, t.now)
		msg.held, msg.retells, gains = &fed, g.Retell(), g
	}
	if t.page != nil {
		msg.page = t.page.taken(t.today)
	}
	return msg, gains
}

// One read of the ledger runs at a time. One owed to the traces is made even if no
// reader follows the tail.
func (m Model) followTail() (Model, tea.Cmd) {
	if !m.tail.due || m.tail.busy() || m.cfg.Ledger == nil || m.log.reading || m.sessionsTab.reading || m.pending != "" {
		return m, nil
	}
	if !m.tail.owed && !m.tailFollowed() {
		return m, nil
	}
	return m.readTail(m.now())
}

// The Log, the List and a page are followed once opened, whatever shows. The stream
// follows until the lines of its ended requests are read, and the store while it holds
// a session, so it can let go of what nobody wants.
func (m Model) tailFollowed() bool {
	return m.log.opened || m.sessionsTab.listed || m.session != nil || m.accountsToday() || m.pastDayTailed(m.now()) || m.traffic.awaitsLines() ||
		m.held.Len() > 0
}

func lateDays(owed []string, log *logFold, page *pageFold, held *heldFold) []string {
	late := slices.Clone(owed)
	if log != nil {
		late = append(late, log.late...)
	}
	if page != nil {
		late = append(late, page.late...)
	}
	if held != nil {
		late = append(late, held.late...)
	}
	return slices.Compact(slices.Sorted(slices.Values(late)))
}

func readLines(l views.Ledger, mark ledger.Mark, late []string) (tailLines, ledger.Mark) {
	gained, next, afresh := l.Today(mark)
	read := tailLines{gained: gained, afresh: afresh, days: make(map[string][]ledger.Held, len(late))}
	for _, date := range late {
		read.days[date] = l.Day(date)
	}
	return read, next
}

// The store the read fed is a copy from before, so it takes in the sessions merged
// since. The page comes after it, as it takes its session from the store. The lines
// are held for letGo only now, once every reader has them.
func (m Model) tailed(msg tailedMsg) Model {
	m.tail = m.tail.read(msg.tailRead)
	m.sessionDays = m.sessionDays.tailFed(msg.days).bounded(m.daysFrom(msg.at), dayfile.DateOf(msg.at))
	m = m.traced(msg.lines.gained)
	if msg.held != nil {
		m = m.holding(msg.held.With(m.merged), msg.retells || m.mergedAny)
	}
	m.merged, m.mergedAny = views.HeldSessions{}, false
	if msg.log != nil {
		m.log = m.log.grown(*msg.log)
	}
	if msg.page != nil {
		m = m.pageTook(*msg.page, msg.lines)
	}
	m.traffic = m.traffic.lined(msg.lines.all()...)
	return m
}

// A request goes only once its line is in every reader. The Log can show a row whose
// line lies on a day before those it has read, so that one is kept until it reads back
// to it.
func (m Model) letGo() Model {
	if !m.traffic.holdsLines() {
		return m
	}
	log := m.log
	m.traffic = m.traffic.letGo(func(r views.Told) bool { return log.opened && log.read.ShowsTold(r, log.from) })
	return m
}
