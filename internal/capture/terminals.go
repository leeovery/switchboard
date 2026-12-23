package capture

import (
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/status"
)

// By session id. The rest are named by their worktree's name, or their id.
var terminalNames = map[string]string{
	idD28C: "router-fix",
	id7F3A: "api-auth",
	idDB8A: "terraform",
	id41E0: "handbook",
	idB9C4: "dashboard",
	id5B19: "ios-build",
	id2B6D: "billing",
	id5E7D: "billing",
	id3D7A: "guides",
	id8A2C: "guides",
}

func inTerminals(lines []ledger.Line) []ledger.Line {
	for i := range lines {
		if name, ok := terminalNames[lines[i].Session]; ok {
			lines[i].Name = name
		}
	}
	return lines
}

func routedInTerminals(sessions []status.Session) []status.Session {
	for _, s := range sessions {
		name, ok := terminalNames[s.ID]
		if !ok {
			continue
		}
		for i := range s.Assignments {
			s.Assignments[i].SessionName = name
		}
	}
	return sessions
}
