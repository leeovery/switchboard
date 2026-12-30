package theme

import (
	"embed"
	"fmt"
	"image/color"
	"maps"
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// The starters draw each mode until a theme is picked for it.
const (
	StarterLight = "tokyo-night-day"
	StarterDark  = "tokyo-night"
)

const Terminal = "terminal"

const fileExt = ".theme"

// The built-ins are read as a user's files are. The terminal theme is code, as #RRGGBB can't name
// its colours.
//
//go:embed builtin/*.theme
var builtinFiles embed.FS

var builtins = loadBuiltins()

func loadBuiltins() map[string]Theme {
	themes := map[string]Theme{Terminal: terminal()}
	files, err := builtinFiles.ReadDir("builtin")
	if err != nil {
		panic(fmt.Sprintf("read the built-in themes: %v", err))
	}
	for _, f := range files {
		data, err := builtinFiles.ReadFile("builtin/" + f.Name())
		if err != nil {
			panic(fmt.Sprintf("read the built-in theme %s: %v", f.Name(), err))
		}
		slug := strings.TrimSuffix(f.Name(), fileExt)
		t, err := Parse(slug, data)
		if err != nil {
			panic(fmt.Sprintf("the built-in theme %s doesn't load: %v", slug, err))
		}
		themes[slug] = t
	}
	return themes
}

func Builtin(slug string) (Theme, bool) {
	t, ok := builtins[slug]
	return t, ok
}

func Builtins() []Theme {
	var themes []Theme
	for _, slug := range slices.Sorted(maps.Keys(builtins)) {
		themes = append(themes, builtins[slug])
	}
	return themes
}

// None of a terminal's sixteen colours is dim on every terminal (bright black is Solarized Dark's
// background), or shows behind its foreground on every one. So dim text is faint and surfaces are
// reversed.
func terminal() Theme {
	t := Theme{Slug: Terminal}
	for tok, c := range map[Token]color.Color{
		AccentPrimary:    ansi.Magenta,
		AccentKey:        ansi.Blue,
		AccentMode:       ansi.Cyan,
		AccentAttention:  ansi.Yellow,
		StatePositive:    ansi.Green,
		StateDestructive: ansi.Red,
		TextOnAttention:  ansi.Yellow,
		VizRamp3:         ansi.BrightRed,
	} {
		t.colours[tok] = c
	}
	for _, tok := range []Token{TextMuted, TextSubtle, TextFaint, Border, VizTrack} {
		t.faint[tok] = true
	}
	for i, slot := range versionSlots {
		t.faint[VizVersion1+Token(i)] = slot.older
	}
	t.reversed[BgSelection], t.reversed[BgAttention], t.reversed[TextPrimary] = true, true, true
	t.derive()
	return t
}
