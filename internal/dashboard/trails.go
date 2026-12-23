package dashboard

import (
	"github.com/leeovery/switchboard/internal/score"
)

type Trails map[Ref]Trail

type Ref struct {
	Account, Window string
}

type Trail struct {
	// Oldest first: a level read again extends its reading's Last.
	Readings []score.Reading
}
