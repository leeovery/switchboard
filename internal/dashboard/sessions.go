package dashboard

import (
	"slices"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/theme"
	"github.com/leeovery/switchboard/internal/views"
)

type SessionsView int

const (
	SessionsSwitchboard SessionsView = iota
	SessionsList
)

var sessionsViews = []string{"Switchboard", "List"}

// SessionsShown is Sessions' state as the watch gives it. Log is nil till the
// days are read.
type SessionsShown struct {
	Shown    SessionsView
	Patched  views.Patched
	Calls    []views.Call
	Log      *views.SessionLog
	Measured LogMeasured
	// On the Switchboard each of a session's calls is chosen on its own. On the
	// List Account is "". The zero Plug chooses none.
	Chosen Plug
}

func SessionsKept(kept theme.SessionsPrefs) SessionsShown {
	return SessionsShown{Shown: SessionsView(placeAmong(kept.View, lowerNames(sessionsViews)))}
}

func (s SessionsShown) Kept() theme.SessionsPrefs {
	return theme.SessionsPrefs{View: lowerNames(sessionsViews)[s.Shown]}
}

func (s SessionsShown) heading(dial views.Dial) heading {
	h := heading{name: strings.ToUpper(Sessions.Title()), subTabs: sessionsViews, shown: int(s.Shown)}
	if s.Shown == SessionsList {
		h.period = periodDial(dial)
	}
	return h
}

func (s SessionsShown) Showing(i int, accounts []string) (SessionsShown, bool) {
	if i < 0 || i >= len(sessionsViews) || SessionsView(i) == s.Shown {
		return s, false
	}
	s.Shown = SessionsView(i)
	s.Chosen = s.chosenThere(accounts)
	return s, true
}

func (s SessionsShown) Turned(by int, accounts []string) (SessionsShown, bool) {
	return s.Showing(round(int(s.Shown)+by, len(sessionsViews)), accounts)
}

func (s SessionsShown) Following(accounts []string) SessionsShown {
	s.Chosen = s.chosenThere(accounts)
	return s
}

// While the List awaits its log the choice is kept as it is.
func (s SessionsShown) chosenThere(accounts []string) Plug {
	if s.Shown == SessionsList && s.Log == nil {
		return s.Chosen
	}
	stops := s.stops(accounts)
	if slices.Contains(stops, s.Chosen) {
		return s.Chosen
	}
	if i := slices.IndexFunc(stops, func(p Plug) bool { return p.Session == s.Chosen.Session }); i >= 0 {
		return stops[i]
	}
	return Plug{}
}

func (s SessionsShown) stops(accounts []string) []Plug {
	var stops []Plug
	if s.Shown == SessionsList {
		if s.Log != nil {
			for _, l := range s.Log.Sessions {
				stops = append(stops, Plug{Session: l.Session})
			}
		}
		return stops
	}
	for _, a := range accounts {
		for _, c := range s.Patched.Line(a).Calls {
			stops = append(stops, Plug{Session: c.Session, Account: a})
		}
	}
	return stops
}

func (s SessionsShown) Choosing(by int, accounts []string) (SessionsShown, bool) {
	stops := s.stops(accounts)
	if len(stops) == 0 {
		return s, false
	}
	i := slices.Index(stops, s.Chosen)
	switch {
	case i < 0 && by < 0:
		i = len(stops) - 1
	case i < 0:
		i = 0
	default:
		i = min(max(i+by, 0), len(stops)-1)
	}
	was := s.Chosen
	s.Chosen = stops[i]
	return s, s.Chosen != was
}

func (s SessionsShown) ChosenOn(row Plug) SessionsShown {
	s.Chosen = row
	return s
}

func (s SessionsShown) Unchosen() (SessionsShown, bool) {
	was := s.Chosen
	s.Chosen = Plug{}
	return s, was != Plug{}
}

func (s SessionsShown) Opens() bool {
	return s.Chosen != Plug{}
}

// A nil func in sessionsForm draws nothing, never scrolls, scrolls the whole
// view, takes no click or fills no bar.
type sessionsForm struct {
	draw      func(c *canvas, top int)
	scrolling func(offset int) Scrolling
	scrolls   func() (x, y, width, rows int)
	targets   func() []Target
	filled    func() map[Ref]float64
	byRows    bool
}

func (f Frame) sessionsForm(doc status.Document, now time.Time) sessionsForm {
	if f.SessionsTab.Shown == SessionsList {
		return f.listForm(doc, now)
	}
	laid := f.switchboardLaid(doc, now)
	if laid.lanes {
		return f.lanesForm(doc, now, laid)
	}
	return f.switchboardForm(doc, now, laid)
}

func (f Frame) switchboardLaid(doc status.Document, now time.Time) boardLayout {
	return sessionsLaid(f.Width, f.viewRows(), f.SessionsTab.Patched, f.boardLines(f.Moment(doc, now)))
}

func (f Frame) boardLines(m status.Moment) boardLines {
	lines := boardLines{windows: len(f.listedWindows(m)), labels: widestLabel(m), moved: f.moved()}
	for _, a := range m.Accounts {
		lines.accounts = append(lines.accounts, a.ID)
	}
	return lines
}

func (f Frame) sessions(c *canvas, doc status.Document, now time.Time, top int) {
	if form := f.sessionsForm(doc, now); form.draw != nil {
		form.draw(c, top)
	}
}

func (f Frame) sessionsScrolling(doc status.Document, now time.Time) func(offset int) Scrolling {
	if form := f.sessionsForm(doc, now); form.scrolling != nil {
		return form.scrolling
	}
	return func(int) Scrolling { return Scrolling{} }
}

func (f Frame) sessionsScrolls(doc status.Document, now time.Time) (x, y, width, rows int) {
	if form := f.sessionsForm(doc, now); form.scrolls != nil {
		return form.scrolls()
	}
	return 0, f.top(), f.Width, f.viewRows()
}

func (f Frame) sessionsTargets(doc status.Document, now time.Time) []Target {
	if form := f.sessionsForm(doc, now); form.targets != nil {
		return form.targets()
	}
	return nil
}

func (f Frame) sessionsFilled(doc status.Document, now time.Time) map[Ref]float64 {
	if form := f.sessionsForm(doc, now); form.filled != nil {
		return form.filled()
	}
	return nil
}
