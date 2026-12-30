package theme_test

import (
	"cmp"
	"image/color"
	"math"
	"slices"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/leeovery/switchboard/internal/theme"
)

var builtIns = []string{
	"amber", "catppuccin-latte", "catppuccin-mocha", "exchange", "github-dark", "github-light", "gitlab-dark-grey", "gitlab-light",
	"gruvbox-dark", "gruvbox-light", "horizon", "nord", "nord-light", "nord-wave", "rose-pine", "rose-pine-dawn", "terminal",
	"tokyo-night", "tokyo-night-day",
}

func TestTheBuiltIns(t *testing.T) {
	var slugs []string
	for _, b := range theme.Builtins() {
		slugs = append(slugs, b.Slug)
	}
	if !slices.Equal(slugs, builtIns) {
		t.Errorf("Builtins() = %q, want %q", slugs, builtIns)
	}
	for _, slug := range []string{theme.StarterLight, theme.StarterDark, theme.Terminal} {
		if _, ok := theme.Builtin(slug); !ok {
			t.Errorf("Builtin(%q) found none", slug)
		}
	}
	if _, ok := theme.Builtin("solarized"); ok {
		t.Error("Builtin(solarized) found one, want none")
	}
}

func TestEveryBuiltInGivesEveryToken(t *testing.T) {
	for _, b := range theme.Builtins() {
		t.Run(b.Slug, func(t *testing.T) {
			for tok := theme.TextPrimary; tok.String() != ""; tok++ {
				if b.Colour(tok) == nil && !b.Faint(tok) && !b.Reversed(tok) && !leftToTheTerminal(b, tok) {
					t.Errorf("%s has no %s", b.Slug, tok)
				}
			}
		})
	}
}

func leftToTheTerminal(b theme.Theme, tok theme.Token) bool {
	if b.Slug != theme.Terminal {
		return false
	}
	return slices.Contains([]theme.Token{
		theme.TextPrimary, theme.TextSecondary, theme.TextTertiary, theme.TextOnSelection,
		theme.Canvas, theme.BgSubtle, theme.VizPace,
		theme.VizFamily4, theme.VizVersion6, theme.VizDay0, theme.VizAccount4,
	}, tok)
}

func TestTheTerminalThemeLeansOnNoColourThatsDimOnlySomewhere(t *testing.T) {
	term, _ := theme.Builtin(theme.Terminal)
	for tok := theme.TextPrimary; tok.String() != ""; tok++ {
		if term.Colour(tok) == ansi.BrightBlack {
			t.Errorf("the terminal theme's %s is the terminal's bright black, which is Solarized Dark's background", tok)
		}
	}
	for _, tok := range []theme.Token{theme.TextMuted, theme.TextSubtle, theme.TextFaint, theme.Border, theme.VizTrack} {
		if !term.Faint(tok) || term.Colour(tok) != nil {
			t.Errorf("the terminal theme's %s is %v, faint: %v; want it faint, in the terminal's own foreground", tok, term.Colour(tok), term.Faint(tok))
		}
	}
	// text.primary as a surface is a field's cursor.
	for _, tok := range []theme.Token{theme.BgSelection, theme.BgAttention, theme.TextPrimary} {
		if !term.Reversed(tok) || term.Colour(tok) != nil {
			t.Errorf("the terminal theme's %s is %v, reversed: %v; want it the terminal's own colours reversed", tok, term.Colour(tok), term.Reversed(tok))
		}
	}
	for _, b := range theme.Builtins() {
		for tok := theme.TextPrimary; tok.String() != "" && b.Slug != theme.Terminal; tok++ {
			if b.Faint(tok) || b.Reversed(tok) {
				t.Errorf("%s draws its %s faint or reversed, want it in its own colour", b.Slug, tok)
			}
		}
	}
}

