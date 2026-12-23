package dashboard

import (
	"github.com/leeovery/switchboard/internal/ledger"
)

const (
	yearShadesSaid = "A day is shaded by how many requests it made, never by its worth, which shifts with the models used and " +
		"their prices. A day with nothing on it has a shade of its own, and the active days are split into quarters by how " +
		"much each did, on one scale for everything shown together, the key giving each quarter's bounds."
	yearSplitSaid = "`v` shows one model version alone, in four steps of its own colour, or one account, `←` and `→` " +
		"stepping between the accounts; the shades, their key and the numbers re-scale to what's shown."
)

func byMonthHelp() helpPart {
	return helpPart{
		heading: "BY MONTH",
		says: []line{
			said("Each month's requests, its worth at API prices, what the plans cost that month and its worth against it, " +
				"and the limits reached. Against is bold, in the theme's positive colour at 1× or more, the plans more than " +
				"paid for, and its attention colour under. A bar is a month's worth against the largest month's, split by " +
				"family, each in its colour, as the dots under the bars name them. The month still running says so far after " +
				"its bar; the first of the 12 months the day they begin, where that's past its 1st, and the month the ledger " +
				"began recording in the day it began, each as from the 16th, its plans priced from then. Where some accounts' plans aren't known, against is over those known, as the heading says, " +
				"with the worth of their accounts alone."),
		},
		glyphs: []glyph{
			{drawn: familyBar(), means: "a month's worth, by family"},
			{drawn: line{noFigure}, means: "against, for the month so far"},
		},
	}
}

func shadesHelp(one, many string, drawn func(level int) line) []glyph {
	means := [shadeLevels]string{
		one + " with nothing on it",
		"the quietest quarter of the active " + many,
		"the second quarter",
		"the third quarter",
		"the busiest quarter",
	}
	glyphs := make([]glyph, 0, shadeLevels)
	for level, m := range means {
		glyphs = append(glyphs, glyph{drawn: drawn(level), means: m})
	}
	return glyphs
}

func (f Frame) yearDay(level int) line {
	return line{f.daySquare(dayInk(level), level)}
}

func familyBar() line {
	var bar line
	for _, family := range ledger.Families() {
		bar = append(bar, span{"▅", familyHue(family).ink()})
	}
	return bar
}
