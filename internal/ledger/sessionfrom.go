package ledger

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
)

// A session as of the start of a day, to be folded into its state. Base is nil if it rests on none.
// Parts, oldest first, are the parts behind Base, given only if asked for by RestOnPage or
// RestToFold. Lines are those after Base, oldest first, and all of them if it's nil. restsOn is nil
// if a state folded from it mustn't be kept.
type SessionFrom struct {
	Base    *SessionBase
	Parts   []SessionPart
	Lines   []Line
	restsOn map[string]int
}

type Rest int

const (
	// The newest state that stands.
	RestOnState Rest = iota
	// On nothing: every line is read.
	RestWhole
	// The newest state whose whole chain of parts reads, the chain given with its times.
	RestOnPage
	// As RestOnPage, without the parts' times, which a fold doesn't need.
	RestToFold
)

func (r Rest) String() string {
	switch r {
	case RestOnState:
		return "on its state"
	case RestWhole:
		return "whole"
	case RestOnPage:
		return "on its page"
	case RestToFold:
		return "to fold"
	}
	return fmt.Sprintf("Rest(%d)", int(r))
}

func (r Rest) paged() bool {
	return r == RestOnPage || r == RestToFold
}

// Date is the day whose digest and parts file hold it. Times is nil unless asked for by RestOnPage,
// or if the part has none.
type SessionPart struct {
	Date  string
	Part  json.RawMessage
	Times json.RawMessage
}

// For tests and a ledger with no digest: each is read whole.
func SessionsWhole(lines map[string][]Line) map[string]SessionFrom {
	sessions := make(map[string]SessionFrom, len(lines))
	for id, held := range lines {
		sessions[id] = SessionFrom{Lines: held}
	}
	return sessions
}

type SessionBase struct {
	Date string
	DigestEntry
}

// The router's writer and a reader each look in their own way, but must judge alike. naming also
// gives sessions a day might name.
type daysLook interface {
	naming(date string, wanted map[string]bool) map[string]bool
	kept(date string) (lines int, known bool)
	digest(date string) (Digest, bool)
	head(date string) (DigestHead, bool)
}

func (f *Follower) lookup(in RoutedIn) *sessionsLookup {
	l := newSessionsLookup(f.days, followerLook{f: f})
	l.in = in
	return l
}

// Each method takes f.mu, so the caller mustn't hold it.
type followerLook struct {
	f *Follower
}

func (l followerLook) digest(date string) (Digest, bool) {
	digest, err := l.f.days.digest(date, l.f.body)
	return digest, err == nil
}

func (l followerLook) head(date string) (DigestHead, bool) {
	l.f.mu.Lock()
	defer l.f.mu.Unlock()
	return l.f.digestHead(date)
}

func (l followerLook) naming(date string, wanted map[string]bool) map[string]bool {
	l.f.mu.Lock()
	defer l.f.mu.Unlock()
	return l.f.naming(date, wanted)
}

// 0 for a day with no files. false if its summary counts more lines than its files hold, as after
// damage: a state folded from them holds more than a read would now.
func (l followerLook) kept(date string) (int, bool) {
	l.f.mu.Lock()
	defer l.f.mu.Unlock()
	d := l.f.follow(date)
	switch {
	case d.look.err != nil:
		return 0, false
	case d.look.none:
		return 0, true
	case d.exact:
		return d.held.Lines, true
	}
	return 0, false
}

// It's for one pass: each day is found once.
type writerLook struct {
	days   days
	body   int
	looked map[string]writtenDay
	find   func(date string) writtenDay
}

// false too if the parts file isn't the size the head records: the day is then built again. Parts
// rewritten at the same size fail their CRC instead.
func (l writerLook) digest(date string) (Digest, bool) {
	digest, err := l.days.digest(date, l.body)
	return digest, err == nil && l.days.partsHeld(date, digest.Head.PartsSize)
}

func (l writerLook) head(date string) (DigestHead, bool) {
	head, err := l.days.digestHead(date, l.body)
	return head, err == nil
}

func (l writerLook) naming(date string, wanted map[string]bool) map[string]bool {
	return l.day(date).naming(wanted)
}

func (l writerLook) kept(date string) (int, bool) {
	return l.day(date).kept()
}

func (l writerLook) day(date string) writtenDay {
	day, looked := l.looked[date]
	if !looked {
		day = l.find(date)
		l.looked[date] = day
	}
	return day
}

// every means it might name any session. It's held for the router's life, so it holds no more of
// the summary.
type writtenDay struct {
	look  look
	ids   []string
	every bool
	lines int
	known bool
}

