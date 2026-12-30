package watch

import (
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/dashboard/backdrop"
	"github.com/leeovery/switchboard/internal/theme"
)

// Both read files, so are called from commands, never in Update.
type Themes interface {
	List() theme.Listing
	// Chosen is what's kept now, which another dashboard may have changed. It fails where what's
	// kept can't be read.
	Chosen() (theme.Choice, error)
}

const (
	tooSmall     = "the terminal's too small for the themes card"
	themeNotKept = "couldn't keep the theme: see the log"

	directoryUnread = "can't read the themes directory"
)

// False under NO_COLOR.
func (m Model) coloured() bool {
	return m.cfg.Themes != nil
}

func (m Model) look() dashboard.Look {
	if !m.coloured() {
		return dashboard.NoColour()
	}
	return dashboard.Screen(m.showing)
}

func (m Model) Backdrop() backdrop.Backdrop {
	return m.backdrop
}

func (m Model) drawInForce() Model {
	m.backdrop, m.showing = m.backdrop.DrawInForce(m.pair)
	return m
}

// If t paints its canvas, the terminal's background is changed, and has to be put
// back.
func (m Model) drawIn(t theme.Theme) Model {
	m.showing = t
	m.backdrop = m.backdrop.DrawIn(t)
	return m
}

// While the themes are open, the screen stays in the one highlighted.
func (m Model) settled(b backdrop.Backdrop, afresh bool, asks ...tea.Cmd) (Model, tea.Cmd) {
	m.backdrop = b
	switch {
	case afresh && m.open == themesOpen:
		return m.askedAfresh()
	case afresh:
		m = m.drawInForce()
	}
	m, lists := m.askForTheme()
	return m, tea.Batch(append(asks, lists)...)
}

func (m Model) onBackdrop(b backdrop.Backdrop, asks tea.Cmd) (Model, tea.Cmd) {
	m.backdrop = b
	return m, asks
}

// themeAskedWithin leaves a slow terminal time to say its mode, and never has a turn long after
// open the card over a dashboard nobody's at.
const themeAskedWithin = 10 * time.Second

// themesHeld is what the watch holds of the themes, which a turn of the pool keeps.
type themesHeld struct {
	// The card opens by itself till then, or till the user does anything. Zero never has it open.
	asksTill time.Time
	listing  listingFor
	card     themesCard
}

// listingFor is who a listing of the themes under way is for.
type listingFor int

const (
	nobody listingFor = iota
	theUser
	theAsking
)

type themesCard struct {
	listing theme.Listing
	rows    []theme.Entry
	cursor  int
	top     int
	past    bool
	// asked: it opened by itself.
	asked   bool
	touched bool
	note    string
}

type listedMsg struct {
	listing theme.Listing
	chosen  theme.Choice
	// Set where what's kept couldn't be read, or there's nowhere to keep it.
	unread bool
}

// The user is doing something, so nothing comes up over it.
func (m Model) busied() Model {
	m.themes.asksTill = time.Time{}
	if m.themes.listing == theAsking {
		m.themes.listing = nobody
	}
	return m
}

func (m Model) askForTheme() (Model, tea.Cmd) {
	if !m.now().Before(m.themes.asksTill) || !m.backdrop.Settled() || m.choice.Picked(m.backdrop.Dark()) {
		return m, nil
	}
	m.themes.asksTill = time.Time{}
	return m.listThemes(theAsking)
}

func (m Model) openThemes() (Model, tea.Cmd) {
	switch {
	case !m.coloured() || !m.backdrop.Settled() || m.themes.listing != nobody:
		return m, nil
	case !m.themesFit(dashboard.ThemesCard{}):
		return m.noting(tooSmall)
	}
	return m.listThemes(theUser)
}

func (m Model) listThemes(who listingFor) (Model, tea.Cmd) {
	m.themes.listing = who
	themes, keeps := m.cfg.Themes, m.cfg.Prefs != nil
	return m, func() tea.Msg {
		msg := listedMsg{listing: themes.List(), unread: !keeps}
		if keeps {
			chosen, err := themes.Chosen()
			if err != nil {
				logger.Warn("can't read the themes picked; those read before stand", "error", err)
			}
			msg.chosen, msg.unread = chosen, err != nil
		}
		return msg
	}
}

// The terminal may have shrunk, or a card opened, since the themes were asked for.
func (m Model) listed(msg listedMsg) (Model, tea.Cmd) {
	who := m.themes.listing
	m.themes.listing = nobody
	if who == nobody || m.open != nothingOpen || who == theAsking && msg.unread {
		return m, nil
	}
	if !msg.unread {
		m.choice = msg.chosen
	}
	m.pair = msg.listing.Pair(m.choice)
	m = m.drawInForce()
	card := themesCard{listing: msg.listing, rows: dashboard.ThemeRows(msg.listing, m.choice), asked: who == theAsking}
	card.cursor = card.find(m.showing.Slug)
	if msg.listing.Problem != nil {
		card.note = directoryUnread
	}
	ask := m.themesAsk(card)
	switch fits := m.themesFit(dashboard.ThemesCard{Ask: ask}); {
	case card.asked && (ask == dashboard.AskNothing || !fits):
		return m, nil
	case !fits:
		return m.noting(tooSmall)
	}
	m.open, m.themes.card = themesOpen, card
	return m.themesFitted(), nil
}

// A terminal slow to say its mode was asked for the wrong one, and one that turns is asked no
// longer true. Once the user has touched the card, the highlight stays where they have it.
func (m Model) askedAfresh() (Model, tea.Cmd) {
	card := m.themes.card
	if !card.asked || card.touched {
		return m.fitThemes()
	}
	if m.themesAsk(card) == dashboard.AskNothing {
		return m.themesShut(), nil
	}
	m = m.drawInForce()
	m.themes.card.cursor = card.find(m.showing.Slug)
	return m.fitThemes()
}

