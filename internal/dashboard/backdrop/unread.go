package backdrop

import "github.com/charmbracelet/x/term"

// Unread does nothing where f isn't a terminal, as the screen then reads one
// Bubble Tea opened itself.
func Unread(f term.File) func() {
	return func() {
		if !term.IsTerminal(f.Fd()) {
			return
		}
		if err := dropTyped(f.Fd()); err != nil {
			logger.Warn("throw away what was typed unread", "err", err)
		}
	}
}
