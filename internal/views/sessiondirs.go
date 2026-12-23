package views

import (
	"cmp"
	"slices"

	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
)

// The zero SessionDirs names a session by its event's directory alone.
type SessionDirs struct {
	routed []status.Session
	held   HeldSessions
}

func SessionDirsOf(routed []status.Session, held HeldSessions) SessionDirs {
	return SessionDirs{routed: routed, held: held}
}

// The event's own directory comes first, so a line's name never changes once told.
func (d SessionDirs) of(e status.Event) string {
	if e.Dir != "" {
		return e.Dir
	}
	var routed status.Session
	if i := slices.IndexFunc(d.routed, func(s status.Session) bool { return s.ID == e.Session }); i >= 0 {
		routed = d.routed[i]
	}
	return listedDir(routed, d.held.dirOf(e.Session))
}

func sessionNamed(id, dir string) status.Words {
	if prose.Clean(id) == "" {
		return nil
	}
	return clause(cmp.Or(SessionDirName(dir), status.ShownID(id)))
}
