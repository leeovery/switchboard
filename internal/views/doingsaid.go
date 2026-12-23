package views

import (
	"strconv"
	"time"

	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
)

var askingSaid = MarkAsking.String() + " " + status.Asking

// Said is what it's doing, as a session's page says it.
func (a Activity) Said(now time.Time) string {
	switch a.Doing {
	case Asking:
		return askingSaid
	case Answering:
		return MarkAnswering.String() + " " + status.Answering
	}
	return a.State(now)
}

// State is what it's doing, as the List says it beside a mark that shows ↑
// and ↓.
func (a Activity) State(now time.Time) string {
	switch a.Doing {
	case Asking:
		return status.Asking
	case Answering:
		return status.Answering
	case Throttled:
		return "… " + strconv.Itoa(a.Status)
	case Refused:
		return "✕ " + strconv.Itoa(a.Status)
	case Ended:
		return "ended " + prose.Past(now, a.Since)
	}
	if a.Since.IsZero() {
		return "idle"
	}
	return "idle " + prose.Span(now.Sub(a.Since))
}

func (a Activity) DayState(now time.Time) string {
	if a.Doing == Ended {
		return "ended " + prose.TimeOfDay(now, a.Since)
	}
	return a.State(now)
}

func (s PeriodSession) DayState(now time.Time) string {
	if s.WentOn {
		return "went on"
	}
	return s.Activity.DayState(now)
}

func (a Activity) WaitingSaid() string {
	if a.Waiting() {
		return askingSaid
	}
	return ""
}

// Short is Said cut for the Overview's few cells. A refusal reads "idle", as
// it has no short word.
func (a Activity) Short() string {
	switch {
	case a.Doing == Answering && a.Tokens() == 0:
		return MarkAnswering.String()
	case a.Doing == Answering:
		return MarkAnswering.String() + " ~" + prose.Tokens(a.Tokens())
	case a.Underway():
		return MarkAsking.String() + " ask"
	}
	return "idle"
}
