package theme_test

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/leeovery/switchboard/internal/logs/logstest"
	"github.com/leeovery/switchboard/internal/theme"
)

func TestAChoiceDrawsATerminalByItsBackground(t *testing.T) {
	tests := []struct {
		name            string
		choice          theme.Choice
		wantLight, want string
	}{
		{name: "nothing picked: the starters", choice: theme.Choice{}, wantLight: "tokyo-night-day", want: "tokyo-night"},
		{name: "one theme, whatever the background", choice: theme.One("amber"), wantLight: "amber", want: "amber"},
		{name: "a pair", choice: theme.Choice{Light: "exchange", Dark: "amber"}, wantLight: "exchange", want: "amber"},
		{name: "a pair's light half alone, the dark its starter", choice: theme.Choice{Light: "exchange"}, wantLight: "exchange", want: "tokyo-night"},
		{name: "a pair's dark half alone, the light its starter", choice: theme.Choice{Dark: "amber"}, wantLight: "tokyo-night-day", want: "amber"},
		{name: "one theme fixed over a pair", choice: theme.Choice{Theme: "terminal", Light: "exchange", Dark: "amber"}, wantLight: "terminal", want: "terminal"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.choice.For(false); got != tt.wantLight {
				t.Errorf("For(a light background) = %s, want %s", got, tt.wantLight)
			}
			if got := tt.choice.For(true); got != tt.want {
				t.Errorf("For(a dark background) = %s, want %s", got, tt.want)
			}
		})
	}
}

func TestATerminalThatDoesntAnswerIsDrawnAsADarkOne(t *testing.T) {
	if got := (theme.Choice{}).For(theme.Dark(nil)); got != theme.StarterDark {
		t.Errorf("a terminal that didn't give its background is drawn in %s, want the dark half, %s", got, theme.StarterDark)
	}
}

