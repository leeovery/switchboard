package views

import (
	"slices"

	"github.com/leeovery/switchboard/internal/status"
)

// KeptListings copies what a listing may change in place, so SameListings can
// tell a later one from it.
func KeptListings(sessions []status.Session) []status.Session {
	kept := make([]status.Session, len(sessions))
	for i, s := range sessions {
		kept[i] = keptListing(s)
	}
	return kept
}

func SameListings(a, b []status.Session) bool {
	return slices.EqualFunc(a, b, func(x, y status.Session) bool { return sameListing(&x, &y) })
}

func keptListing(s status.Session) status.Session {
	s.Assignments = slices.Clone(s.Assignments)
	return s
}

func sameListing(a, b *status.Session) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.ID == b.ID && a.Pin == b.Pin && slices.Equal(a.Assignments, b.Assignments)
}
