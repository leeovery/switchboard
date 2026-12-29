package dashboard

import (
	"slices"
	"sync"
	"time"

	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/theme"
	"github.com/leeovery/switchboard/internal/views"
)

type eventKind struct {
	kind  string
	mark  span
	means string
}

// ■ is shared by the kinds that close an account: their words tell them apart.
var eventKinds = []eventKind{
	{kind: status.EventStarted, mark: span{"▲", accentInk}, means: "a session first seen"},
	{kind: status.EventMoved, mark: span{"▸", keyMarkInk}, means: "a session moved to another account"},
	{kind: status.EventPaced, mark: span{"↕", keyMarkInk}, means: "a session told its pool's pace"},
	{kind: status.EventPressure, mark: span{"◔", warningInk}, means: "an account under pressure"},
	{kind: status.EventCap, mark: span{"╎", warningInk}, means: "an account at its cap"},
	{kind: status.EventLimit, mark: span{"■", errorInk}, means: "an account at its limit"},
	{kind: status.EventRefused, mark: span{"■", errorInk}, means: "an account's token refused"},
	{kind: status.EventHeld, mark: span{"■", errorInk}, means: "an account held, its read refused"},
	{kind: status.EventForeign, mark: span{"■", errorInk}, means: "an account's token not its own"},
	{kind: status.EventPrimed, mark: span{"◇", dimInk}, means: "a window started early"},
	{kind: status.EventRoom, mark: span{"✓", positiveInk}, means: "an account with room again"},
	{kind: status.EventPin, mark: span{"●", keyMarkInk}, means: "routing set by hand"},
	{kind: status.EventAuto, mark: span{"↩", keyMarkInk}, means: "routing given back to the router"},
	{kind: status.EventRestart, mark: span{"!", warningInk}, means: "a restart of the router falling due"},
	{kind: status.EventHealth, mark: span{"⊕", errorInk}, means: "the router unhealthy, or well again"},
}

var keyMarkInk = ink{token: theme.AccentKey}

func kindMark(kind string) span {
	if i := slices.IndexFunc(eventKinds, func(k eventKind) bool { return k.kind == kind }); i >= 0 {
		return eventKinds[i].mark
	}
	return span{}
}

func eventMark(kind string, well bool) span {
	mark := kindMark(kind)
	if well {
		mark.ink = positiveInk
	}
	return mark
}

func (f Frame) latelySection(doc status.Document, now time.Time) section {
	m := f.Moment(doc, now)
	told := latelyTelling(m, f.sessionDirs())
	return listsShort(section{
		Section: SectionLately, least: linesRows(0), readIn: latelyLeast(labelsLeast(widestLabel(m))),
		lines: func() int { return len(told(mostLines)) },
		draw: func(c *canvas, body bounds) {
			f.drawLately(c, m, told(body.rows), body)
		},
		folded: func(cells int) line {
			first := latelyTold(m, told(1), cells)
			if len(first) == 0 {
				return f.quiet(m)
			}
			return first[0]
		},
	})
}

// A move folded into a line that doesn't show then shows alone, so the first n of mostLines'
// sentences aren't always those told for n.
func latelyTelling(m status.Moment, dirs views.SessionDirs) func(n int) []views.Sentence {
	var mu sync.Mutex
	told := make(map[int][]views.Sentence)
	return func(n int) []views.Sentence {
		mu.Lock()
		defer mu.Unlock()
		n = min(n, mostLines)
		if all, ok := told[mostLines]; ok && len(all) <= n {
			return all
		}
		if _, ok := told[n]; !ok {
			told[n] = views.Lately(m, n, dirs)
		}
		return told[n]
	}
}

func (f Frame) drawLately(c *canvas, m status.Moment, sentences []views.Sentence, body bounds) {
	end := body.x + body.width
	if len(sentences) == 0 {
		f.quietly(c, m, body.x, body.y, end)
		return
	}
	for i, l := range latelyTold(m, sentences, body.width) {
		c.line(body.x, body.y+i, l)
		f.freshen(c, sentences[i].ID, body.x, body.y+i, end)
	}
}

func (f Frame) quiet(m status.Moment) line {
	switch {
	case m.Routed && f.Outdated:
		return line{{"restart the router for recent events", dimInk}}
	case m.Routed:
		return nothingLately
	case !m.Probed:
		return nil
	case m.Fallback.Router == status.RouterNotRunning:
		return line{{"the router isn't running", dimInk}}
	case m.Fallback.Router == status.RouterUnhealthy:
		return line{{"the router isn't answering", dimInk}}
	case m.Fallback.Router == status.RouterBeforePools:
		return line{{status.StartedBeforePools, dimInk}}
	default:
		return line{{"none while probing, as asked", dimInk}}
	}
}

var nothingLately = line{{"nothing lately", dimInk}}

func (f Frame) quietly(c *canvas, m status.Moment, x, y, end int) int {
	quiet := f.quiet(m)
	if quiet == nil {
		return 0
	}
	c.line(x, y, quiet.fit(end-x))
	return 1
}

func (f Frame) freshen(c *canvas, id, x, y, end int) {
	if fade, ok := f.Fresh[id]; ok {
		cue(c, f.Look, x, y, end-x, fade)
	}
}

func latelyTold(m status.Moment, sentences []views.Sentence, cells int) []line {
	names := namesOf(m)
	lines := latelyLeads(m, sentences)
	for i, s := range sentences {
		if i == 0 {
			lines[i][0].ink = secondaryInk
		}
		led := func(said views.Said) line { return slices.Concat(lines[i], saidLine(m, names, said)) }
		lines[i] = firstFit(cells, led(s.Full), led(s.Short))
	}
	return lines
}

const afterMark = " "

func latelyLeast(name int) int {
	return prose.DatedWidth() + len(afterTime) + widestMark() + len(afterMark) + name
}

func widestMark() int {
	widest := 0
	for _, k := range eventKinds {
		widest = max(widest, line{k.mark}.width())
	}
	return widest
}

func latelyLeads(m status.Moment, sentences []views.Sentence) []line {
	column := 0
	for _, s := range sentences {
		column = max(column, len(prose.Befell(m.Now, s.At)))
	}
	leads := make([]line, len(sentences))
	for i, s := range sentences {
		leads[i] = line{{padded(prose.Befell(m.Now, s.At), column) + afterTime, dimInk}, eventMark(s.Kind, s.Well), {text: afterMark}}
	}
	return leads
}

func saidLine(m status.Moment, names []accountName, s views.Said) line {
	var l line
	for _, part := range []struct {
		words status.Words
		ink   ink
	}{{s.Subject, titleInk}, {s.Words, mutedInk}, {s.Object, strongInk}, {s.Rest, mutedInk}} {
		for _, p := range part.words {
			said := span{p.Text, part.ink}
			if p.Kind == status.PartAccount {
				said = overviewNamed(m, names, p.Text, part.ink)
			}
			l = append(l, said)
		}
	}
	return l
}

func (f Frame) sessionDirs() views.SessionDirs {
	return views.SessionDirsOf(f.Sessions, f.Held)
}