func TestAThemeSuitsTheBackgroundsOfItsOwnDarkness(t *testing.T) {
	tests := []struct {
		slug            string
		onDark, onLight bool
	}{
		{slug: "nord", onDark: true},
		{slug: "nord-wave", onDark: true},
		{slug: "horizon", onDark: true},
		{slug: "gitlab-dark-grey", onDark: true},
		{slug: "amber", onDark: true},
		{slug: "catppuccin-mocha", onDark: true},
		{slug: "gruvbox-dark", onDark: true},
		{slug: "rose-pine", onDark: true},
		{slug: "github-dark", onDark: true},
		{slug: "tokyo-night-day", onLight: true},
		{slug: "nord-light", onLight: true},
		{slug: "gitlab-light", onLight: true},
		{slug: "catppuccin-latte", onLight: true},
		{slug: "gruvbox-light", onLight: true},
		{slug: "rose-pine-dawn", onLight: true},
		{slug: "github-light", onLight: true},
		{slug: theme.Terminal, onDark: true, onLight: true},
	}
	for _, tt := range tests {
		b, _ := theme.Builtin(tt.slug)
		if got := b.Suits(true); got != tt.onDark {
			t.Errorf("%s.Suits(a dark background) = %v, want %v", tt.slug, got, tt.onDark)
		}
		if got := b.Suits(false); got != tt.onLight {
			t.Errorf("%s.Suits(a light background) = %v, want %v", tt.slug, got, tt.onLight)
		}
	}
}

func TestNordIsNordTunedWithTheDashboardsOwnBars(t *testing.T) {
	nord, _ := theme.Builtin("nord")
	for tok, want := range map[theme.Token]string{
		theme.TextPrimary:      "#ECEFF4",
		theme.TextTertiary:     "#D8DEE9",
		theme.TextMuted:        "#939EB2",
		theme.StatePositive:    "#A7C492",
		theme.StateDestructive: "#DD8188",
		theme.Canvas:           "#2E3440",
		theme.Border:           "#4C566A",
		theme.AccentMode:       "#88C0D0",
		theme.AccentPrimary:    "#B48EAD",
		theme.VizRamp1:         "#A3BE8C",
		theme.VizRamp2:         "#EBCB8B",
		theme.VizRamp3:         "#D08770",
		theme.VizRamp4:         "#BF616A",
		theme.VizTrack:         "#3B4252",
		theme.VizPace:          "#ECEFF4",
		theme.VizReserve:       "#EBCB8B",
		theme.VizFamily1:       "#5E81AC",
		theme.VizFamily2:       "#88C0D0",
		theme.VizFamily3:       "#B48EAD",
		theme.VizFamily4:       "#D8DEE9",
		theme.VizVersion1:      "#5E81AC",
		theme.VizVersion2:      "#45648C",
		theme.VizVersion3:      "#88C0D0",
		theme.VizVersion4:      "#6A9FAF",
		theme.VizVersion5:      "#B48EAD",
		theme.VizVersion6:      "#D8DEE9",
		theme.VizDay0:          "#3B4252",
		theme.VizDay1:          "#44587A",
		theme.VizDay2:          "#5E81AC",
		theme.VizDay3:          "#88C0D0",
		theme.VizDay4:          "#D8EEF5",
	} {
		if got := hex(nord.Colour(tok)); got != want {
			t.Errorf("nord's %s = %s, want %s", tok, got, want)
		}
	}
}

