package dashboard

import (
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/theme"
	"github.com/leeovery/switchboard/internal/views"
)

type AccountsView int

const (
	AccountsCompare AccountsView = iota
	AccountsDetail
	AccountsTokens
)

var accountsViews = []string{"Compare", "Detail", "Tokens"}

type AccountsShown struct {
	// Shown is what was chosen. View is what's drawn.
	Shown    AccountsView
	Accounts config.Accounts
	// Focus is an account's id, "" for all accounts, and counts only while Focused.
	// First is the index of the first account Compare shows.
	Focused bool
	Focus   string
	First   int
	// Chosen is an account's id, "" for all accounts.
	Chosen     string
	ListScroll int
	// InSessions is set while ↑ and ↓ move through Detail's SESSIONS. Selected is
	// a session's id, "" for the first.
	InSessions bool
	Selected   string
	// Page is nil until the days are read.
	Page        *views.AccountsPage
	TokensSplit TokensSplit
	// Tokens is nil until the days are read, and while Tokens isn't shown.
	Tokens *views.TokensPage
	// Lately is only for a past period: at now Detail tells the document's events.
	// LatelyHeld is set once they've been read, to tell none from not yet read.
	Lately     []views.Sentence
	LatelyHeld bool
}

// AccountsKept reads the preferences. A name it doesn't know, as a later build
// may write, falls back to the default.
func AccountsKept(kept theme.AccountsPrefs) AccountsShown {
	return AccountsShown{
		Shown:       AccountsView(placeAmong(kept.View, lowerNames(accountsViews))),
		TokensSplit: TokensSplit(placeAmong(kept.Split, tokensSplitNames)),
	}
}

func (s AccountsShown) Kept() theme.AccountsPrefs {
	return theme.AccountsPrefs{View: lowerNames(accountsViews)[s.Shown], Split: tokensSplitNames[s.TokensSplit]}
}

func (s AccountsShown) Alone() bool {
	return len(s.Accounts) == 1
}

func (s AccountsShown) views() []AccountsView {
	if s.Alone() {
		return []AccountsView{AccountsDetail, AccountsTokens}
	}
	return []AccountsView{AccountsCompare, AccountsDetail, AccountsTokens}
}

func (s AccountsShown) View() AccountsView {
	if s.Alone() && s.Shown == AccountsCompare {
		return AccountsDetail
	}
	return s.Shown
}

func (s AccountsShown) Account() string {
	if s.Alone() {
		return s.Accounts[0].ID
	}
	return s.Chosen
}

func (s AccountsShown) heading(dial views.Dial) heading {
	h := heading{name: strings.ToUpper(Accounts.Title())}
	for i, v := range s.views() {
		h.subTabs = append(h.subTabs, accountsViews[v])
		if v == s.View() {
			h.shown = i
		}
	}
	h.period = periodDial(dial)
	return h
}

func (f Frame) accountsHeading() heading {
	h := f.Accounts.heading(f.Dial)
	if f.Accounts.View() != AccountsCompare {
		return h
	}
	if forms := f.compareState(); len(forms) > 0 {
		h.state, h.shorter = forms[0], forms[1:]
		// A compact heading must hold the least at the clause: the bare form is only a
		// ruled heading's last resort, and must not keep a compact state beside its
		// sub-tabs.
		widest := f.compareStateAt(f.compareLast())
		h.least, h.shortest = widest[1].plain(), widest[2].plain()
	}
	return h
}

func (f Frame) cueState(c *canvas, id string, x, y, width int) {
	if fade, ok := f.StateChanged[id]; ok {
		cue(c, f.Look, x, y, width, fade)
	}
}

// A nil func means the form has none of that. A nil scrolls means the view
// scrolls whole.
type accountsForm struct {
	draw      func(c *canvas, top int)
	scrolling func(offset int) Scrolling
	scrolls   func() (x, y, width, rows int)
	targets   func() []Target
	filled    func() map[Ref]float64
	sessions  func() detailSessions
}

type detailSessions struct {
	rows     []int
	selected string
	paged    rowsPaged
}

// SessionsPlace's zero value means SESSIONS lacks the focus, or none run.
type SessionsPlace struct {
	Enter, Heading, Selected, View int
	Session                        string
}

// The rows are revealed in turn, so the later ones win where they can't all
// show.
func (f Frame) DetailSessions(doc status.Document, now time.Time) (SessionsPlace, int) {
	laid, ok := f.detailSessionsOf(doc, now)
	if !ok {
		return SessionsPlace{}, f.Scroll
	}
	at := f.Scroll
	for _, r := range laid.rows {
		at = laid.paged.revealing(at, r)
	}
	return SessionsPlace{Enter: laid.rows[0], Heading: laid.rows[1], Selected: laid.rows[2], View: laid.paged.rows, Session: laid.selected}, at
}

func (f Frame) detailSessionsOf(doc status.Document, now time.Time) (detailSessions, bool) {
	form := f.accountsForm(doc, now)
	if form.sessions == nil || !f.Accounts.sessionsFocused() {
		return detailSessions{}, false
	}
	laid := form.sessions()
	return laid, len(laid.rows) > 0
}

func (f Frame) accountsForm(doc status.Document, now time.Time) accountsForm {
	if f.built != nil && f.built.at.Of(doc, now, f.Policy) {
		return f.built.accounts()
	}
	return f.buildAccountsForm(doc, now)
}

func (f Frame) buildAccountsForm(doc status.Document, now time.Time) accountsForm {
	switch f.Accounts.View() {
	case AccountsCompare:
		return f.compareForm(doc, now)
	case AccountsTokens:
		return f.tokensForm()
	}
	return f.detailForm(doc, now)
}

func (f Frame) accounts(c *canvas, doc status.Document, now time.Time, top int) {
	if form := f.accountsForm(doc, now); form.draw != nil {
		form.draw(c, top)
	}
}

func (f Frame) accountsScrolling(doc status.Document, now time.Time) func(offset int) Scrolling {
	if form := f.accountsForm(doc, now); form.scrolling != nil {
		return form.scrolling
	}
	return func(int) Scrolling { return Scrolling{} }
}

func (f Frame) accountsScrolls(doc status.Document, now time.Time) (x, y, width, rows int) {
	return f.accountsForm(doc, now).scrolled(f)
}

func (form accountsForm) scrolled(f Frame) (x, y, width, rows int) {
	if form.scrolls != nil {
		return form.scrolls()
	}
	return 0, f.top(), f.Width, f.viewRows()
}

func (f Frame) accountsTargets(doc status.Document, now time.Time) []Target {
	if form := f.accountsForm(doc, now); form.targets != nil {
		return form.targets()
	}
	return nil
}

func (f Frame) accountsFilled(doc status.Document, now time.Time) map[Ref]float64 {
	if form := f.accountsForm(doc, now); form.filled != nil {
		return form.filled()
	}
	return nil
}
