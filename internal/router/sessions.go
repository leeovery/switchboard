package router

import (
	"cmp"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/leeovery/switchboard/internal/status"
)

const forgetAfter = 7 * 24 * time.Hour

// Each pool's work is its own, and a prompt cache is a model's.
type key struct {
	session string
	pool    string
	model   string
}

// r's Pool must be the pool a choice found it in, not the one its header names.
func (r Request) key() key {
	return key{session: r.Session, pool: r.Pool, model: r.Model}
}

func (k key) in() sessionIn {
	return sessionIn{session: k.session, pool: k.pool}
}

// A session can be in two pools at once: resumed in another pool's directory
// while its first process runs on.
type sessionIn struct {
	session string
	pool    string
}

type assignment struct {
	Account string `json:"account"`
	// The session's own pin when it was last routed, "" if it had none.
	Pin string `json:"pin,omitempty"`
	// From the last request to name one, in the form the request ledger gives
	// it. "" if none has.
	Dir     string `json:"dir,omitempty"`
	Project string `json:"project,omitempty"`
	Name    string `json:"name,omitempty"`
	// "" in a config from before pools. One the state file kept from then
	// counts as the first pool, until rehome gives it that.
	Pool   string `json:"pool,omitempty"`
	Reason string `json:"reason"`
	// When the session came to this account. Staying there doesn't change it.
	AssignedAt time.Time `json:"assigned_at"`
	LastSeen   time.Time `json:"last_seen"`
	// The id of the request last noted on it, "" if it's from the state file.
	by string
}

// A pin set since the session was last routed is the user's say, so it isn't one
// the session has left.
func (a assignment) leftPin(pin string, pinnedAt time.Time) bool {
	return pin != "" && a.Pin == pin && a.Account != pin && a.LastSeen.After(pinnedAt)
}

func (a assignment) warm(now time.Time) bool {
	return now.Sub(a.LastSeen) <= cacheLife
}

func (a assignment) dirAfter(req Request) string {
	return cmp.Or(req.Dir, a.Dir)
}

// A project is always that of the directory named with it, so a request that
// names a directory but no project clears it.
func (a assignment) projectAfter(req Request) string {
	if req.Dir == "" && req.Project == "" {
		return a.Project
	}
	return req.Project
}

// A session resumed outside every terminal session then has no name.
func (a assignment) nameAfter(req Request) string {
	if req.Dir == "" && req.Project == "" && req.Name == "" {
		return a.Name
	}
	return req.Name
}

func (a assignment) forgotten(now time.Time) bool {
	return now.Sub(a.LastSeen) >= forgetAfter
}

// However it has been used since.
func (a assignment) same(b assignment) bool {
	return a.Account == b.Account && a.AssignedAt.Equal(b.AssignedAt)
}

func (a assignment) usedAgain(b assignment) bool {
	return a.same(b) && a.Pin == b.Pin && a.Dir == b.Dir && a.Project == b.Project && a.Name == b.Name && a.Pool == b.Pool && a.Reason == b.Reason
}

func (a assignment) inUTC() assignment {
	a.AssignedAt, a.LastSeen = a.AssignedAt.UTC(), a.LastSeen.UTC()
	return a
}

type entry struct {
	model string
	assignment
}

func (e entry) export() status.Assignment {
	return status.Assignment{
		Model:       e.model,
		Account:     e.Account,
		Dir:         e.Dir,
		Project:     e.Project,
		SessionName: e.Name,
		Pinned:      e.Pin != "" && e.Pin == e.Account,
		Reason:      e.Reason,
		AssignedAt:  e.AssignedAt,
		LastSeen:    e.LastSeen,
	}
}

// Overrides the pin the session was launched with. Account is "" if the pin was
// cleared, so the session has none.
type ownPin struct {
	Account string    `json:"account"`
	Since   time.Time `json:"since"`
}

