package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/dashboard/watch"
	"github.com/leeovery/switchboard/internal/filestate"
	"github.com/leeovery/switchboard/internal/logs"
	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/theme"
)

// shownVariable carries what a dashboard shows across its restart onto an
// upgrade. One version writes it and the next reads it, so its form only ever
// gains fields.
const shownVariable = "SWITCHBOARD_DASHBOARD_SHOWN"

type carried struct {
	Prefs json.RawMessage `json:"prefs"`
	Pool  string          `json:"pool,omitempty"`
}

func carriedShown(shown watch.Shown) (string, error) {
	prefs, err := json.Marshal(shown.Prefs)
	if err != nil {
		return "", fmt.Errorf("carry what the dashboard shows: %w", err)
	}
	data, err := json.Marshal(carried{Prefs: prefs, Pool: shown.Pool})
	if err != nil {
		return "", fmt.Errorf("carry what the dashboard shows: %w", err)
	}
	return string(data), nil
}

func (a *app) takeShown() (watch.Shown, bool) {
	value := a.Getenv(shownVariable)
	getenv, environ := a.Getenv, a.Environ
	a.Getenv = func(key string) string {
		if key == shownVariable {
			return ""
		}
		return getenv(key)
	}
	a.Environ = func() []string { return withoutVariable(environ(), shownVariable) }
	if value == "" {
		return watch.Shown{}, false
	}
	shown, err := shownIn(value)
	if err != nil {
		logger.Warn("can't read what the dashboard showed before it restarted; opening as the preferences keep it", "error", err)
		return watch.Shown{}, false
	}
	return shown, true
}

func shownIn(value string) (watch.Shown, error) {
	var c carried
	if err := json.Unmarshal([]byte(value), &c); err != nil {
		return watch.Shown{}, fmt.Errorf("%s: %w", shownVariable, err)
	}
	if len(c.Prefs) == 0 || string(c.Prefs) == "null" {
		return watch.Shown{}, fmt.Errorf("%s holds no preferences", shownVariable)
	}
	prefs, err := theme.PrefsOf(c.Prefs)
	if err != nil {
		return watch.Shown{}, fmt.Errorf("%s's preferences: %w", shownVariable, err)
	}
	return watch.Shown{Prefs: prefs, Pool: c.Pool}, nil
}

func withoutVariable(env []string, name string) []string {
	return slices.DeleteFunc(slices.Clone(env), func(kv string) bool { return strings.HasPrefix(kv, name+"=") })
}

// The dashboard restarts by a command line of its own, never this process's:
// setup opens a dashboard too.
func (a *app) dashboardUpgrade(opts dashboardOptions) watch.Upgrade {
	exe, err := a.Executable()
	if err != nil {
		logger.Warn("can't find this switchboard binary, so the dashboard won't restart onto an upgrade", "error", err)
		return watch.Upgrade{}
	}
	argv, env := opts.commandLine(exe, a.configPath), a.Environ()
	return watch.Upgrade{
		Version: a.Version,
		Binary:  router.Watch(exe),
		Look:    func() filestate.State { return filestate.Of(exe) },
		Health:  a.routersHealth,
		Ask: func(ctx context.Context) (string, error) {
			out, err := a.Check(ctx, exe, []string{exe, "--version"}, env)
			if err != nil {
				return "", err
			}
			return versionIn(out)
		},
		Exec: func(shown watch.Shown) error {
			return a.restartInto(exe, argv, env, shown)
		},
	}
}

// The interval is left out if it's the default, so a release's new default is
// taken up. --pool is never given: the pool shown is carried in shownVariable.
func (o dashboardOptions) commandLine(exe, config string) []string {
	argv := []string{exe, dashboardName}
	if config != "" {
		argv = append(argv, "--config", config)
	}
	for _, flag := range []struct {
		name string
		set  bool
	}{{probeFlag, o.probe}, {noNotifyFlag, o.noNotify}, {noCalmFlag, o.noCalm}} {
		if flag.set {
			argv = append(argv, "--"+flag.name)
		}
	}
	if o.interval != 0 && o.interval != defaultInterval {
		argv = append(argv, strconv.FormatInt(int64(o.interval/time.Second), 10)+"s")
	}
	return argv
}

// The log is closed before the exec, so it ends with this process's exit.
func (a *app) restartInto(exe string, argv, env []string, shown watch.Shown) error {
	value, err := carriedShown(shown)
	if err != nil {
		return err
	}
	env = append(withoutVariable(env, shownVariable), shownVariable+"="+value)
	logs.Close(0)
	if err := a.Exec(exe, argv, env); err != nil {
		logs.Reopen(a.logging, "the dashboard wasn't replaced by its upgrade; it carries on")
		return fmt.Errorf("replace the dashboard with %s: %w", exe, err)
	}
	return nil
}
