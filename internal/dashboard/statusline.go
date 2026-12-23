package dashboard

import (
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
)

var (
	statusApart = span{"  ·  ", mutedInk}
	phoneApart  = span{" · ", mutedInk}
)

const (
	destinationLead      = "new sessions → "
	phoneDestinationLead = "new → "
)

// Each part but state is nil if the line leaves it out.
type statusLine struct {
	state, since, short                  line
	restart, mode, sessions, destination line
}

func (f Frame) routerStatus(c *canvas, doc status.Document, now time.Time) {
	y := f.statusRow()
	if y >= f.Height-1 {
		return
	}
	forms := f.pageStatus(doc, now).forms()
	if f.phone() {
		forms = forms[1:]
	}
	c.line(0, y, firstFit(f.Width, forms...))
}

func (f Frame) pageStatus(doc status.Document, now time.Time) statusLine {
	switch {
	case !f.Pool.Empty():
		return f.statusOf(doc, now)
	// A router that refuses to read the pool hasn't said it doesn't know it, so its
	// state is told as it answered.
	case f.Pool.Refusing != nil:
		return newStatusLine(f.Pool.Refusing.Moment()).accountless(f.Pool.Waiting())
	}
	return f.statusOf(doc, now).accountless(f.Pool.Waiting())
}

func (f Frame) statusOf(doc status.Document, now time.Time) statusLine {
	m := f.Moment(doc, now)
	var s statusLine
	switch {
	case m.Probed:
		return f.failing(probedLine(m), now)
	case m.Routed:
		s = newStatusLine(m)
		if s.mode == nil {
			s.mode = line{{"auto", secondaryInk}}
		}
		if m.Sessions > 0 {
			s.sessions = s.sessions.numbered(Number{Kind: NumberRouted})
		}
	}
	if f.Lost.IsZero() {
		return f.failing(s, now)
	}
	s.state = line{{"■ ", errorInk}, {"the router isn't answering", secondaryInk}}
	s.since = line{{"since " + prose.ToTheSecond(now, f.Lost), mutedInk}}
	s.short = line{{"■ ", errorInk}, {"no router", secondaryInk}, {" since " + prose.TimeOfDay(now, f.Lost), mutedInk}}
	return s
}

type Failure struct {
	Reason string
	Next   time.Time
}

func (f Frame) failing(s statusLine, now time.Time) statusLine {
	if f.Failed.Reason == "" {
		return s
	}
	next := "next " + prose.TimeOfDay(now, f.Failed.Next)
	s.state = line{{"! ", errorInk}, {"couldn't read usage: " + prose.Clean(f.Failed.Reason), secondaryInk}}
	s.since = line{{next, mutedInk}}
	s.short = line{{"! ", errorInk}, {"couldn't read usage", secondaryInk}, {" " + next, mutedInk}}
	return s
}

func (s statusLine) accountless(waiting bool) statusLine {
	said := prose.NoAccounts
	if waiting {
		said = prose.NoneRouted
	}
	return statusLine{state: s.state, since: s.since, short: s.short, restart: s.restart, mode: line{{said, secondaryInk}}}
}

func newStatusLine(m status.Moment) statusLine {
	if !m.Routed {
		return probedLine(m)
	}
	s := statusLine{sessions: line{{prose.SessionCount(m.Sessions), mutedInk}}, destination: destination(m)}
	s.state = line{{"● ", positiveInk}, {"healthy", secondaryInk}}
	if !m.Health.Healthy {
		s.state = line{{"● unhealthy", errorInk}}
	}
	s.short = s.state
	if m.Restart.Due() {
		s.restart = line{{m.Restart.Label(), warningInk}}
	}
	if !m.Pin.IsZero() {
		s.mode = line{{"pinned to " + names(m, m.Pin.Accounts), alertInk}}
	}
	return s
}

func probedLine(m status.Moment) statusLine {
	why := ", as asked"
	switch m.Fallback.Router {
	case status.RouterNotRunning:
		why = " · router not running"
	case status.RouterUnhealthy:
		why = " · " + because("router unhealthy", m.Fallback.Reason)
	case status.RouterBeforePools:
		why = " · router started before pools"
	}
	return statusLine{state: line{{"○ probed" + why, dimInk}}, short: line{{"○ probed", dimInk}}}
}

func destination(m status.Moment) line {
	read := slices.ContainsFunc(m.Accounts, func(a status.AccountNow) bool { return a.Read })
	switch {
	// A lone account is named even before a read, as its row carries ▲ regardless.
	case len(m.Accounts) != 1 && !read:
		return line{{"nothing read yet", dimInk}}
	case m.Next == "":
		return line{{"no account has room", exhaustedInk}}
	default:
		return line{{"▲ " + named(m, m.Next), nameInk}}
	}
}

func (s statusLine) fit(width int) line {
	return firstFit(width, s.forms()...)
}

func (s statusLine) forms() []line {
	going := led(phoneDestinationLead, s.destination)
	return []line{
		joined(statusApart, s.state, s.since, s.restart, s.mode, s.sessions, led(destinationLead, s.destination)),
		joined(phoneApart, s.state, s.since, s.restart, s.mode, s.sessions, going),
		joined(phoneApart, s.state, s.since, s.restart, s.mode, going),
		joined(phoneApart, s.state, s.since, s.restart, s.mode),
		joined(phoneApart, s.state, s.since, s.mode),
		joined(phoneApart, s.short, s.mode),
	}
}

func led(lead string, l line) line {
	if l == nil {
		return nil
	}
	return slices.Concat(line{{lead, mutedInk}}, l)
}

func joined(apart span, parts ...line) line {
	var l line
	for _, p := range parts {
		if p == nil {
			continue
		}
		if l != nil {
			l = append(l, apart)
		}
		l = append(l, p...)
	}
	return l
}
