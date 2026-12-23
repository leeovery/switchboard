package dashboard

import (
	"slices"

	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/theme"
)

const footApart = 3

func burnLegend(width int, reserved bool) []line {
	items := []line{
		{roomIn(lastingInk), {" room left", mutedInk}},
		{headingMark, {" where it's heading", mutedInk}},
		{{outMark, outInk}, {" runs out", mutedInk}},
	}
	if reserved {
		items = append(items, line{reserveMark, {" reserve", mutedInk}})
	}
	return wrapped(spaces(footApart), width, items)
}

func (f Frame) poolLine(m status.Moment, width int) line {
	pool := m.Pool()
	if len(pool.Accounts) == 0 {
		return nil
	}
	parts := []line{{{"Σ ", dimInk}, {"pool", noteInk}}}
	key := GraphsWindow.KeyIn(m)
	if r, ok := runwayRoom(m, key); ok {
		g := gauge{of: Ref{Window: key}, words: poolWords(r.room, r.accounts, false)}
		parts = append(parts, slices.Concat(line{spaces(footApart), {runwayWeek + " ", dimInk}}, g.led(g.words.full)))
		if pool.Pinned {
			parts = append(parts, line{pinnedSaid})
		}
	}
	return wholeParts(parts, width)
}

var (
	headingMark = span{"⠂⠄⡀", lastingInk}
	reserveMark = span{"⠠ ⠠", capDotInk}
)

func roomIn(k ink) span {
	return span{"▆▆", ink{token: k.token, fade: roomFade}}
}

var lastingInk = ink{token: theme.VizRamp1}
