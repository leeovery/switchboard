package cli

import (
	"io"

	"github.com/charmbracelet/colorprofile"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/theme"
)

type themes struct {
	library *theme.Library
	// nil when there's no state directory to keep a choice in.
	prefs *theme.PrefsFile
}

func (a *app) themes() themes {
	dir, err := config.ThemesDir(a.Getenv, a.HomeDir)
	if err != nil {
		logger.Debug("no themes directory: the built-in themes alone", "error", err)
	}
	t := themes{library: theme.NewLibrary(dir)}
	state, err := config.StateDir(a.Getenv, a.HomeDir)
	if err != nil {
		logger.Debug("no state directory: the starter themes, and nowhere to keep a choice", "error", err)
		return t
	}
	prefs := theme.NewPrefsFile(state, a.Now)
	t.prefs = &prefs
	return t
}

func (t themes) kept() theme.Prefs {
	if t.prefs == nil {
		return theme.Prefs{}
	}
	return t.prefs.Read()
}

func (t themes) load() (theme.Prefs, error) {
	if t.prefs == nil {
		return theme.Prefs{}, nil
	}
	return t.prefs.Load()
}

func (t themes) List() theme.Listing {
	return t.library.List()
}

func (t themes) Chosen() (theme.Choice, error) {
	kept, err := t.load()
	return kept.Choice, err
}

// no-color.org: any value but "" counts.
func (a *app) noColour() bool {
	return a.Getenv("NO_COLOR") != ""
}

// No canvas is painted, so a fixed theme is used only on a background as dark,
// or as light, as its own.
func (a *app) printLook(out io.Writer, shows colorprofile.Profile, t themes, chosen theme.Choice) dashboard.Look {
	if a.noColour() || shows <= colorprofile.ASCII {
		return dashboard.NoColour()
	}
	background := a.Background(out)
	dark := theme.Dark(background)
	in := t.library.Pair(chosen).For(dark)
	if in.Slug == chosen.Theme && !in.Suits(dark) {
		logger.Debug("the fixed theme doesn't suit the terminal's background, so the pair's half for it stands in", "theme", in.Slug, "dark", dark)
		in = t.library.Pair(chosen.Unfixed()).For(dark)
	}
	return dashboard.Print(in, background)
}
