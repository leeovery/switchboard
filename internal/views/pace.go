package views

import (
	"strings"

	"github.com/leeovery/switchboard/internal/pace"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
)

// PaceLine tells Claude, in the session's main conversation, how its pool and
// its own work stand. What to do of it is the guide's to say.
func PaceLine(told status.PaceTold, session string) string {
	said := []string{
		"Switchboard: the pool is being used at " + prose.PercentTenths(told.PoolUsed) + " of an account an hour, and can take " + prose.PercentTenths(told.CanTake) + ".",
		"This session used " + prose.Points(told.Used) + " in the last hour: " + comeTo(told) + ".",
	}
	if told.Subagents > 0 {
		said = append(said, subagentsUsed(told)+". For each one's use: `switchboard pace --session "+status.ShortID(session)+"`.")
	}
	return strings.Join(append(said, "What to do: `switchboard agent`."), " ")
}

func comeTo(told status.PaceTold) string {
	to := prose.Points(told.ComeTo)
	if told.Advice == pace.AdviceRoom {
		return "there's room to go up to about " + to
	}
	return "ease to about " + to
}

func subagentsUsed(told status.PaceTold) string {
	lowest, highest := prose.Points(told.Lowest), prose.Points(told.Highest)
	switch {
	case told.Subagents == 1:
		return "Its subagent used " + highest
	case lowest == highest:
		return "Its subagents used " + highest + " each"
	}
	return "Its subagents used " + lowest + " to " + highest + " each"
}
