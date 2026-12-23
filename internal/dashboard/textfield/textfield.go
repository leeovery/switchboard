// Package textfield edits a form's text field in Bubble Tea, a grapheme at a
// time. The dashboard draws it.
package textfield

import (
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/dashboard/graphemes"
)

// cursor counts graphemes, not bytes or runes.
type Text struct {
	value  string
	cursor int
}

func Of(value string) Text {
	return Text{value: value, cursor: len(charactersOf(value))}
}

func (t Text) Value() string {
	return t.value
}

func (t Text) Cursor() int {
	return t.cursor
}

// Pressed reports false for a key it doesn't take. One that changes nothing, as ←
// at the start, is still taken.
func (t Text) Pressed(key tea.KeyPressMsg) (Text, bool) {
	gs := charactersOf(t.value)
	switch key.String() {
	case "left":
		return t.at(gs, t.cursor-1), true
	case "right":
		return t.at(gs, t.cursor+1), true
	case "home":
		return t.at(gs, 0), true
	case "end":
		return t.at(gs, len(gs)), true
	case "backspace":
		if t.cursor == 0 {
			return t, true
		}
		return joined(gs[:t.cursor-1], "", gs[t.cursor:]), true
	case "delete":
		if t.cursor == len(gs) {
			return t, true
		}
		return joined(gs[:t.cursor], "", gs[t.cursor+1:]), true
	}
	if key.Text == "" || key.Mod.Contains(tea.ModCtrl) || key.Mod.Contains(tea.ModAlt) {
		return t, false
	}
	return t.Pasted(key.Text), true
}

func (t Text) Pasted(text string) Text {
	gs := charactersOf(t.value)
	return joined(gs[:t.cursor], strings.Map(kept, text), gs[t.cursor:])
}

func (t Text) at(gs []string, i int) Text {
	t.cursor = min(max(i, 0), len(gs))
	return t
}

// The cursor is counted once joined, as an accent put after a letter joins it.
func joined(before []string, put string, after []string) Text {
	upTo := strings.Join(before, "") + put
	return Text{value: upTo + strings.Join(after, ""), cursor: len(charactersOf(upTo))}
}

func charactersOf(text string) []string {
	var gs []string
	for g := range graphemes.In(text) {
		gs = append(gs, g)
	}
	return gs
}

// Joiners, tags and variation selectors are kept wherever they come. What else a
// value may hold is checked where it's validated.
func kept(r rune) rune {
	if unicode.Is(unicode.Cc, r) || unicode.In(r, unicode.Zl, unicode.Zp) || unicode.Is(unicode.Bidi_Control, r) {
		return -1
	}
	return r
}