func TestTheTerminalThemeDrawsAnOlderVersionFaintAndADaysShadesInOneHue(t *testing.T) {
	term, _ := theme.Builtin(theme.Terminal)
	for _, tt := range []struct {
		version, family theme.Token
		older           bool
	}{
		{version: theme.VizVersion1, family: theme.VizFamily1},
		{version: theme.VizVersion2, family: theme.VizFamily1, older: true},
		{version: theme.VizVersion3, family: theme.VizFamily2},
		{version: theme.VizVersion4, family: theme.VizFamily2, older: true},
		{version: theme.VizVersion5, family: theme.VizFamily3},
	} {
		if got, want := term.Colour(tt.version), term.Colour(tt.family); got != want {
			t.Errorf("the terminal theme's %s is %v, want its family's colour, %v", tt.version, got, want)
		}
		if got := term.Faint(tt.version); got != tt.older {
			t.Errorf("the terminal theme draws %s faint: %v, want %v", tt.version, got, tt.older)
		}
	}
	for tok := theme.VizDay1; tok <= theme.VizDay4; tok++ {
		if got := term.Colour(tok); got != ansi.Blue {
			t.Errorf("the terminal theme's %s is %v, want accent.key, the terminal's blue", tok, got)
		}
	}
	if got := term.Steps(ansi.Cyan); got != [4]color.Color{ansi.Cyan, ansi.Cyan, ansi.Cyan, ansi.Cyan} {
		t.Errorf("the terminal theme's steps toward cyan are %v, want cyan at each", got)
	}
}