// A day with files but no summary that stands might name any session: only a read of its lines
// would tell.
func (d days) written(date string, l look) writtenDay {
	day := writtenDay{look: l, every: !l.none, known: l.none}
	held, err := d.held(date)
	if err != nil {
		return day
	}
	stands, exact := l.none, false
	if l.err == nil && !l.none {
		s, e, err := d.counting(held.Summary, l.files)
		stands, exact = err == nil && s, err == nil && e
	}
	if stands {
		day.ids, day.every = held.named()
	}
	if exact {
		day.lines, day.known = held.Lines, true
	}
	return day
}

func (w writtenDay) named() (ids []string, every bool) {
	return w.ids, w.every
}

func (w writtenDay) naming(wanted map[string]bool) map[string]bool {
	return namingAmong(wanted, w.ids, w.every)
}

func (w writtenDay) kept() (int, bool) {
	return w.lines, w.known
}

// It holds what it finds, so each day is looked at once, and each digest, head and part read once.
// broken are the states with no whole chain of parts. in is nil for every pool. judged and reading
// are for tests, nil otherwise.
type sessionsLookup struct {
	days    days
	look    daysLook
	in      RoutedIn
	kept    map[string]keptLines
	digests map[string]*Digest
	heads   map[string]headLooked
	parts   map[partOf]memberRead
	times   map[partOf]memberRead
	broken  map[partOf]bool
	judged  func(date string)
	reading func(date string, m Member)
}

// A session's part of a day, or its state there.
type partOf struct {
	date string
	stateKey
}

type memberRead struct {
	data json.RawMessage
	read bool
}

type headLooked struct {
	head DigestHead
	held bool
}

func newSessionsLookup(d days, look daysLook) *sessionsLookup {
	return &sessionsLookup{days: d, look: look, kept: make(map[string]keptLines), digests: make(map[string]*Digest), heads: make(map[string]headLooked),
		parts: make(map[partOf]memberRead), times: make(map[partOf]memberRead), broken: make(map[partOf]bool)}
}

// How a session is found: it rests on its newest state that stands, and only later days are read.
// If one of those can't be read whole, or a line in it arrived before the base's day ended, as a
// change of time zone files one, the state can't take it in, so the session is read again whole.
// dates are the days before the one asked for, from the ledger's first, and near those from it on,
// whose every line is read. Both are oldest first.
func (l *sessionsLookup) asOf(dates, near []string, wanted map[string]bool, rest func(id string) Rest, read *sessionsRead) map[string]SessionFrom {
	asked := l.namingEach(dates, near, wanted)
	for id, s := range asked {
		on := RestOnState
		if rest != nil {
			on = rest(id)
		}
		l.rest(id, s, on)
	}
	l.readFor(read, asked, wanted)
	for id, s := range asked {
		if s.base != nil && s.unsettled(read.held[id], read.failed) {
			s.base, s.outside, s.parts = nil, false, nil
		}
	}
	l.readFor(read, asked, wanted)
	return l.from(asked, read)
}

// Today's, the day after's, in case the clock was set back, and the day before's while its digest
// doesn't stand: until then it may hold lines of today's, filed by a change of time zone.
func (l *sessionsLookup) nearDays(now time.Time) []string {
	dates := dayfile.Dates(now, now)
	if l.standing(dates[0]) {
		return dates[1:]
	}
	return dates
}

func (l *sessionsLookup) standing(date string) bool {
	head, held := l.head(date)
	return held && l.grounds().stands(head, DigestEntry{})
}

type keptLines struct {
	lines int
	known bool
}

// naming are the earlier days naming it, oldest first. outside means its base holds none of the
// pool's work: lines are read from after it, but it isn't given as Base. ended is when the base's
// day ended.
type sessionAsked struct {
	naming  []string
	near    []string
	base    *SessionBase
	outside bool
	ended   time.Time
	parts   []SessionPart
}

func (s *sessionAsked) rested() *SessionBase {
	if s.outside {
		return nil
	}
	return s.base
}

func (l *sessionsLookup) namingEach(dates, near []string, wanted map[string]bool) map[string]*sessionAsked {
	asked := make(map[string]*sessionAsked, len(wanted))
	for id := range wanted {
		asked[id] = &sessionAsked{near: near}
	}
	if len(wanted) == 0 {
		return asked
	}
	for _, date := range dates {
		for id := range l.look.naming(date, wanted) {
			asked[id].naming = append(asked[id].naming, date)
		}
	}
	return asked
}

