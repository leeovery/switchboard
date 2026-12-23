//go:build darwin

package router

import "golang.org/x/sys/unix"

// Locked in the Finder or by the system, it refuses a change to it, or to a
// file made in it, with EPERM.
func locked(path string) bool {
	var st unix.Stat_t
	return unix.Stat(path, &st) == nil && st.Flags&(unix.UF_IMMUTABLE|unix.SF_IMMUTABLE) != 0
}
