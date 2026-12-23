package dashboard

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/leeovery/switchboard/internal/dashboard/flex"
	"github.com/leeovery/switchboard/internal/setup"
)

type SetupLinkPage struct {
	// Ended is set once the step has installed the session hook, which it does once,
	// whatever it found.
	Asking, Ended bool
	Hook          *setup.Said
	Offer         *SetupOfferCard
}

type SetupOfferCard struct {
	Adding bool
}

const (
	linkPurpose = "The claude command starts Claude Code through switchboard, so every session is routed."
	linkAsking  = "Asking your shell, as a new terminal starts it, which claude it runs"
	pressR      = "Then press r: setup asks your shell again, as a new terminal would start it."
)

var (
	copyTheDir = Key{Key: "d", Does: "copy the directory"}
	askAgain   = Key{Key: "r", Does: "check again"}
	leaveIt    = onward("leave it for now")
)

func (s Setup) linkPage() setupPage {
	p := setupPage{name: "CLAUDE LINK", purpose: []line{{{linkPurpose, secondaryInk}}}, onward: onward("next: " + SetupSkill.Title())}
	found := s.Link
	if found != nil {
		p.facts = slices.Clone(found.Said)
	}
	switch {
	case s.Failure != "":
		p.facts = append(p.facts, setup.Said{Mark: setup.Failed, Label: setup.NotSetUp, Detail: s.Failure})
	case s.Linking.Asking:
		p.underWay = waiting(s.Now, linkAsking)
	case found == nil:
	case s.Linking.Ended:
		p.facts = append(p.facts, found.Shell.Said)
		if s.Linking.Hook != nil {
			p.facts = append(p.facts, *s.Linking.Hook)
		}
	default:
		p.facts = append(p.facts, found.Shell.Said)
		if r, ok := s.remedy(); ok {
			p.byHand, p.keys = remedied(r), remedyKeys(r)
			p.onward = leaveIt
		}
	}
	return p
}

func (s Setup) remedy() (setup.Remedy, bool) {
	if s.Link == nil || s.Linking.Asking || s.Linking.Ended || s.Linking.Offer != nil || s.Failure != "" {
		return setup.Remedy{}, false
	}
	r := s.Link.Shell.Remedy()
	return r, len(r.Parts) > 0 || r.Checkable
}

func remedied(r setup.Remedy) []handPart {
	var parts []handPart
	for _, part := range r.Parts {
		parts = append(parts, handPart{says: part.Says, put: part.Put})
	}
	if r.Checkable {
		parts = append(parts, handPart{says: pressR, aside: true})
	}
	return parts
}

func remedyKeys(r setup.Remedy) []Key {
	var keys []Key
	if r.Line != "" {
		keys = append(keys, copyLine)
	}
	if r.Dir != "" {
		keys = append(keys, copyTheDir)
	}
	if r.Checkable {
		keys = append(keys, askAgain)
	}
	return keys
}

func (s Setup) linkCopies(key string) string {
	r, ok := s.remedy()
	switch {
	case !ok:
		return ""
	case key == copyLine.Key:
		return r.Line
	case key == copyTheDir.Key:
		return r.Dir
	}
	return ""
}

type handPart struct {
	says  string
	put   string
	aside bool
}

const (
	handIndent = iota
	handPut
)

const handPutAt = 6

func handParts(width int) []flex.Span {
	spans, _ := flex.Lay(width, []flex.Part{
		handIndent: {Least: handPutAt, Natural: handPutAt},
		handPut:    {Least: 1, Grows: true},
	}...)
	return spans
}

func (h handPart) draw(c *canvas, y, width int) int {
	k := secondaryInk
	if h.aside {
		k = mutedInk
	}
	for _, l := range (line{{h.says, k}}).wrap(width - setupIndent) {
		c.line(setupIndent, y, l)
		y++
	}
	if h.put == "" {
		return y
	}
	put := handParts(width)[handPut]
	y++
	for _, l := range wholeLines(h.put, put.Size) {
		c.line(put.At, y, l)
		y++
	}
	return y
}

func wholeLines(put string, width int) []line {
	var lines []line
	for part := range strings.SplitSeq(ansi.Wrap(put, width, ""), "\n") {
		lines = append(lines, line{{part, accentInk}})
	}
	return lines
}

func indented(lines []line, by int) []line {
	in := make([]line, len(lines))
	for i, l := range lines {
		in[i] = append(line{spaces(by)}, l...)
	}
	return in
}

// Its edges included.
const offerCardWidth = 128

const (
	offerSaysAt = 1
	offerLineAt = 3
)

const (
	offerTitle    = "ADD A LINE TO %s"
	offerCan      = "Setup can add one line to the end of %s, %s:"
	offerHandsOff = "The line hands off to a file of switchboard's own, which puts its claude first and loads its completions."
	offerLeaves   = "It does nothing once switchboard is gone, and nothing else in %s changes."
	offerAdding   = "Adding the line to the end of %s"
)

var (
	addIt         = Key{Key: "enter", Does: "add it"}
	addItYourself = Key{Key: "n", Does: "I'll add it myself"}
	noCompletions = Key{Key: "n", Does: "no completions"}
)

func offerKeys(sh setup.ShellFound) []Key {
	if sh.Situation == setup.OfferCompletions {
		return []Key{addIt, noCompletions}
	}
	return []Key{addIt, addItYourself}
}

func (s Setup) offerCard(width int) *setupCard {
	if s.Linking.Offer == nil || s.Link == nil {
		return nil
	}
	cardWidth, _ := cardAcross(width, offerCardWidth)
	return s.Linking.Offer.card(cardWidth, s.Now, s.Link.Shell)
}

func (o SetupOfferCard) card(width int, now time.Time, sh setup.ShellFound) *setupCard {
	content := width - 2*cardInset
	says := func(text string, k ink) []line {
		return indented(line{{text, k}}.wrap(content-offerSaysAt), offerSaysAt)
	}
	body, keys := says(fmt.Sprintf(offerCan, sh.Where, sh.Gains()), secondaryInk), offerKeys(sh)
	if o.Adding {
		body, keys = indented([]line{waiting(now, fmt.Sprintf(offerAdding, sh.Where))}, offerSaysAt), []Key{Quit}
	}
	body = append(append(body, nil), indented(wholeLines(sh.Line, content-offerLineAt), offerLineAt)...)
	body = append(append(body, nil), says(offerHandsOff, mutedInk)...)
	body = append(body, says(fmt.Sprintf(offerLeaves, sh.Where), mutedInk)...)
	return &setupCard{card: Card{title: fmt.Sprintf(offerTitle, sh.Where), width: width, body: body, keys: keys}}
}
