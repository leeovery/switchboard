package status

import (
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/forecast"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/score"
)

func PressureOf(policy score.Policy, pace score.Pace, c score.Candidate, takes func(reserve float64) bool, now time.Time) Pressure {
	return pressureOf(policy, pace, c, takes, now)
}

func (a Account) Held(now time.Time, policy score.Policy) (Hold, bool) {
	return a.held(now, policy)
}

func (a Account) HasLapsed(key string, at time.Time, policy score.Policy) bool {
	return a.hasLapsed(key, at, policy)
}

func (a Account) ReachedReserve(now time.Time) []string {
	return a.reachedReserve(now)
}

func (a Account) Project(w quota.Window, now time.Time, policy score.Policy) Heading {
	return a.project(w, now, policy)
}

func (d Document) Project(a Account, w quota.Window, now time.Time, policy score.Policy) Heading {
	return d.withWeeks(policy).project(a, w, now, policy).Heading
}

func (d Document) ReserveHolds(a Account) bool {
	return d.reserveHolds(a)
}

func (d Document) CapHolds(a Account, now time.Time, policy score.Policy) bool {
	return d.capHolds(a, now, policy)
}

func (d Document) Pressed(a Account, now time.Time, policy score.Policy) string {
	an, _ := d.At(now, policy).Account(a.ID)
	pressed, _ := pressureLine(an.Pressure, now)
	return pressed
}

func (a Account) TokenRefused(now time.Time) bool {
	return a.tokenRefused(now)
}

func (d Document) Floor(a Account) float64 {
	return d.floor(a)
}

func (d Document) RunsOut(a Account, w quota.Window, now time.Time, policy score.Policy) (RunOut, bool) {
	return d.withWeeks(policy).runOutOf(a, w, now, policy)
}

// Without the weeks its forecast played, which JSON doesn't give.
func (d Document) AsGiven() Document {
	d.weeks = nil
	return d
}

func CountForecasts(t *testing.T) func() int {
	t.Helper()
	was, played := playWeeks, 0
	playWeeks = func(p forecast.Pool) map[string]forecast.Out {
		played++
		return was(p)
	}
	t.Cleanup(func() { playWeeks = was })
	return func() int { return played }
}

func (d Document) ForecastPool(policy score.Policy) (forecast.Pool, bool) {
	return d.forecastPool(policy)
}

func CountMargins(t *testing.T) func() int {
	t.Helper()
	was, played := marginOf, 0
	marginOf = func(p forecast.Pool) forecast.Margin {
		played++
		return was(p)
	}
	t.Cleanup(func() { marginOf = was })
	return func() int { return played }
}

func MarginIs(t *testing.T, m forecast.Margin) {
	t.Helper()
	was := marginOf
	marginOf = func(forecast.Pool) forecast.Margin { return m }
	t.Cleanup(func() { marginOf = was })
}

func (l Limit) Holds(now time.Time) bool {
	return l.holds(now)
}

func (r Refusal) Holds(now time.Time) bool {
	return r.holds(now)
}

func Projection(now time.Time, w WindowNow, floor float64) string {
	return projection(now, w, floor)
}

func (d Document) Reserved(a Account, now time.Time) string {
	return d.reservedOf(a, now)
}

func (a Account) UnderPressure(now time.Time) bool {
	return a.underPressure(now)
}

func (d Document) NotStarted(id string, now time.Time) string {
	return notStartedNote(d.primeOf(id), now)
}
