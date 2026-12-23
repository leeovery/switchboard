package dashboard

import (
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/dashboard/flex"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

const (
	callID       = 4
	leastDir     = 6
	callDoing    = 13
	fromLong     = 7
	fromShort    = 2
	leastAccount = 6
)

const (
	callIDPart = iota
	callDirPart
	callDoingPart
	callFromPart
	callAccountPart
	callPartsCount
)

// No width comes from the calls shown, so the columns hold still as calls come,
// go and move. Only the from column's presence does: it's laid once any call
// has moved.
func callParts(doingGap, from int) []flex.Part {
	parts := make([]flex.Part, callPartsCount)
	parts[callIDPart] = flex.Part{Least: callID, Natural: callID}
	parts[callDirPart] = flex.Part{Least: leastDir, Natural: views.SessionDirMost, Narrows: dirToLeast, Gap: 1}
	parts[callDoingPart] = flex.Part{Least: callDoing, Natural: callDoing, Gap: doingGap}
	if from > 0 {
		parts[callFromPart] = flex.Part{Least: fromLong, Natural: fromLong, Leaves: fromDropped, Kept: fromShort}
		parts[callAccountPart] = flex.Part{Least: min(from, leastAccount), Natural: from, Narrows: accountToLeast}
	}
	return parts
}

type callColumns struct {
	id, dir, doing, from, account int
	fromShort                     bool
}

func callColumnsOf(s []flex.Span, at int) callColumns {
	return callColumns{
		id:        at + s[callIDPart].At,
		dir:       s[callDirPart].Size,
		doing:     at + s[callDoingPart].At,
		from:      at + s[callFromPart].At,
		account:   s[callAccountPart].Size,
		fromShort: s[callFromPart].Left,
	}
}

func (f Frame) fromCells(m status.Moment) int {
	return fromOf(widestLabel(m), f.moved())
}

func (f Frame) moved() bool {
	return slices.ContainsFunc(f.SessionsTab.Calls, func(c views.Call) bool { return c.From != "" })
}

func fromOf(labels int, moved bool) int {
	if !moved {
		return 0
	}
	return labels
}

func drawCall(c *canvas, y int, call views.Call, k callColumns, m status.Moment, now time.Time) {
	id := mutedInk
	if call.Activity.Works() {
		id = titleInk
	}
	x := c.text(k.id, y, status.ShownID(call.Session), id)
	if dir := status.DirName(call.Dir, k.dir); dir != "" {
		c.text(x, y, " "+dir, mutedInk)
	}
	c.text(k.doing, y, call.Activity.Said(now), asKnown(call.Activity, callSaidInk(call.Activity.Doing)))
	if call.From != "" {
		c.line(k.from, y, callFrom(m, call.From, k))
	}
}

// What was in flight as last known is never said as happening now.
func asKnown(a views.Activity, k ink) ink {
	if a.Stale {
		return dimInk
	}
	return k
}

func callSaidInk(d views.Doing) ink {
	switch d {
	case views.Asking, views.Answering:
		return keyInk
	case views.Refused:
		return exhaustedInk
	case views.Throttled:
		return dimInk
	}
	return faintInk
}

func callFrom(m status.Moment, id string, k callColumns) line {
	words := " from "
	if k.fromShort {
		words = " "
	}
	return line{{"▸", keyMarkInk}, {words, mutedInk}, {labelledIn(named(m, id), k.account), secondaryInk}}
}
