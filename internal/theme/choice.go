package theme

import "cmp"

// Choice is a light and dark pair, or one theme fixed over it. A half left "" is nobody's pick yet,
// drawn in its starter.
type Choice struct {
	// Fixed whatever the terminal is, the pair kept beneath it. "" for the pair.
	Theme string `json:"theme,omitempty"`
	Light string `json:"theme_light,omitempty"`
	Dark  string `json:"theme_dark,omitempty"`
}

func One(slug string) Choice {
	return Choice{Theme: slug}
}

func (c Choice) IsFixed() bool {
	return c.Theme != ""
}

func (c Choice) Unfixed() Choice {
	c.Theme = ""
	return c
}

func (c Choice) half(dark bool) string {
	if dark {
		return c.Dark
	}
	return c.Light
}

// Picked counts a fixed theme for both.
func (c Choice) Picked(dark bool) bool {
	return c.IsFixed() || c.half(dark) != ""
}

// WithStarters fills the pair's empty halves, under a fixed theme too.
func (c Choice) WithStarters() Choice {
	c.Light, c.Dark = cmp.Or(c.Light, StarterLight), cmp.Or(c.Dark, StarterDark)
	return c
}

func (c Choice) For(dark bool) string {
	return cmp.Or(c.Theme, c.WithStarters().half(dark))
}

// Change is what setting a theme does to a Choice.
type Change int

const (
	NoChange Change = iota
	// Pick makes the theme its mode's half of the pair.
	Pick
	Fix
	Unfix
)

// ChangeFor is what setting t does to the choice shown.
func (c Choice) ChangeFor(t Theme) Change {
	switch {
	case t.Slug == "":
		return NoChange
	case c.Theme == t.Slug:
		return Unfix
	case c.IsFixed(), c.withPicked(t) == c:
		return Fix
	default:
		return Pick
	}
}

// With applies a change decided on the choice shown to c, the choice as it's kept by then, which
// another dashboard may have changed: an Unfix leaves another theme fixed since.
func (c Choice) With(change Change, t Theme) Choice {
	switch change {
	case Pick:
		return c.withPicked(t).WithStarters()
	case Fix:
		c.Theme = t.Slug
		return c
	case Unfix:
		if c.Theme == t.Slug {
			c = c.Unfixed()
		}
		return c.withPicked(t).WithStarters()
	default:
		return c
	}
}

// A theme for any mode is no half of a pair, so it changes nothing.
func (c Choice) withPicked(t Theme) Choice {
	switch t.Mode() {
	case DarkMode:
		c.Dark = t.Slug
	case LightMode:
		c.Light = t.Slug
	}
	return c
}

// Badge marks only what's kept, never a starter standing in.
func (c Choice) Badge(slug string) string {
	fixed, light, dark := c.Theme == slug, c.Light == slug, c.Dark == slug
	switch {
	case slug == "":
		return ""
	case fixed:
		return "● fixed"
	case c.IsFixed():
		return ""
	case light && dark:
		return "● both"
	case light:
		return "● light"
	case dark:
		return "● dark"
	default:
		return ""
	}
}

// Named leaves out the starters, and the pair beneath a fixed theme.
func (c Choice) Named() []string {
	if c.IsFixed() {
		return []string{c.Theme}
	}
	var named []string
	if c.Light != "" {
		named = append(named, c.Light)
	}
	if c.Dark != "" && c.Dark != c.Light {
		named = append(named, c.Dark)
	}
	return named
}

type Pair struct {
	Light, Dark Theme
}

func (p Pair) For(dark bool) Theme {
	if dark {
		return p.Dark
	}
	return p.Light
}

func (c Choice) pair(load func(slug string) (Theme, bool)) Pair {
	if c.IsFixed() {
		if t, ok := load(c.Theme); ok {
			return Pair{Light: t, Dark: t}
		}
		c = c.Unfixed()
	}
	p := Pair{Light: builtins[StarterLight], Dark: builtins[StarterDark]}
	if t, ok := load(c.For(false)); ok {
		p.Light = t
	}
	if t, ok := load(c.For(true)); ok {
		p.Dark = t
	}
	return p
}