func TestSettingAThemePicksItFixesItOrUnfixesIt(t *testing.T) {
	pair := theme.Choice{Light: "paper", Dark: "nord"}
	tests := []struct {
		name       string
		from       theme.Choice
		set        string
		wantChange theme.Change
		want       theme.Choice
	}{
		{name: "nothing, a dark theme", set: "nord", wantChange: theme.Pick, want: theme.Choice{Light: "tokyo-night-day", Dark: "nord"}},
		{name: "nothing, a light theme", set: "paper", wantChange: theme.Pick, want: theme.Choice{Light: "paper", Dark: "tokyo-night"}},
		{name: "nothing, a starter", set: "tokyo-night", wantChange: theme.Pick, want: theme.Choice{Light: "tokyo-night-day", Dark: "tokyo-night"}},
		{name: "nothing, terminal", set: "terminal", wantChange: theme.Fix, want: theme.Choice{Theme: "terminal"}},

		{name: "one half, the other's theme", from: theme.Choice{Dark: "nord"}, set: "paper", wantChange: theme.Pick, want: pair},
		{name: "one half, another of its mode", from: theme.Choice{Dark: "nord"}, set: "horizon", wantChange: theme.Pick, want: theme.Choice{Light: "tokyo-night-day", Dark: "horizon"}},
		{name: "one half, its own", from: theme.Choice{Dark: "nord"}, set: "nord", wantChange: theme.Fix, want: theme.Choice{Theme: "nord", Dark: "nord"}},
		{name: "one half, terminal", from: theme.Choice{Dark: "nord"}, set: "terminal", wantChange: theme.Fix, want: theme.Choice{Theme: "terminal", Dark: "nord"}},

		{name: "a pair, another dark theme", from: pair, set: "horizon", wantChange: theme.Pick, want: theme.Choice{Light: "paper", Dark: "horizon"}},
		{name: "a pair, another light theme", from: pair, set: "tokyo-night-day", wantChange: theme.Pick, want: theme.Choice{Light: "tokyo-night-day", Dark: "nord"}},
		{name: "a pair, its dark theme", from: pair, set: "nord", wantChange: theme.Fix, want: theme.Choice{Theme: "nord", Light: "paper", Dark: "nord"}},
		{name: "a pair, its light theme", from: pair, set: "paper", wantChange: theme.Fix, want: theme.Choice{Theme: "paper", Light: "paper", Dark: "nord"}},
		{name: "a pair, terminal", from: pair, set: "terminal", wantChange: theme.Fix, want: theme.Choice{Theme: "terminal", Light: "paper", Dark: "nord"}},

		{name: "a dark theme in both halves, itself", from: theme.Choice{Light: "nord", Dark: "nord"}, set: "nord", wantChange: theme.Fix, want: theme.Choice{Theme: "nord", Light: "nord", Dark: "nord"}},
		{name: "a dark theme in both halves, a light theme", from: theme.Choice{Light: "nord", Dark: "nord"}, set: "paper", wantChange: theme.Pick, want: pair},
		{name: "a dark theme in both halves, terminal", from: theme.Choice{Light: "nord", Dark: "nord"}, set: "terminal", wantChange: theme.Fix, want: theme.Choice{Theme: "terminal", Light: "nord", Dark: "nord"}},
		{name: "a dark theme in the light half alone, itself", from: theme.Choice{Light: "nord", Dark: "horizon"}, set: "nord", wantChange: theme.Pick, want: theme.Choice{Light: "nord", Dark: "nord"}},

		{name: "a dark theme fixed in its pair, itself", from: theme.Choice{Theme: "nord", Light: "paper", Dark: "nord"}, set: "nord", wantChange: theme.Unfix, want: pair},
		{name: "a dark theme fixed in its pair, the light one", from: theme.Choice{Theme: "nord", Light: "paper", Dark: "nord"}, set: "paper", wantChange: theme.Fix, want: theme.Choice{Theme: "paper", Light: "paper", Dark: "nord"}},
		{name: "a dark theme fixed in its pair, terminal", from: theme.Choice{Theme: "nord", Light: "paper", Dark: "nord"}, set: "terminal", wantChange: theme.Fix, want: theme.Choice{Theme: "terminal", Light: "paper", Dark: "nord"}},
		{name: "a dark theme fixed over another pair, itself", from: theme.Choice{Theme: "horizon", Light: "paper", Dark: "nord"}, set: "horizon", wantChange: theme.Unfix, want: theme.Choice{Light: "paper", Dark: "horizon"}},
		{name: "a light theme fixed over another pair, itself", from: theme.Choice{Theme: "tokyo-night-day", Light: "paper", Dark: "nord"}, set: "tokyo-night-day", wantChange: theme.Unfix, want: theme.Choice{Light: "tokyo-night-day", Dark: "nord"}},
		{name: "a theme fixed over another pair, that pair's dark theme", from: theme.Choice{Theme: "horizon", Light: "paper", Dark: "nord"}, set: "nord", wantChange: theme.Fix, want: theme.Choice{Theme: "nord", Light: "paper", Dark: "nord"}},
		{name: "a theme fixed over no pair, as an older version keeps it, itself", from: theme.One("paper"), set: "paper", wantChange: theme.Unfix, want: theme.Choice{Light: "paper", Dark: "tokyo-night"}},

		{name: "terminal fixed over a pair, itself", from: theme.Choice{Theme: "terminal", Light: "paper", Dark: "nord"}, set: "terminal", wantChange: theme.Unfix, want: pair},
		{name: "terminal fixed over a pair, its dark theme", from: theme.Choice{Theme: "terminal", Light: "paper", Dark: "nord"}, set: "nord", wantChange: theme.Fix, want: theme.Choice{Theme: "nord", Light: "paper", Dark: "nord"}},
		{name: "terminal fixed over a pair, another light theme", from: theme.Choice{Theme: "terminal", Light: "paper", Dark: "nord"}, set: "tokyo-night-day", wantChange: theme.Fix, want: theme.Choice{Theme: "tokyo-night-day", Light: "paper", Dark: "nord"}},
		{name: "terminal fixed over no pair, itself", from: theme.One("terminal"), set: "terminal", wantChange: theme.Unfix, want: theme.Choice{Light: "tokyo-night-day", Dark: "tokyo-night"}},

		{name: "terminal in a half, from an older version, itself", from: theme.Choice{Light: "paper", Dark: "terminal"}, set: "terminal", wantChange: theme.Fix, want: theme.Choice{Theme: "terminal", Light: "paper", Dark: "terminal"}},
		{name: "terminal in a half and fixed, itself", from: theme.Choice{Theme: "terminal", Light: "paper", Dark: "terminal"}, set: "terminal", wantChange: theme.Unfix, want: theme.Choice{Light: "paper", Dark: "terminal"}},
		{name: "terminal in a half, a dark theme", from: theme.Choice{Light: "paper", Dark: "terminal"}, set: "nord", wantChange: theme.Pick, want: pair},
		{name: "terminal in a half, a light theme", from: theme.Choice{Dark: "terminal"}, set: "paper", wantChange: theme.Pick, want: theme.Choice{Light: "paper", Dark: "terminal"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			set := themeNamed(t, tt.set)
			change := tt.from.ChangeFor(set)
			if change != tt.wantChange {
				t.Errorf("%+v.ChangeFor(%s) = %d, want %d", tt.from, tt.set, change, tt.wantChange)
			}
			if got := tt.from.With(change, set); got != tt.want {
				t.Errorf("%+v.With(%d, %s) = %+v, want %+v", tt.from, change, tt.set, got, tt.want)
			}
		})
	}
}