type found struct {
	current  assignment
	assigned bool
	own      ownPin
	given    bool
	pins     pins
}

// The time is zero for the pin the session was launched with.
func (f found) pin(launched string) (string, time.Time) {
	if f.given {
		return f.own.Account, f.own.Since
	}
	return launched, time.Time{}
}

func (f found) situation(req Request, now time.Time, accounts view) situation {
	on := situation{req: req, now: now, current: f.current, assigned: f.assigned, pin: f.pins[accounts.pool], accounts: accounts}
	on.req.Pool = accounts.pool
	on.req.Pin, on.pinnedAt, on.unpooled = f.pinIn(req.Pin, accounts)
	return on
}

// A pin outside the pool is no pin for the request, and doesn't override the
// one the session was launched with. unpooled is its account.
func (f found) pinIn(launched string, accounts view) (pin string, since time.Time, unpooled string) {
	pin, since = f.pin(launched)
	switch {
	case pin == "" || accounts.pooled(pin):
		return pin, since, ""
	case f.given && accounts.pooled(launched):
		return launched, time.Time{}, pin
	}
	return "", time.Time{}, pin
}

// It's safe for concurrent use.
type sessions struct {
	now func() time.Time
	// Both are called with s.mu held, so they mustn't block or call s. A change
	// that's only an assignment used again calls usedAgain, as the file keeps
	// those less often.
	changed, usedAgain func()
	bound              func(model string) bool

	mu          sync.Mutex
	assignments map[key]assignment
	// Each assignment as it stood before the last request noted on it, for
	// forget to put back. Missing if there was none.
	before map[key]assignment
	// New assignments with no request answered yet, so not told of as started.
	unstarted map[key]bool
	own       map[sessionIn]ownPin
	pins      pins
}

func newSessions(now func() time.Time, changed, usedAgain func()) *sessions {
	return &sessions{
		now:         now,
		changed:     changed,
		usedAgain:   usedAgain,
		bound:       func(string) bool { return false },
		assignments: make(map[key]assignment),
		before:      make(map[key]assignment),
		unstarted:   make(map[key]bool),
		own:         make(map[sessionIn]ownPin),
	}
}

func (s *sessions) lookup(k key) found {
	s.mu.Lock()
	defer s.mu.Unlock()
	current, assigned := s.assignments[k]
	own, given := s.own[k.in()]
	return found{current: current, assigned: assigned, own: own, given: given, pins: s.pins}
}

// If another request of the session has moved it since the choice was made,
// that newer assignment stands and it reports false. was is the assignment the
// choice saw, and the one returned is what it found.
func (s *sessions) remember(req Request, was assignment, d decision, now time.Time) (assignment, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := req.key()
	found, had := s.assignments[k]
	if !found.same(was) {
		return found, false
	}
	if !had || found.by != req.ID {
		s.noteBefore(k, found, had)
	}
	if !had {
		s.unstarted[k] = true
	}
	a := found
	if a.Account != d.account {
		a.Account, a.AssignedAt = d.account, now
	}
	if !d.sticky {
		a.Reason = d.reason
	}
	a.Pin, a.Pool, a.LastSeen, a.by = req.Pin, req.Pool, now, req.ID
	a.Dir, a.Project, a.Name = a.dirAfter(req), a.projectAfter(req), a.nameAfter(req)
	s.assignments[k] = a.inUTC()
	if a.usedAgain(found) {
		s.usedAgain()
	} else {
		s.changed()
	}
	return found, true
}

// s.mu must be held.
func (s *sessions) noteBefore(k key, found assignment, had bool) {
	if had {
		s.before[k] = found
		return
	}
	delete(s.before, k)
}

// Nothing changes if a later request has been noted on the assignment, even one
// that only stayed on it.
func (s *sessions) forget(req Request) (left, back assignment, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := req.key()
	left, ok = s.assignments[k]
	if !ok || left.by != req.ID {
		return assignment{}, assignment{}, false
	}
	back, had := s.before[k]
	delete(s.before, k)
	if had {
		s.assignments[k] = back
	} else {
		delete(s.assignments, k)
		delete(s.unstarted, k)
	}
	s.changed()
	return left, back, true
}

