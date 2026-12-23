package views

import (
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
)

// Warning is the days of the nearest warning the year ends within, which colours the part.
type TokenNote struct {
	Told, Short []prose.TokenPart
	Warning     int
}

// It reports false where the token's year isn't known or ends further off than status.TokenWarning
// days.
func TokenNoteOf(a status.AccountNow) (TokenNote, bool) {
	warning, warned := a.TokenWarned()
	if !warned {
		return TokenNote{}, false
	}
	ending := a.TokenEnding()
	return TokenNote{Told: ending.Told(), Short: ending.Short(), Warning: warning}, true
}
