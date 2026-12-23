// Package logs is switchboard's logging: the one place that decides where records go and what
// they must never show. A package logs through For, and records go nowhere until Init.
package logs

import (
	"cmp"
	"context"
	"io"
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"time"
)

type Role string

const (
	RoleRouter Role = "router"
	RoleCLI    Role = "cli"
)

func (r Role) Path(dir string) string {
	return filepath.Join(dir, string(r)+".log")
}

// A statusline can run a command every few seconds, so CLI commands note start and exit at debug.
func (r Role) noteLevel() slog.Level {
	if r == RoleRouter {
		return slog.LevelInfo
	}
	return slog.LevelDebug
}

func Dir(stateDir string) string {
	return filepath.Join(stateDir, "logs")
}

type Options struct {
	// Without an absolute Dir, records go to no file.
	Dir string
	// Empty means RoleCLI.
	Role Role
	// Nil means the level SWITCHBOARD_LOG_LEVEL names, else info.
	Level  slog.Leveler
	Getenv func(key string) string
	// Mirror, if set, gets every record too, even when the file can't be written.
	Mirror     io.Writer
	MirrorOnly bool
	// Command is the command path, never the arguments: run passes Claude Code's through, and they
	// can hold a prompt.
	Version string
	Command string
}

// Several processes can share a file.
var pid = os.Getpid()

var current atomic.Pointer[session]

var (
	process = For("process")
	logger  = For("logs")
	// The standard log package gets net/http's HTTP/2 debugging, which prints every request's headers.
	standard = For("stdlog")
)

type session struct {
	handler slog.Handler
	role    Role
	started time.Time
	// file is nil when it couldn't be opened.
	file *logFile
}

func (s *session) close() {
	if s.file != nil {
		_ = s.file.Close()
	}
}

// For may be called before Init: a record goes where logging sends it when it's logged.
func For(component string) *slog.Logger {
	return slog.New(forwarder{}).With("component", component, "pid", pid)
}

func StdLogger(component string, level slog.Level) *log.Logger {
	return slog.NewLogLogger(For(component).Handler(), level)
}

// Init never fails: if the file can't be opened, records go only to the mirror. Another Init
// replaces this one without noting an exit.
func Init(opts Options) {
	role, unknown, err := open(opts, time.Now())
	noteStart(role, opts)
	if unknown != "" {
		logger.Warn("unknown "+levelVariable+"; logging at info", "value", unknown)
	}
	if err != nil {
		logger.Warn("can't write the log file", "error", err)
	}
}

// Reopen is for a process that Close readied to be replaced, as by syscall.Exec, and wasn't. The
// log notes why, and the exit counts from the first start.
func Reopen(opts Options, why string) {
	started := time.Now()
	if c := closed.Load(); c != nil {
		started = c.started
	}
	role, _, _ := open(opts, started)
	process.Log(context.Background(), role.noteLevel(), why)
	noteStart(role, opts)
}

var closed atomic.Pointer[session]

func open(opts Options, started time.Time) (Role, string, error) {
	role := cmp.Or(opts.Role, RoleCLI)
	level, unknown := opts.level()
	file, err := opts.file(role)
	s := &session{handler: newHandler(output(file, opts.Mirror), level), role: role, started: started, file: file}
	if old := current.Swap(s); old != nil {
		old.close()
	}
	slog.SetDefault(standard)
	return role, unknown, err
}

func noteStart(role Role, opts Options) {
	process.Log(context.Background(), role.noteLevel(), "start",
		"role", string(role), "version", opts.Version, "command", opts.Command)
}

func Close(status int) {
	s := current.Load()
	if s == nil {
		return
	}
	process.Log(context.Background(), s.role.noteLevel(), "exit",
		"status", status, "duration", time.Since(s.started).Round(time.Millisecond))
	if current.CompareAndSwap(s, nil) {
		closed.Store(s)
		s.close()
	}
}

func (o Options) file(role Role) (*logFile, error) {
	if o.MirrorOnly {
		return nil, nil
	}
	return openFile(o.Dir, role)
}

func output(file *logFile, mirror io.Writer) io.Writer {
	switch {
	case file != nil && mirror != nil:
		return tee{file, mirror}
	case file != nil:
		return file
	default:
		return mirror
	}
}

// A logger is made before any session, so what it's derived with is replayed onto the session's
// handler at every record.
type forwarder struct {
	derive []func(slog.Handler) slog.Handler
}

func (f forwarder) Enabled(ctx context.Context, level slog.Level) bool {
	s := current.Load()
	return s != nil && s.handler.Enabled(ctx, level)
}

func (f forwarder) Handle(ctx context.Context, r slog.Record) error {
	s := current.Load()
	if s == nil {
		return nil
	}
	h := s.handler
	for _, step := range f.derive {
		h = step(h)
	}
	return h.Handle(ctx, r)
}

func (f forwarder) WithAttrs(attrs []slog.Attr) slog.Handler {
	return f.then(func(h slog.Handler) slog.Handler { return h.WithAttrs(attrs) })
}

func (f forwarder) WithGroup(name string) slog.Handler {
	return f.then(func(h slog.Handler) slog.Handler { return h.WithGroup(name) })
}

func (f forwarder) then(step func(slog.Handler) slog.Handler) forwarder {
	return forwarder{derive: append(slices.Clip(f.derive), step)}
}
