package dashboard

import (
	"slices"
	"strings"
)

type Help struct {
	Keys   []Key
	Scroll int
}

func (h Help) card(f Frame) Card {
	width := f.cardWidth(helpWidth)
	inside := width - 2*cardInset
	body := slices.Concat(keyRows(h.Keys, inside), helpRows(f.helpParts(), inside))
	shown := min(max(f.bodyRoom(2, true), 0), len(body))
	from := min(max(h.Scroll, 0), len(body)-shown)
	keys := []Key{{Key: "esc", Does: "close"}}
	if shown < len(body) {
		keys = slices.Insert(keys, 0, Key{Key: "j k", Does: "scroll"})
	}
	return Card{
		title:  "HELP · " + strings.ToUpper(f.helpName()),
		width:  width,
		body:   body[from : from+shown],
		keys:   keys,
		scroll: cardScroll{above: from, below: len(body) - from - shown},
	}
}

func keyRows(keys []Key, width int) []line {
	var rows []line
	var row line
	for _, k := range keys {
		words := k.words()
		switch {
		case len(row) == 0:
			row = words
		case row.width()+keysApart+words.width() <= width:
			row = slices.Concat(row, line{spaces(keysApart)}, words)
		default:
			rows = append(rows, row)
			row = words
		}
	}
	if len(row) > 0 {
		rows = append(rows, row)
	}
	return rows
}

// Each line of says is a paragraph, wrapped to the card.
type helpPart struct {
	heading string
	says    []line
	glyphs  []glyph
}

func (f Frame) helpParts() []helpPart {
	switch f.Shown() {
	case SessionPage:
		return sessionHelp()
	case Overview:
		return overviewHelp()
	case Accounts:
		return f.accountsHelp()
	case Projects:
		return projectsHelp()
	case Sessions:
		return f.sessionsHelp()
	case Runway:
		return f.runwayHelp()
	case Graphs:
		return f.graphsHelp()
	case Log:
		return f.logHelp()
	}
	return nil
}

func helpRows(parts []helpPart, width int) []line {
	column := 0
	for _, part := range parts {
		for _, g := range part.glyphs {
			column = max(column, g.drawn.width()+glyphsGap)
		}
	}
	var rows []line
	for _, part := range parts {
		rows = append(rows, nil)
		if part.heading != "" {
			rows = append(rows, line{{part.heading, headingInk}})
		}
		for _, said := range part.says {
			rows = append(rows, said.wrap(width)...)
		}
		for _, g := range part.glyphs {
			rows = append(rows, glyphRows(g, column, width)...)
		}
	}
	return rows
}

func glyphRows(g glyph, column, width int) []line {
	meaning := line{{g.means, secondaryInk}}
	wrapped := []line{meaning}
	if column+meaning.width() > width {
		wrapped = meaning.wrap(width - column)
	}
	var rows []line
	for i, means := range wrapped {
		lead := line{spaces(column)}
		if i == 0 {
			lead = append(slices.Clone(g.drawn), spaces(column-g.drawn.width()))
		}
		rows = append(rows, slices.Concat(lead, means))
	}
	return rows
}
