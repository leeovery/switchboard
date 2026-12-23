package screen

import (
	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/dashboard/textfield"
)

// from is the first glyph the box shows, kept so the view holds still while the cursor moves
// within it.
type entry struct {
	text   textfield.Text
	from   int
	hidden bool
}

func entryOf(value string) entry {
	return entry{}.holding(textfield.Of(value))
}

func (e entry) value() string {
	return e.text.Value()
}

func (e entry) field(typing bool) dashboard.Field {
	return dashboard.Field{Value: e.text.Value(), Cursor: e.text.Cursor(), From: e.from, Typing: typing, Hidden: e.hidden}
}

func (e entry) holding(text textfield.Text) entry {
	e.text = text
	e.from = e.field(true).InView().From
	return e
}

func (e entry) pressed(key tea.KeyPressMsg) (entry, bool) {
	text, ok := e.text.Pressed(key)
	if !ok {
		return e, false
	}
	return e.holding(text), true
}

func (e entry) pasted(text string) entry {
	return e.holding(e.text.Pasted(text))
}
