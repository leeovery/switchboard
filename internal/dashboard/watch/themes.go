package watch

import (
	"slices"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/dashboard/backdrop"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/theme"
)

// List reads the themes directory. Both are called from commands, never in Update.
type Themes interface {
	List() theme.Listing
	// Another dashboard may have changed it since this one read it.
	Chosen() theme.Choice
}

const tooSmall = "the terminal's too small for the theme picker"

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

// A theme the picker is showing stays.
func (m Model) settled(b backdrop.Backdrop, afresh bool) Model {
	m.backdrop = b
	if !afresh || m.picker.open {
		return m
	}
	return m.drawInForce()
}

func (m Model) onBackdrop(b backdrop.Backdrop, asks tea.Cmd) (Model, tea.Cmd) {
	m.backdrop = b
	return m, asks
}

type picker struct {
	open bool
	// Set while the themes are being listed.
	opening bool
	listing theme.Listing
	rows    []theme.Entry
	cursor  int
	// The half it asks whether to set, over one theme chosen. Zero while it isn't asking.
	asking pick
	note   string
}

// The zero pick sets nothing. half is "" for the one theme.
type pick struct {
	slug string
	half string
}

const (
	darkHalf  = "dark"
	lightHalf = "light"
)

func (p pick) of(c theme.Choice) theme.Choice {
	if p.half == "" {
		return theme.One(p.slug)
	}
	return c.WithHalf(p.half == darkHalf, p.slug)
}

type listedMsg struct {
	listing theme.Listing
}

// chosen was read afresh, as another dashboard may have changed it.
type askMsg struct {
	pick    pick
	chosen  theme.Choice
	listing theme.Listing
	pair    theme.Pair
}

func (m Model) openPicker() (Model, tea.Cmd) {
	switch {
	case !m.coloured() || !m.backdrop.Settled() || m.picker.opening:
		return m, nil
	case !dashboard.PickerFits(m.size.Width, m.size.Height):
		return m.noting(tooSmall)
	}
	m.picker.opening = true
	themes := m.cfg.Themes
	return m, func() tea.Msg {
		return listedMsg{listing: themes.List()}
	}
}

// The terminal may have shrunk, or a card opened, since t was pressed. A card's keys
// alone act, so the picker stays shut.
func (m Model) listed(msg listedMsg) (Model, tea.Cmd) {
	m.picker.opening = false
	switch {
	case m.open != nothingOpen:
		return m, nil
	case !dashboard.PickerFits(m.size.Width, m.size.Height):
		return m.noting(tooSmall)
	}
	m.pair = msg.listing.Pair(m.choice)
	m = m.drawInForce()
	m.picker = picker{open: true, listing: msg.listing, rows: msg.listing.Rows(m.choice)}
	m.picker.cursor = m.picker.find(m.showing.Slug)
	return m, nil
}

// A theme that didn't load can't be picked.
func (p picker) find(slug string) int {
	if i := slices.IndexFunc(p.rows, func(e theme.Entry) bool { return e.Slug == slug && e.Problem == nil }); i >= 0 {
		return i
	}
	return max(slices.IndexFunc(p.rows, func(e theme.Entry) bool { return e.Problem == nil }), 0)
}

func (m Model) pickerKey(key string) (tea.Model, tea.Cmd) {
	m.picker.note = ""
	if m.picker.asking != (pick{}) {
		return m.answer(key)
	}
	switch key {
	case "up":
		return m.moveCursor(-1), nil
	case "down":
		return m.moveCursor(1), nil
	case "enter":
		return m.choose("")
	case "d", "D":
		return m.choose(darkHalf)
	case "l", "L":
		return m.choose(lightHalf)
	case "esc":
		return m.closePicker(), nil
	}
	return m, nil
}

