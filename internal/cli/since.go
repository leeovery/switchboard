package cli

import (
	"fmt"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/redact"
)

const sinceForms = "a day, as 2026-10-01, a time today, as 14:00, or how long ago, as 3h or 2d"

func since(given string, now time.Time) (time.Time, error) {
	from, err := startOf(given, now)
	if err == nil && from.After(now) {
		return time.Time{}, fmt.Errorf("--since %s is still to come", given)
	}
	return from, err
}

func sinceOr(given string, now, fallback time.Time) (time.Time, error) {
	if given == "" {
		return fallback, nil
	}
	return since(given, now)
}

// A count of days is of 24 hours each. One past config.MostDays is clamped, as
// a duration holds no more, and the ledger starts at its first day anyway.
func startOf(given string, now time.Time) (time.Time, error) {
	if start, _, ok := dayfile.Day(given); ok {
		return start, nil
	}
	if at, err := time.Parse("15:04", given); err == nil {
		return dayfile.TimeOfDay(now, at.Hour(), at.Minute()), nil
	}
	if days, ok := config.ParseDays(given); ok && days > 0 {
		return now.Add(-time.Duration(min(days, config.MostDays)) * 24 * time.Hour), nil
	}
	if ago, err := time.ParseDuration(given); err == nil && ago > 0 {
		return now.Add(-ago), nil
	}
	return time.Time{}, fmt.Errorf("--since %q isn't %s", redact.Text(given), sinceForms)
}

func startOfDay(now time.Time, days int) time.Time {
	return dayfile.DayStart(now.Local(), -days)
}
