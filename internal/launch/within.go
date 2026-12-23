package launch

import (
	"time"

	"github.com/leeovery/switchboard/internal/config"
)

type Processes interface {
	Process(pid int) (Process, bool)
	// Environ returns switchboard's variables only, as any other can hold a
	// token.
	Environ(pid int) ([]string, bool)
}

// ProcessTable reads the system's processes, on macOS only.
type ProcessTable struct{}

// Process is a running process. Parent is a process id, and Owner the effective
// user's id.
type Process struct {
	Parent  int
	Started time.Time
	Owner   int
}

// The zero session is none.
type session struct {
	pid           int
	pool, project string
}

func (s session) attrs() []any {
	if s.pid == 0 {
		return nil
	}
	return []any{"within", s.pid}
}

type outerSessions struct {
	nearest, pooled session
}

// Sessions must be added nearest first.
func (o outerSessions) with(s session) outerSessions {
	if o.nearest.pid == 0 {
		o.nearest = s
	}
	if o.pooled.pid == 0 && s.pool != "" {
		o.pooled = s
	}
	return o
}

// A session started while the config had no pools can't place a launch among
// them.
func (o outerSessions) among(pools config.Pools) session {
	if len(pools) > 0 {
		return o.pooled
	}
	return o.nearest
}

// The mark gives whole seconds, so a claude can start up to a second after it
// says.
const markRounding = time.Second

// Deeper than any real tree. The process table changes as it's read, so the
// walk up it might otherwise never end.
const ancestorsMost = 64

// Only a session whose claude is still an ancestor counts, as its mark lives on
// in what it leaves running, such as a tmux server. A parent that started after
// its child is a later process that took its id.
func (l Launcher) findOuter() outerSessions {
	var outer outerSessions
	if l.Processes == nil {
		return outer
	}
	self, ok := l.Processes.Process(l.PID)
	child := self
	for range ancestorsMost {
		if !ok || child.Parent <= 1 || outer.pooled.pid != 0 {
			break
		}
		pid := child.Parent
		parent, running := l.Processes.Process(pid)
		if !running || parent.Started.After(child.Started) {
			break
		}
		if s, found := l.sessionOf(pid, parent, self.Owner); found {
			outer = outer.with(s)
		}
		child = parent
	}
	return outer
}

// Another user's process is never a session's claude, so a launch under sudo is
// placed by its folder. What p started with is tried first, as nothing the
// session runs can change it. A process can write over it, though, as Node's
// title does, so the inherited environment is tried next.
func (l Launcher) sessionOf(pid int, p Process, owner int) (session, bool) {
	if p.Owner != owner {
		return session{}, false
	}
	if s, found := l.ownSession(pid, p); found {
		return s, true
	}
	return sessionIn(environ(l.Environ), pid, p)
}

func (l Launcher) ownSession(pid int, p Process) (session, bool) {
	own, read := l.Processes.Environ(pid)
	if !read {
		return session{}, false
	}
	return sessionIn(environ(own), pid, p)
}

// Process ids are reused, and env may be inherited from another claude, so both
// marks must name the same one, by p's id and a second p had started by. The
// pool and project are read from the mark, as the session can change the
// variables.
func sessionIn(env environ, pid int, p Process) (session, bool) {
	m, marked := env.started()
	if !marked || m.pid != pid || p.Started.After(m.at.Add(markRounding)) || !env.markedFor(m) {
		return session{}, false
	}
	s := session{pid: pid, pool: env.runGave(PoolEnv), project: env.runGave(projectEnv)}
	return s, s.pool != "" || s.project != ""
}

func (l Launcher) outerPool(pools config.Pools) (session, config.Pool, bool) {
	s := l.outer.among(pools)
	if s.pool == "" {
		return session{}, config.Pool{}, false
	}
	p, ok := pools.ByID(s.pool)
	return s, p, ok
}
