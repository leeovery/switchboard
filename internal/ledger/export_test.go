package ledger

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/atomicfile"
)

// SummariseAtOnce is how many days a round summarises again at most.
const SummariseAtOnce = summariseAtOnce

// FoldAtOnce is how many of a day's sessions its Digester is handed at once.
const FoldAtOnce = foldAtOnce

// SetLooked has a round call looked with the date of each day it summarises
// once it has looked at the day's files, before it reads them, for tests of
// what comes between the two.
func (l *Ledger) SetLooked(looked func(date string)) {
	l.looked = looked
}

// SetStoredMost has the ledger, and its digesting, keep the digests and day
// heads they read and write to most bytes inflated, for tests of a day too
// large to keep. The ledger must be opened Digesting.
func (l *Ledger) SetStoredMost(most int64) {
	l.days.most, l.digesting.days.most = most, most
}

// SetStoredMost has the follower read no digest, nor day head, inflating past
// most bytes, as the ledger's.
func (f *Follower) SetStoredMost(most int64) {
	f.days.most = most
}

// WriteDigest writes digest as the ledger in dir holds the digest of its
// day, its file alone, as one written by hand would be: its head, and its
// entries' parts, as given, the day's parts file left as it is, for tests of
// what passes over it.
func WriteDigest(dir string, digest Digest) error {
	data, err := gzippedJSON(storedOf(digest), storedMax)
	if err != nil {
		return err
	}
	return atomicfile.Write(digestFile(dir, digest.Head.Day), data, 0o600)
}

// WriteParts writes the parts given, by their sessions' ids, of no times, as
// the ledger in dir holds the parts file of the local day with the given
// date, as a build writes it before its digest, the digest left as it is,
// for tests of a build that stopped between the two.
func WriteParts(dir, date string, parts map[string]json.RawMessage) error {
	built, err := builtParts(parts, nil)
	if err != nil {
		return err
	}
	file, _ := partsFileOf(built)
	return days{files: Files(dir, nil)}.writeParts(date, file)
}

// builtParts returns parts, by their sessions' ids, each as builtPartOf
// builds it of no times, of each one's own state, folded on the state of
// the date on gives it, "" for none.
func builtParts(parts map[string]json.RawMessage, on map[string]string) (map[stateKey]builtPart, error) {
	built := make(map[stateKey]builtPart, len(parts))
	for id, part := range parts {
		b, err := builtPartOf(on[id], part, nil)
		if err != nil {
			return nil, err
		}
		built[stateKey{id: id}] = b
	}
	return built, nil
}

// ReadDigest returns the digest the ledger in dir holds of the local day with
// the given date, its sessions' states of the version body, for tests of
// what's written.
func ReadDigest(dir, date string, body int) (Digest, error) {
	return days{files: Files(dir, nil)}.digest(date, body)
}

// ReadPart returns the part of a session ref points at in the parts file the
// ledger in dir holds of the local day with the given date, as readMember
// reads it, for tests of what's written.
func ReadPart(dir, date string, ref PartRef) (json.RawMessage, error) {
	return days{files: Files(dir, nil)}.readMember(date, ref.Member)
}

// ReadTimes returns the times of the part of a session ref points at in the
// parts file the ledger in dir holds of the local day with the given date,
// as readMember reads them, for tests of what's written: failing where ref
// points at none.
func ReadTimes(dir, date string, ref PartRef) (json.RawMessage, error) {
	if ref.Times == nil {
		return nil, fmt.Errorf("the part of %s at %+v has no times", date, ref.Member)
	}
	return days{files: Files(dir, nil)}.readMember(date, *ref.Times)
}

// SessionsAsOf returns the sessions with the given ids as of the start of
// the local day with the given date, as the follower's lookup finds them,
// resting as rest says of each, handing take each line read, where it's
// given, for tests of the lookup.
func (f *Follower) SessionsAsOf(ids []string, date string, rest func(id string) Rest, take func(date string, l Line)) map[string]SessionFrom {
	read := newSessionsRead(f.now(), take)
	return f.lookup(nil).asOf(f.datesBefore(date, read.now), nil, wanting(make(map[string]bool), ids), rest, read)
}

// RestsAsOf returns the date of the state each of the sessions with the given
// ids rests on as of the start of the local day with the given date, as the
// follower's lookup rests it, as rest says of each, "" for none, by its id:
// before any of its lines is read, so before a base falls to a line read
// after it that arrived before the base's day ended, as asOf drops it, for
// tests of the rest alone.
func (f *Follower) RestsAsOf(ids []string, date string, rest func(id string) Rest) map[string]string {
	l := f.lookup(nil)
	rests := make(map[string]string, len(ids))
	for id, s := range l.namingEach(f.datesBefore(date, f.now()), nil, wanting(make(map[string]bool), ids)) {
		l.rest(id, s, rest(id))
		if s.base != nil {
			rests[id] = s.base.Date
		}
	}
	return rests
}

