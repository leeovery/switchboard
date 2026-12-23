package dashboard

import "slices"

type toggledSection interface {
	~int
	list() sectionList
}

// A page has 8 sections at most: first and shown.toggled keep a bit each.
type sectionList struct {
	words []sectionWording
	first uint8
}

type sectionWording struct {
	key, word, heading, name string
}

func wordingOf[S toggledSection](s S) sectionWording {
	return s.list().words[s]
}

func everyOf[S toggledSection]() []S {
	var s S
	every := make([]S, len(s.list().words))
	for i := range every {
		every[i] = S(i)
	}
	return every
}

func keyedOf[S toggledSection](key string) (S, bool) {
	for _, s := range everyOf[S]() {
		if wordingOf(s).key == key {
			return s, true
		}
	}
	return 0, false
}

// The zero shown shows the sections shown at first.
type shown[S toggledSection] struct {
	toggled uint8
}

func (s shown[S]) first() uint8 {
	var section S
	return section.list().first
}

func (s shown[S]) Has(section S) bool {
	return (s.first()^s.toggled)&(1<<section) != 0
}

func (s shown[S]) Toggled(section S) shown[S] {
	return shown[S]{toggled: s.toggled ^ 1<<section}
}

// Names is never nil, so that none showing is kept as none.
func (s shown[S]) Names() []string {
	names := []string{}
	for _, section := range everyOf[S]() {
		if s.Has(section) {
			names = append(names, wordingOf(section).name)
		}
	}
	return names
}

func (s shown[S]) Toggles() []Key {
	every := everyOf[S]()
	toggles := make([]Key, 0, len(every))
	for _, section := range every {
		words := wordingOf(section)
		toggles = append(toggles, Key{Key: words.key, Does: words.word, Hidden: !s.Has(section)})
	}
	return toggles
}

func (s shown[S]) none() bool {
	return !slices.ContainsFunc(everyOf[S](), s.Has)
}

// shownNamed passes over a name it doesn't know. Nil names, or only unknown
// ones, show those shown at first; empty names show none.
func shownNamed[S toggledSection](names []string) shown[S] {
	var s shown[S]
	var named uint8
	for _, section := range everyOf[S]() {
		if slices.Contains(names, wordingOf(section).name) {
			named |= 1 << section
		}
	}
	if names == nil || (named == 0 && len(names) > 0) {
		return s
	}
	return shown[S]{toggled: named ^ s.first()}
}
