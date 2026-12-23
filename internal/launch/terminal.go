package launch

import (
	"strings"

	"github.com/leeovery/switchboard/internal/ledger"
)

const (
	zmxSessionEnv = "ZMX_SESSION"
	// TMUX doesn't hold the session's name, so tmux itself is asked.
	tmuxEnv = "TMUX"
)

func (l Launcher) terminalName() string {
	env := environ(l.Environ)
	if name := namedBy(env.get(zmxSessionEnv)); name != "" {
		return name
	}
	if env.get(tmuxEnv) == "" || l.TmuxSession == nil {
		return ""
	}
	name, err := l.TmuxSession()
	if err != nil {
		logger.Debug("tmux didn't name its session; the session goes unnamed", "error", err)
		return ""
	}
	return namedBy(name)
}

// tmux numbers the sessions it isn't given a name for, and a number names
// nothing.
func namedBy(name string) string {
	name = ledger.LineName(name)
	if strings.Trim(name, "0123456789") == "" {
		return ""
	}
	return name
}

func (l Launcher) toldName(state routerState) string {
	if !state.strips {
		return ""
	}
	return l.terminalName()
}
