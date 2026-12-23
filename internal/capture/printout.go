package capture

import (
	"context"
	"strings"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/status"
)

// printout draws what usage prints, less its leading blank line.
func (f Fixture) printout(width int) string {
	// The fixture's router answers every read, so Read never fails.
	doc, _, _ := f.router.Read(context.Background(), status.Read{Probe: true})
	p := dashboard.Printout{Width: width, Look: f.printLook(), By: f.by, Windows: f.windows, Name: status.NameOfKey}
	return strings.Join(p.Draw(doc.At(f.now, claude.Policy())), "\n") + "\n"
}

func (f Fixture) printLook() dashboard.Look {
	if f.colourless {
		return dashboard.NoColour()
	}
	return dashboard.Print(f.theme, nil)
}
