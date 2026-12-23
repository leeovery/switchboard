package watch

import (
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

// Scrolling keeps the Overview's layout as it is, while a key the page acts on,
// through acting, has it laid out afresh. esc drops a session's page still being
// read, whatever else it does.
func (m Model) pageKey(key tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	k := key.String()
	if k == "esc" {
		m = m.unasked()
	}
	if by, ok := scrollKey(k); ok {
		return m.scrollView(by), nil
	}
	if by, ok := m.overviewScroll(k); ok {
		return m.scrollView(by), nil
	}
	afresh := m.acting()
	if next, ok := afresh.overviewKey(k); ok {
		return next, nil
	}
	if next, ok := afresh.graphsKey(k); ok {
		return next, nil
	}
	if next, cmd, ok := afresh.accountsKey(k); ok {
		return next, cmd
	}
	if next, cmd, ok := afresh.projectsKey(k); ok {
		return next, cmd
	}
	if next, cmd, ok := afresh.sessionsKey(k); ok {
		return next, cmd
	}
	if next, ok := afresh.runwayKey(k); ok {
		return next, nil
	}
	if next, cmd, ok := afresh.logKey(k); ok {
		return next, cmd
	}
	switch k {
	case "tab":
		return afresh.turn(1)
	case "shift+tab":
		return afresh.turn(-1)
	case "t":
		return afresh.openPicker()
	}
	return m, nil
}

func (m Model) overviewKey(key string) (Model, bool) {
	if m.shownView() != dashboard.Overview {
		return m, false
	}
	if section, ok := dashboard.SectionKeyed(key); ok {
		return m.toggle(section), true
	}
	if key == "b" {
		return m.regroup(), true
	}
	return m, false
}

func (m Model) overviewScroll(key string) (scrollStep, bool) {
	if m.shownView() != dashboard.Overview {
		return scrollStep{}, false
	}
	switch key {
	case "down":
		return scrollStep{rows: 1}, true
	case "up":
		return scrollStep{rows: -1}, true
	}
	return scrollStep{}, false
}

func (m Model) graphsKey(key string) (Model, bool) {
	if m.shownView() != dashboard.Graphs {
		return m, false
	}
	section, ok := dashboard.GraphsSectionKeyed(key)
	if !ok {
		return m.trendsKey(key)
	}
	return m.toggleGraphs(section), true
}

// helpful keys are left to help. leads takes tab views' place at the front, and
// apart starts a group. A phone's line leaves out wide keys and drops kept ones
// last. scrolls keys work only if the view scrolls. phoneDoes is the word a
// phone's line uses, without the state.
type keyListing struct {
	dashboard.Key
	works, helpful, leads, apart, wide, kept, scrolls bool
	phoneDoes                                         string
}

// The page's keys, but for whether its view scrolls, which depends on the size
// it's drawn at.
type pageKeys struct {
	own     []keyListing
	toggles bool
	// Lists the scroll keys even if the page fits: the Log scrolls back through
	// the days, and USAGE scrolls once its accounts outgrow it.
	scrollsAlways bool
	pin           dashboard.Key
	pinned        bool
	pool          bool
	// The pool has no accounts, so its page lists no view's keys.
	empty    bool
	coloured bool
}

func (m Model) keys(running []string, shown status.ShownPool, dial views.Dial) pageKeys {
	keys := pageKeys{empty: true, coloured: m.coloured()}
	if !shown.Empty() {
		keys = m.viewKeys(running, dial)
	}
	keys.pool = m.turnsPools()
	return keys
}

// Every tab's keys are joined, as each marks its own as working only while its tab
// shows.
func (m Model) viewKeys(running []string, dial views.Dial) pageKeys {
	shown := m.shownView()
	if shown == dashboard.SessionPage {
		return m.sessionKeys()
	}
	toggles := shown == dashboard.Overview || shown == dashboard.Graphs
	pin, pinned := m.pinKey()
	own := slices.Concat(m.overviewListings(), m.accountsListings(running, dial), m.projectsListings(dial), m.sessionsListings(dial), m.runwayListings(), m.graphsListings(), m.logListings())
	scrollsAlways := toggles || shown == dashboard.Log
	return pageKeys{own: own, toggles: toggles, scrollsAlways: scrollsAlways, pin: pin, pinned: pinned, coloured: m.coloured()}
}

func (m Model) overviewListings() []keyListing {
	overview := m.shownView() == dashboard.Overview
	var own []keyListing
	for _, s := range dashboard.EverySection() {
		own = append(own, keyListing{Key: dashboard.Key{Key: s.Key(), Does: s.Word(), Hidden: !m.sections.Has(s)}, works: overview})
	}
	return append(own,
		keyListing{Key: dashboard.Key{Key: "b", Does: "by", State: string(layoutOf(m.by))}, works: overview},
		keyListing{Key: dashboard.Key{Key: "↑↓", Does: "scroll"}, works: overview, helpful: true, scrolls: true},
	)
}

func (m Model) graphsListings() []keyListing {
	graphs, year := m.shownView() == dashboard.Graphs, m.yearWanted()
	var own []keyListing
	for _, k := range m.graphs.Toggles() {
		own = append(own, keyListing{Key: k, works: graphs})
	}
	return append(own,
		keyListing{Key: dashboard.Key{Key: "v", Does: "split", State: m.graphsShown().SplitShown()}, works: year, apart: true, wide: true},
		keyListing{Key: dashboard.Key{Key: "←→", Does: "account"}, works: year && m.trends.split.Account != "", wide: true},
	)
}

func (m Model) accountsListings(running []string, dial views.Dial) []keyListing {
	s := m.accounts.shown
	shown := m.shownView() == dashboard.Accounts
	compare := m.comparing()
	detail := shown && s.View() == dashboard.AccountsDetail
	listed, alone := detail && !s.Alone(), detail && s.Alone()
	selected := s.Selection(running) != ""
	inSessions := listed && s.InSessions || alone && selected
	split := s.Split()
	return slices.Concat([]keyListing{
		{Key: dashboard.Key{Key: "[ ]", Does: "view"}, works: shown, apart: true},
	}, dialListings(dial, shown), []keyListing{
		{Key: dashboard.Key{Key: "v", Does: "split", State: split}, works: shown && split != "", apart: true, wide: true},
		{Key: dashboard.Key{Key: "←→", Does: "account"}, works: compare, apart: true, wide: true},
		{Key: dashboard.Key{Key: "↑↓", Does: "account"}, works: listed && !s.InSessions, apart: true, wide: true},
		{Key: dashboard.Key{Key: "↑↓", Does: "session"}, works: inSessions, apart: true, wide: true},
		{Key: dashboard.Key{Key: "→", Does: "sessions"}, works: listed && !s.InSessions && selected, helpful: true},
		{Key: dashboard.Key{Key: "←", Does: "accounts"}, works: listed && s.InSessions, wide: true},
		{Key: dashboard.Key{Key: "enter", Does: "its page", Off: !s.Opens(running)}, works: compare || listed || inSessions, wide: true},
		{Key: dashboard.Key{Key: "esc", Does: "unfocus"}, works: compare && s.Focused, wide: true},
	})
}

func (p pageKeys) listings(scrolls bool) []keyListing {
	listed := slices.Clone(p.own)
	for i, k := range listed {
		listed[i].works = k.works && (scrolls || !k.scrolls)
	}
	for _, k := range scrollKeys {
		listed = append(listed, keyListing{Key: k, works: scrolls || p.scrollsAlways, helpful: true})
	}
	return listed
}

var scrollKeys = []dashboard.Key{{Key: "j k", Does: "scroll"}, {Key: "PgUp PgDn", Does: "page"}, {Key: "wheel", Does: "scroll"}}

// q isn't listed while the find is open, as it types. A page of toggles leaves a
// phone only P: the rest are in its help.
func (m Model) keyLine(f dashboard.Frame, now time.Time) dashboard.KeyLine {
	if m.picker.open {
		return dashboard.KeyLine{Groups: [][]dashboard.Key{m.picker.keys(), {dashboard.Quit}}, Lead: dashboard.KeysAfter, Note: m.noted(now)}
	}
	if m.finding() {
		return dashboard.KeyLine{Groups: [][]dashboard.Key{findKeys()}, Note: m.noted(now)}
	}
	keys := m.keys(m.runningIn(f, now), f.Pool, f.Dial)
	page := grouped(keys.listings(f.KeysScroll(m.doc, now)))
	lead, apart := []dashboard.Key{tabViews}, 3
	if page.lead != nil {
		lead, apart = page.lead, dashboard.KeysAfter
	}
	l := dashboard.KeyLine{Groups: append([][]dashboard.Key{lead}, page.groups...), Lead: apart, PhoneHelp: "keys", Note: m.noted(now)}
	if keys.toggles || keys.empty {
		l.Lead, l.After, l.Phone = togglesApart, togglesApart, keys.pools()
		if keys.toggles {
			l.PhoneHelp = "keys and toggles"
		}
		l.Groups = append(l.Groups, append(keys.ends(), helpKey, dashboard.Quit))
		l.Narrower = spared(l.Groups, page.spare)
		return l
	}
	l.Phone, l.PhoneKept = page.phone, page.kept
	switch m.shownView() {
	case dashboard.Projects:
		l.After = apart
	case dashboard.Log:
		l.Phone = m.logPhoneKeys()
	case dashboard.Sessions:
		l.Phone = m.sessionsPhoneKeys()
		if m.sessionsTab.shown.Shown == dashboard.SessionsList {
			l.After = apart
		}
	}
	l.Phone = slices.Concat(l.Phone, keys.pools())
	if ends := keys.ends(); ends != nil {
		l.Groups = append(l.Groups, ends)
	}
	l.Groups = append(l.Groups, []dashboard.Key{helpKey, dashboard.Quit})
	if m.dialShown() {
		l.Narrower = dialNarrower(l.Groups)
	}
	return l
}

// spare gives places among the page's own groups, which follow tab views in
// groups.
func spared(groups [][]dashboard.Key, spare []int) [][][]dashboard.Key {
	var narrower [][][]dashboard.Key
	for _, g := range spare {
		groups = slices.Clone(groups)
		groups[1+g] = nil
		narrower = append(narrower, groups)
	}
	return narrower
}

func (p pageKeys) ends() []dashboard.Key {
	var ends []dashboard.Key
	if p.pinned {
		ends = append(ends, p.pin)
	}
	return append(ends, p.pools()...)
}

func (p pageKeys) pools() []dashboard.Key {
	if !p.pool {
		return nil
	}
	return []dashboard.Key{poolKey}
}

type lineKeys struct {
	groups [][]dashboard.Key
	// The groups a phone's line has no key of, by place, which a wide line that
	// doesn't fit drops first.
	spare             []int
	lead, phone, kept []dashboard.Key
}

func grouped(listed []keyListing) lineKeys {
	var keys lineKeys
	var narrow []bool
	for _, k := range listed {
		switch {
		case !k.works || k.helpful:
		case k.leads:
			keys.lead = append(keys.lead, k.Key)
		default:
			if k.apart || len(keys.groups) == 0 {
				keys.groups, narrow = append(keys.groups, nil), append(narrow, false)
			}
			last := len(keys.groups) - 1
			keys.groups[last] = append(keys.groups[last], k.Key)
			switch {
			case k.wide:
			case k.kept:
				keys.kept, narrow[last] = append(keys.kept, k.phoned()), true
			default:
				keys.phone, narrow[last] = append(keys.phone, k.phoned()), true
			}
		}
	}
	for i, kept := range narrow {
		if !kept {
			keys.spare = append(keys.spare, i)
		}
	}
	return keys
}

func (k keyListing) phoned() dashboard.Key {
	if k.phoneDoes != "" {
		k.Does, k.State = k.phoneDoes, ""
	}
	return k.Key
}

var (
	tabViews = dashboard.Key{Key: "tab", Does: "views"}
	helpKey  = dashboard.Key{Key: "?", Does: "help"}
)

var (
	pinWord    = dashboard.Key{Key: "p", Does: "pin"}
	themesKey  = dashboard.Key{Key: "t", Does: "themes"}
	refreshKey = dashboard.Key{Key: "R", Does: "refresh"}
)

// In blank cells.
const togglesApart = 5

func (p pageKeys) helpKeys(scrolls bool) []dashboard.Key {
	keys := []dashboard.Key{tabViews}
	for _, k := range p.listings(scrolls) {
		if k.works {
			keys = append(keys, k.Key)
		}
	}
	keys = append(keys, p.ends()...)
	if p.coloured {
		keys = append(keys, themesKey)
	}
	return append(keys, refreshKey, helpKey, dashboard.Quit)
}