func TestTheBuiltInsAsTheirSheetsDrawThem(t *testing.T) {
	tests := []struct {
		slug string
		want map[theme.Token]string
	}{
		{slug: "tokyo-night", want: map[theme.Token]string{
			theme.Canvas: "#0B0C14", theme.TextPrimary: "#C0CAF5", theme.AccentAttention: "#FF9E64",
			theme.VizRamp1: "#9ECE6A", theme.VizRamp2: "#E0AF68", theme.VizRamp3: "#FF9E64", theme.VizRamp4: "#F7768E",
		}},
		{slug: "tokyo-night-day", want: map[theme.Token]string{
			theme.Canvas: "#E1E2E7", theme.TextPrimary: "#2E3C64", theme.Border: "#C9CDDB",
			theme.VizRamp1: "#587539", theme.VizRamp2: "#8C6C3E", theme.VizRamp3: "#B15C00", theme.VizRamp4: "#BD2545", theme.VizTrack: "#D2D4DE",
		}},
		{slug: "amber", want: map[theme.Token]string{
			theme.Canvas: "#0E0B06", theme.TextPrimary: "#FFD27A", theme.StateDestructive: "#FF5A36",
			theme.VizRamp1: "#B07A00", theme.VizRamp4: "#FF5A36", theme.VizTrack: "#2A1E05", theme.VizPace: "#FFE7B0", theme.VizReserve: "#FF8A1F",
		}},
		{slug: "exchange", want: map[theme.Token]string{
			theme.Canvas: "#1B1714", theme.TextPrimary: "#F4EEDF", theme.AccentKey: "#C9A44C",
			theme.VizRamp3: "#E07A3F", theme.VizReserve: "#EDAE49", theme.VizTrack: "#241E19", theme.VizPace: "#F4EEDF",
			theme.VizAccount1: "#7FB069", theme.VizAccount2: "#C9A44C", theme.VizAccount3: "#E07A3F", theme.VizAccount4: "#D9CDB2",
		}},
		{slug: "nord-wave", want: map[theme.Token]string{
			theme.Canvas: "#212121", theme.TextPrimary: "#ECEFF4", theme.StateDestructive: "#CB6B74", theme.BgSelection: "#3B4252",
		}},
		{slug: "horizon", want: map[theme.Token]string{
			theme.Canvas: "#1C1E26", theme.TextPrimary: "#E5E5E5", theme.AccentPrimary: "#EE64AC", theme.AccentAttention: "#FAB795",
		}},
		{slug: "gitlab-dark-grey", want: map[theme.Token]string{
			theme.Canvas: "#222222", theme.TextPrimary: "#FFFFFF", theme.AccentPrimary: "#AD95E9", theme.BgSelection: "#3A3644",
		}},
		{slug: "nord-light", want: map[theme.Token]string{
			theme.Canvas: "#E5E9F0", theme.TextPrimary: "#2E3440", theme.AccentPrimary: "#916D8A", theme.AccentKey: "#205867", theme.StateDestructive: "#A74C56",
			theme.VizFamily1: "#628D8D", theme.VizAccount3: "#628D8D",
		}},
		{slug: "gitlab-light", want: map[theme.Token]string{
			theme.Canvas: "#FAFAFF", theme.TextPrimary: "#303030", theme.AccentPrimary: "#583CAC", theme.AccentKey: "#006CD8", theme.StateDestructive: "#A31700",
		}},
		{slug: "catppuccin-mocha", want: map[theme.Token]string{
			theme.Canvas: "#1E1E2E", theme.TextPrimary: "#CDD6F4", theme.AccentPrimary: "#CBA6F7", theme.AccentKey: "#89B4FA", theme.StateDestructive: "#F38BA8",
			theme.VizFamily4: "#FAB387", theme.VizAccount4: "#FAB387",
		}},
		{slug: "catppuccin-latte", want: map[theme.Token]string{
			theme.Canvas: "#EFF1F5", theme.TextPrimary: "#4C4F69", theme.AccentPrimary: "#8839EF", theme.AccentKey: "#1B63F2", theme.StateDestructive: "#D20F39",
		}},
		{slug: "gruvbox-dark", want: map[theme.Token]string{
			theme.Canvas: "#282828", theme.TextPrimary: "#EBDBB2", theme.AccentPrimary: "#FABD2F", theme.AccentKey: "#83A598", theme.StateDestructive: "#FF4F39",
		}},
		{slug: "gruvbox-light", want: map[theme.Token]string{
			theme.Canvas: "#FBF1C7", theme.TextPrimary: "#3C3836", theme.AccentPrimary: "#AE6F04", theme.AccentKey: "#076678", theme.StateDestructive: "#9D0006",
			theme.VizRamp2: "#AE6F03", theme.VizRamp3: "#AF3A03",
		}},
		{slug: "rose-pine", want: map[theme.Token]string{
			theme.Canvas: "#191724", theme.TextPrimary: "#E0DEF4", theme.AccentPrimary: "#EBBCBA", theme.AccentKey: "#9CCFD8", theme.StateDestructive: "#EB6F92",
			theme.VizFamily4: "#31748F", theme.VizAccount4: "#31748F",
		}},
		{slug: "rose-pine-dawn", want: map[theme.Token]string{
			theme.Canvas: "#FAF4ED", theme.TextPrimary: "#464261", theme.AccentPrimary: "#286983", theme.AccentKey: "#3B7984", theme.StateDestructive: "#A7586F",
			theme.VizRamp2: "#B27100", theme.VizFamily2: "#907AA9", theme.VizFamily3: "#CA7773", theme.VizAccount1: "#6D8F89", theme.VizAccount2: "#CA7773",
		}},
		{slug: "github-dark", want: map[theme.Token]string{
			theme.Canvas: "#0D1117", theme.TextPrimary: "#F0F6FC", theme.AccentPrimary: "#4493F8", theme.AccentKey: "#1CB0AB", theme.StateDestructive: "#F85149",
		}},
		{slug: "github-light", want: map[theme.Token]string{
			theme.Canvas: "#FFFFFF", theme.TextPrimary: "#1F2328", theme.AccentPrimary: "#0969DA", theme.AccentKey: "#106E75", theme.StateDestructive: "#D1242F",
		}},
	}
	for _, tt := range tests {
		t.Run(tt.slug, func(t *testing.T) {
			b, _ := theme.Builtin(tt.slug)
			for tok, want := range tt.want {
				if got := hex(b.Colour(tok)); got != want {
					t.Errorf("%s's %s = %s, want %s", tt.slug, tok, got, want)
				}
			}
		})
	}
}

const (
	huesApart  = 8.0
	stepsApart = 4.5
	sameRed    = 10.0
	fromCanvas = 3.0
	// The percentages are written in the bar's colours too.
	barFromCanvas = 3.6
	fromSelection = 3.0
)

const amberIs = "amber is few-coloured by design: one phosphor in every token"

