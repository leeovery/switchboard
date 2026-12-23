package dashboard

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"

	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

var noFigure = span{"—", faintInk}

var (
	widestDay   = ansi.StringWidth(views.DateNamed("2026-09-22"))
	widestRun   = ansi.StringWidth(views.DaysInARow(366))
	widestShare = ansi.StringWidth(prose.Percent(1))
)

func worthSaid(w views.Worth, k ink) line {
	said := w.Dollars()
	if said == "" {
		return line{noFigure}
	}
	if priced, part := strings.CutSuffix(said, views.PartUnpriced); part {
		return line{{priced, k}, {views.PartUnpriced, faintInk}}
	}
	return line{{said, k}}
}

func worthPart(w views.Worth, k ink) part {
	if w.Amount == nil && len(w.Unpriced) > 0 {
		return wordsPart(worthSaid(w, k))
	}
	return figurePart(worthSaid(w, k), Number{})
}

func countedParts(n int, noun string, k ink) []part {
	return saidParts(views.CountedWords(n, noun), k)
}

func saidParts(said status.Words, k ink) []part {
	parts := make([]part, len(said))
	for i, p := range said {
		parts[i] = wordsIn(p.Text, k)
		if p.Kind == status.PartFigure {
			parts[i] = figureIn(p.Text, k)
		}
	}
	return parts
}

func againstSaid(ratio *float64) line {
	if ratio == nil {
		return line{noFigure}
	}
	k := boldPositiveInk
	if prose.NearestTenth(*ratio) < 1 {
		k = alertInk
	}
	return line{{prose.Ratio(*ratio), k}}
}

func shareSaid(share *float64, k ink) line {
	if share == nil {
		return line{noFigure}
	}
	return line{{prose.Percent(*share), k}}
}

func familyName(family string) string {
	return capitalised(prose.Clean(family))
}

func capitalised(words string) string {
	if first, size := utf8.DecodeRuneInString(words); size > 0 {
		return string(unicode.ToUpper(first)) + words[size:]
	}
	return words
}

func familyDot(family string, name ink) line {
	return line{{"●", familyHue(family).ink()}, {" " + familyName(family), name}}
}
