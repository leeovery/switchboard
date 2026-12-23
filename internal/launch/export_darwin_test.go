//go:build darwin

package launch

import (
	"bytes"
	"encoding/binary"
	"slices"
	"strings"
)

var SwitchboardsOf = switchboardsOf

// LaidOut lays out what kern.procargs2 gives of a process. follows is whatever
// comes after the environment.
func LaidOut(path string, argv, env []string, follows string) []byte {
	args := binary.NativeEndian.AppendUint32(nil, uint32(len(argv)))
	args = append(append(args, path...), 0)
	for (len(args)-4)%argsAlign != 0 {
		args = append(args, 0)
	}
	for _, s := range slices.Concat(argv, env) {
		args = append(append(args, s...), 0)
	}
	return append(args, follows...)
}

// Titled writes title over args as libuv does for Node: the title, then NULs to
// the end of the arguments. A longer title runs on over the environment.
func Titled(args []byte, path string, argv []string, title string) []byte {
	return TitledTo(args, path, title, argsStart(path)+max(len(strings.Join(argv, "\x00"))+1, len(title)+1))
}

// TitledAhead writes title over everything ahead of the variable name.
func TitledAhead(args []byte, path, title, name string) []byte {
	return TitledTo(args, path, title, bytes.Index(args, []byte(name+"=")))
}

func TitledTo(args []byte, path, title string, end int) []byte {
	over := args[argsStart(path):end]
	clear(over)
	copy(over, title)
	return args
}

func argsStart(path string) int {
	start := 4 + len(path) + 1
	for (start-4)%argsAlign != 0 {
		start++
	}
	return start
}