// Reports true only once for each assignment.
func (s *sessions) started(k key) (assignment, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.assignments[k]
	if !ok || !s.unstarted[k] {
		return assignment{}, false
	}
	delete(s.unstarted, k)
	return a, true
}

func (s *sessions) onAccount(k key, id string, now time.Time) time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.assignments[k]
	if !ok || a.Account != id {
		return 0
	}
	return now.Sub(a.AssignedAt)
}

func (s *sessions) pinsNow() pins {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pins
}

func (s *sessions) setPin(rd poolRead, pin status.Pin, force bool) (cleared int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pins = s.pins.with(rd.pool, pin)
	if force {
		cleared = s.clearOwn(rd.routes)
	}
	s.changed()
	return cleared
}

func (s *sessions) unpin(rd poolRead, force bool) (was status.Pin, cleared int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pins, was = s.pins.without(rd.pool)
	if force {
		cleared = s.clearOwn(rd.routes)
	}
	if !was.IsZero() || cleared > 0 {
		s.changed()
	}
	return was, cleared
}

func (s *sessions) fit(t *poolTable) (pins, []gonePin) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next, gone, changed := s.pins.fitted(t)
	if changed {
		s.pins = next
		s.changed()
	}
	return s.pins, gone
}

func (s *sessions) poolOf(id string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	last, seen := s.lastUsed(ofSession(id))
	return last.Pool, seen
}

func (s *sessions) routedIn(in sessionIn) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.seenIn(in)
}

func (s *sessions) runsIn(in sessionIn, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	last, seen := s.lastUsed(in.holds)
	return seen && last.warm(now)
}

// "" as account clears the session's pin in that pool, even the one it was
// launched with. It reports false for a session never seen there.
func (s *sessions) pinSession(in sessionIn, account string) (was string, seen bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	last, seen := s.lastUsed(in.holds)
	if !seen {
		return "", false
	}
	was, _ = s.pinOf(in, last)
	s.own[in] = ownPin{Account: account, Since: s.now().UTC()}
	s.changed()
	return was, true
}

type listed struct {
	pool string
	status.Session
}

func (s *sessions) session(id string, in func(pool string) bool) (listed, bool) {
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	for at, entries := range s.latestIn(in) {
		if at.session == id {
			return s.report(at, entries, now), true
		}
	}
	return listed{}, false
}

func (s *sessions) running(now time.Time, in func(pool string) bool) []listed {
	s.mu.Lock()
	defer s.mu.Unlock()
	running := []listed{}
	for at, entries := range s.latestIn(in) {
		if entries[0].warm(now) {
			running = append(running, s.report(at, entries, now))
		}
	}
	slices.SortFunc(running, func(a, b listed) int { return status.SeenLastFirst(a.Session, b.Session) })
	return running
}

// A session counts once in all, even if its models went to two accounts or it's
// in two pools.
func (s *sessions) active(now time.Time, in func(pool string) bool) (byAccount map[string]int, all int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	on := make(map[string]map[string]bool)
	anywhere := make(map[string]bool)
	for k, a := range s.assignments {
		if !a.warm(now) || !in(a.Pool) {
			continue
		}
		if on[a.Account] == nil {
			on[a.Account] = make(map[string]bool)
		}
		on[a.Account][k.session] = true
		anywhere[k.session] = true
	}
	byAccount = make(map[string]int, len(on))
	for account, sessions := range on {
		byAccount[account] = len(sessions)
	}
	return byAccount, len(anywhere)
}

