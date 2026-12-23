package dashboard

import "github.com/leeovery/switchboard/internal/theme"

const (
	pulseLength  = 5
	trailGlow    = 0.7
	glowStep     = 0.12
	shimmerEvery = 4
	shimmerGlow  = 0.75
)

const (
	plugGlyph    = "●"
	pluggedJack  = "◉"
	freeJack     = "○"
	refusedJack  = "✕"
	hangingGlyph = "╌"
)

type cordGlyphs struct {
	along, turnDown, down, turnAlong string
}

// lightCord is an idle call's where the look can't dim the heavy one.
var (
	heavyCord = cordGlyphs{along: "━", turnDown: "┓", down: "┃", turnAlong: "┗"}
	lightCord = cordGlyphs{along: "─", turnDown: "┐", down: "│", turnAlong: "└"}
)

const restingCord = 0.55

// A cord's ink says what's happening, never which account.
func cordInk(works bool) ink {
	k := ink{token: theme.AccentKey}
	if !works {
		k.fade = restingCord
	}
	return k
}

func (l Look) cordDrawn(works bool) cordGlyphs {
	if !works && !l.blends() {
		return lightCord
	}
	return heavyCord
}

type cord struct {
	plug, from, to, bend int
}

type point struct {
	x, y int
}

func (k cord) path(jack int) []point {
	if k.from == k.to {
		return rowCells(k.plug, jack+1, k.from)
	}
	path := rowCells(k.plug, k.bend, k.from)
	for y := k.from; y <= k.to; y++ {
		path = append(path, point{k.bend, y})
	}
	return append(path, rowCells(k.bend+1, jack+1, k.to)...)
}

func rowCells(from, to, y int) []point {
	var cells []point
	for x := from; x < to; x++ {
		cells = append(cells, point{x, y})
	}
	return cells
}

func (k cord) glyph(p point, i, last int, g cordGlyphs) string {
	switch {
	case i == 0:
		return plugGlyph
	case i == last:
		return pluggedJack
	case k.from == k.to || p.x != k.bend:
		return g.along
	case p.y == k.from:
		return g.turnDown
	case p.y == k.to:
		return g.turnAlong
	default:
		return g.down
	}
}

func travel(c *canvas, path []point, token theme.Token, call Call) {
	last := len(path) - 1
	switch call.Doing {
	case Streaming:
		for i := 1; i < last; i++ {
			if (i+call.Shimmer)%shimmerEvery == 0 {
				relight(c, path[i], ink{token: token, glow: shimmerGlow, bold: true})
			}
		}
		relight(c, path[last], titleInk)
	case Refused:
		c.text(path[last].x, path[last].y, refusedJack, exhaustedInk)
	}
	if call.Pulsing {
		pulse(c, path, call.Pulse, token)
	}
}

func pulse(c *canvas, path []point, p Pulse, token theme.Token) {
	if p.Red {
		token = theme.StateDestructive
	}
	last := len(path) - 1
	head, behind := int(p.Along*float64(last)), -1
	if p.Back {
		head, behind = last-head, 1
	}
	for k := range pulseLength {
		i := head + k*behind
		if i < 0 || i > last {
			continue
		}
		lit := titleInk
		if k > 0 {
			lit = ink{token: token, glow: trailGlow - glowStep*float64(k)}
		}
		relight(c, path[i], lit)
	}
}

func (c *canvas) corded(path []point, p Plug) {
	c.marked(path, mark{cord: p})
}

func (c *canvas) hung(path []point, l Loose) {
	c.marked(path, mark{cord: Plug{Session: l.Session, Account: l.From}, loose: true})
}

func relight(c *canvas, p point, k ink) {
	if here := c.at(p.x, p.y); here != nil && here.glyph != "" {
		here.ink = k
	}
}
