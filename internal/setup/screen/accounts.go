package screen

import (
	"slices"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/setup"
)

func (m Model) reviewed(msg reviewMsg) Model {
	was := m.status.review
	m.status = m.status.reviewAnswered(msg)
	m.rereading = m.rereading && msg.ask < m.status.asked
	if m.walk.step != dashboard.SetupAccounts || !m.status.reviewed {
		return m
	}
	if !m.walk.done {
		var err error
		if m.status.review == nil {
			err = msg.err
		}
		m.walk = m.walk.finished(err)
	}
	if was == nil && m.status.review != nil && len(m.status.review.Accounts) == 0 {
		m.firstRun, m.add = true, addOpened(m.status.review)
	}
	return m.following(was).madeChosen(msg)
}

func (m Model) madeChosen(msg reviewMsg) Model {
	if m.madeFor == "" || m.rereading {
		return m
	}
	id := m.madeFor
	m.madeFor = ""
	if msg.err != nil || m.status.review == nil {
		return m
	}
	if i := slices.IndexFunc(m.status.review.Accounts, func(a setup.Reviewed) bool { return a.ID == id }); i >= 0 {
		m.chosen = i
		m = m.chosenInView()
	}
	return m
}

// The account keys and enter wait while settling, so none acts on a row a removal has taken out.
func (m Model) settling() bool {
	return m.marking > 0 || m.rereading
}

// following scrolls only if the chosen row has moved, so a page scrolled past it stays there.
func (m Model) following(was *setup.Review) Model {
	if was == nil {
		return m.chose(0)
	}
	at := m.chosen
	switch now := m.status.review; {
	case now == nil || at >= len(was.Accounts):
		at = m.rows() - 1
	default:
		id := was.Accounts[at].ID
		if i := slices.IndexFunc(now.Accounts, func(a setup.Reviewed) bool { return a.ID == id }); i >= 0 {
			at = i
		} else {
			at = max(min(at, len(now.Accounts)-1), 0)
		}
	}
	if at == m.chosen {
		return m.scrolled(0, 0)
	}
	m.chosen = at
	return m.chosenInView()
}

func (m Model) rows() int {
	if m.status.review == nil {
		return 1
	}
	return len(m.status.review.Accounts) + 1
}

func (m Model) adding() bool {
	return m.chosen == m.rows()-1
}

func (m Model) choosing(key string) (by int, ok bool) {
	if m.walk.step != dashboard.SetupAccounts {
		return 0, false
	}
	switch key {
	case "up", "k":
		return -1, true
	case "down", "j":
		return 1, true
	}
	return 0, false
}

func (m Model) chose(by int) Model {
	m.chosen = min(max(m.chosen+by, 0), m.rows()-1)
	return m.chosenInView()
}

func (m Model) chosenInView() Model {
	if m.walk.step == dashboard.SetupAccounts {
		m.scroll = m.page().ScrolledToChosen(m.size.Width, m.size.Height)
	}
	return m
}

func (m Model) accountsEntered() (tea.Model, tea.Cmd) {
	switch {
	case m.settling():
	case m.adding():
		m.add = addOpened(m.status.review)
	case m.status.review.Unmarked:
	default:
		if card := m.askingReserve(); card != nil {
			m.reserve, m.reserveAsked = card, true
			return m, nil
		}
		return m.movedOn()
	}
	return m, nil
}

func (m Model) accountsPage() *dashboard.SetupAccountsPage {
	p := &dashboard.SetupAccountsPage{FirstRun: m.firstRun, Chosen: m.chosen, Failed: m.accountsFailed}
	if m.add != nil {
		p.Add = m.add.drawn()
	}
	if m.edit != nil {
		p.Edit = m.edit.drawn()
	}
	if m.newPool != nil {
		p.NewPool = m.newPool.drawn()
	}
	if m.remove != nil {
		p.Remove = m.remove.drawn()
	}
	if m.token != nil {
		p.Token = m.token.drawn(m.now())
	}
	if m.paste != nil {
		p.Paste = m.paste.drawn()
	}
	if m.which != nil {
		p.Which = m.which.drawn(m.now())
	}
	if m.reserve != nil {
		p.Reserve = m.reserve.drawn()
	}
	return p
}

var accountKeys = []string{"e", "r", "p", "t"}

func (m Model) chosenAccount() (setup.Reviewed, bool) {
	review := m.status.review
	if m.walk.step != dashboard.SetupAccounts || !m.walk.done || m.walk.failed != nil || m.settling() || review == nil || m.chosen >= len(review.Accounts) {
		return setup.Reviewed{}, false
	}
	return review.Accounts[m.chosen], true
}

func (m Model) accountKey(key string, a setup.Reviewed) (tea.Model, tea.Cmd) {
	switch key {
	case "e":
		m.edit = editing(a, m.status.review)
	case "r":
		m.remove = &removeCard{id: a.ID, name: a.Name()}
	case "p":
		return m.madePrimary(a)
	case "t":
		return m.madeOnceChecked(setup.TokenFor{Account: config.NewAccount{ID: a.ID, Label: a.Label}})
	}
	return m, nil
}

func (m Model) organizations() setup.Organizations {
	if m.status.review == nil {
		return nil
	}
	return m.status.review.Organizations()
}