func TestFixingAndUnfixingBringsThePairBack(t *testing.T) {
	pair := theme.Choice{Light: "paper", Dark: "nord"}
	for _, slug := range []string{"nord", "paper", "terminal"} {
		t.Run(slug, func(t *testing.T) {
			set := themeNamed(t, slug)
			fixed := pair.With(pair.ChangeFor(set), set)
			if got := fixed.For(true); got != slug || fixed.For(false) != slug {
				t.Errorf("fixed, %+v draws a dark terminal in %s and a light one in %s, want %s in both", fixed, got, fixed.For(false), slug)
			}
			if got := fixed.With(fixed.ChangeFor(set), set); got != pair {
				t.Errorf("fixed then unfixed = %+v, want %+v", got, pair)
			}
		})
	}
}

func TestAChangeIsMadeToTheChoiceKeptSince(t *testing.T) {
	tests := []struct {
		name   string
		kept   theme.Choice
		change theme.Change
		set    string
		want   theme.Choice
	}{
		{name: "no change", kept: theme.Choice{Dark: "horizon"}, change: theme.NoChange, set: "nord", want: theme.Choice{Dark: "horizon"}},
		{name: "a change there's no such thing as", kept: theme.Choice{Dark: "horizon"}, change: theme.Unfix + 1, set: "nord", want: theme.Choice{Dark: "horizon"}},
		{name: "a pick beside the half picked since", kept: theme.Choice{Light: "paper"}, change: theme.Pick, set: "nord", want: theme.Choice{Light: "paper", Dark: "nord"}},
		{name: "a pick beneath the theme fixed since", kept: theme.One("amber"), change: theme.Pick, set: "nord", want: theme.Choice{Theme: "amber", Light: "tokyo-night-day", Dark: "nord"}},
		{name: "a fix over the pair picked since", kept: theme.Choice{Light: "paper", Dark: "amber"}, change: theme.Fix, set: "nord", want: theme.Choice{Theme: "nord", Light: "paper", Dark: "amber"}},
		{name: "a fix in place of the theme fixed since", kept: theme.Choice{Theme: "amber", Dark: "amber"}, change: theme.Fix, set: "nord", want: theme.Choice{Theme: "nord", Dark: "amber"}},
		{name: "an unfix, another fixed since", kept: theme.Choice{Theme: "amber", Dark: "horizon"}, change: theme.Unfix, set: "nord", want: theme.Choice{Theme: "amber", Light: "tokyo-night-day", Dark: "nord"}},
		{name: "an unfix, unfixed since", kept: theme.Choice{Light: "paper", Dark: "amber"}, change: theme.Unfix, set: "nord", want: theme.Choice{Light: "paper", Dark: "nord"}},
		{name: "an unfix of terminal, another fixed since", kept: theme.Choice{Theme: "amber", Light: "paper", Dark: "horizon"}, change: theme.Unfix, set: "terminal", want: theme.Choice{Theme: "amber", Light: "paper", Dark: "horizon"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.kept.With(tt.change, themeNamed(t, tt.set)); got != tt.want {
				t.Errorf("%+v.With(%d, %s) = %+v, want %+v", tt.kept, tt.change, tt.set, got, tt.want)
			}
		})
	}
}

