// Package sessionhook is the SessionStart hook switchboard puts in Claude
// Code's settings, which tells a session that didn't start through it.
package sessionhook

import (
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"

	"github.com/leeovery/switchboard/internal/skill"
)

const Event = "SessionStart"

func Path(getenv func(string) string, homeDir func() (string, error)) (string, error) {
	dir, err := skill.ConfigDir(getenv, homeDir)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "settings.json"), nil
}

const maxInput = 64 << 10

var errInputTooLong = fmt.Errorf("the hook's input is longer than %d bytes", maxInput)

func ReadInput(r io.Reader) ([]byte, error) {
	input, err := io.ReadAll(io.LimitReader(r, maxInput+1))
	switch {
	case err != nil:
		return nil, fmt.Errorf("read the hook's input: %w", err)
	case len(input) > maxInput:
		return nil, errInputTooLong
	}
	return input, nil
}

const message = "This session isn't going through switchboard, as the claude that started it isn't switchboard's: " +
	"from a terminal, switchboard setup puts that right; an app that runs its own Claude Code isn't routed."

// SystemMessage is shown to the user and not told to Claude, so headless runs
// such as claude -p don't carry it in their prompt.
type notice struct {
	SystemMessage string `json:"systemMessage"`
}

// Notice returns the line the hook prints, or nil to say nothing. started is
// whether switchboard started the session.
func Notice(input []byte, started bool) []byte {
	if started || !speaks(input) {
		return nil
	}
	out, err := json.Marshal(notice{SystemMessage: message})
	if err != nil {
		panic(fmt.Sprintf("encode the session hook's notice: %v", err))
	}
	return append(out, '\n')
}

// A cleared or compacted session heard it as it started.
func speaks(input []byte) bool {
	var hook struct {
		Source *string `json:"source"`
	}
	if err := json.Unmarshal(input, &hook); err != nil || hook.Source == nil {
		return true
	}
	switch *hook.Source {
	case "startup", "resume":
		return true
	}
	return false
}
