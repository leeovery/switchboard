package dashboard

import "github.com/leeovery/switchboard/internal/views"

// nerdFont is the config's [dashboard] nerd_font. Every Nerd Font glyph goes through it: a font
// without them draws each as a box.
type nerdFont bool

// Nerd Font's tree, fa-tree.
const worktreeGlyph = ""

func (n nerdFont) worktree() string {
	if !n {
		return ""
	}
	return worktreeGlyph + " "
}

func (n nerdFont) marked(shown views.ShownName) string {
	if !shown.Worktree {
		return shown.Name
	}
	return n.worktree() + shown.Name
}
