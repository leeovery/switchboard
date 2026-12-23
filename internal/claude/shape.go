package claude

import (
	"bytes"
	"encoding/json"
	"errors"

	"github.com/leeovery/switchboard/internal/ledger"
)

type asked struct {
	Model             string                       `json:"model"`
	MaxTokens         setting[int64]               `json:"max_tokens"`
	Messages          []entry                      `json:"messages"`
	System            count                        `json:"system"`
	Tools             []entry                      `json:"tools"`
	Thinking          setting[ledger.Thinking]     `json:"thinking"`
	Stream            setting[bool]                `json:"stream"`
	ToolChoice        setting[ledger.ToolChoice]   `json:"tool_choice"`
	Temperature       setting[float64]             `json:"temperature"`
	TopK              setting[int64]               `json:"top_k"`
	TopP              setting[float64]             `json:"top_p"`
	ServiceTier       setting[string]              `json:"service_tier"`
	OutputConfig      setting[ledger.OutputConfig] `json:"output_config"`
	Speed             setting[string]              `json:"speed"`
	InferenceGeo      setting[string]              `json:"inference_geo"`
	ContextManagement setting[contextManagement]   `json:"context_management"`
}

// A field of a type the API wouldn't take is left unread.
func readAsked(body []byte, req *asked) bool {
	return objectRead(json.Unmarshal(body, req))
}

// Only a plain-typed field's mismatch names the field. A type that decodes itself,
// such as time.Time, fails without naming one, so it must leave a bad value
// unread itself, as setting does. null reads as an empty object.
func objectRead(err error) bool {
	mistyped, ok := errors.AsType[*json.UnmarshalTypeError](err)
	return err == nil || ok && mistyped.Field != ""
}

func (a asked) shape(size int) ledger.Shape {
	return ledger.Shape{
		Bytes:             size,
		Messages:          len(a.Messages),
		System:            int(a.System),
		Tools:             len(a.Tools),
		MaxTokens:         a.MaxTokens.pointer(),
		Thinking:          a.Thinking.read,
		Stream:            a.Stream.pointer(),
		ToolChoice:        a.ToolChoice.read,
		Temperature:       a.Temperature.pointer(),
		TopK:              a.TopK.pointer(),
		TopP:              a.TopP.pointer(),
		ServiceTier:       a.ServiceTier.read,
		OutputConfig:      a.OutputConfig.read,
		Speed:             a.Speed.read,
		InferenceGeo:      a.InferenceGeo.read,
		ContextManagement: a.ContextManagement.read.kept(),
	}
}

type contextManagement struct {
	Edits []struct {
		Type string `json:"type"`
	} `json:"edits"`
}

func (c contextManagement) kept() ledger.ContextManagement {
	var kept ledger.ContextManagement
	for _, edit := range c.Edits {
		kept.Edits = append(kept.Edits, edit.Type)
	}
	return kept
}

// UnmarshalJSON has the decoder pass over each entry whole in its one pass.
type entry struct{}

func (*entry) UnmarshalJSON([]byte) error {
	return nil
}

// null, or a value of the wrong type, is passed over without failing the rest.
type setting[T any] struct {
	read  T
	given bool
}

func (s *setting[T]) UnmarshalJSON(data []byte) error {
	var read T
	if string(data) != "null" && json.Unmarshal(data, &read) == nil {
		s.read, s.given = read, true
	}
	return nil
}

func (s setting[T]) pointer() *T {
	if !s.given {
		return nil
	}
	return new(s.read)
}

type count int

func (c *count) UnmarshalJSON(data []byte) error {
	*c = count(entries(data))
	return nil
}

func entries(value []byte) int {
	value = bytes.TrimSpace(value)
	switch {
	case len(value) == 0 || string(value) == "null":
		return 0
	case value[0] == '[':
		return elements(value)
	}
	return 1
}

// Strings are skipped whole, as they can hold the structuring characters.
func elements(array []byte) int {
	if inner := bytes.TrimSpace(array[1:]); len(inner) == 0 || inner[0] == ']' {
		return 0
	}
	n, depth := 1, 0
	for i := 0; i < len(array); i++ {
		switch array[i] {
		case '"':
			i = closingQuote(array, i+1)
		case '[', '{':
			depth++
		case ']', '}':
			depth--
		case ',':
			if depth == 1 {
				n++
			}
		}
	}
	return n
}

// An odd run of backslashes escapes a quote.
func closingQuote(data []byte, from int) int {
	for {
		quote := bytes.IndexByte(data[from:], '"')
		if quote < 0 {
			return len(data)
		}
		quote += from
		backslashes := 0
		for i := quote - 1; i >= from && data[i] == '\\'; i-- {
			backslashes++
		}
		if backslashes%2 == 0 {
			return quote
		}
		from = quote + 1
	}
}
