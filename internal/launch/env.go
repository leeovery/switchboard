package launch

import (
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/redact"
	"github.com/leeovery/switchboard/internal/router"
)

// startedEnv marks every claude switchboard starts, as "<pid>:<unix
// time>:<path>". The path is last because it can hold a colon. exec keeps the
// process id, so a switchboard that finds its own id in the mark was started by
// that claude, such as a wrapper script. It must look past that claude, or they
// start each other forever.
const startedEnv = "SWITCHBOARD_STARTED"

// Process ids are reused, and the mark lives on in whatever a session leaves
// running, such as a tmux server. A wrapper comes back within seconds.
const startedFor = 30 * time.Second

// StartedBy reports whether switchboard started the claude this environment
// came from, however long ago.
func StartedBy(getenv func(string) string) bool {
	return getenv(startedEnv) != ""
}

// setEnv records, query-encoded, what run set in a claude's environment and
// what it replaced, so a claude started inside the session without switchboard
// can have the user's own back. It also names the claude it was made for:
// anything started since inherits it, and may reuse that claude's process id.
const setEnv = "SWITCHBOARD_SET"

const (
	setKey    = "set:"
	hadKey    = "had:"
	headerKey = "header"
	claudeKey = "claude"
)

// PoolEnv tells the skill which pool the session is in. The session can change
// it, so the pool is read back from setEnv's mark instead.
const PoolEnv = "SWITCHBOARD_POOL"

const projectEnv = "SWITCHBOARD_PROJECT"

// The token isn't marked: everything the session runs can read the mark, and
// without run's value a token set since couldn't be told from run's.
var markedVars = []string{claude.BaseURLEnv, claude.HintHeadersEnv, PoolEnv, projectEnv}

// environ is "key=value" entries, as os.Environ gives them. No method changes
// it in place.
type environ []string

func (e environ) with(key, value string) environ {
	return append(e.without(key), key+"="+value)
}

func (e environ) without(keys ...string) environ {
	return slices.DeleteFunc(slices.Clone(e), func(variable string) bool {
		key, _, _ := strings.Cut(variable, "=")
		return slices.Contains(keys, key)
	})
}

func (e environ) get(key string) string {
	value, _ := e.lookup(key)
	return value
}

// A key set twice has its first value, as getenv reads it.
func (e environ) lookup(key string) (string, bool) {
	for _, variable := range e {
		if k, value, _ := strings.Cut(variable, "="); k == key {
			return value, true
		}
	}
	return "", false
}

// The request ledger keeps what these headers say. The user's own setting
// stands, except "", which Claude Code reads as unset.
func (e environ) hinting() environ {
	if e.get(claude.HintHeadersEnv) != "" {
		return e
	}
	return e.with(claude.HintHeadersEnv, "1")
}

func (e environ) startingAt(m startedMark) environ {
	return e.with(startedEnv, m.claude()+":"+m.path)
}

type startedMark struct {
	pid  int
	at   time.Time
	path string
}

func (m startedMark) claude() string {
	return strconv.Itoa(m.pid) + ":" + strconv.FormatInt(m.at.Unix(), 10)
}

func (e environ) started() (startedMark, bool) {
	id, rest, _ := strings.Cut(e.get(startedEnv), ":")
	at, path, _ := strings.Cut(rest, ":")
	pid, idErr := strconv.Atoi(id)
	unix, atErr := strconv.ParseInt(at, 10, 64)
	if idErr != nil || atErr != nil {
		return startedMark{}, false
	}
	return startedMark{pid: pid, at: time.Unix(unix, 0), path: path}, true
}

func (e environ) startedAt(pid int, now time.Time) string {
	m, ok := e.started()
	if !ok || m.pid != pid {
		return ""
	}
	if age := now.Sub(m.at); age < 0 || age > startedFor {
		return ""
	}
	return m.path
}

// Everything the session runs can read the mark, so a value holding a secret is
// left out. A variable that already had run's value is marked too, as the mark
// also says which router and pool the session has.
func (e environ) markedAgainst(own environ, m startedMark) environ {
	mark := url.Values{}
	for _, key := range markedVars {
		set, isSet := e.lookup(key)
		if !isSet || redact.HoldsToken(set) {
			continue
		}
		had, hadIt := own.lookup(key)
		mark.Set(setKey+key, set)
		if hadIt {
			keepHad(mark, key, had)
		}
	}
	ownLines := own.headerLines()
	for _, line := range e.headerLines() {
		if !slices.Contains(ownLines, line) && !redact.HoldsToken(line) {
			mark.Add(headerKey, line)
		}
	}
	if blank, isSet := own.lookup(claude.CustomHeadersEnv); isSet && len(ownLines) == 0 && mark.Has(headerKey) {
		keepHad(mark, claude.CustomHeadersEnv, blank)
	}
	if len(mark) == 0 {
		return e.without(setEnv)
	}
	mark.Set(claudeKey, m.claude())
	return e.with(setEnv, mark.Encode())
}

