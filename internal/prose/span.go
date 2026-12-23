package prose

import (
	"fmt"
	"strconv"
	"time"
)

// Countdown is "5d 12h", "4h 57m" or "7m", and "now" once t has come.
func Countdown(now, t time.Time) string {
	if !t.After(now) {
		return "now"
	}
	return Duration(t.Sub(now))
}

// Duration is Countdown's form for a span, "0m" for none.
func Duration(d time.Duration) string {
	return countdown(max(d, 0), "%dm")
}

func countdown(d time.Duration, minutesAfterHours string) string {
	hours, minutes := int(d/time.Hour), int(d%time.Hour/time.Minute)
	switch {
	case hours >= 24:
		return withRest(fmt.Sprintf("%dd", hours/24), hours%24, "%dh")
	case hours >= 1:
		return withRest(fmt.Sprintf("%dh", hours), minutes, minutesAfterHours)
	default:
		return fmt.Sprintf("%dm", minutes)
	}
}

// Span is "34s", "9m", "1h 05m" or "1d 3h", cut rather than rounded.
func Span(d time.Duration) string {
	if d < time.Minute {
		return strconv.Itoa(int(max(d, 0)/time.Second)) + "s"
	}
	return countdown(d, "%02dm")
}

// SeenAgo is "now", "9m" or "2h", to the nearest.
func SeenAgo(now, seen time.Time) string {
	d := now.Sub(seen)
	switch minutes := int((d + time.Minute/2) / time.Minute); {
	case minutes < 1:
		return "now"
	case minutes < 60:
		return strconv.Itoa(minutes) + "m"
	default:
		return strconv.Itoa(int((d+time.Hour/2)/time.Hour)) + "h"
	}
}

// Seconds is "11.8s" under a minute, then "1m 05s".
func Seconds(d time.Duration) string {
	if tenths := d.Round(100 * time.Millisecond); tenths < time.Minute {
		return strconv.FormatFloat(tenths.Seconds(), 'f', 1, 64) + "s"
	}
	seconds := int(d.Round(time.Second) / time.Second)
	return fmt.Sprintf("%dm %02ds", seconds/60, seconds%60)
}

// Stopwatch is "0:21", or "1:02:05" from an hour.
func Stopwatch(d time.Duration) string {
	seconds := int(max(d, 0) / time.Second)
	if seconds >= 60*60 {
		return fmt.Sprintf("%d:%02d:%02d", seconds/(60*60), seconds/60%60, seconds%60)
	}
	return fmt.Sprintf("%d:%02d", seconds/60, seconds%60)
}

func withRest(count string, rest int, format string) string {
	if rest == 0 {
		return count
	}
	return count + " " + fmt.Sprintf(format, rest)
}

// Until is "in 4h 08m" or "in 1d 15h", or "now". Within a day it rounds up to the minute, so it
// never says less time is left than is.
func Until(now, t time.Time) string {
	left := t.Sub(now)
	if left <= 0 {
		return "now"
	}
	if up := left.Truncate(time.Minute); up < left {
		left = up + time.Minute
	}
	return "in " + countdown(left, "%02dm")
}

// Ago is "11m ago", "1h 05m ago" or "1d 4h ago", and "now" within a minute or for a time ahead.
func Ago(now, t time.Time) string {
	gone := now.Sub(t)
	if gone < time.Minute {
		return "now"
	}
	return countdown(gone, "%02dm") + " ago"
}

func AgoWidest() string {
	var t time.Time
	return Ago(t.Add(24*time.Hour-time.Minute), t)
}

func Resets(now, t time.Time) string {
	if !t.After(now) {
		return "resets now"
	}
	return "resets in " + Countdown(now, t)
}

// Over is "last 18 min" or "last 2h".
func Over(d time.Duration) string {
	if d < time.Hour {
		return fmt.Sprintf("last %d min", int(d/time.Minute))
	}
	return "last " + countdown(d, "%dm")
}

// ColumnLength is "10 minutes" if whole, else about: "≈ 10.6 minutes", or "≈ 74 minutes".
func ColumnLength(d time.Duration) string {
	if d%time.Minute == 0 {
		return minutesSaid(strconv.Itoa(int(d / time.Minute)))
	}
	if tenths := int(d.Round(tenthOfAMinute) / tenthOfAMinute); d < 20*time.Minute && tenths%10 != 0 {
		return "≈ " + minutesSaid(fmt.Sprintf("%d.%d", tenths/10, tenths%10))
	}
	return "≈ " + minutesSaid(strconv.Itoa(int(d.Round(time.Minute)/time.Minute)))
}

const tenthOfAMinute = 6 * time.Second

func minutesSaid(count string) string {
	if count == "1" {
		return count + " minute"
	}
	return count + " minutes"
}

// Minutes counts both the minute from falls in and the one to falls in.
func Minutes(from, to time.Time) string {
	return strconv.Itoa(minutesCounted(from, to)) + "m"
}

func minutesCounted(from, to time.Time) int {
	return int(to.Truncate(time.Minute).Sub(from.Truncate(time.Minute))/time.Minute) + 1
}

// MinutesWithin is "999m", "16h" or "69d": four characters for any span under 1,000 days.
func MinutesWithin(from, to time.Time) string {
	minutes := minutesCounted(from, to)
	switch {
	case minutes < 1000:
		return Minutes(from, to)
	case minutes < 100*60:
		return strconv.Itoa(minutes/60) + "h"
	}
	return strconv.Itoa(minutes/(24*60)) + "d"
}

func Hours(d time.Duration) string {
	return strconv.Itoa(int(max(d, 0)/time.Hour)) + "h"
}

// ClockOf shows a time since midnight as "08:00".
func ClockOf(d time.Duration) string {
	return fmt.Sprintf("%02d:%02d", int(d/time.Hour), int(d%time.Hour/time.Minute))
}

func ClockSpan(start, end time.Duration) string {
	return ClockOf(start) + "–" + ClockOf(end)
}
