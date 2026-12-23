// Package filestate tells whether a file has changed: which file it is, its
// links followed, and when it last changed.
package filestate

import (
	"io/fs"
	"os"
)

// The zero State is a file that isn't there.
type State struct {
	info fs.FileInfo
}

func Of(path string) State {
	info, err := os.Stat(path)
	if err != nil {
		return State{}
	}
	return State{info: info}
}

func Info(info fs.FileInfo) State {
	return State{info: info}
}

func (s State) There() bool {
	return s.info != nil
}

// A path that leads nowhere hasn't moved: it may for a moment while an upgrade
// moves a link, or an editor saves.
func (s State) MovedTo(t State) bool {
	return t.There() && !t.Same(s)
}

func (s State) Same(t State) bool {
	if !s.There() || !t.There() {
		return s.There() == t.There()
	}
	return os.SameFile(s.info, t.info) && s.info.ModTime().Equal(t.info.ModTime())
}
