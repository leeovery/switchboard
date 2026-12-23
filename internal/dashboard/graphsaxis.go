package dashboard

import (
	"slices"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/views"
)

const tickMark = "╵"

type axisTick struct {
	at    time.Time
	label span
}

func (cd burnCard) axis(c *canvas, x, y, width int) {
	tl := cd.timeline(width)
	next := width + 1
	ticks := cd.dayTicks(tl)
	for _, t := range slices.Backward(ticks) {
		col := tl.Column(t.at)
		if end := col + 1 + ansi.StringWidth(t.label.text); end >= next || col < 0 {
			continue
		}
		c.line(x+col, y, line{{tickMark, faintInk}, t.label})
		next = col
	}
}

func (cd burnCard) dayTicks(tl views.Timeline) []axisTick {
	now := cd.window.now
	var ticks []axisTick
	for _, at := range tl.Midnights() {
		k := dimInk
		if prose.SameDay(now, at, now) {
			k = strongInk
		}
		name := labelFor(tl, quota.Day, prose.Weekday(at.Weekday()), prose.WeekdayPair(at.Weekday()))
		ticks = append(ticks, axisTick{at: at, label: span{name, k}})
	}
	return ticks
}

func labelFor(tl views.Timeline, every time.Duration, long, short string) string {
	if every >= time.Duration(ansi.StringWidth(long)+2)*tl.Step() {
		return long
	}
	return short
}
