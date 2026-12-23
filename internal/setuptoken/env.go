package setuptoken

import (
	"slices"
	"strings"

	"github.com/leeovery/switchboard/internal/childenv"
	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/launch"
)

// environ holds each key once.
type environ []string

// ownEnviron keeps the last of a key set twice, as exec.Cmd does, then takes it
// back to how the user set it (launch.OwnLogin).
func ownEnviron(env []string) environ {
	seen := make(map[string]bool)
	var last []string
	for _, variable := range slices.Backward(env) {
		if key, _, _ := strings.Cut(variable, "="); !seen[key] {
			seen[key] = true
			last = append(last, variable)
		}
	}
	slices.Reverse(last)
	return launch.OwnLogin(last)
}

func (e environ) get(key string) string {
	for _, variable := range e {
		if k, value, _ := strings.Cut(variable, "="); k == key {
			return value
		}
	}
	return ""
}

func (e environ) forSetupToken(path, browser string) []string {
	unset := append(claude.SetupTokenUnset(), claude.BrowserEnv)
	env := slices.DeleteFunc(slices.Clone(e), func(variable string) bool {
		key, _, _ := strings.Cut(variable, "=")
		return slices.Contains(unset, key)
	})
	return childenv.Beside(append(env, claude.BrowserEnv+"="+browser), path)
}
