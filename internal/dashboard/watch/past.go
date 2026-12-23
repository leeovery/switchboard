package watch

import (
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/views"
)

// last is the last 12 months, read once a run. back reaches to the earliest day
// any page has wanted, and a read reaching less far never replaces it.
type pastDays struct {
	last, back heldDays
	// held and backs count the changes to last and back, for the pages built of
	// them.
	held    int
	backs   int
	asked   int
	reading bool
	// A look since the last read asks for the days since.
	due bool
}

type heldDays struct {
	past views.Past
	// from is zero till the days are read.
	from, to time.Time
}

func (d heldDays) held() bool {
	return !d.from.IsZero()
}

// Days read from where the ledger began reach any day, as it holds nothing
// earlier.
func (d heldDays) reach(from, began time.Time) bool {
	return d.held() && (!from.Before(d.from) || !began.IsZero() && !began.Before(d.from))
}

type pastReadMsg struct {
	asked int
	days  heldDays
	back  bool
	beginning
}

type sinceMsg struct {
	asked int
	days  []ledger.Summary
	at    time.Time
	beginning
}

type beginning struct {
	// Zero if the ledger failed to say, or wasn't asked.
	began time.Time
	// The ledger holds no day yet, so it begins with today.
	none bool
	err  error
}

type begun struct {
	// Zero till a read tells it.
	began     time.Time
	beganNone bool
	warned    bool
}

// One read at a time, which Accounts, Runway and Trends share. What else is wanted
// waits for it to land.
func (m Model) readPast() (Model, tea.Cmd) {
	now := m.now()
	from, wanted := m.pastWanted(now)
	if !wanted && !m.trendsDaysWanted() || m.past.reading || m.cfg.Ledger == nil {
		return m, nil
	}
	switch _, reached := m.past.reaching(from, m.begun.began); {
	case !m.past.last.held():
		return m.readHeld(views.DaysFrom(0, now, m.cfg.WeekStarts), false, now)
	case wanted && !reached:
		return m.readHeld(from, true, now)
	case m.past.due:
		return m.readSince(now)
	}
	return m, nil
}

func (m Model) pastWanted(now time.Time) (time.Time, bool) {
	from, wanted := m.runwayFrom(now)
	if m.view != dashboard.Accounts {
		return from, wanted
	}
	accounts := m.period.AccountsFrom(now, m.cfg.WeekStarts)
	if !wanted || accounts.Before(from) {
		from = accounts
	}
	return from, true
}

func (m Model) asking() (Model, int) {
	m.past.asked++
	m.past.reading, m.past.due = true, false
	return m, m.past.asked
}

func (m Model) readHeld(from time.Time, back bool, now time.Time) (Model, tea.Cmd) {
	in := views.HistoryInput{
		From: from, Now: now, Began: m.begun.began, Prices: m.cfg.Prices, Accounts: m.cfg.Accounts, Removed: m.cfg.Removed, Moved: m.cfg.Moved,
		WeekStarts: m.cfg.WeekStarts, WeekWindow: m.cfg.WeekWindow, Family: m.cfg.Family,
	}
	l, start := m.ledgerDays(), m.begun.beganAsked(m.ledgerStart())
	m, asked := m.asking()
	return m, func() tea.Msg {
		msg := pastReadMsg{asked: asked, back: back}
		if start != nil {
			msg.beginning = ledgerBegan(start, now)
		}
		msg.days = heldDays{past: views.NewPast(in, l.Days(from)), from: from, to: now}
		return msg
	}
}

func (m Model) ledgerDays() views.LedgerDays {
	return m.cfg.PoolRead.Days(m.cfg.Ledger)
}

// nil if the ledger can't tell.
func (m Model) ledgerStart() views.LedgerStart {
	return m.cfg.PoolRead.Start(m.cfg.Ledger)
}

// Asked again while the ledger holds no day, as it then begins with today,
// whichever day that is. nil asks nothing.
func (b begun) beganAsked(start views.LedgerStart) views.LedgerStart {
	if start == nil || !b.began.IsZero() && !b.beganNone {
		return nil
	}
	return start
}

