package hooks

import (
	"encoding/json"
	"fmt"
	"io"
)

// A PostToolUse carries the tool's whole response.
const maxInput = 64 << 20

var errInputTooLong = fmt.Errorf("the hook's input is longer than %d bytes", maxInput)

// Input is what switchboard reads of what Claude Code tells a hook.
type Input struct {
	Event   string `json:"hook_event_name"`
	Session string `json:"session_id"`
	// Agent is the subagent the hook ran in, empty in the main conversation.
	Agent string `json:"agent_id"`
	// Source is how the session started, on a SessionStart alone.
	Source string `json:"source"`
}

// ReadInput takes an input it can't read for a session starting. It's to be
// used even with an error, which is only why it couldn't be read whole.
func ReadInput(r io.Reader) (Input, error) {
	var in Input
	err := decode(r, &in)
	if in.Event == "" && (err != nil || in.Source != "") {
		in.Event = SessionStart
	}
	return in, err
}

func decode(r io.Reader, in *Input) error {
	data, err := io.ReadAll(io.LimitReader(r, maxInput+1))
	switch {
	case err != nil:
		return fmt.Errorf("read the hook's input: %w", err)
	case len(data) > maxInput:
		return errInputTooLong
	}
	if err := json.Unmarshal(data, in); err != nil {
		return fmt.Errorf("parse the hook's input: %w", err)
	}
	return nil
}