func (s *sessions) prune(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	held := len(s.assignments)
	maps.DeleteFunc(s.assignments, func(_ key, a assignment) bool { return a.forgotten(now) })
	maps.DeleteFunc(s.before, func(k key, _ assignment) bool {
		_, assigned := s.assignments[k]
		return !assigned
	})
	maps.DeleteFunc(s.unstarted, func(k key, _ bool) bool {
		_, assigned := s.assignments[k]
		return !assigned
	})
	if forgotten := held - len(s.assignments); forgotten > 0 {
		logger.Debug("forgot sessions unused for a week", "assignments", forgotten)
		maps.DeleteFunc(s.own, func(in sessionIn, _ ownPin) bool { return !s.seenIn(in) })
		s.changed()
	}
}

func (s *sessions) pooled(first string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.rehome(first) {
		s.changed()
	}
}

// A request naming no pool is now in the first, so what was kept from before
// pools moves there. If it's there already, the later one stands. s.mu must be
// held.
func (s *sessions) rehome(first string) (changed bool) {
	if first == "" {
		return false
	}
	for k, a := range s.assignments {
		if k.pool != "" {
			continue
		}
		to := key{session: k.session, pool: first, model: k.model}
		if held, ok := s.assignments[to]; !ok || held.LastSeen.Before(a.LastSeen) {
			s.moveAssignment(k, to)
		} else {
			s.dropAssignment(k)
		}
		changed = true
	}
	for in, own := range s.own {
		if in.pool != "" {
			continue
		}
		delete(s.own, in)
		to := sessionIn{session: in.session, pool: first}
		if held, ok := s.own[to]; !ok || held.Since.Before(own.Since) {
			s.own[to] = own
		}
		changed = true
	}
	return changed
}

// s.mu must be held.
func (s *sessions) moveAssignment(from, to key) {
	a := s.assignments[from]
	a.Pool = to.pool
	s.assignments[to] = a
	delete(s.before, to)
	if b, had := s.before[from]; had {
		b.Pool = to.pool
		s.before[to] = b
	}
	delete(s.unstarted, to)
	if s.unstarted[from] {
		s.unstarted[to] = true
	}
	s.dropAssignment(from)
}

// s.mu must be held.
func (s *sessions) dropAssignment(k key) {
	delete(s.assignments, k)
	delete(s.before, k)
	delete(s.unstarted, k)
}

// The one used last comes first. s.mu must be held.
func (s *sessions) entries() map[sessionIn][]entry {
	bySession := make(map[sessionIn][]entry)
	for k, a := range s.assignments {
		bySession[k.in()] = append(bySession[k.in()], entry{model: k.model, assignment: a})
	}
	for _, entries := range bySession {
		slices.SortFunc(entries, byUse)
	}
	return bySession
}

// Only the pool each session was last routed in, of those in holds. s.mu must
// be held.
func (s *sessions) latestIn(in func(pool string) bool) map[sessionIn][]entry {
	every := s.entries()
	latest := make(map[string]sessionIn)
	for at, entries := range every {
		was, ok := latest[at.session]
		if in(at.pool) && (!ok || byUse(entries[0], every[was][0]) < 0) {
			latest[at.session] = at
		}
	}
	held := make(map[sessionIn][]entry, len(latest))
	for _, at := range latest {
		held[at] = every[at]
	}
	return held
}

// s.mu must be held.
func (s *sessions) lastUsed(of func(k key) bool) (assignment, bool) {
	var last entry
	seen := false
	for k, a := range s.assignments {
		if e := (entry{model: k.model, assignment: a}); of(k) && (!seen || byUse(e, last) < 0) {
			last, seen = e, true
		}
	}
	return last.assignment, seen
}

func (in sessionIn) holds(k key) bool {
	return k.in() == in
}

func ofSession(id string) func(k key) bool {
	return func(k key) bool { return k.session == id }
}

