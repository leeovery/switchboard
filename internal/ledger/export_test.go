package ledger

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/atomicfile"
)

const SummariseAtOnce = summariseAtOnce

const FoldAtOnce = foldAtOnce

func (l *Ledger) SetLooked(looked func(date string)) {
	l.looked = looked
}

// The ledger must be opened Digesting.
func (l *Ledger) SetStoredMost(most int64) {
	l.days.most, l.digesting.days.most = most, most
}

func (f *Follower) SetStoredMost(most int64) {
	f.days.most = most
}

// The day's parts file is left as it is.
func WriteDigest(dir string, digest Digest) error {
	data, err := gzippedJSON(storedOf(digest), storedMax)
	if err != nil {
		return err
	}
	return atomicfile.Write(digestFile(dir, digest.Head.Day), data, 0o600)
}

// As a build that stopped before writing the digest leaves it. The parts have no times.
func WriteParts(dir, date string, parts map[string]json.RawMessage) error {
	built, err := builtParts(parts, nil)
	if err != nil {
		return err
	}
	file, _ := partsFileOf(built)
	return days{files: Files(dir, nil)}.writeParts(date, file)
}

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

func ReadDigest(dir, date string, body int) (Digest, error) {
	return days{files: Files(dir, nil)}.digest(date, body)
}

func ReadPart(dir, date string, ref PartRef) (json.RawMessage, error) {
	return days{files: Files(dir, nil)}.readMember(date, ref.Member)
}

func ReadTimes(dir, date string, ref PartRef) (json.RawMessage, error) {
	if ref.Times == nil {
		return nil, fmt.Errorf("the part of %s at %+v has no times", date, ref.Member)
	}
	return days{files: Files(dir, nil)}.readMember(date, *ref.Times)
}

func (f *Follower) SessionsAsOf(ids []string, date string, rest func(id string) Rest, take func(date string, l Line)) map[string]SessionFrom {
	read := newSessionsRead(f.now(), take)
	return f.lookup(nil).asOf(f.datesBefore(date, read.now), nil, wanting(make(map[string]bool), ids), rest, read)
}

// It's before any line is read, so before a base falls to one that arrived early.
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

// The ledger must be opened Digesting.
func (l *Ledger) SessionsAsOf(ids []string, date string, now time.Time, rest func(id string) Rest) map[string]SessionFrom {
	l.digesting.passing.Lock()
	defer l.digesting.passing.Unlock()
	first, err := l.days.first()
	view := l.digesting.view()
	return newSessionsLookup(l.days, view).asOf(l.days.datesBefore(date, first, err, now), nil, wanting(make(map[string]bool), ids), rest, newSessionsRead(now, nil))
}

// The parts have no times. on gives the date each was folded on, "" for none.
func WriteDigestWithParts(dir string, digest Digest, parts map[string]json.RawMessage, on map[string]string) (Digest, error) {
	built, err := builtParts(parts, on)
	if err != nil {
		return Digest{}, err
	}
	return days{files: Files(dir, nil)}.writeDigest(digest, built)
}

// The day's rows file is left as it is.
func WriteDayHead(dir string, head DayHead) error {
	data, err := head.file(storedMax)
	if err != nil {
		return err
	}
	return atomicfile.Write(logdayFile(dir, head.Day), data, 0o600)
}

// As a build that stopped before writing the head leaves it.
func WriteRows(dir, date string, chunks []BuiltChunk) error {
	file, _ := rowsFileOf(chunks)
	return days{files: Files(dir, nil)}.writeRows(date, file)
}

// The ledger must be opened Digesting.
func (l *Ledger) HeadsHeld() map[string]DayHead {
	l.digesting.passing.Lock()
	defer l.digesting.passing.Unlock()
	held := make(map[string]DayHead, len(l.digesting.heads))
	for date, s := range l.digesting.heads {
		held[date] = s.head
	}
	return held
}

func ReadDayHead(dir, date string, body int) (DayHead, error) {
	return days{files: Files(dir, nil)}.dayHead(date, body)
}

func (s SessionFrom) RestsOn() map[string]int {
	return s.restsOn
}

func (f *Follower) Kept(date string) (int, bool) {
	return followerLook{f: f}.kept(date)
}

// The ledger must be opened Digesting.
func (l *Ledger) Kept(date string) (int, bool) {
	l.digesting.passing.Lock()
	defer l.digesting.passing.Unlock()
	return l.digesting.view().kept(date)
}

func (r *Reader) SetHistory(history History) {
	r.days.history = history
}

func (f *Follower) SetHistory(history History) {
	f.days.history = history
}

func (f *Follower) Followed() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Sorted(maps.Keys(f.followed))
}

func (f *Follower) TodayHeld() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var held []string
	for _, line := range slices.Concat(f.today.given, f.today.pending) {
		held = append(held, line.Request)
	}
	return held
}
