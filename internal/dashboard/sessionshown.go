package dashboard

import "github.com/leeovery/switchboard/internal/views"

type SessionShown struct {
	Page  views.SessionPage
	Story views.Story
	// Turn and Open are turns' numbers, from 1: 0 means none.
	Turn            int
	Open            int
	Requests        []views.LogLine
	Request         int
	RequestsLoading bool
	// RequestsRows is set as the turn opens and at each resize, so it holds as
	// turns come and go.
	RequestsRows           int
	Scroll, RequestsScroll int
	Pin                    Key
	Pinned                 bool
	// Home "" shows the directory whole.
	Home    string
	Loading bool
}
