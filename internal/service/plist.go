package service

import (
	"encoding/xml"
	"slices"
	"strconv"
	"strings"
)

type node struct {
	XMLName xml.Name
	Text    string `xml:",chardata"`
	Nodes   []node `xml:",any"`
}

type entry struct {
	key   string
	value node
}

func parsePlist(data []byte) ([]entry, error) {
	var doc struct {
		Dict node `xml:"dict"`
	}
	if err := xml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	return doc.Dict.entries(), nil
}

func (n node) entries() []entry {
	var entries []entry
	for i := 0; i+1 < len(n.Nodes); i++ {
		if n.Nodes[i].XMLName.Local == "key" {
			entries = append(entries, entry{key: n.Nodes[i].Text, value: n.Nodes[i+1]})
			i++
		}
	}
	return entries
}

func (n node) strings() []string {
	texts := make([]string, len(n.Nodes))
	for i, element := range n.Nodes {
		texts[i] = element.Text
	}
	return texts
}

// canonical writes two values that launchd reads alike as the same string.
func (n node) canonical() string {
	kind := n.XMLName.Local
	switch kind {
	case "dict":
		entries := n.entries()
		slices.SortFunc(entries, func(a, b entry) int { return strings.Compare(a.key, b.key) })
		parts := make([]string, len(entries))
		for i, e := range entries {
			parts[i] = strconv.Quote(e.key) + ":" + e.value.canonical()
		}
		return "dict{" + strings.Join(parts, ",") + "}"
	case "array":
		parts := make([]string, len(n.Nodes))
		for i, element := range n.Nodes {
			parts[i] = element.canonical()
		}
		return "array[" + strings.Join(parts, ",") + "]"
	case "string", "key":
		return kind + " " + strconv.Quote(n.Text)
	}
	return kind + " " + strconv.Quote(strings.TrimSpace(n.Text))
}

func lookup(entries []entry, key string) (node, bool) {
	i := slices.IndexFunc(entries, func(e entry) bool { return e.key == key })
	if i < 0 {
		return node{}, false
	}
	return entries[i].value, true
}

// in ends each phrase with where the difference is, "" for the top.
func differences(want, have []entry, in string) []string {
	var found []string
	for _, w := range want {
		h, ok := lookup(have, w.key)
		switch {
		case !ok:
			found = append(found, "no "+w.key+in)
		case w.value.canonical() == h.canonical():
		case w.value.XMLName.Local == "dict" && h.XMLName.Local == "dict":
			found = append(found, differences(w.value.entries(), h.entries(), " in its "+w.key)...)
		case w.value.XMLName.Local == "array" && h.XMLName.Local == "array":
			found = append(found, argumentDifferences(w.value.strings(), h.strings(), " in its "+w.key)...)
		default:
			found = append(found, "another "+w.key+in)
		}
	}
	for _, h := range have {
		if _, ok := lookup(want, h.key); !ok {
			found = append(found, "an extra "+h.key+in)
		}
	}
	return found
}

func argumentDifferences(want, have []string, in string) []string {
	wantPlain, wantFlags, _ := arguments(want)
	havePlain, haveFlags, repeated := arguments(have)
	var found []string
	if !slices.Equal(wantPlain, havePlain) {
		found = append(found, "another program"+in)
	}
	found = append(found, differences(wantFlags, haveFlags, in)...)
	for _, name := range repeated {
		found = append(found, "a repeated "+name+in)
	}
	return found
}

// arguments splits them as serve parses its flags: a value follows = or comes as
// the next argument, and the last of a repeated flag wins.
func arguments(program []string) (plain []string, flags []entry, repeated []string) {
	for i := 0; i < len(program); i++ {
		arg := program[i]
		if i == 0 || !strings.HasPrefix(arg, "-") {
			plain = append(plain, arg)
			continue
		}
		name, value, given := strings.Cut(arg, "=")
		if !given && i+1 < len(program) && (slices.Contains(valueFlags, name) || !strings.HasPrefix(program[i+1], "-")) {
			i++
			value = program[i]
		}
		if name == configFlag {
			value = asLaunchdRuns(value)
		}
		flag := entry{key: name, value: node{XMLName: xml.Name{Local: "string"}, Text: value}}
		if j := slices.IndexFunc(flags, func(e entry) bool { return e.key == name }); j >= 0 {
			flags[j] = flag
			if !slices.Contains(repeated, name) {
				repeated = append(repeated, name)
			}
			continue
		}
		flags = append(flags, flag)
	}
	return plain, flags, repeated
}
