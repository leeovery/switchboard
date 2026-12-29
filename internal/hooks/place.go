package hooks

import (
	"encoding/json"
	"fmt"
	"slices"
)

// In seconds.
const timeout = 5

func entry(command string) object {
	return object{
		{key: "type", value: encodeString("command")},
		{key: "command", value: encodeString(command)},
		{key: "timeout", value: json.RawMessage(fmt.Sprint(timeout))},
	}
}

// place puts the hook of each event right, or adds it, running the switchboard
// that runs gives. An event runs doesn't give one for is left as it is.
func place(s *settings, runs func(event string) (string, bool)) Outcome {
	found, changed := false, false
	s.editEvents(func(event string, groups []json.RawMessage) ([]json.RawMessage, bool) {
		switchboard, ok := runs(event)
		if !ok {
			return groups, false
		}
		p := placer{command: Command(switchboard)}
		groups = p.groups(groups)
		found, changed = found || p.found, changed || p.changed
		return groups, p.changed
	})
	switch {
	case found && changed:
		return PutRight
	case changed:
		return Installed
	}
	return InPlace
}

func refresh(s *settings, placed []string) Outcome {
	all := installedIn(s)
	if len(all) == 0 {
		return Absent
	}
	return place(s, func(event string) (string, bool) {
		its := slices.DeleteFunc(slices.Clone(all), func(h installedHook) bool { return h.event != event })
		if len(its) > 0 {
			return named(its), true
		}
		return named(all), !slices.Contains(placed, event)
	})
}

type installedHook struct {
	event, switchboard string
	everything         bool
}

// named returns the switchboard that the first hook run every time names, else
// the first of all.
func named(installed []installedHook) string {
	i := slices.IndexFunc(installed, func(h installedHook) bool { return h.everything })
	return installed[max(i, 0)].switchboard
}

func installedIn(s *settings) []installedHook {
	var installed []installedHook
	for _, event := range events {
		for _, raw := range s.groups[event] {
			group, hooks, _ := parseGroup(raw)
			for _, hook := range hooks {
				if switchboard, ok := switchboardIn(hook); ok {
					installed = append(installed, installedHook{event: event, switchboard: switchboard, everything: matchesEverything(group)})
				}
			}
		}
	}
	return installed
}

func remove(s *settings) bool {
	removed := false
	s.editEvents(func(_ string, groups []json.RawMessage) ([]json.RawMessage, bool) {
		// kept from the start, so every one of switchboard's goes.
		p := placer{kept: true}
		groups = p.groups(groups)
		removed = removed || p.found
		return groups, p.found
	})
	return removed
}

type placer struct {
	command              string
	found, kept, changed bool
}

func (p *placer) groups(groups []json.RawMessage) []json.RawMessage {
	placed := make([]json.RawMessage, 0, len(groups)+1)
	for _, raw := range groups {
		if group, kept := p.group(raw); kept {
			placed = append(placed, group)
		}
	}
	if !p.kept {
		p.changed = true
		placed = append(placed, object{{key: "hooks", value: encodeArray([]json.RawMessage{entry(p.command).encode()})}}.encode())
	}
	return placed
}

func (p *placer) group(raw json.RawMessage) (json.RawMessage, bool) {
	group, hooks, ok := parseGroup(raw)
	if !ok {
		return raw, true
	}
	everything := matchesEverything(group)
	kept := make([]json.RawMessage, 0, len(hooks))
	touched := false
	for _, hook := range hooks {
		placed, keep, changed := p.hook(hook, everything)
		touched = touched || changed
		if keep {
			kept = append(kept, placed)
		}
	}
	if !touched {
		return raw, true
	}
	p.changed = true
	if len(kept) == 0 {
		return nil, false
	}
	group.set("hooks", encodeArray(kept))
	return group.encode(), true
}

// A group Claude Code wouldn't read is the user's, and not ok.
func parseGroup(raw json.RawMessage) (group object, hooks []json.RawMessage, ok bool) {
	group, err := parseObject(raw)
	if err != nil {
		return nil, nil, false
	}
	list, ok := group.get("hooks")
	if !ok {
		return nil, nil, false
	}
	hooks, err = parseArray(list)
	return group, hooks, err == nil
}

// To Claude Code, a missing, empty or "*" matcher matches everything.
func matchesEverything(group object) bool {
	raw, ok := group.get("matcher")
	if !ok {
		return true
	}
	var matcher string
	return json.Unmarshal(raw, &matcher) == nil && (matcher == "" || matcher == "*")
}

func (p *placer) hook(raw json.RawMessage, everything bool) (placed json.RawMessage, keep, changed bool) {
	if _, ours := switchboardIn(raw); !ours {
		return raw, true, false
	}
	p.found = true
	if p.kept || !everything {
		return nil, false, true
	}
	p.kept = true
	hook, _ := parseObject(raw)
	if !correct(&hook, entry(p.command)) {
		return raw, true, false
	}
	return hook.encode(), true, true
}

func switchboardIn(raw json.RawMessage) (string, bool) {
	hook, err := parseObject(raw)
	if err != nil {
		return "", false
	}
	value, ok := hook.get("command")
	if !ok {
		return "", false
	}
	var command string
	if json.Unmarshal(value, &command) != nil {
		return "", false
	}
	return pathIn(command)
}

func correct(hook *object, want object) bool {
	changed := false
	for _, m := range want {
		if have, ok := hook.get(m.key); ok && sameValue(have, m.value) {
			continue
		}
		hook.set(m.key, m.value)
		changed = true
	}
	return changed
}

func sameValue(have, want json.RawMessage) bool {
	var h, w any
	if json.Unmarshal(have, &h) != nil || json.Unmarshal(want, &w) != nil {
		return false
	}
	// Comparing values of different types is false, not a panic, and want's
	// type is comparable.
	return h == w
}
