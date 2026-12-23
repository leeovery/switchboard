package watch

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/score"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/theme"
	"github.com/leeovery/switchboard/internal/views"
)

type accountsTab struct {
	shown dashboard.AccountsShown
	// page is worked out of the days held, and stood is page at the moment at.
	// Both are nil till the days it reads have landed.
	page     *views.AccountsPage
	of       builtOf
	stood    *views.AccountsPage
	at       *stoodAt
	tokens   *views.TokensPage
	tokensOf builtOf
	lately   pastLatelyBuilt
	running  []string
	// Whether the last message left Accounts showing today by the hour.
	today bool
	// Where SESSIONS lay when the view was last scrolled to show them. Zero shows
	// them afresh.
	placed dashboard.SessionsPlace
}

type stoodAt struct {
	moment      *status.HeldMoment
	from, until time.Time
}

func stoodTill(mo status.Moment, until time.Time) *stoodAt {
	return &stoodAt{moment: mo.Held(), from: mo.Now, until: until}
}

func (s *stoodAt) holds(doc status.Document, now time.Time, policy score.Policy) bool {
	return s != nil && s.moment.Of(doc, s.from, policy) && !now.Before(s.from) && now.Before(s.until)
}

// A page is built again only once one of these changes, so anything new that a
// page reads must be here too.
type builtOf struct {
	held, backs int
	period      views.Period
	day         string
	hours       hoursOf
	hour        int
}

func (m Model) accountsToday() bool {
	_, gone, day := m.period.Day(m.now(), m.cfg.WeekStarts)
	return day && !gone && m.accountsHourly()
}

// Not Tokens, which reads only the days held.
func (m Model) accountsHourly() bool {
	return m.shownView() == dashboard.Accounts && m.accounts.shown.View() != dashboard.AccountsTokens
}

// The tail isn't followed while Accounts shows another period, Tokens or another
// tab, so its fold may be behind. Coming to today reads it at once, not at the
// next look.
func (m Model) accountsEntered() Model {
	today := m.accountsToday()
	if today && !m.accounts.today {
		m.tail.due = m.tail.due || !m.tail.busy()
	}
	m.accounts.today = today
	return m
}

// Built once for each change to what it's built of, never once a frame. Past
// midnight the page moves on to the new day before a look has read it. The hour
// now falls in is part of what today's page is built of, so its charts mark the
// right one with nothing arriving.
func (m Model) accountsBuilt() Model {
	m = m.accountsEntered()
	if m.view != dashboard.Accounts {
		return m
	}
	now := m.now()
	if m = m.pastLatelyTold(now); !m.past.last.held() {
		return m
	}
	past, reached := m.past.reaching(m.period.AccountsFrom(now, m.cfg.WeekStarts), m.begun.began)
	if !reached || m.accountsHourly() && !m.hoursReady(now) {
		m = m.hoursWaited(now)
		m.accounts = m.accounts.awaited()
		return m
	}
	hours := m.hoursFold(now)
	of := builtOf{
		held: m.past.held, backs: m.past.backs, period: m.period, day: dayfile.DateOf(now), hours: m.hoursOf(now, hours), hour: todayHour(m.period, now, m.cfg.WeekStarts),
	}
	if m.accounts.page == nil || m.accounts.of != of {
		page := past.Since(nil, now).Accounts(of.period).Hourly(hours)
		m.accounts.page, m.accounts.of, m.accounts.at = &page, of, nil
	}
	if !m.accounts.at.holds(m.doc, now, m.cfg.Policy) {
		mo := m.moment(now)
		m.accounts.stood = new(m.accounts.page.At(mo))
		m.accounts.at = stoodTill(mo, m.accounts.page.Until(mo))
	}
	return m.tokensBuilt(now, past, builtOf{held: of.held, backs: of.backs, period: of.period, day: of.day})
}

func (t accountsTab) awaited() accountsTab {
	t.page, t.stood, t.at, t.tokens = nil, nil, nil, nil
	return t
}

