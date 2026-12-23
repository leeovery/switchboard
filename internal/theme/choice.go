package theme

import "cmp"

// Choice is one theme, or a light and dark pair. A half left "" is its default, so the zero Choice
// is the default pair.
type Choice struct {
	// "" for a pair.
	Theme string `json:"theme,omitempty"`
	Light string `json:"theme_light,omitempty"`
	Dark  string `json:"theme_dark,omitempty"`
}

func One(slug string) Choice {
	return Choice{Theme: slug}
}

func (c Choice) IsOne() bool {
	return c.Theme != ""
}

// WithHalf sets one half of the pair and clears the one theme.
func (c Choice) WithHalf(dark bool, slug string) Choice {
	if dark {
		return Choice{Light: c.Light, Dark: slug}
	}
	return Choice{Light: slug, Dark: c.Dark}
}

func (c Choice) For(dark bool) string {
	switch {
	case c.IsOne():
		return c.Theme
	case dark:
		return cmp.Or(c.Dark, DefaultDark)
	default:
		return cmp.Or(c.Light, DefaultLight)
	}
}

func (c Choice) Badge(slug string) string {
	light, dark := c.For(false) == slug, c.For(true) == slug
	switch {
	case c.IsOne() && light:
		return "●"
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

// Named leaves out the defaults.
func (c Choice) Named() []string {
	if c.IsOne() {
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
	p := Pair{Light: builtins[DefaultLight], Dark: builtins[DefaultDark]}
	if c.IsOne() {
		if t, ok := load(c.Theme); ok {
			return Pair{Light: t, Dark: t}
		}
		return p
	}
	if t, ok := load(c.For(false)); ok {
		p.Light = t
	}
	if t, ok := load(c.For(true)); ok {
		p.Dark = t
	}
	return p
}
