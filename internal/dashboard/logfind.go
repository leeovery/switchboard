package dashboard

import (
	"slices"

	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/theme"
	"github.com/leeovery/switchboard/internal/views"
)

// Cursor and From count glyphs, as a terminal draws them. Picked is a session's whole id: if it's
// "" or no longer found, the first found is picked.
type LogFinding struct {
	Open   bool
	Typed  string
	Cursor int
	From   int
	Found  views.Found
	Picked string
}

func (f LogFinding) Retyped(typed string, cursor int) LogFinding {
	if typed != f.Typed {
		f.Picked = ""
	}
	f.Typed, f.Cursor = typed, cursor
	return f
}

func (f LogFinding) picked() (int, bool) {
	found := f.Found.Sessions
	if len(found) == 0 {
		return 0, false
	}
	return max(slices.IndexFunc(found, func(s views.FoundSession) bool { return s.ID == f.Picked }), 0), true
}

func (f LogFinding) Pick() (views.FoundSession, bool) {
	at, ok := f.picked()
	if !ok {
		return views.FoundSession{}, false
	}
	return f.Found.Sessions[at], true
}

func (f LogFinding) Stepped(by int) LogFinding {
	at, ok := f.picked()
	if !ok {
		return f
	}
	f.Picked = f.Found.Sessions[min(max(at+by, 0), len(f.Found.Sessions)-1)].ID
	return f
}

func (p LogPage) FoundOnly(id string) LogPage {
	p.Filter.Sessions, p.Shows.Sessions = []string{id}, []string{id}
	p.Finding = LogFinding{}
	for v, s := range p.Stands {
		p.Stands[v] = LogStand{filledAt: s.filledAt}
	}
	return p.refiltered(LogRequests, LogEvents)
}

func (p LogPage) refiltered(tables ...LogView) LogPage {
	for _, v := range tables {
		if p.refills(v) {
			p.Stands[v].filledAt = 0
		}
	}
	return p
}

// The days' summaries bound how far back a table reads through its filter. They don't tell the days
// of an event's kind, so the Events refill whenever no account is chosen.
func (p LogPage) refills(v LogView) bool {
	if _, ok := p.reach(v); ok {
		return true
	}
	return v == LogEvents && len(p.Shows.Accounts) == 0
}

func (p LogPage) Reach() (views.LogFilter, bool) {
	return p.reach(p.Shown)
}

// The one rule both for the days' summaries the watch reads and for the tables the page refills.
func (p LogPage) reach(v LogView) (views.LogFilter, bool) {
	if v == LogEvents {
		return p.Shows.Reach()
	}
	return p.Filter.Reach()
}

// The kinds shown don't count as a filter.
func (p LogPage) Filtered() bool {
	f, s := p.Filter, p.Shows
	return len(f.Sessions)+len(f.Accounts)+len(f.Models)+len(s.Sessions)+len(s.Accounts) > 0 || f.Failed
}

func (p LogPage) Unfiltered() LogPage {
	p.Filter = views.LogFilter{Kinds: p.Filter.Kinds}
	p.Shows = views.EventFilter{Kinds: p.Shows.Kinds}
	return p.refiltered(LogRequests, LogEvents)
}

const (
	findMatchGap = 3
	findDayGap   = 2
)

var (
	typedInk  = ink{token: theme.TextPrimary}
	cursorInk = ink{token: theme.AccentKey}
)

func (p LogPage) findLine(width int) (line, bool) {
	f := p.Finding
	if !f.Open {
		return nil, false
	}
	typed := f.typedLine(width)
	named, day := typed, typed
	if s, ok := f.Pick(); ok {
		named = slices.Concat(typed, line{spaces(findMatchGap)}, sessionCell(s.ID, s.Dir, true))
		day = slices.Concat(named, line{spaces(findDayGap), {foundOn(s, p.Today), mutedInk}})
	}
	count, keyed := f.counted()
	for _, form := range [][2]line{{day, keyed}, {day, count}, {named, count}, {named, nil}} {
		if form[0].width()+headingGap+form[1].width() <= width {
			return spread(form[0], form[1], width), true
		}
	}
	return typed.fit(width), true
}

const findTypedAt = 2

func (f Frame) FindInView() LogFinding {
	found := f.Log.Finding
	found.From = found.typedView().first(f.Width - findTypedAt)
	return found
}

func (f LogFinding) typedView() fieldView {
	v := Field{Value: f.Typed, Cursor: f.Cursor, From: f.From}.typedView()
	v.between = true
	return v
}

func (f LogFinding) typedLine(width int) line {
	v := f.typedView()
	from, to := v.shown(width - findTypedAt)
	before, after := " ", ""
	if from > 0 {
		before += prose.Ellipsis
	}
	if to < len(v.glyphs) {
		after = prose.Ellipsis
	}
	l := line{{"/", keyInk}, {before + spelt(v.glyphs[from:v.cursor]), typedInk}, {"▏", cursorInk}}
	if rest := spelt(v.glyphs[v.cursor:to]) + after; rest != "" {
		l = append(l, span{rest, typedInk})
	}
	return l
}

func (f LogFinding) counted() (count, keyed line) {
	n := len(f.Found.Sessions)
	if n == 0 {
		count = line{{prose.SessionCount(n), mutedInk}}
		return count, count
	}
	count = logCounted(n, "session", secondaryInk)
	return count, slices.Concat(count, line{{" · ", mutedInk}, {"↑↓", keyInk}, {" ", mutedInk}, {"enter", keyInk}})
}

func foundOn(s views.FoundSession, today views.LedgerDay) string {
	if s.Day.Date == today.Date {
		return "today"
	}
	return views.DateNamed(s.Day.Date)
}