func TestAThemeWithNoSlugIsNeitherMarkedNorSet(t *testing.T) {
	for _, c := range []theme.Choice{{}, theme.One("nord"), {Dark: "nord"}, {Light: "paper", Dark: "nord"}} {
		if got := c.Badge(""); got != "" {
			t.Errorf("%+v.Badge(\"\") = %q, want no mark", c, got)
		}
		change := c.ChangeFor(theme.Theme{})
		if got := c.With(change, theme.Theme{}); change != theme.NoChange || got != c {
			t.Errorf("%+v.ChangeFor(no slug) = %d, leaving %+v; want no change", c, change, got)
		}
	}
}

func TestWhatsPickedAndWhatAStarterFills(t *testing.T) {
	tests := []struct {
		name                    string
		choice                  theme.Choice
		pickedLight, pickedDark bool
		want                    theme.Choice
	}{
		{name: "nothing", want: theme.Choice{Light: "tokyo-night-day", Dark: "tokyo-night"}},
		{name: "a dark half", choice: theme.Choice{Dark: "nord"}, pickedDark: true, want: theme.Choice{Light: "tokyo-night-day", Dark: "nord"}},
		{name: "a light half", choice: theme.Choice{Light: "paper"}, pickedLight: true, want: theme.Choice{Light: "paper", Dark: "tokyo-night"}},
		{name: "a pair", choice: theme.Choice{Light: "paper", Dark: "nord"}, pickedLight: true, pickedDark: true, want: theme.Choice{Light: "paper", Dark: "nord"}},
		{name: "one fixed, for both", choice: theme.One("nord"), pickedLight: true, pickedDark: true, want: theme.Choice{Theme: "nord", Light: "tokyo-night-day", Dark: "tokyo-night"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if light, dark := tt.choice.Picked(false), tt.choice.Picked(true); light != tt.pickedLight || dark != tt.pickedDark {
				t.Errorf("%+v picked for light: %t, for dark: %t; want %t and %t", tt.choice, light, dark, tt.pickedLight, tt.pickedDark)
			}
			if got := tt.choice.WithStarters(); got != tt.want {
				t.Errorf("%+v.WithStarters() = %+v, want %+v", tt.choice, got, tt.want)
			}
		})
	}
}

func TestBadgesSayWhatEachThemeFills(t *testing.T) {
	tests := []struct {
		name   string
		choice theme.Choice
		want   map[string]string
	}{
		{name: "nothing picked: no starter marked", choice: theme.Choice{}},
		{name: "a dark half alone: the light starter unmarked", choice: theme.Choice{Dark: "amber"}, want: map[string]string{"amber": "● dark"}},
		{name: "a starter picked", choice: theme.Choice{Light: "tokyo-night-day"}, want: map[string]string{"tokyo-night-day": "● light"}},
		{name: "a pair", choice: theme.Choice{Light: "exchange", Dark: "amber"}, want: map[string]string{"exchange": "● light", "amber": "● dark"}},
		{name: "a theme both halves", choice: theme.Choice{Light: "amber", Dark: "amber"}, want: map[string]string{"amber": "● both"}},
		{name: "one fixed, no pair", choice: theme.One("amber"), want: map[string]string{"amber": "● fixed"}},
		{name: "one fixed over its own pair", choice: theme.Choice{Theme: "amber", Light: "exchange", Dark: "amber"}, want: map[string]string{"amber": "● fixed"}},
		{name: "one fixed over another pair", choice: theme.Choice{Theme: "nord", Light: "exchange", Dark: "amber"}, want: map[string]string{"nord": "● fixed"}},
		{name: "terminal fixed", choice: theme.Choice{Theme: "terminal", Dark: "amber"}, want: map[string]string{"terminal": "● fixed"}},
		{name: "terminal in a half, from an older version", choice: theme.Choice{Dark: "terminal"}, want: map[string]string{"terminal": "● dark"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, b := range theme.Builtins() {
				if got, want := tt.choice.Badge(b.Slug), tt.want[b.Slug]; got != want {
					t.Errorf("Badge(%s) = %q, want %q", b.Slug, got, want)
				}
			}
		})
	}
}

