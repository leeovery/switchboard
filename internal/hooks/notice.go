package hooks

import (
	"encoding/json"
	"fmt"
)

const message = "This session isn't going through switchboard, as the claude that started it isn't switchboard's: " +
	"from a terminal, switchboard setup puts that right; an app that runs its own Claude Code isn't routed."

// SystemMessage is shown to the user and not told to Claude, so headless runs
// such as claude -p don't carry it in their prompt.
type notice struct {
	SystemMessage string `json:"systemMessage"`
}

// Notice returns the line the hook prints, or nil to say nothing. started is
// whether switchboard started the session.
func Notice(in Input, started bool) []byte {
	if started || !in.begins() {
		return nil
	}
	out, err := json.Marshal(notice{SystemMessage: message})
	if err != nil {
		panic(fmt.Sprintf("encode the hook's notice: %v", err))
	}
	return append(out, '\n')
}

// A cleared or compacted session heard it as it started.
func (in Input) begins() bool {
	if in.Event != SessionStart {
		return false
	}
	switch in.Source {
	case "", "startup", "resume":
		return true
	}
	return false
}