// If any day naming it can't be told against its summary, it rests on nothing.
func (l *sessionsLookup) rest(id string, s *sessionAsked, on Rest) {
	if on == RestWhole || !l.told(s.naming) {
		return
	}
	for i, date := range slices.Backward(s.naming) {
		naming := s.naming[:i+1]
		st, ended, ok := l.stateStanding(id, naming, l.in)
		if !ok || on.paged() && l.broken[partOf{date: date, id: id, apart: st.apart}] {
			continue
		}
		var parts []SessionPart
		if on.paged() && !st.outside {
			if parts, ok = l.chainOf(id, naming, st, l.in, on == RestOnPage); !ok {
				continue
			}
		}
		s.base, s.outside, s.ended, s.parts = &SessionBase{Date: date, DigestEntry: st.entry}, st.outside, ended, parts
		return
	}
}

// naming's last day is the digest's own.
func (l *sessionsLookup) stateStanding(id string, naming []string, in RoutedIn) (entryState, time.Time, bool) {
	entry, ended, ok := l.entryStanding(id, naming)
	if !ok {
		return entryState{}, time.Time{}, false
	}
	st, ok := entry.in(in)
	return st, ended, ok
}

// The head is judged first, so the entries of another version's digest are never read.
func (l *sessionsLookup) entryStanding(id string, naming []string) (DigestEntry, time.Time, bool) {
	date := naming[len(naming)-1]
	if !l.standing(date) {
		return DigestEntry{}, time.Time{}, false
	}
	digest := l.digest(date)
	if digest == nil {
		return DigestEntry{}, time.Time{}, false
	}
	entry, ok := digest.Sessions[id]
	return entry, digest.Head.End, ok && l.standsFor(digest.Head, entry, naming)
}

// Oldest part first. If a link fails, every state above it is marked broken, so none is walked
// again.
func (l *sessionsLookup) chainOf(id string, naming []string, st entryState, in RoutedIn, timed bool) ([]SessionPart, bool) {
	var chain []SessionPart
	var judged []partOf
	for {
		key := partOf{date: naming[len(naming)-1], id: id, apart: st.apart}
		judged = append(judged, key)
		part, below, ok := l.link(key, naming, st.entry, in, timed)
		if !ok {
			l.broke(judged)
			return nil, false
		}
		chain = append(chain, part)
		if below == nil {
			slices.Reverse(chain)
			return chain, true
		}
		naming, st = below.naming, below.state
	}
}

// false if the base holds no state of the pool alone, or that state's chain doesn't read. A session
// with no base, or none in the pool, gives none and true.
func (l *sessionsLookup) restingIn(id string, from SessionFrom, in RoutedIn) (*SessionBase, []SessionPart, bool) {
	if from.Base == nil {
		return nil, nil, true
	}
	st, ok := from.Base.in(in)
	switch {
	case !ok:
		return nil, nil, false
	case st.outside:
		return nil, nil, true
	}
	base := &SessionBase{Date: from.Base.Date, DigestEntry: st.entry}
	if st.apart == 0 {
		return base, from.Parts, true
	}
	naming := slices.Sorted(maps.Keys(from.restsOn))
	parts, ok := l.chainOf(id, naming[:slices.Index(naming, base.Date)+1], st, in, false)
	return base, parts, ok
}

// naming ends at the state's own day.
type stateOf struct {
	naming []string
	state  entryState
}

// It gives the part, and the state it was folded onto, nil if none. false if either doesn't read or
// stand.
func (l *sessionsLookup) link(key partOf, naming []string, entry DigestEntry, in RoutedIn, timed bool) (SessionPart, *stateOf, bool) {
	if l.judged != nil {
		l.judged(key.date)
	}
	part, ok := l.part(key, entry.Part, timed)
	if !ok || entry.Part.On == "" {
		return part, nil, ok
	}
	on := slices.Index(naming[:len(naming)-1], entry.Part.On)
	if on < 0 {
		return SessionPart{}, nil, false
	}
	below := &stateOf{naming: naming[:on+1]}
	below.state, _, ok = l.stateStanding(key.id, below.naming, in)
	if !ok || below.state.outside || l.broken[partOf{date: entry.Part.On, id: key.id, apart: below.state.apart}] {
		return SessionPart{}, nil, false
	}
	return part, below, true
}

func (l *sessionsLookup) broke(judged []partOf) {
	for _, key := range judged {
		l.broken[key] = true
	}
}

// false if ref is nil, or the part doesn't read. Its times are read only if timed.
func (l *sessionsLookup) part(key partOf, ref *PartRef, timed bool) (SessionPart, bool) {
	if ref == nil {
		return SessionPart{}, false
	}
	p := SessionPart{Date: key.date}
	var ok bool
	if p.Part, ok = l.member(l.parts, key, ref.Member); !ok || !timed || ref.Times == nil {
		return p, ok
	}
	p.Times, ok = l.member(l.times, key, *ref.Times)
	return p, ok
}

