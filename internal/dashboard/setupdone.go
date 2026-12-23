package dashboard

import (
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/leeovery/switchboard/internal/dashboard/flex"
	"github.com/leeovery/switchboard/internal/setup"
)

const (
	doneHeading = "SWITCHBOARD IS SET UP"
	nextHeading = "NEXT"
)

var nextCommands = []command{
	{name: "claude", does: "start Claude Code as usual: its sessions route through switchboard"},
	{name: "switchboard", does: "open the dashboard: every account's windows, sessions and history"},
}

var (
	copyLine      = Key{Key: "c", Does: "copy the line"}
	copyDirectory = Key{Key: "c", Does: "copy the directory"}
)

type command struct {
	name, does string
}

func (s Setup) donePage() setupPage {
	p := setupPage{name: doneHeading, steps: s.Lines(), next: nextCommands, onward: onward("open the dashboard")}
	switch l, offers := s.offered(); {
	case !offers:
	case l.Directory:
		p.keys = []Key{copyDirectory}
	default:
		p.keys = []Key{copyLine}
	}
	return p
}

// Copies is what the page showing copies at the key, "" if nothing.
func (s Setup) Copies(key string) string {
	if card := s.tokenCard(); card != nil {
		if key != copyAddress.Key || card.Stage != TokenWaiting || !card.Unopened {
			return ""
		}
		return card.Address
	}
	if s.At == SetupLink {
		return s.linkCopies(key)
	}
	if l, offers := s.offered(); offers && key == copyLine.Key {
		return l.Add
	}
	return ""
}

func (s Setup) offered() (setup.StepLine, bool) {
	if s.At != SetupDone {
		return setup.StepLine{}, false
	}
	for _, l := range s.Lines() {
		if l.Add != "" {
			return l, true
		}
	}
	return setup.StepLine{}, false
}

// No colour, as nothing's styled for a terminal that's gone. A line to add is left
// for the terminal to wrap, so it copies as the one line it is.
func SetupPrinted(s setup.Summary, width int) []string {
	var rows []string
	for _, l := range s.Lines() {
		c := growing(width)
		fact(c, 0, width, l.Said)
		rows = append(rows, c.rows(Look{})...)
		if l.Add != "" {
			rows = append(rows, strings.Repeat(" ", factParts(width)[factLabel].At)+l.Add)
		}
	}
	return rows
}

func stepLine(c *canvas, y, width int, l setup.StepLine) int {
	y = fact(c, y, width, l.Said)
	if l.Add == "" {
		return y
	}
	detail := factParts(width)[factDetail]
	// Words wider than the column are broken, never cut: the line is copied whole.
	for part := range strings.SplitSeq(ansi.Wrap(l.Add, detail.Size, ""), "\n") {
		c.line(detail.At, y, line{{part, accentInk}})
		y++
	}
	return y
}

const (
	commandIndent = iota
	commandName
	commandDoes
)

func commandParts(width int) []flex.Span {
	name := factDetailAt - setupIndent - 1
	spans, _ := flex.Lay(width, []flex.Part{
		commandIndent: {Least: setupIndent, Natural: setupIndent},
		commandName:   {Least: name, Natural: name},
		commandDoes:   {Least: 1, Grows: true, Gap: 1},
	}...)
	return spans
}

func (cmd command) draw(c *canvas, y, width int) int {
	spans := commandParts(width)
	name, does := spans[commandName], spans[commandDoes]
	c.line(name.At, y, line{{cmd.name, nameInk}}.fit(name.Size))
	return wrapAlong(c, does, y, line{{cmd.does, secondaryInk}})
}
