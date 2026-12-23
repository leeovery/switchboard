package views

import (
	"slices"

	"github.com/leeovery/switchboard/internal/status"
)

// Auto is "" where the router lists no assignment of the model, can't say (no account has room), or
// is too old to say.
func autoOf(s status.Session, model string) string {
	if i := slices.IndexFunc(s.Assignments, func(a status.Assignment) bool { return a.Model == model }); i >= 0 {
		return s.Assignments[i].Auto
	}
	return ""
}
