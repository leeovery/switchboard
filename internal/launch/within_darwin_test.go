//go:build darwin

package launch_test

import (
	"testing"

	"github.com/leeovery/switchboard/internal/launch"
)

// laidOutProcesses reads the environments in args as ProcessTable would.
type laidOutProcesses struct {
	processes
	args map[int][]byte
}

func (p laidOutProcesses) Environ(pid int) ([]string, bool) {
	if args, ok := p.args[pid]; ok {
		return launch.SwitchboardsOf(args)
	}
	return p.processes.Environ(pid)
}

// The title can take the pool's own variable and leave the mark, which still
// gives the pool.
func TestALaunchWithinASessionWhoseClaudeNodeRunsIsInItsPool(t *testing.T) {
	const node = "/usr/local/bin/node"
	argv := []string{node, "/usr/local/lib/node_modules/@anthropic-ai/claude-code/cli.js", "--resume"}
	cfg := pooledConfig()
	sessionEnv := session(t, cfg, acmeDir)
	cleaned := []string{"HOME=/home/tester"}
	laid := func() []byte { return launch.LaidOut(node, argv, sessionEnv, "\x00ptr_munge=\x00") }
	aheadOfProject := launch.TitledAhead(laid(), node, "claude", "SWITCHBOARD_PROJECT")
	tests := []struct {
		name    string
		args    []byte
		environ []string
	}{
		{name: "its title written over its arguments, the launch's environment cleaned", args: launch.Titled(laid(), node, argv, "claude"), environ: cleaned},
		{name: "its title written over all ahead of its project, the launch inheriting the session's environment", args: aheadOfProject, environ: sessionEnv},
		{name: "its title written over all ahead of its project, the launch's environment cleaned", args: aheadOfProject, environ: cleaned},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := within(t, tt.environ, sessionEnv, scratchpad)
			h.launcher.Processes = laidOutProcesses{processes: sessionTable(sessionEnv), args: map[int][]byte{pid: tt.args}}

			runs(t, h, cfg)
			placedIn(t, h.environment(t), acmePool.ID, acme1Token, acmeDir)
		})
	}
}
