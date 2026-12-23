package screen

import (
	"slices"

	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/redact"
	"github.com/leeovery/switchboard/internal/setup"
)

// heldToken is held from a making's start till its token is known saved, so no card opening or
// closing loses a token made, which lasts a year on the account.
type heldToken struct {
	making int
	f      setup.TokenFor
	kept   chan tokenedMsg
	later  *setup.Tokened
}

type heldTokens []heldToken

func (h heldTokens) with(t heldToken) heldTokens {
	return append(slices.Clone(h), t)
}

// For an account to add, only the making numbered making counts as saved: two to add can share a
// label and be different subscriptions.
func (h heldTokens) savedFor(f setup.TokenFor, making int) heldTokens {
	return slices.DeleteFunc(slices.Clone(h), func(t heldToken) bool {
		if f.Add {
			return t.making == making
		}
		return !t.f.Add && t.f.Account.ID == f.Account.ID
	})
}

func makingOf(from *tokenCard) int {
	if from == nil {
		return 0
	}
	return from.told.making
}

func (h heldTokens) without(making int) heldTokens {
	return slices.DeleteFunc(slices.Clone(h), func(t heldToken) bool { return t.making == making })
}

func (h heldTokens) unsavedAs(making int, later setup.Tokened) heldTokens {
	h = slices.Clone(h)
	for i := range h {
		if h[i].making == making {
			h[i].later = &later
		}
	}
	return h
}

// tokenLeft gives back an ending that shows a token however cards have come and gone. It gives
// any other only while its card is open, so a retried making isn't given back once a try.
func (m Model) tokenLeft() (unsaved []TokenLeft, interrupted bool) {
	interrupted = m.interrupted
	open := m.makingCard()
	for _, held := range m.goneHeld() {
		var ended tokenedMsg
		select {
		case ended = <-held.kept:
		default:
			continue
		}
		interrupted = interrupted || ended.tokened.InterruptHeld
		if ended.err != nil {
			logger.Error("making a token failed once setup's screen had gone", held.f.Logged("error", ended.err)...)
			continue
		}
		left := TokenLeft{For: prose.Clean(held.f.Name()), Tokened: ended.tokened}
		switch r := ended.tokened.Result; {
		case r == setup.TokenSaved || r == setup.TokenCancelled || r == setup.TokenInterrupted:
		case held.later != nil:
			left.Tokened = *held.later
			unsaved = append(unsaved, left)
		case showsToken(ended.tokened) || open != nil && open.told.making == held.making:
			unsaved = append(unsaved, left)
		}
	}
	return unsaved, interrupted
}

// setup-token's error is shown too, but is no token.
func showsToken(t setup.Tokened) bool {
	r := t.Result
	return (r == setup.TokenUnread || r == setup.TokenNotSaved || r == setup.TokenAsked) && len(t.Shown) > 0
}

func (m Model) goneHeld() heldTokens {
	held := m.held
	if m.paste != nil {
		if ended, ok := m.paste.endedOnceGone(); ok && ended.saved() {
			held = held.savedFor(m.paste.f, makingOf(m.paste.from))
		}
	}
	if m.which != nil {
		if ended, ok := m.which.endedOnceGone(); ok {
			switch {
			case ended.saved():
				held = held.savedFor(m.which.f, makingOf(m.which.from))
			case m.which.made() && len(ended.tokened.Shown) > 0:
				held = held.unsavedAs(m.which.from.told.making, ended.tokened)
			}
		}
	}
	return held
}

func (c pasteCard) endedOnceGone() (pastedMsg, bool) {
	if !c.checking {
		return pastedMsg{}, false
	}
	select {
	case ended := <-c.kept:
		if ended.err != nil {
			why := redact.Text(ended.err.Error(), c.token.value())
			logger.Error("pasting a token failed once setup's screen had gone", c.f.Logged("error", why)...)
		}
		return ended, true
	default:
		return pastedMsg{}, false
	}
}

func (p pastedMsg) saved() bool {
	return p.err == nil && p.tokened.Result == setup.TokenSaved
}

func (c whichCard) endedOnceGone() (answeredMsg, bool) {
	if !c.saving {
		return answeredMsg{}, false
	}
	select {
	case ended := <-c.kept:
		if ended.err != nil {
			why := redact.Text(ended.err.Error(), c.ended.Shown...)
			logger.Error("saving a token as the user answered failed once setup's screen had gone", c.f.Logged("error", why)...)
		}
		return ended, true
	default:
		return answeredMsg{}, false
	}
}

func (a answeredMsg) saved() bool {
	return a.err == nil && a.tokened.Result == setup.TokenSaved
}
