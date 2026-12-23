package theme

import (
	"fmt"
	"image/color"
	"strconv"
	"strings"
	"unicode"
)

// The theme picker shows these beside a theme, so each is a word or two.
const (
	badName       = "bad name"
	reservedName  = "reserved name"
	unreadable    = "unreadable"
	badSyntax     = "bad syntax"
	badColour     = "bad colour"
	missingTokens = "missing tokens"
	notFound      = "not found"
)

type Problem struct {
	Reason string
	Detail string
	Err    error
}

func (p *Problem) Error() string {
	if p.Detail == "" {
		return p.Reason
	}
	return p.Reason + ": " + p.Detail
}

func (p *Problem) Unwrap() error {
	return p.Err
}

var byName = func() map[string]Token {
	m := make(map[string]Token, tokens)
	for tok := Token(1); tok < tokens; tok++ {
		m[tok.String()] = tok
	}
	return m
}()

// Parse reads flat `key = #RRGGBB` lines: a # starts a comment only at the start of a line, and a
// key is given once. Unknown keys, such as a newer switchboard's, are passed over.
func Parse(slug string, data []byte) (Theme, error) {
	t, p := parse(slug, data)
	if p != nil {
		return Theme{}, p
	}
	return t, nil
}

func parse(slug string, data []byte) (Theme, *Problem) {
	pairs, p := lex(data)
	if p != nil {
		return Theme{}, p
	}
	t := Theme{Slug: slug}
	var bad []string
	for _, p := range pairs {
		tok, known := byName[p.key]
		if !known {
			continue
		}
		c, ok := hexColour(p.value)
		if !ok {
			bad = append(bad, p.key+" = "+p.value)
			continue
		}
		t.colours[tok] = c
	}
	if len(bad) > 0 {
		return Theme{}, &Problem{Reason: badColour, Detail: strings.Join(bad, ", ")}
	}
	var missing []string
	for tok := firstBase; tok <= lastBase; tok++ {
		if t.colours[tok] == nil {
			missing = append(missing, tok.String())
		}
	}
	if len(missing) > 0 {
		return Theme{}, &Problem{Reason: missingTokens, Detail: "missing " + strings.Join(missing, ", ")}
	}
	t.derive()
	return t, nil
}

// Some editors save one.
const byteOrderMark = string(rune(0xFEFF))

type pair struct {
	key, value string
}

func lex(data []byte) ([]pair, *Problem) {
	seen := make(map[string]bool)
	var pairs []pair
	for i, raw := range strings.Split(strings.TrimPrefix(string(data), byteOrderMark), "\n") {
		text := strings.TrimSpace(raw)
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		key, value, isPair := strings.Cut(text, "=")
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		switch {
		case !isPair || key == "" || strings.ContainsFunc(key, unicode.IsSpace):
			return nil, syntaxProblem(i, "not a key = value pair")
		case strings.HasPrefix(value, `"`) || strings.HasPrefix(value, "'"):
			return nil, syntaxProblem(i, "quoted value")
		case seen[key]:
			return nil, syntaxProblem(i, "duplicate key "+key)
		}
		seen[key] = true
		pairs = append(pairs, pair{key: key, value: value})
	}
	return pairs, nil
}

func syntaxProblem(line int, what string) *Problem {
	return &Problem{Reason: badSyntax, Detail: fmt.Sprintf("line %d: %s", line+1, what)}
}

func hexColour(value string) (color.Color, bool) {
	if len(value) != len("#RRGGBB") || value[0] != '#' {
		return nil, false
	}
	n, err := strconv.ParseUint(value[1:], 16, 32)
	if err != nil {
		return nil, false
	}
	return color.RGBA{R: uint8(n >> 16), G: uint8(n >> 8), B: uint8(n), A: 0xff}, true
}

// ValidSlug guards paths: nothing else is ever made one.
func ValidSlug(s string) bool {
	for i, r := range s {
		lower, digit := 'a' <= r && r <= 'z', '0' <= r && r <= '9'
		if !lower && !digit && (i == 0 || r != '-') {
			return false
		}
	}
	return s != ""
}
