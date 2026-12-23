package capture

import (
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/status"
)

// The scene's labels and directories made long, so each view's cut shows.
// longLabels are 14, 17 and 22 cells, more than any view gives a label.
var longLabels = map[string]string{
	"work":     "work-team-plan",
	"personal": "personal-research",
	"side":     "side-hustle-consulting",
}

// Names of 23 to 31 cells: the Log cuts them all, and the List shows the
// 23-cell ones whole.
var longDirs = map[string]string{
	"~/Code/switchboard": "~/Code/switchboard-dashboard-fluid",
	"~/Code/mobile":      "~/Code/mobile-app-offline-sync",
	"~/Code/api":         "~/Code/api-gateway-rate-limits",
	"~/Code/infra":       "~/Code/infra-terraform-modules",
	"~/Code/docs":        "~/Code/docs-site-getting-started",
	"~/Code/website":     "~/Code/website-marketing-redesign-2026",
}

// 32 cells, more than the List gives a name.
const longTerminal = "offline-sync-conflict-resolution"

func (a accountWorlds) longNames() accountWorld {
	return a.kept("longNames", func() accountWorld {
		w := a.scene()
		for i, account := range w.accounts {
			w.accounts[i].Label = longLabels[account.ID]
		}
		routed := w.routed
		w.routed = func(now time.Time) []status.Session { return inLongDirs(routed(now)) }
		w.lines = func(now time.Time) []ledger.Line {
			lines := sessionsLines(now)
			for i := range lines {
				lines[i].Dir, lines[i].Project = longDir(lines[i].Dir), longDir(lines[i].Project)
				if lines[i].Session == idC61B {
					lines[i].Name = longTerminal
				}
			}
			return lines
		}
		w.events, w.ownEvents = eventsInLongDirs(w.events), true
		return w
	})
}

func eventsInLongDirs(told []status.Event) []status.Event {
	long := slices.Clone(told)
	for i := range long {
		long[i].Dir, long[i].Project = longDir(long[i].Dir), longDir(long[i].Project)
	}
	return long
}

func inLongDirs(sessions []status.Session) []status.Session {
	for _, s := range sessions {
		for i := range s.Assignments {
			s.Assignments[i].Dir, s.Assignments[i].Project = longDir(s.Assignments[i].Dir), longDir(s.Assignments[i].Project)
			if s.ID == idC61B {
				s.Assignments[i].SessionName = longTerminal
			}
		}
	}
	return sessions
}

func longDir(dir string) string {
	if long, ok := longDirs[dir]; ok {
		return long
	}
	return dir
}
