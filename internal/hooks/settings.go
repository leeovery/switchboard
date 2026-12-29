package hooks

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"unicode/utf8"
)

const hooksKey = "hooks"

var bom = []byte("\xef\xbb\xbf")

// settings is Claude Code's settings file, of which only hooks may change.
type settings struct {
	data  []byte
	mode  fs.FileMode
	top   object
	hooks object
	// groups are each event's of ours, but for those in unread, which hold no
	// array, so nothing of ours.
	groups map[string][]json.RawMessage
	unread []string
}

func parseSettings(data []byte, mode fs.FileMode) (settings, error) {
	top, err := parseTop(data)
	if err != nil {
		return settings{}, err
	}
	s := settings{data: data, mode: mode, top: top, groups: make(map[string][]json.RawMessage)}
	if raw, ok := top.get(hooksKey); ok {
		if s.hooks, err = parseObject(raw); err != nil {
			return settings{}, fmt.Errorf("hooks: %w", err)
		}
	}
	for _, event := range events {
		raw, ok := s.hooks.get(event)
		if !ok {
			continue
		}
		groups, err := parseArray(raw)
		if err != nil {
			s.unread = append(s.unread, event)
			continue
		}
		s.groups[event] = groups
	}
	return s, nil
}

func (s *settings) readOnly() bool {
	return s.mode&0o200 == 0
}

// editEvents gives edit the groups of each of switchboard's events that reads,
// and puts back those it says it edited.
func (s *settings) editEvents(edit func(event string, groups []json.RawMessage) ([]json.RawMessage, bool)) {
	for _, event := range events {
		if slices.Contains(s.unread, event) {
			continue
		}
		groups, edited := edit(event, s.groups[event])
		switch {
		case !edited:
		case len(groups) == 0:
			s.hooks.remove(event)
		default:
			s.hooks.set(event, encodeArray(groups))
		}
	}
}

// encode returns the file as it was read but for its hooks.
func (s *settings) encode() ([]byte, error) {
	if len(s.hooks) == 0 {
		return s.withoutHooks(), nil
	}
	newline := newlineOf(s.data)
	var laid bytes.Buffer
	if err := json.Indent(&laid, s.hooks.encode(), "  ", "  "); err != nil {
		return nil, err
	}
	hooks := bytes.ReplaceAll(laid.Bytes(), []byte("\n"), newline)
	if i := s.top.index(hooksKey); i >= 0 {
		return splice(s.data, s.top[i].start(), s.top[i].end, hooks), nil
	}
	added := slices.Concat(newline, []byte(`  "`+hooksKey+`": `), hooks)
	if len(bytes.TrimSpace(s.data)) == 0 {
		return slices.Concat([]byte("{"), added, newline, []byte("}"), newline), nil
	}
	if len(s.top) > 0 {
		at := s.top[len(s.top)-1].end
		return splice(s.data, at, at, append([]byte(","), added...)), nil
	}
	opened, closing := s.braces()
	if !bytes.Contains(s.data[opened:closing], []byte("\n")) {
		added = append(added, newline...)
	}
	return splice(s.data, opened, opened, added), nil
}

func (s *settings) withoutHooks() []byte {
	i := s.top.index(hooksKey)
	if i < 0 {
		return s.data
	}
	// Taking out the last of two would bring the first back into force.
	if slices.ContainsFunc(s.top[:i], func(m member) bool { return m.key == hooksKey }) {
		return splice(s.data, s.top[i].start(), s.top[i].end, []byte("{}"))
	}
	if i > 0 {
		return splice(s.data, s.top[i-1].end, s.top[i].end, nil)
	}
	opened, closing := s.braces()
	if len(s.top) == 1 {
		return splice(s.data, opened, closing, nil)
	}
	const between = ", \t\r\n"
	from := closing - len(bytes.TrimLeft(s.data[opened:closing], between))
	to := closing - len(bytes.TrimLeft(s.data[s.top[0].end:closing], between))
	return splice(s.data, from, to, nil)
}

// braces returns where what's inside the file's object starts and ends.
func (s *settings) braces() (opened, closing int) {
	return bytes.IndexByte(s.data, '{') + 1, bytes.LastIndexByte(s.data, '}')
}

func splice(data []byte, from, to int, with []byte) []byte {
	return slices.Concat(data[:from], with, data[to:])
}

func newlineOf(data []byte) []byte {
	if i := bytes.IndexByte(data, '\n'); i > 0 && data[i-1] == '\r' {
		return []byte("\r\n")
	}
	return []byte("\n")
}

func parseTop(data []byte) (object, error) {
	if bytes.HasPrefix(data, bom) {
		return nil, errors.New("it starts with a byte order mark, which JSON doesn't allow")
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return object{}, nil
	}
	settings, err := parseObject(data)
	if err == nil {
		return settings, nil
	}
	if cutShort(data) {
		return nil, errors.New("it ends before its JSON does")
	}
	if syntax, ok := errors.AsType[*json.SyntaxError](err); ok {
		line, column := position(data, syntax.Offset)
		return nil, fmt.Errorf("line %d, column %d: %w", line, column, err)
	}
	return nil, err
}

// cutShort can't go by data's error: a bad last byte and an early end both fail
// at its end. No JSON takes a 0 byte, which fails past data's end only if all
// before it is well formed.
func cutShort(data []byte) bool {
	_, err := parseObject(append(slices.Clip(data), 0))
	syntax, ok := errors.AsType[*json.SyntaxError](err)
	return ok && syntax.Offset > int64(len(data))
}

// offset counts the bytes read, the one that failed included.
func position(data []byte, offset int64) (line, column int) {
	before := data[:max(0, min(offset-1, int64(len(data))))]
	start := bytes.LastIndexByte(before, '\n') + 1
	return bytes.Count(before, []byte{'\n'}) + 1, utf8.RuneCount(before[start:]) + 1
}