// read is l.parts or l.times.
func (l *sessionsLookup) member(read map[partOf]memberRead, key partOf, m Member) (json.RawMessage, bool) {
	r, asked := read[key]
	if !asked {
		if l.reading != nil {
			l.reading(key.date, m)
		}
		data, err := l.days.readMember(key.date, m)
		r = memberRead{data: data, read: err == nil}
		read[key] = r
	}
	return r.data, r.read
}

func (l *sessionsLookup) standsFor(head DigestHead, entry DigestEntry, naming []string) bool {
	return restsOnEach(entry, naming) && l.grounds().stands(head, entry)
}

// The days must be exactly those naming it now: a line filed since under a day it hadn't run on, as
// after a clock set back, isn't in the state.
func restsOnEach(entry DigestEntry, naming []string) bool {
	return len(entry.RestsOn) == len(naming) && !slices.ContainsFunc(naming, func(date string) bool {
		_, rests := entry.RestsOn[date]
		return !rests
	})
}

func (l *sessionsLookup) grounds() digestGrounds {
	return digestGrounds{kept: l.keptOn, heads: l.head}
}

func (l *sessionsLookup) told(dates []string) bool {
	return !slices.ContainsFunc(dates, func(date string) bool {
		_, known := l.keptOn(date)
		return !known
	})
}

func (l *sessionsLookup) keptOn(date string) (int, bool) {
	k, asked := l.kept[date]
	if !asked {
		k.lines, k.known = l.look.kept(date)
		l.kept[date] = k
	}
	return k.lines, k.known
}

func (l *sessionsLookup) head(date string) (DigestHead, bool) {
	h, asked := l.heads[date]
	if !asked {
		h.head, h.held = l.look.head(date)
		l.heads[date] = h
	}
	return h.head, h.held
}

func (l *sessionsLookup) digest(date string) *Digest {
	digest, read := l.digests[date]
	if !read {
		if held, ok := l.look.digest(date); ok {
			digest = &held
		}
		l.digests[date] = digest
	}
	return digest
}

// Days already read are passed over.
func (l *sessionsLookup) readFor(read *sessionsRead, asked map[string]*sessionAsked, wanted map[string]bool) {
	dates := make(map[string]bool)
	for _, s := range asked {
		for _, date := range s.reads() {
			dates[date] = true
		}
	}
	read.days(l.days, slices.Sorted(maps.Keys(dates)), wanted)
}

func (s *sessionAsked) reads() []string {
	naming := s.naming
	if s.base != nil {
		naming = naming[slices.Index(naming, s.base.Date)+1:]
	}
	return slices.Concat(naming, s.near)
}

// failed are the days that couldn't be read whole. Call it once the days after the base are read.
func (s *sessionAsked) unsettled(held []filed, failed map[string]bool) bool {
	reads := s.reads()
	if slices.ContainsFunc(reads, func(date string) bool { return failed[date] }) {
		return true
	}
	return slices.ContainsFunc(filedOn(held, reads), func(l filed) bool { return l.At.Before(s.ended) })
}

// It lets go of each session's lines once they're copied, so they're never all in memory twice.
func (l *sessionsLookup) from(asked map[string]*sessionAsked, read *sessionsRead) map[string]SessionFrom {
	sessions := make(map[string]SessionFrom, len(asked))
	for id, s := range asked {
		held := filedOn(read.held[id], s.reads())
		delete(read.held, id)
		base := s.rested()
		if base == nil && len(held) == 0 {
			continue
		}
		from := SessionFrom{Base: base, Parts: s.parts, restsOn: l.restsOn(s, read.failed)}
		if len(held) > 0 {
			from.Lines = oldestFirst(held)
		}
		sessions[id] = from
	}
	return sessions
}

// Lines are counted as before any were read, so a day that changes since stops the state standing.
// nil, a state not to keep, if a day can't be told or read whole, or near days were read: today's
// lines go on growing.
func (l *sessionsLookup) restsOn(s *sessionAsked, failed map[string]bool) map[string]int {
	if len(s.near) > 0 || !l.told(s.naming) || slices.ContainsFunc(s.reads(), func(date string) bool { return failed[date] }) {
		return nil
	}
	restsOn := make(map[string]int, len(s.naming))
	for _, date := range s.naming {
		restsOn[date], _ = l.keptOn(date)
	}
	return restsOn
}

func filedOn(held []filed, dates []string) []filed {
	on := make(map[string]bool, len(dates))
	for _, date := range dates {
		on[date] = true
	}
	return slices.DeleteFunc(slices.Clone(held), func(l filed) bool { return !on[l.date] })
}