func (m Model) tokensBuilt(now time.Time, past views.Past, of builtOf) Model {
	if m.accounts.shown.View() != dashboard.AccountsTokens {
		return m
	}
	if m.accounts.tokens == nil || m.accounts.tokensOf != of {
		page := past.Since(nil, now).TokensOver(of.period)
		m.accounts.tokens, m.accounts.tokensOf = &page, of
	}
	return m
}

// The columns and the list are scrolled afresh here, as the frame may be smaller
// than the one they were last scrolled in.
func (t accountsTab) standing(f dashboard.Frame) dashboard.AccountsShown {
	s := t.shown
	s.Page, s.Tokens, s.Lately, s.LatelyHeld = t.stood, t.tokens, t.lately.sentences, t.lately.told()
	s.First, s.ListScroll = f.CompareFirst(s.Focus), f.DetailListScroll(s.Account())
	return s
}

func (m Model) showAccounts(s dashboard.AccountsShown) Model {
	was := m.accounts.shown
	if s.View() != was.View() || s.TokensSplit != was.TokensSplit {
		m.scroll = 0
	}
	m.accounts.shown = s
	drawn := m.frame(m.now()).Accounts
	m.accounts.shown.First, m.accounts.shown.ListScroll = drawn.First, drawn.ListScroll
	if kept := s.Kept(); kept != was.Kept() {
		m = m.keepPrefs("what Accounts shows", func(prefs *theme.Prefs) {
			prefs.Accounts.View, prefs.Accounts.Split = kept.View, kept.Split
		}, "accounts", kept.View, "split", kept.Split)
	}
	return m
}

func (m Model) detailShown() bool {
	return m.view == dashboard.Accounts && m.accounts.shown.View() == dashboard.AccountsDetail
}

// None for all accounts or in a past period, so → and enter do nothing there.
func (m Model) sessionsOn(mo status.Moment, sessions []status.Session, s views.Stream) []string {
	if !m.detailShown() {
		return nil
	}
	var ids []string
	running := views.RunningOf(mo, views.ListLive{Running: sessions, Stream: s}, m.held)
	for _, r := range views.RunningIn(running, m.accounts.shown.Account(), m.dial(mo.Now)) {
		ids = append(ids, r.Session)
	}
	return ids
}

func (m Model) running(now time.Time) []string {
	return m.sessionsOn(m.moment(now), m.sessions, m.traffic.stream(now))
}

func (m Model) runningIn(f dashboard.Frame, now time.Time) []string {
	return m.sessionsOn(f.Moment(m.doc, now), f.Sessions, f.Stream)
}

// This decides whether the request stream is opened, so it goes by the router's
// list alone.
func (m Model) detailsSessions() bool {
	return m.detailShown() && len(m.sessionsOn(m.moment(m.now()), m.sessions, views.Stream{})) > 0
}

// A frame takes nothing in, so it moves nothing. Leaving Detail forgets where
// SESSIONS lay, so coming back shows them.
func (m Model) followed(msg tea.Msg) Model {
	if _, frame := msg.(frameMsg); frame {
		return m
	}
	if !m.detailShown() {
		m.accounts.placed = dashboard.SessionsPlace{}
		return m
	}
	is := m.running(m.now())
	m.accounts.shown, m.accounts.running = m.accounts.shown.Following(m.accounts.running, is), is
	return m
}

func (m Model) sessionsHeld() bool {
	return m.detailShown() && m.accounts.placed != dashboard.SessionsPlace{}
}