func (b begun) told(n beginning) begun {
	if n.err != nil && !b.warned {
		logger.Warn("couldn't read where the request ledger begins", "error", n.err)
		b.warned = true
	}
	if !n.began.IsZero() {
		b.began, b.beganNone = n.began, n.none
	}
	return b
}

func ledgerBegan(start views.LedgerStart, now time.Time) beginning {
	first, err := start.FirstDay(now)
	began, none, err := ledger.Begins(first, err, now)
	return beginning{began: began, none: none, err: err}
}

// Today's alone, but the first time on a new date, also the days before it that
// the last read hadn't finished.
func (m Model) readSince(now time.Time) (Model, tea.Cmd) {
	from := dayfile.DayStart(m.past.readTo(now).Local(), 0)
	l, start := m.ledgerDays(), m.begun.beganAsked(m.ledgerStart())
	m, asked := m.asking()
	return m, func() tea.Msg {
		msg := sinceMsg{asked: asked, at: now}
		if start != nil {
			msg.beginning = ledgerBegan(start, now)
		}
		msg.days = l.Days(from)
		return msg
	}
}

func (t pastDays) readTo(now time.Time) time.Time {
	to := now
	for _, d := range []heldDays{t.last, t.back} {
		if d.held() && d.to.Before(to) {
			to = d.to
		}
	}
	return to
}

// A read another overtook is dropped. A read back the dial has stepped on from is
// kept, as it holds more than is needed.
func (m Model) pastRead(msg pastReadMsg) Model {
	if msg.asked != m.past.asked {
		return m
	}
	t := m.past
	t.reading = false
	if msg.back {
		t.back, t.backs = msg.days, t.backs+1
	} else {
		t.last, t.held = msg.days, t.held+1
	}
	m.past = t
	return m.learned(msg.beginning)
}

func (m Model) learned(b beginning) Model {
	m.begun = m.begun.told(b)
	if b.began.IsZero() {
		return m
	}
	for _, d := range []*heldDays{&m.past.last, &m.past.back} {
		if d.held() {
			d.past = d.past.Begun(b.began)
		}
	}
	return m
}

func usedAsk(ask views.YearAsk, past views.Past) views.YearAsk {
	if v := ask.Version; v != "" && !slices.Contains(past.Versions(), v) {
		ask.Version = ""
	}
	return ask
}

// The page is drawn before and after at one moment, so only what the days changed
// brightens. Where the ledger began is learned before both, so learning it
// brightens nothing.
func (m Model) sinceRead(msg sinceMsg) Model {
	if msg.asked != m.past.asked {
		return m
	}
	m = m.learned(msg.beginning)
	m.past.reading = false
	now := m.now()
	var was Model
	switch m.view {
	case dashboard.Accounts:
		was = m.accountsBuilt()
		m.past = m.past.since(msg.days, msg.at, now)
		m = m.accountsBuilt()
	case dashboard.Runway, dashboard.Graphs:
		was = m
		was.past = m.past.since(nil, now, now)
		was = was.trendsBuilt()
		m.past = m.past.since(msg.days, msg.at, now)
		m = m.lanesBuilt().trendsBuilt()
	default:
		m.past = m.past.since(msg.days, msg.at, now)
		return m
	}
	m.numbers = m.numbers.changed(was.numbersDrawn(now), m.numbersDrawn(now), now)
	return m
}

// at is when the read was asked, not when it landed, so the days aren't taken to
// hold what came between.
func (t pastDays) since(days []ledger.Summary, at, now time.Time) pastDays {
	t.held++
	for _, d := range []*heldDays{&t.last, &t.back} {
		if !d.held() {
			continue
		}
		d.past = d.past.Since(days, at).Since(nil, now)
		if len(days) > 0 {
			d.to = at
		}
	}
	return t
}

func (t pastDays) reaching(from, began time.Time) (views.Past, bool) {
	for _, d := range []heldDays{t.last, t.back} {
		if d.reach(from, began) {
			return d.past, true
		}
	}
	return views.Past{}, false
}
