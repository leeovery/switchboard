//go:build darwin

package launch

import (
	"bytes"
	"encoding/binary"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

func (ProcessTable) Process(pid int) (Process, bool) {
	info, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || int(info.Proc.P_pid) != pid {
		return Process{}, false
	}
	started := info.Proc.P_starttime
	return Process{
		Parent:  int(info.Eproc.Ppid),
		Started: time.Unix(started.Sec, int64(started.Usec)*int64(time.Microsecond)),
		Owner:   int(info.Eproc.Ucred.Uid),
	}, true
}

func (ProcessTable) Environ(pid int) ([]string, bool) {
	args, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil {
		return nil, false
	}
	return switchboardsOf(args)
}

func switchboardsOf(args []byte) ([]string, bool) {
	_, env, ok := procArgs(args)
	if !ok {
		return nil, false
	}
	return switchboards(env), true
}

// In kern.procargs2 the system pads a process's path to this boundary, counted
// from the path's start.
const argsAlign = 8

// kern.procargs2 gives the number of arguments, as 32 bits in the machine's
// byte order, then the path, padded with NULs to argsAlign, then the arguments
// and the environment, each ended by a NUL. The first argument can be empty, so
// only the padding is skipped. It's the process's memory as it is now: Node
// writes its title over the arguments and fills the rest with NULs, so empty
// strings ahead of the environment are skipped too. With no environment, the
// system's own strings, such as ptr_munge=, are read in its place.
func procArgs(args []byte) (argv, env []string, ok bool) {
	if len(args) < 4 {
		return nil, nil, false
	}
	argc := int(int32(binary.NativeEndian.Uint32(args)))
	strs := args[4:]
	end := bytes.IndexByte(strs, 0)
	if end < 0 || argc < 0 {
		return nil, nil, false
	}
	start := end + 1
	for start < len(strs) && start%argsAlign != 0 && strs[start] == 0 {
		start++
	}
	fields := strings.Split(string(strs[start:]), "\x00")
	if argc > len(fields) {
		return nil, nil, false
	}
	env = fields[argc:]
	for len(env) > 0 && env[0] == "" {
		env = env[1:]
	}
	if end := slices.Index(env, ""); end >= 0 {
		env = env[:end]
	}
	return fields[:argc], env, true
}

func switchboards(env []string) []string {
	var own []string
	for _, variable := range env {
		if strings.HasPrefix(variable, "SWITCHBOARD_") {
			own = append(own, variable)
		}
	}
	return own
}
