package setup

import (
	"unicode"
	"unicode/utf8"

	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/service"
)

type Mark int

const (
	Done Mark = iota
	Warning
	Failed
)

type Said struct {
	Mark   Mark
	Label  string
	Detail string
}

const (
	NotRead      = "Not read"
	NotSaved     = "Not saved"
	NotDeleted   = "Not deleted"
	NotChecked   = "Not checked"
	NotSet       = "Not set"
	NotSetUp     = "Not set up"
	NotInstalled = "Not installed"
)

// Router is nil if the step didn't see it answer. A swap, once begun, runs to its end whatever
// stops the step.
type Serviced struct {
	Said   []Said
	Router *router.Health
	Swap   service.Swap
}

func capital(text string) string {
	if text == "" {
		return text
	}
	first, size := utf8.DecodeRuneInString(text)
	return string(unicode.ToUpper(first)) + text[size:]
}

func lowered(text string) string {
	if text == "" {
		return text
	}
	first, size := utf8.DecodeRuneInString(text)
	return string(unicode.ToLower(first)) + text[size:]
}