func TestNamedIsWhatAChoiceNamesItself(t *testing.T) {
	tests := []struct {
		choice theme.Choice
		want   []string
	}{
		{choice: theme.Choice{}},
		{choice: theme.One("lake"), want: []string{"lake"}},
		{choice: theme.Choice{Light: "lake"}, want: []string{"lake"}},
		{choice: theme.Choice{Light: "lake", Dark: "pond"}, want: []string{"lake", "pond"}},
		{choice: theme.Choice{Light: "lake", Dark: "lake"}, want: []string{"lake"}},
		{choice: theme.Choice{Theme: "lake", Dark: "pond"}, want: []string{"lake"}},
	}
	for _, tt := range tests {
		if got := tt.choice.Named(); !slices.Equal(got, tt.want) {
			t.Errorf("%+v.Named() = %q, want %q", tt.choice, got, tt.want)
		}
	}
}

func TestAThemeThatDoesntLoadGivesWay(t *testing.T) {
	log := logstest.Capture(t)
	dir := t.TempDir()
	write(t, filepath.Join(dir, "lake.theme"), file(nil))
	write(t, filepath.Join(dir, "broken.theme"), file([]string{"canvas"}))
	lib := theme.NewLibrary(dir)
	tests := []struct {
		name            string
		choice          theme.Choice
		wantLight, want string
	}{
		{name: "one theme from its file", choice: theme.One("lake"), wantLight: "lake", want: "lake"},
		{name: "one theme that doesn't load, no pair: the starters", choice: theme.One("broken"), wantLight: "tokyo-night-day", want: "tokyo-night"},
		{name: "one theme that doesn't load: the pair beneath it", choice: theme.Choice{Theme: "broken", Light: "exchange", Dark: "lake"}, wantLight: "exchange", want: "lake"},
		{name: "one theme and a half that don't load: the half's starter", choice: theme.Choice{Theme: "broken", Light: "exchange", Dark: "gone"}, wantLight: "exchange", want: "tokyo-night"},
		{name: "one theme that isn't there: the starters", choice: theme.One("gone"), wantLight: "tokyo-night-day", want: "tokyo-night"},
		{name: "a half that doesn't load: its starter", choice: theme.Choice{Light: "broken", Dark: "lake"}, wantLight: "tokyo-night-day", want: "lake"},
		{name: "a half that can't name a theme: its starter", choice: theme.Choice{Light: "lake", Dark: "../lake"}, wantLight: "lake", want: "tokyo-night"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for source, pair := range map[string]theme.Pair{"loaded": lib.Pair(tt.choice), "listed": lib.List().Pair(tt.choice)} {
				if got := pair.For(false).Slug; got != tt.wantLight {
					t.Errorf("%s, a light terminal is drawn in %s, want %s", source, got, tt.wantLight)
				}
				if got := pair.For(true).Slug; got != tt.want {
					t.Errorf("%s, a dark terminal is drawn in %s, want %s", source, got, tt.want)
				}
			}
		})
	}
	if !log.Has("level=WARN", `msg="a chosen theme doesn't load, so another stands in"`, "theme=broken", "missing canvas") {
		t.Errorf("the log reads\n%s\nwant it to say the broken theme doesn't load, and why", log)
	}
}

// paper is a light theme beside the one built-in.
func themeNamed(t *testing.T, slug string) theme.Theme {
	t.Helper()
	if slug == "paper" {
		paper, err := theme.Parse(slug, []byte(file([]string{"canvas"}, "canvas = #FAFAFA")))
		if err != nil {
			t.Fatal(err)
		}
		return paper
	}
	b, ok := theme.Builtin(slug)
	if !ok {
		t.Fatalf("no built-in theme %s", slug)
	}
	return b
}
