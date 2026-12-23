package launch

import (
	"cmp"
	"errors"
	"fmt"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/redact"
)

// whenDownEnv overrides the config's when_router_down for one launch.
const whenDownEnv = "SWITCHBOARD_WHEN_ROUTER_DOWN"

// ErrNotStarted means nothing was started and Stderr has already been told why.
var ErrNotStarted = errors.New("claude not started")

const goDirectOnce = "go direct this once with " + whenDownEnv + "=direct claude"

// If the state directory can't be located, the service commands fail too, so
// they aren't suggested. A router takes up accounts added to the config only
// when it restarts.
func goingOn(state routerState) string {
	switch state.name {
	case notFound:
		return goDirectOnce
	case otherPools:
		return "restart it with switchboard service restart, or " + goDirectOnce
	}
	return "see to it with switchboard service status, or " + goDirectOnce
}

func (l Launcher) whenDown(configured config.RouterDown) (config.RouterDown, error) {
	given := environ(l.Environ).get(whenDownEnv)
	if given == "" {
		return cmp.Or(configured, config.Stop), nil
	}
	if down, ok := config.ParseRouterDown(given); ok {
		return down, nil
	}
	return config.Stop, fmt.Errorf("%s takes %s or %s, not %q", whenDownEnv, config.Stop, config.Direct, redact.Text(given))
}

func (l Launcher) goDirect(configured config.RouterDown, state routerState) error {
	down, err := l.whenDown(configured)
	if down == config.Direct {
		return nil
	}
	attrs := []any{"mode", "stop", "router", state.name, "reason", state.reason}
	if state.name != notFound {
		attrs = append(attrs, "asked", state.asked)
	}
	why := "the router " + state.String()
	if err != nil {
		attrs = append(attrs, "error", err)
		why += ", and " + err.Error()
	}
	logger.Warn("not starting claude", attrs...)
	Notice(l.Stderr, why+" — not starting claude: "+goingOn(state))
	return ErrNotStarted
}