// The terminal theme's colours are whatever the terminal makes them.
func builtInsThatPaint() []theme.Theme {
	return slices.DeleteFunc(theme.Builtins(), func(b theme.Theme) bool { return !b.Paints() })
}

func TestEveryBuiltInsModelFamiliesTellApart(t *testing.T) {
	fewColours := map[string]string{
		"amber":    amberIs,
		"exchange": "exchange is few-coloured by design: brass in both accent.primary and accent.key",
	}
	// Its Sonnet and Haiku, shipped before this floor, are 7.97 apart.
	floors := map[string]float64{"tokyo-night-day": 7.9}
	for _, b := range builtInsThatPaint() {
		t.Run(b.Slug, func(t *testing.T) {
			if why, few := fewColours[b.Slug]; few {
				t.Skip(why)
			}
			tellApart(t, b, theme.VizFamily1, theme.VizFamily4, cmp.Or(floors[b.Slug], huesApart))
		})
	}
}

func TestEveryBuiltInsAccountsTellApart(t *testing.T) {
	for _, b := range builtInsThatPaint() {
		t.Run(b.Slug, func(t *testing.T) {
			if b.Slug == "amber" {
				t.Skip(amberIs)
			}
			tellApart(t, b, theme.VizAccount1, theme.VizAccount4, huesApart)
		})
	}
}

func tellApart(t *testing.T, b theme.Theme, first, last theme.Token, floor float64) {
	t.Helper()
	for i := first; i <= last; i++ {
		for j := i + 1; j <= last; j++ {
			if got := apart(b.Colour(i), b.Colour(j)); got < floor {
				t.Errorf("%s's %s and %s are %.2f apart, want %v at least", b.Slug, i, j, got, floor)
			}
		}
	}
}

func TestEveryBuiltInsBarFillsInStepsThatTellApart(t *testing.T) {
	for _, b := range builtInsThatPaint() {
		t.Run(b.Slug, func(t *testing.T) {
			for i := theme.VizRamp1; i < theme.VizRamp4; i++ {
				if got := apart(b.Colour(i), b.Colour(i+1)); got < stepsApart {
					t.Errorf("%s's %s and %s are %.2f apart, want %v at least", b.Slug, i, i+1, got, stepsApart)
				}
			}
		})
	}
}

func TestEveryBuiltInsBarStartsAtItsGoodColour(t *testing.T) {
	for _, b := range builtInsThatPaint() {
		t.Run(b.Slug, func(t *testing.T) {
			if b.Slug == "amber" {
				t.Skip(amberIs)
			}
			first := b.Colour(theme.VizRamp1)
			if apart(first, b.Colour(theme.StatePositive)) >= apart(first, b.Colour(theme.StateDestructive)) {
				t.Errorf("%s's %s, %s, is nearer its state.destructive than its state.positive", b.Slug, theme.VizRamp1, hex(first))
			}
		})
	}
}

func TestEveryBuiltInsBarEndsAtItsRed(t *testing.T) {
	for _, b := range builtInsThatPaint() {
		t.Run(b.Slug, func(t *testing.T) {
			last := b.Colour(theme.VizRamp4)
			if got := apart(last, b.Colour(theme.StateDestructive)); got > sameRed {
				t.Errorf("%s's %s, %s, is %.2f from its state.destructive, want %v at most", b.Slug, theme.VizRamp4, hex(last), got, sameRed)
			}
			if second, third := apart(b.Colour(theme.VizRamp2), last), apart(b.Colour(theme.VizRamp3), last); third >= second {
				t.Errorf("%s's %s is %.2f from its last step and %s %.2f, want the third nearer", b.Slug, theme.VizRamp2, second, theme.VizRamp3, third)
			}
		})
	}
}

func TestEveryBuiltInsFamiliesAndAccountsStandOutFromItsCanvas(t *testing.T) {
	for _, b := range builtInsThatPaint() {
		t.Run(b.Slug, func(t *testing.T) {
			standOut(t, b, theme.VizFamily1, theme.VizFamily4, theme.Canvas, fromCanvas)
			standOut(t, b, theme.VizAccount1, theme.VizAccount4, theme.Canvas, fromCanvas)
		})
	}
}

