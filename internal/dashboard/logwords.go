package dashboard

import (
	"slices"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

var (
	noRequestsToday = line{{"no requests today", faintInk}}
	noEventsToday   = line{{"no events today", faintInk}}
)

func logCounted(n int, noun string, figure ink) line {
	said := views.CountedWords(n, noun)
	l := make(line, len(said))
	for i, p := range said {
		l[i] = span{p.Text, mutedInk}
		if p.Kind == status.PartFigure {
			l[i].ink = figure
		}
	}
	return l
}

func muted(l line) line {
	m := slices.Clone(l)
	for i := range m {
		m[i].ink = mutedInk
	}
	return m
}

type logHeadingCount struct {
	count, why line
}

// by is "" when several things hide the lines, as with a filter on.
func hiddenCount(hidden int, by string) logHeadingCount {
	if hidden == 0 {
		return logHeadingCount{}
	}
	c := logHeadingCount{count: line{{prose.Grouped(hidden) + " hidden", secondaryInk}}}
	if by != "" {
		c.why = line{{": " + by, mutedInk}}
	}
	return c
}

func todayCount(shown, all int) logHeadingCount {
	count := line{{prose.Grouped(shown), secondaryInk}}
	if shown != all {
		count = append(count, span{" of ", mutedInk}, span{prose.Grouped(all), secondaryInk})
	}
	return logHeadingCount{count: append(count, span{" today", mutedInk})}
}

const phoneCountGap = 2

var (
	fKey     = span{"f", keyInk}
	fShowsIt = span{" what it shows", mutedInk}
)

func (c logHeadingCount) forms() []line {
	apart := func(parts ...line) line {
		var l line
		for _, p := range parts {
			if l != nil && p != nil {
				l = append(l, spaces(headingGap))
			}
			l = append(l, p...)
		}
		return l
	}
	whole := apart(slices.Concat(c.count, c.why), line{fKey, fShowsIt})
	forms := []line{whole, apart(c.count, line{fKey, fShowsIt}), apart(c.count, line{fKey})}
	return slices.CompactFunc(forms, func(a, b line) bool { return slices.Equal(a, b) })
}

func (c logHeadingCount) phone() line {
	if c.count == nil {
		return line{fKey}
	}
	return slices.Concat(muted(c.count), line{spaces(phoneCountGap), fKey})
}

// room runs from the end of [ ] to the last column. before is what heading.pieces puts ahead of the
// right: the gaps, the filter and the rule.
func logHeadingRight(forms []line, filter line, room int) line {
	before := 2 * ruleGap
	if filter != nil {
		before = headingGap + filter.width() + 1 + ruleGap
	}
	for _, form := range forms {
		if before+form.width() <= room {
			return form
		}
	}
	return forms[len(forms)-1]
}

type logFilterNames struct {
	sessions, accounts, models []string
	failed                     bool
}

func (f logFilterNames) said() line {
	kept := slices.Concat(f.sessions, f.accounts, f.models)
	if f.failed {
		kept = append(kept, "failed")
	}
	if len(kept) == 0 {
		return nil
	}
	return line{{"only " + strings.Join(kept, " · "), faintInk}}
}

type logStanding int

const (
	logFollowing logStanding = iota
	logPaused
	logNotLive
)

// at is zero when not live and no line was read. of is the id of the one session the filter keeps,
// "" for none.
type logState struct {
	standing logStanding
	at       time.Time
	fresh    int
	shown    int
	noun     string
	of       string
}

func (s logState) line(width int, now time.Time) line {
	whole, kept := s.said(now)
	count := s.count()
	for _, left := range []line{whole, kept} {
		if left.width()+headingGap+count.width() <= width {
			return spread(left, count, width)
		}
	}
	return kept.fit(width)
}

func (s logState) said(now time.Time) (whole, kept line) {
	switch s.standing {
	case logPaused:
		kept = s.pausedSaid(now)
		if s.fresh > 0 {
			kept = slices.Concat(kept, line{spaces(headingGap)}, s.freshSaid())
		}
		return slices.Concat(kept, line{spaces(headingGap), {"end", keyInk}, {" to follow", mutedInk}}), kept
	case logNotLive:
		kept = line{{"○", dimInk}, {" not live", secondaryInk}}
		if s.at.IsZero() {
			return kept, kept
		}
		kept = append(kept, spaces(headingGap), span{"the ledger's lines to " + loggedAt(now, s.at), mutedInk})
		return slices.Concat(kept, line{{"; those since come in as the router answers again", mutedInk}}), kept
	}
	kept = line{{"●", positiveInk}, {" following", secondaryInk}}
	return kept, kept
}

func (s logState) pausedSaid(now time.Time) line {
	return line{{"‖", alertInk}, {" paused", secondaryInk}, {" at " + loggedAt(now, s.at), mutedInk}}
}

func (s logState) freshSaid() line {
	return line{{"▼ ", keyMarkInk}, {prose.Grouped(s.fresh) + " new", keyInk}}
}

func (s logState) count() line {
	if s.of != "" {
		return line{{prose.Grouped(s.shown), secondaryInk}, {" of " + s.of + "'s today", mutedInk}}
	}
	return append(logCounted(s.shown, s.noun, secondaryInk), span{" today", mutedInk})
}

func loggedAt(now, t time.Time) string {
	if prose.SameDay(now, t, now) {
		return prose.ToTheSecond(now, t)
	}
	return prose.Day(t.In(now.Location())) + " " + prose.ToTheSecond(now, t)
}

const (
	dayRuleGap   = 3
	dayRuleApart = 2
	dayRuleLeast = 3
)

func logDayRule(r views.DayRule, cells int) line {
	ended := line{{views.DateNamed(r.Ended.Date), titleInk}}
	began := line{{views.DateNamed(r.Began.Date), titleInk}}
	ruled := func(left line) line {
		n := cells - left.width() - 2*dayRuleApart - began.width()
		return slices.Concat(left, line{spaces(dayRuleApart), {rule(n), borderInk}, spaces(dayRuleApart)}, began)
	}
	parts := daySummary(r.Totals)
	for n := len(parts); n > 0; n-- {
		left := slices.Concat(ended, line{spaces(dayRuleGap)}, joinedSummary(parts[:n]))
		if left.width()+2*dayRuleApart+dayRuleLeast+began.width() <= cells {
			return ruled(left)
		}
	}
	return ruled(ended).fit(cells)
}

func daySummary(t views.DayTotals) []line {
	var parts []line
	if t.Requests > 0 {
		parts = append(parts, logCounted(t.Requests, "request", secondaryInk))
	}
	if t.Sessions > 0 {
		parts = append(parts, logCounted(t.Sessions, "session", secondaryInk))
	}
	if t.Limits > 0 {
		parts = append(parts, append(logCounted(t.Limits, "limit", exhaustedInk), span{" reached", mutedInk}))
	}
	switch said := t.Dollars(); {
	case said == "":
	case t.Amount == nil:
		parts = append(parts, worthSaid(t.Worth, strongInk))
	default:
		parts = append(parts, append(worthSaid(t.Worth, strongInk), span{" at API prices", mutedInk}))
	}
	return parts
}

func joinedSummary(parts []line) line {
	var l line
	for i, p := range parts {
		if i > 0 {
			l = append(l, span{" · ", mutedInk})
		}
		l = append(l, p...)
	}
	return l
}

func oldestDay(keep time.Duration, cells int) line {
	said := "the ledger's first day: it keeps its lines for good"
	if keep != dayfile.Forever {
		said = "the oldest day kept: the ledger keeps its lines " + prose.Counted(int(keep/(24*time.Hour)), "day")
	}
	return line{{said, faintInk}}.fit(cells)
}
