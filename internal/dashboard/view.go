package dashboard

import (
	"cmp"
	"slices"
	"strings"
)

// The preferences file keeps these values.
type View string

const (
	Overview View = "overview"
	Accounts View = "accounts"
	Projects View = "projects"
	Sessions View = "sessions"
	Runway   View = "runway"
	// Graphs is the Trends tab, under the value the preferences already keep.
	Graphs View = "graphs"
	Log    View = "log"
	// SessionPage is no tab: the title row never lists it, tab never moves to it, and
	// the preferences never keep it.
	SessionPage View = "session"
)

var titles = map[View]string{
	Overview: "Overview", Accounts: "Accounts", Projects: "Projects", Sessions: "Sessions", Runway: "Runway", Graphs: "Trends", Log: "Log", SessionPage: "Session",
}

func Views() []View {
	return []View{Overview, Accounts, Projects, Sessions, Runway, Graphs, Log}
}

const historyView View = "history"

var retiredViews = map[View]View{historyView: Graphs}

// The name may be no tab of this build's, as one a later build kept.
func ViewKept(name string) View {
	kept := View(name)
	return cmp.Or(retiredViews[kept], kept)
}

func (v View) headsItself() bool {
	return v == Overview || v == Graphs
}

// Runway's axis starts with a row holding now alone, which already keeps the
// lanes off the heading.
func (v View) blankUnderHeading() int {
	if v == Runway {
		return 0
	}
	return 1
}

func (v View) SubViews() []string {
	switch v {
	case Accounts:
		return lowerNames(accountsViews)
	case Sessions:
		return lowerNames(sessionsViews)
	case Log:
		return lowerNames(logViews)
	}
	return nil
}

func (v View) Title() string {
	return cmp.Or(titles[v], string(v))
}

func lowerNames(names []string) []string {
	lowered := make([]string, len(names))
	for i, name := range names {
		lowered[i] = strings.ToLower(name)
	}
	return lowered
}

func placeAmong(name string, names []string) int {
	return max(slices.Index(names, name), 0)
}

func round(i, n int) int {
	return (i%n + n) % n
}