func TestEveryBuiltInsBarReadsOnItsCanvasAsItsPercentagesMust(t *testing.T) {
	// Its red, Nord's own as published and shipped before this floor, is 3.05 to 1.
	floors := map[string]float64{"nord": fromCanvas}
	for _, b := range builtInsThatPaint() {
		t.Run(b.Slug, func(t *testing.T) {
			standOut(t, b, theme.VizRamp1, theme.VizRamp4, theme.Canvas, cmp.Or(floors[b.Slug], barFromCanvas))
		})
	}
}

func TestEveryBuiltInsBarAndRedReadOnItsSelectionAsWordsInThemMust(t *testing.T) {
	for _, b := range builtInsThatPaint() {
		t.Run(b.Slug, func(t *testing.T) {
			for _, tok := range []theme.Token{theme.StateDestructive, theme.VizRamp1, theme.VizRamp2, theme.VizRamp3, theme.VizRamp4} {
				own, written := b.Colour(tok), b.OnSelection(tok)
				if ratio := contrast(written, b.Colour(theme.BgSelection)); ratio < fromSelection {
					t.Errorf("%s's %s on its bg.selection contrasts %.2f to 1, want %v at least", b.Slug, tok, ratio, fromSelection)
				}
				if contrast(own, b.Colour(theme.BgSelection)) >= fromSelection && written != own {
					t.Errorf("%s's %s is written %s on its bg.selection, want %s, which reads there", b.Slug, tok, hex(written), hex(own))
				}
			}
		})
	}
}

func standOut(t *testing.T, b theme.Theme, first, last, surface theme.Token, floor float64) {
	t.Helper()
	for tok := first; tok <= last; tok++ {
		if ratio := contrast(b.Colour(tok), b.Colour(surface)); ratio < floor {
			t.Errorf("%s's %s on its %s contrasts %.2f to 1, want %v at least", b.Slug, tok, surface, ratio, floor)
		}
	}
}

// OKLab's distance, times 100.
func apart(a, b color.Color) float64 {
	al, aa, ab := theme.OKLab(a)
	bl, ba, bb := theme.OKLab(b)
	return 100 * math.Hypot(al-bl, math.Hypot(aa-ba, ab-bb))
}

func TestTheTerminalThemeGivesFourAccountsHuesOfTheirOwn(t *testing.T) {
	term, _ := theme.Builtin(theme.Terminal)
	for i := theme.VizAccount1; i <= theme.VizAccount4; i++ {
		for j := i + 1; j <= theme.VizAccount4; j++ {
			if term.Colour(i) == term.Colour(j) {
				t.Errorf("the terminal theme's %s and %s are both %v", i, j, term.Colour(i))
			}
		}
	}
}

func TestEveryBuiltInsTextReadsOnItsSurfaces(t *testing.T) {
	tests := []struct {
		text, surface theme.Token
		floor         float64
	}{
		{text: theme.TextPrimary, surface: theme.Canvas, floor: 4.5},
		{text: theme.TextOnSelection, surface: theme.BgSelection, floor: 4.5},
		{text: theme.TextOnAttention, surface: theme.BgAttention, floor: 4.5},
		{text: theme.StateDestructive, surface: theme.Canvas, floor: 3},
		{text: theme.AccentAttention, surface: theme.Canvas, floor: 3},
		{text: theme.StatePositive, surface: theme.Canvas, floor: 3},
	}
	for _, tt := range tests {
		t.Run(tt.text.String()+" on "+tt.surface.String(), func(t *testing.T) {
			for _, b := range builtInsThatPaint() {
				if ratio := contrast(b.Colour(tt.text), b.Colour(tt.surface)); ratio < tt.floor {
					t.Errorf("%s's %s on its %s contrasts %.2f to 1, want %v at least", b.Slug, tt.text, tt.surface, ratio, tt.floor)
				}
			}
		})
	}
}

