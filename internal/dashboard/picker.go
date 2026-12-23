package dashboard

import (
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/leeovery/switchboard/internal/dashboard/flex"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/theme"
)

type Picker struct {
	Rows   []PickerRow
	Cursor int
	// The one theme chosen, while the picker asks whether to clear it to set a half of the pair: ""
	// otherwise.
	Clearing string
	Note     string
}

type PickerRow struct {
	Name  string
	Badge string
	// "" for one that loads.
	Problem string
}

const (
	pickerWide   = 30
	pickerNarrow = 24
	// So the wide picker never takes more than half the screen.
	besidePicker = pickerWide
	pickerChrome = 2
	cursorColumn = 2
	nameFloor    = 4
)

var (
	pickerKeys = []Key{{Key: "enter", Does: "set theme"}, {Key: "d", Does: "set as dark"}, {Key: "l", Does: "set as light"}, {Key: "esc", Does: "close"}}
	answerKeys = []Key{{Key: "y", Does: "confirm"}, {Key: "n", Does: "cancel"}}
)

var pickerHead = []line{nil, {{"Themes", nameInk}}, nil}

func PickerWidth(width int) int {
	wide := flex.Part{Least: pickerWide, Natural: pickerWide}
	beside := flex.Part{Least: besidePicker, Natural: besidePicker}
	if _, fits := flex.Lay(width, wide, beside); fits {
		return pickerWide
	}
	if s, fits := flex.Lay(width, flex.Part{Least: pickerNarrow, Natural: pickerNarrow}); fits {
		return s[0].Size
	}
	return 0
}

func PickerFits(width, height int) bool {
	return PickerWidth(width) > 0 && height >= len(pickerHead)+1+len(Picker{}.foot(0))
}

func (p Picker) Over(screen []string, width int, look Look) []string {
	pw := PickerWidth(width)
	keep := width - pw
	panel := p.lines(pw, len(screen))
	drawn := make([]string, len(screen))
	for i, row := range screen {
		var b strings.Builder
		kept := ansi.Truncate(row, keep, "")
		b.WriteString(kept)
		if gap := keep - ansi.StringWidth(kept); gap > 0 {
			b.WriteString(look.render(strings.Repeat(" ", gap), ink{}))
		}
		if look.styled {
			// The screen's line may be cut in the middle of a span: nothing
			// of its style may run on into the picker.
			b.WriteString(ansi.ResetStyle)
		}
		panel[i].draw(&b, look)
		drawn[i] = b.String()
	}
	return drawn
}

func (p Picker) lines(width, height int) []line {
	inner := width - pickerChrome
	foot := p.foot(inner)
	shown := max(height-len(pickerHead)-len(foot), 0)
	top := min(max(p.Cursor-shown+1, 0), max(len(p.Rows)-shown, 0))
	lines := make([]line, 0, height)
	for _, l := range pickerHead {
		lines = append(lines, framed(l, inner, hue{}))
	}
	for i := top; i < top+shown; i++ {
		var on hue
		var content line
		if i < len(p.Rows) {
			if i == p.Cursor {
				on = hue{token: theme.BgSelection}
			}
			content = p.Rows[i].line(inner, on)
		}
		lines = append(lines, framed(content, inner, on))
	}
	for _, l := range foot {
		lines = append(lines, framed(l, inner, hue{}))
	}
	return lines[:min(len(lines), height)]
}

func (p Picker) foot(inner int) []line {
	var message line
	keys := pickerKeys
	switch {
	case p.Clearing != "":
		const ask, answers = "clear ", "?  y / n"
		name := prose.Cut(p.Clearing, max(inner-ansi.StringWidth(ask+answers), nameFloor))
		message = line{{ask + name + answers, ink{token: theme.TextSecondary}}}
		keys = answerKeys
	case p.Note != "":
		message = line{{"⚠ " + p.Note, warningInk}}
	}
	foot := []line{message, {{rule(inner), borderInk}}}
	for _, k := range keys {
		foot = append(foot, k.words())
	}
	return foot
}

func (r PickerRow) line(inner int, on hue) line {
	bar, name := span{strings.Repeat(" ", cursorColumn), ink{on: on}}, ink{token: theme.TextPrimary, on: on}
	switch {
	case on != hue{}:
		bar, name = span{"▌ ", ink{token: theme.AccentPrimary, on: on}}, ink{token: theme.TextOnSelection, on: on, bold: true}
	case r.Problem != "":
		name = ink{token: theme.TextSubtle, on: on}
	}
	tail := r.tail(inner, on)
	room := inner - cursorColumn - tail.width()
	label := prose.Cut(r.Name, max(room, nameFloor))
	gap := span{strings.Repeat(" ", max(room-ansi.StringWidth(label), 0)), ink{on: on}}
	return append(line{bar, {label, name}, gap}, tail...)
}

func (r PickerRow) tail(inner int, on hue) line {
	var tail line
	if r.Problem != "" {
		warning := "⚠"
		room := inner - cursorColumn - max(ansi.StringWidth(r.Name), nameFloor)
		if why := warning + " " + r.Problem; r.Badge == "" && 1+ansi.StringWidth(why) <= room {
			warning = why
		}
		tail = line{{" ", ink{on: on}}, {warning, ink{token: theme.AccentAttention, on: on}}}
	}
	if r.Badge != "" {
		tail = append(tail, span{" ", ink{on: on}}, span{r.Badge, ink{token: theme.AccentPrimary, on: on}})
	}
	return tail
}

func framed(content line, inner int, on hue) line {
	content = content.fit(inner)
	l := append(line{{"│", borderInk}, {" ", ink{on: on}}}, content...)
	return append(l, span{strings.Repeat(" ", max(inner-content.width(), 0)), ink{on: on}})
}