// From the assignment used last that names a directory, as the dashboard reads
// it off the session's listing.
func (s *sessions) placeIn(in sessionIn) (dir, project string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var last entry
	for k, a := range s.assignments {
		if e := (entry{model: k.model, assignment: a}); in.holds(k) && a.Dir != "" && (last.Dir == "" || byUse(e, last) < 0) {
			last = e
		}
	}
	return last.Dir, last.Project
}

func byUse(a, b entry) int {
	return cmp.Or(b.LastSeen.Compare(a.LastSeen), cmp.Compare(a.model, b.model), cmp.Compare(a.Pool, b.Pool))
}

// entries must have the one used last first. s.mu must be held.
func (s *sessions) report(in sessionIn, entries []entry, now time.Time) listed {
	pin, pinnedAt := s.pinOf(in, entries[0].assignment)
	assignments := make([]status.Assignment, len(entries))
	for i, e := range entries {
		assignments[i] = e.export()
		if pin != "" {
			assignments[i].PinnedAt = pinnedAt
		}
		assignments[i].Yielded = e.yielded(pin, pinnedAt, now, s.bound(e.model))
	}
	return listed{pool: in.pool, ID: in.session, Pin: pin, Assignments: assignments}
}

// As situation.yielded, but told between requests, so with none to say whether
// the session has compacted, and whether or not its account has room.
func (e entry) yielded(pin string, pinnedAt, now time.Time, bound bool) bool {
	return e.leftPin(pin, pinnedAt) && (e.warm(now) || bound)
}

// The time is zero for the pin the session was launched with. s.mu must be
// held.
func (s *sessions) pinOf(in sessionIn, last assignment) (string, time.Time) {
	if own, given := s.own[in]; given {
		return own.Account, own.Since
	}
	return last.Pin, time.Time{}
}

// The pin a session was launched with goes too: its requests still carry it,
// but the cleared one overrides it. s.mu must be held.
func (s *sessions) clearOwn(in func(pool string) bool) int {
	cleared := ownPin{Since: s.now().UTC()}
	n := 0
	for at, entries := range s.entries() {
		if pin, _ := s.pinOf(at, entries[0].assignment); pin != "" && in(at.pool) {
			s.own[at] = cleared
			n++
		}
	}
	return n
}

// s.mu must be held.
func (s *sessions) seenIn(in sessionIn) bool {
	for k := range s.assignments {
		if in.holds(k) {
			return true
		}
	}
	return false
}

func (s *sessions) saved() savedSessions {
	s.mu.Lock()
	defer s.mu.Unlock()
	pooled := maps.Clone(s.pins)
	delete(pooled, "")
	saved := savedSessions{
		Pin:      s.pins[""],
		Pins:     pooled,
		Sessions: make([]savedAssignment, 0, len(s.assignments)),
	}
	for k, a := range s.assignments {
		saved.Sessions = append(saved.Sessions, savedAssignment{Session: k.session, Model: k.model, assignment: a})
	}
	// A router from before pools keeps the last it reads of a session's
	// assignments for a model, so the one used last comes last.
	slices.SortFunc(saved.Sessions, func(a, b savedAssignment) int {
		return cmp.Or(cmp.Compare(a.Session, b.Session), cmp.Compare(a.Model, b.Model), a.LastSeen.Compare(b.LastSeen), cmp.Compare(a.Pool, b.Pool))
	})
	saved.SessionPins, saved.SessionPinsApart = s.savedOwnPins()
	return saved
}

// A router from before pools reads only the first map, so each session's pin in
// the pool it used last goes there, and the rest go apart. s.mu must be held.
func (s *sessions) savedOwnPins() (map[string]savedPin, []savedPinApart) {
	seen := make(map[sessionIn]time.Time, len(s.own))
	for in := range s.own {
		last, _ := s.lastUsed(in.holds)
		seen[in] = last.LastSeen
	}
	ins := slices.SortedFunc(maps.Keys(s.own), func(a, b sessionIn) int {
		return cmp.Or(cmp.Compare(a.session, b.session), seen[b].Compare(seen[a]), cmp.Compare(a.pool, b.pool))
	})
	byID := make(map[string]savedPin, len(ins))
	var apart []savedPinApart
	for _, in := range ins {
		pin := savedPin{ownPin: s.own[in], Pool: in.pool}
		if _, kept := byID[in.session]; kept {
			apart = append(apart, savedPinApart{Session: in.session, savedPin: pin})
			continue
		}
		byID[in.session] = pin
	}
	return byID, apart
}