// Scrolls only once SESSIONS lie elsewhere than when the view last showed them. So
// whatever moves them, they stay in view, while j and k, which only scroll the
// view, are never undone. A session's page open over Detail changes nothing, so
// closing it shows Detail as it was left.
func (m Model) sessionsKept(page dashboard.Frame, now time.Time) (Model, dashboard.Frame) {
	s := m.accounts.shown
	switch {
	case !m.detailShown() || m.session != nil:
		return m, page
	case !s.InSessions && (!s.Alone() || s.Selected == ""):
		m.accounts.placed = dashboard.SessionsPlace{}
		return m, page
	}
	placed, scroll := page.DetailSessions(m.doc, now)
	if placed == m.accounts.placed {
		return m, page
	}
	m.accounts.placed = placed
	if scroll == m.scroll {
		return m, page
	}
	m.scroll = scroll
	return m, m.frame(now).Built(m.doc, now)
}

var accountsSteps = map[string]int{"[": -1, "]": 1, "left": -1, "right": 1, "up": -1, "down": 1}

func (m Model) accountsKey(key string) (Model, tea.Cmd, bool) {
	if m.shownView() != dashboard.Accounts {
		return m, nil, false
	}
	if m.focusless(key) {
		return m, nil, true
	}
	if stepped, ok := m.periodStepped(key); ok {
		return stepped, nil, true
	}
	s, now, by := m.accounts.shown, m.now(), accountsSteps[key]
	var next dashboard.AccountsShown
	var changed bool
	switch key {
	case "[", "]":
		next, changed = s.Turned(by)
	case "left", "right":
		next, changed = s.Moved(by, m.running(now))
	case "up", "down":
		next, changed = s.Choosing(by, m.running(now))
	case "enter":
		opened, cmd := m.entered(m.running(now))
		return opened, cmd, true
	case "esc":
		next, changed = s.Unfocused()
	case "v":
		next, changed = s.Cycled()
	default:
		return m, nil, false
	}
	if changed {
		m = m.showAccounts(next)
	}
	return m, nil, true
}

func (m Model) comparing() bool {
	s := m.accounts.shown
	return m.shownView() == dashboard.Accounts && s.View() == dashboard.AccountsCompare &&
		dashboard.Frame{Width: m.size.Width, Accounts: s}.CompareWide()
}

var focusKeys = map[string]bool{"left": true, "right": true, "enter": true, "esc": true}

func (m Model) focusless(key string) bool {
	return focusKeys[key] && m.accounts.shown.View() == dashboard.AccountsCompare && !m.comparing()
}

func (m Model) entered(running []string) (Model, tea.Cmd) {
	s := m.accounts.shown
	if !s.Opens(running) {
		if why := unopened(s, m.gone(m.now())); why != "" {
			return m.noting(why)
		}
		return m, nil
	}
	if next, opened := s.Opened(); opened {
		return m.showAccounts(next), nil
	}
	return m.openSession(s.Selection(running))
}

// "" where the key line lists no enter, so there's nothing to explain.
func unopened(s dashboard.AccountsShown, gone bool) string {
	switch {
	case s.View() == dashboard.AccountsCompare:
		return "no account is focused"
	case s.Alone(), s.View() == dashboard.AccountsTokens:
		return ""
	case gone:
		return "no sessions in a past period"
	case s.Account() == "":
		return "all accounts lists no sessions"
	}
	return "no session is running on this account"
}

func (m Model) accountsClick(t dashboard.Target) (tea.Model, tea.Cmd, bool) {
	if m.shownView() != dashboard.Accounts {
		return m, nil, false
	}
	s := m.accounts.shown
	var next dashboard.AccountsShown
	switch t.On {
	case dashboard.OnSubTab:
		next, _ = s.Showing(t.SubTab)
	case dashboard.OnColumn:
		next = s.FocusedOn(t.Account)
	case dashboard.OnAccount:
		next = s.ChosenOn(t.Account)
	case dashboard.OnSession:
		if t.Session == s.Selection(m.running(m.now())) {
			opened, cmd := m.openSession(t.Session)
			return opened, cmd, true
		}
		next = s.SelectedOn(t.Session)
	default:
		return m, nil, false
	}
	return m.acting().showAccounts(next), nil, true
}
