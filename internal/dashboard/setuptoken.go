package dashboard

import (
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/setup"
)

type SetupTokenCard struct {
	Name    string
	Stage   TokenStage
	Waited  time.Duration
	Opening string
	Private bool
	// Address is set only where Unopened is.
	Unopened bool
	Address  string
	Unsaved  setup.Unsaved
}

type TokenStage int

const (
	TokenStarting TokenStage = iota
	TokenWaiting
	TokenStopping
	// TokenChecking goes on to check and save the token however setup is left.
	TokenChecking
	TokenUnsaved
)

func (t TokenStage) spins() bool {
	return t != TokenUnsaved
}

const tokenSaysAt = 5

var (
	reopenKey   = Key{Key: "o", Does: "reopen window"}
	copyAddress = Key{Key: "c", Does: "copy the address"}
	pasteKey    = Key{Key: "p", Does: "paste a token"}
	cancelKey   = Key{Key: "esc", Does: "cancel"}
	tryAgainKey = Key{Key: "enter", Does: "try again"}
)

func (t SetupTokenCard) card(width int, now time.Time) *setupCard {
	content := width - 2*cardInset
	return &setupCard{card: Card{title: "NEW TOKEN · " + strings.ToUpper(t.Name), width: width, body: t.body(now, content), keys: t.keys()}}
}

func (t SetupTokenCard) body(now time.Time, content int) []line {
	b := tokenBody{width: content}
	switch t.Stage {
	case TokenStarting:
		b.underWay(now, setup.MakingStarts).gap().says(line{{setup.MakingStartsSays, mutedInk}})
	case TokenWaiting:
		t.waiting(&b, now)
	case TokenStopping:
		b.underWay(now, setup.MakingStops).gap().says(line{{setup.MakingStopsSays, mutedInk}})
	case TokenChecking:
		b.underWay(now, setup.MakingChecks).gap().says(line{{setup.MakingChecksSays, secondaryInk}}).gap().says(line{{setup.MakingKept, mutedInk}})
	case TokenUnsaved:
		t.unsaved(&b)
	}
	return b.lines
}

func (t SetupTokenCard) waiting(b *tokenBody, now time.Time) {
	b.lines = append(b.lines, spread(waiting(now, setup.MakingWaits), line{{prose.Stopwatch(t.Waited), faintInk}}, b.width))
	b.gap()
	if t.Opening != "" {
		b.says(line{{t.Opening, secondaryInk}}).gap()
	}
	if t.Private {
		b.says(line{{setup.SharedSignIn, warningInk}}).gap()
	}
	if t.Unopened {
		for _, l := range wholeLines(prose.Visible(t.Address), b.width-tokenSaysAt) {
			b.said(l)
		}
		b.gap()
	}
	b.says(line{{setup.MakingSaves, mutedInk}})
}

func (t SetupTokenCard) unsaved(b *tokenBody) {
	u := t.Unsaved
	b.lines = append(b.lines, line{markOf(u.Mark), spaces(tokenSaysAt - 1), {u.Headline, titleInk}}.fit(b.width))
	b.says(line{{u.Says, secondaryInk}})
	if len(u.Shown) > 0 {
		b.gap()
	}
	for _, shown := range u.Shown {
		for part := range strings.SplitSeq(ansi.Wrap(shown, b.width-tokenSaysAt-ansi.StringWidth(shownBar), ""), "\n") {
			b.said(line{{shownBar, faintInk}, {part, mutedInk}})
		}
	}
	b.gap().says(line{{u.Then, mutedInk}})
}

const shownBar = "│ "

func (t SetupTokenCard) keys() []Key {
	switch t.Stage {
	case TokenStarting:
		return []Key{pasteKey, cancelKey}
	case TokenWaiting:
		if t.Unopened {
			return []Key{copyAddress, pasteKey, cancelKey}
		}
		return []Key{reopenKey, pasteKey, cancelKey}
	case TokenUnsaved:
		if t.Unsaved.Again {
			return []Key{tryAgainKey, pasteKey, cancelKey}
		}
		return []Key{pasteKey, cancelKey}
	}
	return nil
}

type tokenBody struct {
	width int
	lines []line
}

func (b *tokenBody) underWay(now time.Time, words string) *tokenBody {
	b.lines = append(b.lines, waiting(now, words).fit(b.width))
	return b
}

func (b *tokenBody) gap() *tokenBody {
	b.lines = append(b.lines, nil)
	return b
}

func (b *tokenBody) says(l line) *tokenBody {
	for _, part := range l.wrap(b.width - tokenSaysAt) {
		b.said(part)
	}
	return b
}

func (b *tokenBody) said(l line) {
	b.lines = append(b.lines, append(line{spaces(tokenSaysAt)}, l...))
}