// Whatever names an account no longer configured is dropped. One without a
// usable token is kept, as its token file may have been caught mid-write. It
// reports whether anything changed, and returns the pools' pins dropped whole.
func (s *sessions) recall(saved savedSessions, accounts accounts, now time.Time, t *poolTable) (bool, []gonePin) {
	s.mu.Lock()
	defer s.mu.Unlock()
	assignments := s.recallAssignments(saved.Sessions, accounts, now)
	ownPins := s.recallOwnPins(saved, accounts)
	rehomed := s.rehome(t.of(""))
	pins, gone := s.recallPins(saved, accounts, t)
	return assignments || ownPins || rehomed || pins, gone
}

// s.mu must be held.
func (s *sessions) recallAssignments(saved []savedAssignment, accounts accounts, now time.Time) (dropped bool) {
	for _, a := range saved {
		if a.Session == "" || a.forgotten(now) || !accounts.includes(a.Account) {
			dropped = true
			continue
		}
		s.assignments[key{session: a.Session, pool: a.Pool, model: a.Model}] = a.inUTC()
	}
	return dropped
}

// s.mu must be held.
func (s *sessions) recallOwnPins(saved savedSessions, accounts accounts) (dropped bool) {
	for id, pin := range saved.SessionPins {
		dropped = !s.recallOwnPin(id, pin, accounts) || dropped
	}
	for _, pin := range saved.SessionPinsApart {
		dropped = !s.recallOwnPin(pin.Session, pin.savedPin, accounts) || dropped
	}
	return dropped
}

// A pin saved without a pool, by a router from before pools, is in the pool the
// session used last. It reports false if the pin was dropped. s.mu must be
// held.
func (s *sessions) recallOwnPin(id string, pin savedPin, accounts accounts) bool {
	in := sessionIn{session: id, pool: pin.Pool}
	if in.pool == "" {
		last, _ := s.lastUsed(ofSession(id))
		in.pool = last.Pool
	}
	switch {
	case !s.seenIn(in):
		return false
	case pin.Account != "" && !accounts.includes(pin.Account):
		logger.Warn("session's pin dropped: its account is no longer configured", "session", status.ShortID(id), "account", pin.Account)
		return false
	}
	s.own[in] = pin.ownPin
	return true
}

// gone leaves out the one pin of a config from before pools, which has no pool
// to tell of. s.mu must be held.
func (s *sessions) recallPins(saved savedSessions, accounts accounts, t *poolTable) (changed bool, gone []gonePin) {
	everyPin := saved.everyPin()
	kept := make(pins)
	for _, pool := range slices.Sorted(maps.Keys(everyPin)) {
		pin, left := recalledPin(everyPin[pool], accounts)
		changed = changed || left
		switch {
		case !pin.IsZero():
			kept[pool] = pin
		case pool != "":
			gone = append(gone, gonePin{pool: pool, pin: everyPin[pool]})
		}
	}
	fitted, refit, refitted := kept.fitted(t)
	s.pins = fitted
	return changed || refitted, append(gone, refit...)
}

func recalledPin(saved status.Pin, accounts accounts) (status.Pin, bool) {
	kept := accounts.only(saved.Accounts).configured().IDs()
	left := except(saved.Accounts, kept)
	for _, id := range left {
		logger.Warn("dropped from the pin: the account is no longer configured", "account", id)
	}
	saved.Accounts = kept
	return saved, len(left) > 0
}