func contrast(a, b color.Color) float64 {
	la, lb := luminance(a), luminance(b)
	return (max(la, lb) + 0.05) / (min(la, lb) + 0.05)
}

func luminance(c color.Color) float64 {
	r, g, b, _ := c.RGBA()
	linear := func(v uint32) float64 {
		s := float64(v) / 0xffff
		if s <= 0.03928 {
			return s / 12.92
		}
		return math.Pow((s+0.055)/1.055, 2.4)
	}
	return 0.2126*linear(r) + 0.7152*linear(g) + 0.0722*linear(b)
}

func TestTheStartersAreTokyoNightsForEachMode(t *testing.T) {
	light, _ := theme.Builtin(theme.StarterLight)
	dark, _ := theme.Builtin(theme.StarterDark)
	if light.Slug != "tokyo-night-day" || light.Mode() != theme.LightMode {
		t.Errorf("the light starter is %s, of mode %d; want tokyo-night-day, for a light terminal", light.Slug, light.Mode())
	}
	if dark.Slug != "tokyo-night" || dark.Mode() != theme.DarkMode {
		t.Errorf("the dark starter is %s, of mode %d; want tokyo-night, for a dark terminal", dark.Slug, dark.Mode())
	}
}

func TestTheTerminalThemeIsTheTerminalsOwn(t *testing.T) {
	term, _ := theme.Builtin(theme.Terminal)
	if term.Paints() {
		t.Error("the terminal theme paints its canvas, want the terminal's own background left as it is")
	}
	for tok := theme.TextPrimary; tok.String() != ""; tok++ {
		c := term.Colour(tok)
		if _, basic := c.(ansi.BasicColor); c != nil && !basic {
			t.Errorf("the terminal theme's %s is %#v, want one of the terminal's own sixteen colours, or its own", tok, c)
		}
	}
	for _, b := range theme.Builtins() {
		if b.Slug != theme.Terminal && !b.Paints() {
			t.Errorf("%s paints no canvas, want only the terminal theme to leave it", b.Slug)
		}
	}
}

func TestDark(t *testing.T) {
	tests := []struct {
		name       string
		background color.Color
		want       bool
	}{
		{name: "no answer, taken for dark", want: true},
		{name: "black", background: color.Black, want: true},
		{name: "white", background: color.White},
		{name: "nord's canvas", background: color.RGBA{R: 0x2E, G: 0x34, B: 0x40, A: 0xff}, want: true},
		{name: "tokyo night day's canvas", background: color.RGBA{R: 0xE1, G: 0xE2, B: 0xE7, A: 0xff}},
		{name: "a mid grey, just dark", background: color.RGBA{R: 0x7F, G: 0x7F, B: 0x7F, A: 0xff}, want: true},
		{name: "a mid grey, just light", background: color.RGBA{R: 0x80, G: 0x80, B: 0x80, A: 0xff}},
		{name: "saturated blue, its lightness half", background: color.RGBA{B: 0xff, A: 0xff}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := theme.Dark(tt.background); got != tt.want {
				t.Errorf("Dark(%v) = %v, want %v", tt.background, got, tt.want)
			}
		})
	}
}

func TestMix(t *testing.T) {
	green, red := color.RGBA{R: 0xA3, G: 0xBE, B: 0x8C, A: 0xff}, color.RGBA{R: 0xBF, G: 0x61, B: 0x6A, A: 0xff}
	tests := []struct {
		t    float64
		want string
	}{
		{t: 0, want: "#A3BE8C"},
		{t: 1, want: "#BF616A"},
		{t: 0.5, want: "#B1907B"},
	}
	for _, tt := range tests {
		if got := hex(theme.Mix(green, red, tt.t)); got != tt.want {
			t.Errorf("Mix(green, red, %v) = %s, want %s", tt.t, got, tt.want)
		}
	}
}
