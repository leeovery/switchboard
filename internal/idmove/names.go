package idmove

import (
	"bytes"
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"io"
	"slices"

	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/status"
)

// names are patterns for where a kind of JSON names accounts and pools. values are account
// ids, uses those of them that show this Mac used the account, texts are reasons that name
// ids, and keys are objects whose member names are ids.
type names struct {
	values, uses, texts, keys, pools []pattern
	pool                             pooling
}

func (n names) rewrittenBy(rename ledger.Renaming) bool {
	names := len(n.values)+len(n.texts)+len(n.keys) > 0
	return rename.Account != nil && names || rename.Pool != nil && len(n.pools) > 0 || rename.Unpooled != "" && n.pool.gives()
}

// pooling puts a pool in a line after the last of the after fields it has, else first, the
// order the line's type marshals in. A non-nil of limits it to those kinds. The zero value
// gives no pool.
type pooling struct {
	after []string
	of    func(kind string) bool
}

func (p pooling) gives() bool {
	return p.after != nil
}

// Data that isn't one JSON object is left as it is, as readers skip it.
func (p pooling) pooled(data []byte, pool string) ([]byte, bool) {
	if !p.gives() {
		return data, false
	}
	at, fields, kind, ok := p.place(data)
	if !ok || p.of != nil && !p.of(kind) {
		return data, false
	}
	// A string always marshals.
	quoted, _ := json.Marshal(pool)
	field := append([]byte(`"pool":`), quoted...)
	switch {
	case at.after:
		field = append([]byte{','}, field...)
	case fields > 0:
		field = append(field, ',')
	}
	return slices.Concat(data[:at.offset], field, data[at.offset:]), true
}

type poolAt struct {
	offset int64
	after  bool
}

func (p pooling) place(data []byte) (at poolAt, fields int, kind string, ok bool) {
	dec := jsontext.NewDecoder(bytes.NewReader(data), jsontext.AllowDuplicateNames(true), jsontext.AllowInvalidUTF8(true))
	if open, err := dec.ReadToken(); err != nil || open.Kind() != '{' {
		return poolAt{}, 0, "", false
	}
	at.offset = dec.InputOffset()
	for dec.PeekKind() != '}' {
		name, err := dec.ReadToken()
		if err != nil {
			return poolAt{}, 0, "", false
		}
		key := name.String()
		value, err := dec.ReadValue()
		if err != nil || key == "pool" {
			return poolAt{}, 0, "", false
		}
		fields++
		if key == "kind" {
			// A kind that isn't a string is no kind pooling names.
			_ = json.Unmarshal(value, &kind)
		}
		if slices.Contains(p.after, key) {
			at = poolAt{offset: dec.InputOffset(), after: true}
		}
	}
	if _, err := dec.ReadToken(); err != nil {
		return poolAt{}, 0, "", false
	}
	if _, err := dec.ReadToken(); !errors.Is(err, io.EOF) {
		return poolAt{}, 0, "", false
	}
	return at, fields, kind, true
}

// A pattern is a JSON pointer's tokens, "*" matching any.
type pattern []string

func patterns(pointers ...string) []pattern {
	made := make([]pattern, len(pointers))
	for i, p := range pointers {
		made[i] = pointerTokens(jsontext.Pointer(p))
	}
	return made
}

var (
	// An account's windows are its own whatever pool it's in, so a reading gives no pool.
	readingNames = names{values: patterns("/account"), uses: patterns("/account")}
	lineNames    = names{
		values: patterns("/account", "/from", "/tried/*/account"),
		uses:   patterns("/account", "/tried/*/account"),
		texts:  patterns("/reason"),
		pools:  patterns("/pool"),
		pool:   pooling{after: []string{"at", "request", "kind", "session", "dir", "model"}},
	}
	eventNames = names{
		values: patterns("/account", "/accounts/*", "/from", "/to"),
		texts:  patterns("/reason"),
		pools:  patterns("/pool"),
		pool:   pooling{after: []string{"id", "at", "kind", "account", "accounts"}, of: status.KindNamesItsPool},
	}
	summaryNames = names{values: patterns("/accounts/*/account"), pools: patterns("/accounts/*/pool", "/accounts/*/pools/*/pool")}
	// /pin is the pin from before pools.
	stateNames = names{
		values: patterns("/pin/accounts/*", "/pin/account", "/pins/*/accounts/*", "/sessions/*/account", "/sessions/*/pin", "/session_pins/*/account", "/session_pins_apart/*/account", "/tokens/*/former/*/from"),
		texts:  patterns("/sessions/*/reason"),
		keys:   patterns("/tokens/*", "/readings/*", "/token_years/*", "/pools_joined/*"),
	}
)

func (n names) renamed(data []byte, rename func(id string) string) ([]byte, bool) {
	return n.walk(data, func(id string, _ bool) string { return rename(id) })
}

func (n names) visit(data []byte, seen func(id string, use bool)) {
	n.walk(data, func(id string, use bool) string {
		seen(id, use)
		return id
	})
}

func (n names) walk(data []byte, rename func(id string, use bool) string) ([]byte, bool) {
	dec := jsontext.NewDecoder(bytes.NewReader(data), jsontext.AllowDuplicateNames(true), jsontext.AllowInvalidUTF8(true))
	var out []byte
	copied := int64(0)
	for {
		before := dec.InputOffset()
		tok, err := dec.ReadToken()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return data, false
		}
		if tok.Kind() != '"' {
			continue
		}
		was := tok.String()
		now := n.rename(dec, was, rename)
		if now == was {
			continue
		}
		end := dec.InputOffset()
		start := before + int64(bytes.IndexByte(data[before:end], '"'))
		// A string always marshals.
		quoted, _ := json.Marshal(now)
		out = append(append(out, data[copied:start]...), quoted...)
		copied = end
	}
	if out == nil {
		return data, false
	}
	return append(out, data[copied:]...), true
}

func (n names) rename(dec *jsontext.Decoder, was string, rename func(id string, use bool) string) string {
	at := pointerTokens(dec.StackPointer())
	kind, length := dec.StackIndex(dec.StackDepth())
	// An odd length in an object means was is a member's name.
	if kind == '{' && length%2 == 1 {
		if matchesAny(n.keys, at) {
			return rename(was, false)
		}
		return was
	}
	switch {
	case matchesAny(n.values, at):
		return rename(was, matchesAny(n.uses, at))
	case matchesAny(n.texts, at):
		return status.RenamedReason(was, func(id string) string { return rename(id, false) })
	}
	return was
}

func pointerTokens(p jsontext.Pointer) []string {
	return slices.Collect(p.Tokens())
}

func matchesAny(patterns []pattern, at []string) bool {
	return slices.ContainsFunc(patterns, func(p pattern) bool {
		return slices.EqualFunc(p, at, func(want, got string) bool { return want == "*" || want == got })
	})
}