// SessionsAsOf returns the sessions with the given ids as of the start of
// the local day with the given date, at now, as the router's digester's
// lookup finds them, resting as rest says of each, through the look its
// passes take at the days, held from one to the next, their states of the
// version its Digester gives, for tests of the lookup. The ledger must be
// opened Digesting.
func (l *Ledger) SessionsAsOf(ids []string, date string, now time.Time, rest func(id string) Rest) map[string]SessionFrom {
	l.digesting.passing.Lock()
	defer l.digesting.passing.Unlock()
	first, err := l.days.first()
	view := l.digesting.view()
	return newSessionsLookup(l.days, view).asOf(l.days.datesBefore(date, first, err, now), nil, wanting(make(map[string]bool), ids), rest, newSessionsRead(now, nil))
}

// WriteDigestWithParts writes digest as the router's writer writes it, with
// the parts of its sessions given, by their ids, each of no times, folded on
// the state of the date on gives it, "" for none, as the day's parts file,
// its entries pointing at them, for tests of what reads them. It returns the
// digest as written.
func WriteDigestWithParts(dir string, digest Digest, parts map[string]json.RawMessage, on map[string]string) (Digest, error) {
	built, err := builtParts(parts, on)
	if err != nil {
		return Digest{}, err
	}
	return days{files: Files(dir, nil)}.writeDigest(digest, built)
}

// WriteDayHead writes head as the ledger in dir holds the head of its day,
// its file alone, as one written by hand would be, pointing at its rows as
// given, the day's rows file left as it is, for tests of what reads it.
func WriteDayHead(dir string, head DayHead) error {
	data, err := head.file(storedMax)
	if err != nil {
		return err
	}
	return atomicfile.Write(logdayFile(dir, head.Day), data, 0o600)
}

// WriteRows writes the chunks given as the ledger in dir holds the rows file
// of the local day with the given date, as a build writes it before its
// head, the head left as it is, for tests of a build that stopped between
// the two.
func WriteRows(dir, date string, chunks []BuiltChunk) error {
	file, _ := rowsFileOf(chunks)
	return days{files: Files(dir, nil)}.writeRows(date, file)
}

// HeadsHeld returns each day's head the router's digester holds from pass to
// pass, as seen holds it, by its day's date, for tests of what it holds. The
// ledger must be opened Digesting.
func (l *Ledger) HeadsHeld() map[string]DayHead {
	l.digesting.passing.Lock()
	defer l.digesting.passing.Unlock()
	held := make(map[string]DayHead, len(l.digesting.heads))
	for date, s := range l.digesting.heads {
		held[date] = s.head
	}
	return held
}

// ReadDayHead returns the head the ledger in dir holds of the local day with
// the given date, its side of the version body, for tests of what's written.
func ReadDayHead(dir, date string, body int) (DayHead, error) {
	return days{files: Files(dir, nil)}.dayHead(date, body)
}

// RestsOn returns what a state folded from s rests on, as the lookup found
// it, for tests of the lookup.
func (s SessionFrom) RestsOn() map[string]int {
	return s.restsOn
}

// Kept gives the lines the ledger keeps of the local day with the given
// date, as the follower's look gives them to the lookup, for tests of its
// contract.
func (f *Follower) Kept(date string) (int, bool) {
	return followerLook{f: f}.kept(date)
}

// Kept gives the lines the ledger keeps of the local day with the given
// date, as the router's digester's look gives them to the lookup, for tests
// of its contract. The ledger must be opened Digesting.
func (l *Ledger) Kept(date string) (int, bool) {
	l.digesting.passing.Lock()
	defer l.digesting.passing.Unlock()
	return l.digesting.view().kept(date)
}

// SetHistory has the reader list and read the readings history as history
// gives it, for tests of how it's asked.
func (r *Reader) SetHistory(history History) {
	r.days.history = history
}

// SetHistory has the follower list the readings history as history gives
// it, for tests of how it's asked.
func (f *Follower) SetHistory(history History) {
	f.days.history = history
}

// Followed returns the dates of the days the follower has looked at the
// files of, sorted, for tests of how far a read reaches.
func (f *Follower) Followed() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Sorted(maps.Keys(f.followed))
}

// TodayHeld returns the requests of today's lines the follower holds, given
// and pending, for tests of what it lets go of.
func (f *Follower) TodayHeld() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var held []string
	for _, line := range slices.Concat(f.today.given, f.today.pending) {
		held = append(held, line.Request)
	}
	return held
}
