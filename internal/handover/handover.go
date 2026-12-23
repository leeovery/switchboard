// Package handover hands a process's listening sockets to the program it
// replaces itself with by exec. They stay open throughout, so a connection
// made meanwhile waits rather than being refused.
package handover

import (
	"errors"
	"fmt"
	"maps"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

// Variable's value is like "control=9,proxy=8". An upgrade has one version set
// it and the next read it, so its form can change only in ways the next can
// still read.
const Variable = "SWITCHBOARD_LISTENERS"

const firstFD = 3

type Held struct {
	files map[string]*os.File
}

// Hold duplicates each socket, so it outlives its listener's closing. It stops
// unix listeners removing their paths on Close, as the next program listens
// there.
func Hold(listeners map[string]net.Listener) (*Held, error) {
	h := &Held{files: make(map[string]*os.File, len(listeners))}
	for name, ln := range listeners {
		f, err := duplicate(ln)
		if err != nil {
			h.Close()
			return nil, fmt.Errorf("hold the %s listener: %w", name, err)
		}
		h.files[name] = f
	}
	for _, ln := range listeners {
		if u, ok := ln.(*net.UnixListener); ok {
			u.SetUnlinkOnClose(false)
		}
	}
	return h, nil
}

func duplicate(ln net.Listener) (*os.File, error) {
	socket, ok := ln.(interface{ File() (*os.File, error) })
	if !ok {
		return nil, fmt.Errorf("a %T can't be handed over", ln)
	}
	return socket.File()
}

// Exec returns only if exec does, closing the copies it made if that failed.
// Close closes the rest.
func (h *Held) Exec(exec func(path string, argv, env []string) error, path string, argv, env []string) error {
	// Descriptors that survive exec would also be inherited by a program started
	// meanwhile. ForkLock keeps any from starting.
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	handing, err := h.inheritable()
	if err != nil {
		return err
	}
	if err := exec(path, argv, handing.set(env)); err != nil {
		handing.close()
		return err
	}
	return nil
}

func (h *Held) inheritable() (handed, error) {
	handing := make(handed, len(h.files))
	for name, f := range h.files {
		fd, err := dupForExec(f)
		if err != nil {
			handing.close()
			return nil, fmt.Errorf("hand the %s listener over: %w", name, err)
		}
		handing[name] = fd
	}
	return handing, nil
}

func (h *Held) Close() {
	for _, f := range h.files {
		_ = f.Close()
	}
}

// Named returns "" if env hands over no listeners.
func Named(env []string) string {
	for _, variable := range env {
		if value, ok := strings.CutPrefix(variable, Variable+"="); ok {
			return value
		}
	}
	return ""
}

// A unix listener taken up removes its path on Close, as a fresh one does. A
// descriptor that isn't a listener is left open, as it may be anything, but
// marked to close on exec.
func Take(value string) (map[string]net.Listener, error) {
	named, err := parse(value)
	if err != nil {
		return nil, err
	}
	taken := make(map[string]net.Listener, len(named))
	var passed []error
	for _, name := range slices.Sorted(maps.Keys(named)) {
		ln, err := take(named[name])
		if err != nil {
			passed = append(passed, fmt.Errorf("%s=%d: %w", name, named[name], err))
			continue
		}
		taken[name] = ln
	}
	return taken, errors.Join(passed...)
}

func take(fd int) (net.Listener, error) {
	if err := listening(fd); err != nil {
		keepFromExec(fd)
		return nil, err
	}
	f := os.NewFile(uintptr(fd), "listener")
	defer func() { _ = f.Close() }()
	ln, err := net.FileListener(f)
	if err != nil {
		return nil, err
	}
	if u, ok := ln.(*net.UnixListener); ok {
		u.SetUnlinkOnClose(true)
	}
	return ln, nil
}

type handed map[string]int

func parse(value string) (handed, error) {
	named := make(handed)
	fds := make(map[int]bool)
	for pair := range strings.SplitSeq(value, ",") {
		name, fd, ok := parsePair(pair)
		_, again := named[name]
		if !ok || again || fds[fd] {
			return nil, fmt.Errorf("%s isn't listeners' names and descriptors, each given once, such as control=9,proxy=8: %q", Variable, value)
		}
		named[name], fds[fd] = fd, true
	}
	return named, nil
}

func parsePair(pair string) (name string, fd int, ok bool) {
	name, digits, found := strings.Cut(pair, "=")
	fd, err := strconv.Atoi(digits)
	ok = found && name != "" && !strings.ContainsFunc(name, notLower) &&
		err == nil && strconv.Itoa(fd) == digits && fd >= firstFD
	return name, fd, ok
}

func notLower(r rune) bool {
	return r < 'a' || r > 'z'
}

func (h handed) String() string {
	pairs := make([]string, 0, len(h))
	for _, name := range slices.Sorted(maps.Keys(h)) {
		pairs = append(pairs, name+"="+strconv.Itoa(h[name]))
	}
	return strings.Join(pairs, ",")
}

func (h handed) set(env []string) []string {
	return append(without(env), Variable+"="+h.String())
}

func without(env []string) []string {
	return slices.DeleteFunc(slices.Clone(env), func(variable string) bool {
		return strings.HasPrefix(variable, Variable+"=")
	})
}

func (h handed) close() {
	for _, fd := range h {
		closeFD(fd)
	}
}