func (m Model) moveCursor(by int) Model {
	for i := m.picker.cursor + by; 0 <= i && i < len(m.picker.rows); i += by {
		if m.picker.rows[i].Problem == nil {
			m.picker.cursor = i
			return m.drawIn(m.picker.rows[i].Theme)
		}
	}
	return m
}

func (m Model) cursorTheme() (string, bool) {
	if m.picker.cursor >= len(m.picker.rows) {
		return "", false
	}
	row := m.picker.rows[m.picker.cursor]
	return row.Slug, row.Slug != "" && row.Problem == nil
}

// Setting a half over one theme clears it, so the picker asks first, going by the
// choice as it's kept now.
func (m Model) choose(half string) (Model, tea.Cmd) {
	slug, ok := m.cursorTheme()
	if !ok {
		return m, nil
	}
	p := pick{slug: slug, half: half}
	if half == "" {
		return m.keepPick(p, m.picker.listing), nil
	}
	themes, listing := m.cfg.Themes, m.picker.listing
	return m, func() tea.Msg {
		chosen := themes.Chosen()
		return askMsg{pick: p, chosen: chosen, listing: listing, pair: listing.Pair(chosen)}
	}
}

func (m Model) answer(key string) (Model, tea.Cmd) {
	p := m.picker.asking
	switch key {
	case "y", "Y":
		m.picker.asking = pick{}
		return m.keepPick(p, m.picker.listing), nil
	case "n", "N", "esc":
		m.picker.asking = pick{}
	}
	return m, nil
}

// The answer can come after the picker closed. Nothing is asked then, and the pick is
// dropped if one theme is chosen.
func (m Model) asked(msg askMsg) Model {
	switch {
	case !msg.chosen.IsOne():
		return m.keepPick(msg.pick, msg.listing)
	case !m.picker.open:
		return m
	}
	m = m.chosen(msg.chosen, msg.pair)
	m.picker.asking = msg.pick
	return m
}

func (m Model) pickNotKept() Model {
	if m.picker.open {
		m.picker.note = "not kept: see the log"
	}
	return m
}

// While the picker is open, the screen stays in the theme under its cursor.
func (m Model) chosen(choice theme.Choice, pair theme.Pair) Model {
	m.choice, m.pair = choice, pair
	if !m.picker.open {
		return m.drawInForce()
	}
	slug, _ := m.cursorTheme()
	m.picker.rows = m.picker.listing.Rows(choice)
	m.picker.cursor = m.picker.find(slug)
	return m
}

func (m Model) closePicker() Model {
	m.picker = picker{}
	return m.drawInForce()
}

func (m Model) fitPicker() (Model, tea.Cmd) {
	if !m.picker.open || dashboard.PickerFits(m.size.Width, m.size.Height) {
		return m, nil
	}
	return m.closePicker().noting(tooSmall)
}

func (p picker) drawn(choice theme.Choice) dashboard.Picker {
	d := dashboard.Picker{Cursor: p.cursor, Note: p.note}
	if d.Note == "" && p.listing.Problem != nil {
		d.Note = "can't read the themes directory"
	}
	for _, row := range p.rows {
		r := dashboard.PickerRow{Name: prose.Clean(row.Name)}
		if row.Slug != "" {
			r.Badge = choice.Badge(row.Slug)
		}
		if row.Problem != nil {
			r.Problem = row.Problem.Reason
		}
		d.Rows = append(d.Rows, r)
	}
	if p.asking != (pick{}) {
		d.Clearing = prose.Clean(choice.Theme)
	}
	return d
}

func (p picker) keys() []dashboard.Key {
	if p.asking != (pick{}) {
		return []dashboard.Key{{Key: "y", Does: "confirm"}, {Key: "n", Does: "cancel"}}
	}
	return []dashboard.Key{
		{Key: "↑↓", Does: "preview"},
		{Key: "enter", Does: "set theme"},
		{Key: "d", Does: "set as dark"},
		{Key: "l", Does: "set as light"},
		{Key: "esc", Does: "close"},
	}
}
