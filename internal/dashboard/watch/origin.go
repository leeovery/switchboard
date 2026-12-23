package watch

import (
	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/status"
)

// The zero origin is before any look.
type origin struct {
	read   bool
	routed bool
	router router.Health
}

func originOf(look status.Moment, from router.Health) origin {
	return origin{read: true, routed: look.Routed, router: from}
}

// What two looks found can be compared only if both came from the same run of the
// router, or both from probing.
func (o origin) follows(was origin) bool {
	return was.read && o.routed == was.routed && (!o.routed || o.router.Same(was.router))
}
