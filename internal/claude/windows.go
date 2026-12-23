package claude

import "github.com/leeovery/switchboard/internal/score"

// Each call gives a new value, so no caller changes another's.
func Policy() score.Policy {
	return score.Policy{
		Shared:     SharedWindows(),
		Perishable: PerishableWindow,
		Tiebreak:   TiebreakWindow,
		Started:    StartedWindow,
		Pressure:   PressureWindow,
	}
}

// The five-hour session and the week count every request and every response
// reports them; other windows count only their own models' requests. Each call
// gives a new slice.
func SharedWindows() []string {
	return []string{FiveHourWindow, WeekWindow}
}

const FiveHourWindow = "5h"

const WeekWindow = "7d"

// Using the account whose week resets soonest wastes the least; the five-hour
// window comes round too often to steer by.
const PerishableWindow = WeekWindow

// The session's allowance left at its reset is lost.
const TiebreakWindow = FiveHourWindow

// The session begins at the first request after the last ended. A probe is a
// request, so probing a lapsed account starts it.
const StartedWindow = FiveHourWindow

// Several busy sessions on one account run it out together, then each rebuilds
// its cache elsewhere at once.
const PressureWindow = FiveHourWindow
