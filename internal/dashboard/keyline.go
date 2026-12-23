package dashboard

import (
	"cmp"
	"slices"
)

const (
	keysInGroup = 2
	KeysAfter   = 4
	keysApart   = 3
)

var Quit = Key{Key: "q", Does: "quit"}

type KeyLine struct {
	// The first group is the tab views: a phone's line leads with it.
	Groups [][]Key
	// An After of 0 means KeysAfter.
	Lead, After int
	// A line with no PhoneHelp is laid out on a phone as on a wider terminal.
	Phone     []Key
	PhoneHelp string
	// Where there are any, the tab views give way after Phone's keys, not before.
	PhoneKept []Key
	// Tried in order where Groups don't fit, before a phone's line takes over.
	Narrower [][][]Key
	// "" shows the keys.
	Note string
}

// Key is a key and what it does. Off can't act now. Hidden toggles a section that's hidden.
type Key struct {
	Key, Does, State string
	Off, Hidden      bool
}

func (k Key) words() line {
	word := " " + k.Does
	if k.State != "" {
		word += ": "
	}
	switch {
	case k.Off:
		return line{{k.Key + word + k.State, faintInk}}
	case k.Hidden:
		return line{{k.Key, keyInk}, {word + k.State, faintInk}}
	case k.State == "":
		return line{{k.Key, keyInk}, {word, mutedInk}}
	}
	return line{{k.Key, keyInk}, {word, mutedInk}, {k.State, secondaryInk}}
}

type keyAt struct {
	key Key
	x   int
}

type spaced struct {
	key Key
	gap int
}

func (f Frame) keyLine(c *canvas) {
	y, keys, ok := f.keyLineRow()
	if !ok {
		return
	}
	if note := f.KeyLine.Note; note != "" {
		c.line(0, y, line{{note, noteInk}}.fit(f.Width))
		return
	}
	for _, k := range keys {
		c.line(k.x, y, k.key.words())
	}
}

func (f Frame) keyLineRow() (y int, keys []keyAt, ok bool) {
	y = f.Height - 1
	switch {
	case y < f.titleRows():
		return y, nil, false
	case f.KeyLine.Note != "":
		return y, nil, true
	}
	return y, f.keysAt(), true
}

func (f Frame) keysAt() []keyAt {
	keys := f.KeyLine.fitting(f.Width)
	if f.KeyLine.PhoneHelp != "" && (f.phone() || widthOf(keys) > f.Width) {
		keys = f.KeyLine.phone(f.Width)
	}
	var laid []keyAt
	x := 0
	for _, k := range keys {
		end := x + k.gap + k.key.words().width()
		if end > f.Width {
			break
		}
		laid = append(laid, keyAt{key: k.key, x: x + k.gap})
		x = end
	}
	return laid
}

func (l KeyLine) wide(groups [][]Key) []spaced {
	var keys []spaced
	gap := 0
	for i, group := range groups {
		if len(group) == 0 {
			continue
		}
		for _, k := range group {
			keys = append(keys, spaced{key: k, gap: gap})
			gap = keysInGroup
		}
		gap = cmp.Or(l.After, KeysAfter)
		if i == 0 {
			gap = l.Lead
		}
	}
	return keys
}

func (l KeyLine) fitting(width int) []spaced {
	keys := l.wide(l.Groups)
	for _, groups := range l.Narrower {
		if widthOf(keys) <= width {
			break
		}
		keys = l.wide(groups)
	}
	return keys
}

func (l KeyLine) phone(width int) []spaced {
	var lead []Key
	if len(l.Groups) > 0 {
		lead = l.Groups[0]
	}
	page, kept := l.Phone, l.PhoneKept
	ends := []Key{{Key: "?", Does: l.PhoneHelp}, Quit}
	for {
		keys := evenly(slices.Concat(lead, page, kept, ends))
		switch {
		case widthOf(keys) <= width:
			return keys
		case len(lead) > 0 && (len(kept) == 0 || len(page) == 0):
			lead = nil
		case len(page) > 0:
			page = page[:len(page)-1]
		case len(kept) > 0:
			kept = kept[:len(kept)-1]
		default:
			return keys
		}
	}
}

func evenly(keys []Key) []spaced {
	laid := make([]spaced, len(keys))
	for i, k := range keys {
		laid[i] = spaced{key: k, gap: keysApart}
	}
	if len(laid) > 0 {
		laid[0].gap = 0
	}
	return laid
}

func widthOf(keys []spaced) int {
	n := 0
	for _, k := range keys {
		n += k.gap + k.key.words().width()
	}
	return n
}
