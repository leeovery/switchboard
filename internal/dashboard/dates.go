package dashboard

import (
	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/prose"
)

func monthName(month string, withYear bool) string {
	first, ok := dayfile.MonthStart(month)
	if !ok {
		return month
	}
	return prose.Month(first, withYear)
}

func weekHead(date string, this bool) line {
	k := faintInk
	if this {
		k = strongInk
	}
	if day, ok := dayfile.Civil(date); ok {
		return line{{prose.DayMonth(day), k}}
	}
	return line{{prose.Clean(date), k}}
}