func (e environ) markedFor(m startedMark) bool {
	mark, ok := e.mark()
	return ok && mark.Get(claudeKey) == m.claude()
}

func keepHad(mark url.Values, key, had string) {
	if !redact.HoldsSecret(had) {
		mark.Set(hadKey+key, had)
	}
}

// A value changed since run set it is left alone: a script may have pointed
// claude at a gateway of its own.
func (e environ) unmarked() environ {
	if _, marked := e.lookup(setEnv); !marked {
		return e
	}
	env := e.without(setEnv)
	mark, ok := e.mark()
	if !ok {
		return env
	}
	for _, key := range markedVars {
		env = env.restored(key, mark)
	}
	return env.restoredHeaders(mark)
}

func (e environ) restoredHeaders(mark url.Values) environ {
	env := e.withoutHeaderLines(mark[headerKey])
	_, held := e.lookup(claude.CustomHeadersEnv)
	_, holds := env.lookup(claude.CustomHeadersEnv)
	if held && !holds && mark.Has(hadKey+claude.CustomHeadersEnv) {
		return env.with(claude.CustomHeadersEnv, mark.Get(hadKey+claude.CustomHeadersEnv))
	}
	return env
}

func (e environ) routedByRun() bool {
	mark, ok := e.mark()
	return ok && e.holdsWhatRunSet(claude.BaseURLEnv, mark)
}

func (e environ) runGave(key string) string {
	mark, ok := e.mark()
	if !ok {
		return ""
	}
	return mark.Get(setKey + key)
}

func (e environ) holdsWhatRunSet(key string, mark url.Values) bool {
	value, isSet := e.lookup(key)
	return isSet && mark.Has(setKey+key) && value == mark.Get(setKey+key)
}

func (e environ) mark() (url.Values, bool) {
	raw, marked := e.lookup(setEnv)
	if !marked {
		return nil, false
	}
	mark, err := url.ParseQuery(raw)
	return mark, err == nil
}

func (e environ) restored(key string, mark url.Values) environ {
	if !e.holdsWhatRunSet(key, mark) {
		return e
	}
	if mark.Has(hadKey + key) {
		return e.with(key, mark.Get(hadKey+key))
	}
	return e.without(key)
}

func (e environ) pinnedTo(account string) environ {
	return e.withHeader(router.PinHeader, account)
}

func (e environ) workingIn(dir, project string) environ {
	return e.withHeader(router.DirHeader, router.EncodeDir(dir)).withHeader(router.ProjectHeader, router.EncodeDir(project))
}

func (e environ) named(name string) environ {
	return e.withHeader(router.NameHeader, router.EncodeDir(name))
}

func (e environ) inPool(pool string) environ {
	return e.withHeader(router.PoolHeader, pool)
}

func (e environ) withOrUnset(key, value string) environ {
	if value == "" {
		return e.without(key)
	}
	return e.with(key, value)
}

// Any value the header already has goes, so nothing told for an outer session
// carries into this one. "" removes the header.
func (e environ) withHeader(key, value string) environ {
	lines := slices.DeleteFunc(e.headerLines(), func(line string) bool {
		name, _, _ := strings.Cut(line, ":")
		return strings.EqualFold(strings.TrimSpace(name), key)
	})
	if value != "" {
		lines = append(lines, key+": "+value)
	}
	return e.withHeaderLines(lines)
}

func (e environ) withoutHeaderLines(gone []string) environ {
	lines := e.headerLines()
	kept := slices.DeleteFunc(slices.Clone(lines), func(line string) bool {
		return slices.Contains(gone, line)
	})
	if len(kept) == len(lines) {
		return e
	}
	return e.withHeaderLines(kept)
}

func (e environ) headerLines() []string {
	var lines []string
	for line := range strings.Lines(e.get(claude.CustomHeadersEnv)) {
		line = strings.TrimRight(line, "\r\n")
		if strings.TrimSpace(line) != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

func (e environ) withHeaderLines(lines []string) environ {
	if len(lines) == 0 {
		return e.without(claude.CustomHeadersEnv)
	}
	return e.with(claude.CustomHeadersEnv, strings.Join(lines, "\n"))
}