func (m Model) themesAsk(card themesCard) dashboard.ThemesAsk {
	if !card.asked {
		return dashboard.AskNothing
	}
	return dashboard.AskFor(m.choice, m.backdrop.Dark())
}

// A theme that didn't load can't be picked.
func (c themesCard) find(slug string) int {
	if i := slices.IndexFunc(c.rows, func(e theme.Entry) bool { return e.Slug == slug && e.Problem == nil }); i >= 0 {
		return i
	}
	return max(slices.IndexFunc(c.rows, func(e theme.Entry) bool { return e.Problem == nil }), 0)
}

func (m Model) themesKey(key string) (tea.Model, tea.Cmd) {
	m.themes.card.note, m.themes.card.touched = "", true
	switch key {
	case "q":
		return m, tea.Quit
	case "up", "k":
		return m.movedThemes(-1), nil
	case "down", "j":
		return m.movedThemes(1), nil
	case "enter":
		return m.setTheme()
	case "esc", "t":
		return m.closeThemes()
	}
	return m, nil
}

func (m Model) movedThemes(by int) Model {
	card := m.themes.card
	if by < 0 && card.past {
		return m.highlighted(card.cursor)
	}
	for i := card.cursor + by; 0 <= i && i < len(card.rows); i += by {
		if card.rows[i].Problem == nil {
			return m.highlighted(i)
		}
	}
	if by > 0 {
		return m.themesScrolled(m.themesDrawn().ScrolledOn(m.size.Width, m.size.Height))
	}
	return m
}

func (m Model) highlighted(row int) Model {
	m.themes.card.cursor, m.themes.card.past = row, false
	return m.themesFitted().drawIn(m.themes.card.rows[row].Theme)
}

func (m Model) wheeledThemes(way int) Model {
	m.themes.card.note, m.themes.card.touched = "", true
	return m.movedThemes(m.cfg.Scrolling.Fingers(way))
}

func (m Model) clickedThemes(x, y int) Model {
	row, ok := m.themesDrawn().At(m.size.Width, m.size.Height, x, y)
	if !ok {
		return m
	}
	m.themes.card.note, m.themes.card.touched = "", true
	return m.highlighted(row)
}

func (c themesCard) theme() (theme.Theme, bool) {
	if c.cursor >= len(c.rows) || c.rows[c.cursor].Problem != nil {
		return theme.Theme{}, false
	}
	return c.rows[c.cursor].Theme, true
}

// What enter does is decided on the choice as it's to be, as the card says it, so pressed again
// before the first is kept it does what the card then says.
func (m Model) setTheme() (Model, tea.Cmd) {
	if m.themes.card.past {
		return m.highlighted(m.themes.card.cursor), nil
	}
	t, ok := m.themes.card.theme()
	change := m.choiceToBe().ChangeFor(t)
	if !ok || change == theme.NoChange {
		return m, nil
	}
	return m.keepChoice(func(c theme.Choice) theme.Choice { return c.With(change, t) }, "theme", t.Slug)
}

func (m Model) choiceToBe() theme.Choice {
	prefs := theme.Prefs{Choice: m.choice}
	for _, c := range m.keeping.unkept {
		if c.themes != nil {
			c.change(&prefs)
		}
	}
	return prefs.Choice
}

func (m Model) themeKept(choice theme.Choice, pair theme.Pair) Model {
	m.choice, m.pair = choice, pair
	if m.open != themesOpen {
		return m.drawInForce()
	}
	t, _ := m.themes.card.theme()
	m.themes.card.note, m.themes.card.past = "", false
	m.themes.card.rows = dashboard.ThemeRows(m.themes.card.listing, choice)
	m.themes.card.cursor = m.themes.card.find(t.Slug)
	return m.themesFitted()
}

func (m Model) themeNotKept() (Model, tea.Cmd) {
	if m.open != themesOpen {
		return m.noting(themeNotKept)
	}
	m.themes.card.note = themeNotKept
	return m, nil
}

// One that asked leaves a whole pair behind it, so nobody is asked twice.
func (m Model) closeThemes() (Model, tea.Cmd) {
	asked, next := m.themes.card.asked, m.choiceToBe()
	var said tea.Cmd
	if asked && next != next.WithStarters() {
		m, said = m.keepChoice(theme.Choice.WithStarters)
	}
	return m.themesShut(), said
}

func (m Model) themesShut() Model {
	m.open, m.themes.card = nothingOpen, themesCard{}
	return m.drawInForce()
}

func (m Model) themesFit(card dashboard.ThemesCard) bool {
	return card.Fits(m.size.Width, m.size.Height)
}

func (m Model) fitThemes() (Model, tea.Cmd) {
	switch {
	case m.open != themesOpen:
		return m, nil
	case m.themesFit(m.themesDrawn()):
		return m.themesFitted(), nil
	// The user never opened it, so it closes without a word.
	case m.themes.card.asked && !m.themes.card.touched:
		return m.themesShut(), nil
	default:
		return m.themesShut().noting(tooSmall)
	}
}

func (m Model) themesFitted() Model {
	return m.themesScrolled(m.themesDrawn().Fitted(m.size.Width, m.size.Height))
}

func (m Model) themesScrolled(to dashboard.ThemesCard) Model {
	m.themes.card.top, m.themes.card.past = to.Top, to.Past
	return m
}

func (m Model) themesDrawn() dashboard.ThemesCard {
	card := m.themes.card
	return dashboard.ThemesCard{Ask: m.themesAsk(card), Rows: card.rows, Cursor: card.cursor, Top: card.top, Past: card.past, Kept: m.choice, Next: m.choiceToBe(), Note: card.note}
}
