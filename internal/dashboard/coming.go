package dashboard

import (
	"time"

	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
)

const comingTail = 12

const (
	leastLines = 3
	mostLines  = 12
)

const afterTime = "  "

const (
	projected = "~"
	primed    = " is primed"
)

func comingLeast(name int) int {
	return len(projected) + prose.RunOutWidth() + len(afterTime) + name + len(primed) + comingTail
}

const shortLines = 2

const givenShort = givenNone + 1

func listsShort(s section) section {
	short := s
	short.heads = 1
	short.description = oneForm(func() line {
		if s.lines() <= shortLines {
			return nil
		}
		return line{moreMark}
	})
	s.leaner = []int{short.heads + shortLines}
	s.leaned = func(giving) section { return short }
	return s
}

func linesRows(lines int) int {
	return sectionHead + min(max(lines, leastLines), mostLines)
}

func (f Frame) comingSection(doc status.Document, now time.Time) section {
	things := f.upcoming(doc, now)
	return listsShort(section{
		Section: SectionComing, least: linesRows(0), lines: func() int { return len(things) },
		readIn: comingLeast(labelsLeast(widestLabel(f.Moment(doc, now)))),
		draw: func(c *canvas, body bounds) {
			comingLines(c, things, now, body)
		},
		folded: oneForm(func() line {
			if len(things) == 0 {
				return nil
			}
			return things[0].said(now, 0)
		}),
	})
}

type happening struct {
	at      time.Time
	name    span
	what    string
	runsOut bool
}

func (f Frame) upcoming(doc status.Document, now time.Time) []happening {
	m := f.Moment(doc, now)
	return comingTeller{moment: m, names: namesOf(m), window: f.windowNamer(m)}.happenings(m.ComingUp)
}

// namesStarted names the window a request starts in its run-out too, as Runway
// does.
type comingTeller struct {
	moment       status.Moment
	names        []accountName
	window       func(key string) string
	namesStarted bool
}

func (t comingTeller) happenings(coming []status.Upcoming) []happening {
	var all []happening
	for _, u := range coming {
		if h, ok := t.happening(u); ok {
			all = append(all, h)
		}
	}
	return all
}

func (t comingTeller) happening(u status.Upcoming) (happening, bool) {
	h := happening{at: u.At, name: overviewNamed(t.moment, t.names, u.Account, titleInk)}
	switch u.Kind {
	case status.UpcomingBack:
		h.what = " back from its " + t.holder(u)
	case status.UpcomingRunsOut:
		h.what, h.runsOut = t.runningOut(u), true
	case status.UpcomingReset:
		h.what = "'s " + t.windowOf(u.Window) + " resets"
	case status.UpcomingPrime:
		h.what = primed
	default:
		return happening{}, false
	}
	return h, true
}

func (t comingTeller) holder(u status.Upcoming) string {
	what := "limit"
	switch {
	case u.Refused:
		return "refused token"
	case u.Cap:
		what = "cap"
	}
	if u.Window == "" {
		return what
	}
	return t.windowOf(u.Window) + " " + what
}

func (t comingTeller) runningOut(u status.Upcoming) string {
	what := " runs out at its pace"
	if u.Cap {
		what = " reaches its cap"
	}
	if u.Window == t.moment.Policy().Started && !t.namesStarted {
		return what
	}
	return "'s " + t.windowOf(u.Window) + what
}

func (t comingTeller) windowOf(key string) string {
	return status.InProse(status.Short(t.window(key)))
}

func limited(a status.AccountNow) bool {
	return a.Held && a.Hold.Every
}

func comingLines(c *canvas, things []happening, now time.Time, body bounds) {
	things = things[:min(body.rows, len(things))]
	column := whenColumn(things, now)
	for i, h := range things {
		_, _, until := h.inks()
		c.right(body.x+body.width, body.y+i, line{{prose.Until(now, h.at), until}})
		c.line(body.x, body.y+i, h.said(now, column).fit(body.width-comingTail))
	}
}

func whenColumn(things []happening, now time.Time) int {
	column := 0
	for _, h := range things {
		column = max(column, len(h.when(now)))
	}
	return column
}

func (h happening) said(now time.Time, column int) line {
	at, words, _ := h.inks()
	return line{{padded(h.when(now), column) + afterTime, at}, h.name, {h.what, words}}
}

func (h happening) when(now time.Time) string {
	if h.runsOut {
		return projected + prose.RunOut(now, h.at)
	}
	return prose.Dated(now, h.at)
}

func (h happening) inks() (at, words, until ink) {
	if h.runsOut {
		return warningInk, warningInk, warningInk
	}
	return secondaryInk, mutedInk, dimInk
}
