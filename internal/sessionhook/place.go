package sessionhook

import (
	"encoding/json"
	"fmt"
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

func place(settings *object, command string) (Outcome, error) {
	hooks, groups, err := sessionStart(*settings)
	if err != nil {
		return InPlace, err
	}
	p := placer{command: command}
	groups = p.groups(groups)
	outcome := p.outcome()
	if outcome != InPlace {
		hooks.set(Event, encodeArray(groups))
		settings.set("hooks", hooks.encode())
	}
	return outcome, nil
}

func remove(settings *object) (bool, error) {
	hooks, groups, err := sessionStart(*settings)
	if err != nil {
		return false, err
	}
	// kept from the start, so every one of switchboard's goes.
	p := placer{kept: true}
	groups = p.groups(groups)
	if !p.found {
		return false, nil
	}
	if len(groups) == 0 {
		hooks.remove(Event)
	} else {
		hooks.set(Event, encodeArray(groups))
	}
	if len(hooks) == 0 {
		settings.remove("hooks")
	} else {
		settings.set("hooks", hooks.encode())
	}
	return true, nil
}

func sessionStart(settings object) (object, []json.RawMessage, error) {
	hooks := object{}
	if raw, ok := settings.get("hooks"); ok {
		var err error
		if hooks, err = parseObject(raw); err != nil {
			return nil, nil, fmt.Errorf("hooks: %w", err)
		}
	}
	var groups []json.RawMessage
	if raw, ok := hooks.get(Event); ok {
		var err error
		if groups, err = parseArray(raw); err != nil {
			return nil, nil, fmt.Errorf("hooks.%s: %w", Event, err)
		}
	}
	return hooks, groups, nil
}

type placer struct {
	command              string
	found, kept, changed bool
}

func (p *placer) outcome() Outcome {
	switch {
	case !p.found:
		return Installed
	case !p.kept, p.changed:
		return PutRight
	}
	return InPlace
}

func (p *placer) groups(groups []json.RawMessage) []json.RawMessage {
	placed := make([]json.RawMessage, 0, len(groups)+1)
	for _, raw := range groups {
		if group, kept := p.group(raw); kept {
			placed = append(placed, group)
		}
	}
	if !p.kept {
		placed = append(placed, object{{key: "hooks", value: encodeArray([]json.RawMessage{entry(p.command).encode()})}}.encode())
	}
	return placed
}

func (p *placer) group(raw json.RawMessage) (json.RawMessage, bool) {
	// A group Claude Code wouldn't read is the user's, and left as it is.
	group, err := parseObject(raw)
	if err != nil {
		return raw, true
	}
	list, ok := group.get("hooks")
	if !ok {
		return raw, true
	}
	hooks, err := parseArray(list)
	if err != nil {
		return raw, true
	}
	everySession := matchesEverySession(group)
	kept := make([]json.RawMessage, 0, len(hooks))
	touched := false
	for _, hook := range hooks {
		placed, keep, changed := p.hook(hook, everySession)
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

// To Claude Code, a missing, empty or "*" matcher matches every session.
func matchesEverySession(group object) bool {
	raw, ok := group.get("matcher")
	if !ok {
		return true
	}
	var matcher string
	return json.Unmarshal(raw, &matcher) == nil && (matcher == "" || matcher == "*")
}

func (p *placer) hook(raw json.RawMessage, everySession bool) (placed json.RawMessage, keep, changed bool) {
	hook, err := parseObject(raw)
	if err != nil || !isOurs(hook) {
		return raw, true, false
	}
	p.found = true
	if p.kept || !everySession {
		return nil, false, true
	}
	p.kept = true
	if !correct(&hook, entry(p.command)) {
		return raw, true, false
	}
	return hook.encode(), true, true
}

func isOurs(hook object) bool {
	raw, ok := hook.get("command")
	if !ok {
		return false
	}
	var command string
	return json.Unmarshal(raw, &command) == nil && isOurCommand(command)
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
