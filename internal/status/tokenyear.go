package status

import (
	"errors"
	"time"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/tokens"
)

// In days left of a token's year.
const (
	TokenWarning     = 30
	TokenLastWarning = 7
)

// Each is zero if it isn't known.
type TokenYear struct {
	Taken, GoodUntil time.Time
}

func TokenYearFrom(taken time.Time) TokenYear {
	taken = taken.UTC()
	return TokenYear{Taken: taken, GoodUntil: taken.Add(claude.SetupTokenLifetime)}
}

func (y TokenYear) Known() bool {
	return !y.GoodUntil.IsZero()
}

func (y TokenYear) Up(now time.Time) bool {
	return y.Known() && !now.Before(y.GoodUntil)
}

// True once the year is up.
func (y TokenYear) EndsWithin(now time.Time, days int) bool {
	left, counted := y.DaysLeft(now)
	return y.Up(now) || counted && left <= days
}

func (y TokenYear) Warned(now time.Time) (days int, warned bool) {
	for _, days := range []int{TokenLastWarning, TokenWarning} {
		if y.EndsWithin(now, days) {
			return days, true
		}
	}
	return 0, false
}

// DaysLeft counts calendar days in now's time zone, 0 on the last. counted is
// false if the year is up, or isn't known.
func (y TokenYear) DaysLeft(now time.Time) (days int, counted bool) {
	if !y.Known() || y.Up(now) {
		return 0, false
	}
	return dayfile.DaysBetween(now, y.GoodUntil, now.Location()), true
}

// Only for a year that's known: any other would end on 1 Jan 0001.
func (y TokenYear) Ending(now time.Time) prose.TokenEnding {
	left, _ := y.DaysLeft(now)
	return prose.TokenEnding{Now: now, Until: y.GoodUntil, Up: y.Up(now), DaysLeft: left}
}

// Gone is the share of the year gone, 0 if either end isn't known.
func (y TokenYear) Gone(now time.Time) float64 {
	switch {
	case y.Up(now):
		return 1
	case y.Taken.IsZero() || !y.Taken.Before(y.GoodUntil):
		return 0
	}
	return max(float64(now.Sub(y.Taken))/float64(y.GoodUntil.Sub(y.Taken)), 0)
}

func (c Collector) withTokenTaken(a Account, token tokens.Token) Account {
	if c.Taken == nil {
		return a
	}
	taken, err := c.Taken(a.ID, token)
	switch {
	case errors.Is(err, tokens.ErrUnrecorded):
	case err != nil:
		logger.Debug("not going by the record of when the token was taken", "account", a.ID, "error", err)
	default:
		a = a.WithTokenTaken(taken)
	}
	return a
}

func (a Account) WithTokenTaken(taken time.Time) Account {
	year := TokenYearFrom(taken)
	a.TokenTaken, a.TokenGoodUntil = year.Taken, year.GoodUntil
	return a
}

func (a Account) TokenYear() TokenYear {
	return TokenYear{Taken: a.TokenTaken, GoodUntil: a.TokenGoodUntil}
}

func (a AccountNow) TokenWarned() (days int, warned bool) {
	return a.TokenYear.Warned(a.now)
}

func (a AccountNow) TokenEnding() prose.TokenEnding {
	return a.TokenYear.Ending(a.now)
}
