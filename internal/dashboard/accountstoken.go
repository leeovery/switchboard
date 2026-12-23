package dashboard

import (
	"slices"

	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

const stateWordsAt = 2

// Warnings and commands are figures, never cut part-way: "2…" would read as fewer
// days left.
func tokenNoteParts(said []prose.TokenPart, warning int) []part {
	parts := make([]part, len(said))
	for i, p := range said {
		switch p.Kind {
		case prose.TokenWarning:
			parts[i] = figurePart(line{{p.Text, warnedInk(warning)}}, Number{})
		case prose.TokenCommand:
			parts[i] = figurePart(line{{p.Text, secondaryInk}}, Number{})
		default:
			parts[i] = wordsPart(line{{p.Text, mutedInk}})
		}
	}
	return parts
}

func warnedInk(warning int) ink {
	if warning == status.TokenLastWarning {
		return exhaustedInk
	}
	return alertInk
}

func tokenNoteLines(note views.TokenNote, noted bool, width int) []line {
	if !noted {
		return nil
	}
	return wrapParts(width, tokenNoteParts(note.Told, note.Warning)...)
}

func tokenShortForms(note views.TokenNote) partForms {
	warns := slices.IndexFunc(note.Short, func(p prose.TokenPart) bool { return p.Kind == prose.TokenWarning })
	return partForms{tokenNoteParts(note.Short, note.Warning), tokenNoteParts(note.Short[warns:warns+1], note.Warning)}
}
