package ledger

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
)

// decoded are the digests read whole, whose entries were decoded.
type countingLook struct {
	daysLook
	lines   map[string]keptDay
	decoded []string
}

func (l *countingLook) digest(date string) (Digest, bool) {
	l.decoded = append(l.decoded, date)
	return l.daysLook.digest(date)
}

func (l *countingLook) kept(date string) (int, bool) {
	return l.lines[date].lines, l.lines[date].known
}

func TestALookupDecodesNoDigestWhoseHeadDoesntStand(t *testing.T) {
	entry := func(restsOn map[string]int) map[string]DigestEntry {
		return map[string]DigestEntry{"work": {RestsOn: restsOn, State: json.RawMessage(`{}`)}}
	}
	older := Digest{Head: headOf(rested, 12), Sessions: entry(map[string]int{rested: 12})}
	newer := Digest{Head: headOf(digested, 40), Sessions: entry(map[string]int{rested: 12, digested: 40})}
	shifted := newer
	shifted.Head.Start, shifted.Head.End = newer.Head.Start.Add(-time.Hour), newer.Head.End.Add(-time.Hour)
	otherStates, olderStates := newer, older
	otherStates.Head.Body, olderStates.Head.Body = statesVersion+1, statesVersion+1
	envelope := storedOf(newer)
	envelope.Version = digestVersion + 1
	tests := []struct {
		name string
		// older is nil for one that stands. newer is nil if stored is written instead.
		older  *Digest
		newer  *Digest
		stored *storedDigest
		kept   map[string]int
		// base is the date of the digest the session rests on, "" for none.
		decoded []string
		base    string
	}{
		{name: "both standing", newer: &newer, decoded: []string{digested}, base: digested},
		{name: "the newer of another version of the states", newer: &otherStates, decoded: []string{rested}, base: rested},
		{name: "the newer of another version of the envelope", stored: &envelope, decoded: []string{rested}, base: rested},
		{name: "the newer of another day's bounds", newer: &shifted, decoded: []string{rested}, base: rested},
		{name: "the newer day's summary made again since, of more lines", newer: &newer, kept: map[string]int{digested: 41}, decoded: []string{rested}, base: rested},
		{name: "both of another version of the states", older: &olderStates, newer: &otherStates, base: ""},
		{name: "neither standing, each summary made again since", newer: &newer, kept: map[string]int{rested: 13, digested: 41}, base: ""},
	}
	for name, lookOf := range looks() {
		for _, tt := range tests {
			t.Run(name+", "+tt.name, func(t *testing.T) {
				d := digestDays(t)
				if _, err := d.writeDigest(*cmp.Or(tt.older, &older), nil); err != nil {
					t.Fatal(err)
				}
				writeNewer(t, d, tt.newer, tt.stored)
				look := &countingLook{daysLook: lookOf(d), lines: keeping(withDayBeforeRested(tt.kept))}
				s := &sessionAsked{naming: []string{rested, digested}}

				newSessionsLookup(d, look).rest("work", s, RestOnState)

				base := ""
				if s.base != nil {
					base = s.base.Date
				}
				if !slices.Equal(look.decoded, tt.decoded) || base != tt.base {
					t.Errorf("rest decoded the digests of %q, resting the session on %q; want those of %q decoded, resting it on %q",
						look.decoded, base, tt.decoded, tt.base)
				}
			})
		}
	}
}

func looks() map[string]func(d days) daysLook {
	return map[string]func(d days) daysLook{
		"the writer's": func(d days) daysLook { return writerLook{days: d, body: statesVersion} },
		"a reader's": func(d days) daysLook {
			return followerLook{f: &Follower{days: d, body: statesVersion, heads: make(map[string]heldHead)}}
		},
	}
}

// older's session is folded on none, and digested's on it.
func pagedDigests(t *testing.T, d days, older Digest) []Digest {
	t.Helper()
	newer := Digest{Head: headOf(digested, 40), Sessions: map[string]DigestEntry{"work": {RestsOn: map[string]int{rested: 12, digested: 40}, State: json.RawMessage(`{}`)}}}
	var digests []Digest
	for _, written := range []struct {
		digest Digest
		on     string
	}{
		{digest: older},
		{digest: newer, on: rested},
	} {
		date := written.digest.Head.Day
		digest, err := d.writeDigest(written.digest, builtOf(t, map[string]givenPart{"work": pagedPart(written.on, date)}))
		if err != nil {
			t.Fatal(err)
		}
		digests = append(digests, digest)
	}
	return digests
}

func pagedPart(on, date string) givenPart {
	return givenPart{on: on, part: `["` + date + `"]`, times: `["times of ` + date + `"]`}
}

func olderPaged(body int) Digest {
	head := headOf(rested, 12)
	head.Body = body
	return Digest{Head: head, Sessions: map[string]DigestEntry{"work": {RestsOn: map[string]int{rested: 12}, State: json.RawMessage(`{}`)}}}
}

func partsDated(parts []SessionPart) []string {
	dates := make([]string, len(parts))
	for i, p := range parts {
		dates[i] = p.Date
	}
	return dates
}

func TestAPagesWalkDecodesNoLinkWhoseHeadDoesntStand(t *testing.T) {
	tests := []struct {
		name    string
		older   Digest
		decoded []string
		base    string
		parts   []string
	}{
		{name: "each standing", older: olderPaged(statesVersion), decoded: []string{digested, rested}, base: digested, parts: []string{rested, digested}},
		{name: "the older of another version of the states", older: olderPaged(statesVersion + 1), decoded: []string{digested}, base: ""},
	}
	for name, lookOf := range looks() {
		for _, tt := range tests {
			t.Run(name+", "+tt.name, func(t *testing.T) {
				d := digestDays(t)
				pagedDigests(t, d, tt.older)
				look := &countingLook{daysLook: lookOf(d), lines: keeping(withDayBeforeRested(nil))}
				s := &sessionAsked{naming: []string{rested, digested}}

				newSessionsLookup(d, look).rest("work", s, RestOnPage)

				base := ""
				if s.base != nil {
					base = s.base.Date
				}
				if !slices.Equal(look.decoded, tt.decoded) || base != tt.base || !slices.Equal(partsDated(s.parts), tt.parts) {
					t.Errorf("rest decoded the digests of %q, resting the session on %q, of the parts of %q; want those of %q decoded, resting it on %q, of the parts of %q",
						look.decoded, base, partsDated(s.parts), tt.decoded, tt.base, tt.parts)
				}
			})
		}
	}
}

func TestALookupReadsASessionsPartOnce(t *testing.T) {
	d := digestDays(t)
	pagedDigests(t, d, olderPaged(statesVersion))
	l := newSessionsLookup(d, &countingLook{daysLook: looks()["a reader's"](d), lines: keeping(withDayBeforeRested(nil))})
	first := &sessionAsked{naming: []string{rested, digested}}
	l.rest("work", first, RestOnPage)
	for _, date := range []string{rested, digested} {
		if err := os.Remove(partsFile(d.files.Dir, date)); err != nil {
			t.Fatal(err)
		}
	}

	again := &sessionAsked{naming: []string{rested, digested}}
	l.rest("work", again, RestOnPage)

	timed := !slices.ContainsFunc(first.parts, func(p SessionPart) bool { return p.Times == nil })
	if again.base == nil || again.base.Date != digested || !reflect.DeepEqual(again.parts, first.parts) || len(first.parts) != 2 || !timed {
		t.Errorf("rested again, its parts gone, the session rests on %+v, of the parts %q; want it on %s's state, of the parts first read, %q, each with its times",
			again.base, partsDated(again.parts), digested, partsDated(first.parts))
	}
}

type memberAt struct {
	date string
	m    Member
}

func readsOf(l *sessionsLookup) *[]memberAt {
	var read []memberAt
	l.reading = func(date string, m Member) { read = append(read, memberAt{date: date, m: m}) }
	return &read
}

func TestALookupRestingToFoldReadsNoPartsTimes(t *testing.T) {
	for name, lookOf := range looks() {
		for _, on := range []Rest{RestToFold, RestOnPage} {
			t.Run(name+", "+on.String(), func(t *testing.T) {
				d := digestDays(t)
				written := pagedDigests(t, d, olderPaged(statesVersion))
				l := newSessionsLookup(d, &countingLook{daysLook: lookOf(d), lines: keeping(withDayBeforeRested(nil))})
				read := readsOf(l)
				s := &sessionAsked{naming: []string{rested, digested}}

				l.rest("work", s, on)

				var parts []SessionPart
				var reads []memberAt
				for _, digest := range slices.Backward(written) {
					date, ref := digest.Head.Day, digest.Sessions["work"].Part
					given, p := pagedPart(ref.On, date), SessionPart{Date: date}
					p.Part, reads = compacted(t, given.part), append(reads, memberAt{date: date, m: ref.Member})
					if on == RestOnPage {
						p.Times, reads = compacted(t, given.times), append(reads, memberAt{date: date, m: *ref.Times})
					}
					parts = append([]SessionPart{p}, parts...)
				}
				if s.base == nil || s.base.Date != digested || !reflect.DeepEqual(s.parts, parts) || !slices.Equal(*read, reads) {
					t.Errorf("the session rests on %+v, of the parts\n%s\nthe members read %+v; want it on %s's state, of the parts\n%s\nthe members read %+v",
						s.base, partsSaid(s.parts), *read, digested, partsSaid(parts), reads)
				}
			})
		}
	}
}

func partsSaid(parts []SessionPart) string {
	var said strings.Builder
	for _, p := range parts {
		fmt.Fprintf(&said, "%s: %s, times %s\n", p.Date, p.Part, p.Times)
	}
	return said.String()
}

func TestAPartsTimesDamagedBreakAPagesChainButNotAFolds(t *testing.T) {
	for name, lookOf := range looks() {
		d := digestDays(t)
		written := pagedDigests(t, d, olderPaged(statesVersion))
		damaged(t, partsFile(d.files.Dir, digested), *written[1].Sessions["work"].Part.Times)
		for on, chain := range map[Rest][]string{RestToFold: {rested, digested}, RestOnPage: {rested}} {
			l := newSessionsLookup(d, &countingLook{daysLook: lookOf(d), lines: keeping(withDayBeforeRested(nil))})
			s := &sessionAsked{naming: []string{rested, digested}}

			l.rest("work", s, on)

			want := chain[len(chain)-1]
			if s.base == nil || s.base.Date != want || !slices.Equal(partsDated(s.parts), chain) {
				t.Errorf("%s, resting %s, the session rests on %+v, of the parts %q; want it on %s's state, of the parts %q", name, on, s.base, partsDated(s.parts), want, chain)
			}
		}
	}
}

// The root of the chain is damaged: without noting that, each state would be judged again for every
// state above it.
func TestAPagesWalkJudgesEachLinkOnce(t *testing.T) {
	const length = 40
	d := digestDays(t)
	first, _, _ := dayfile.Day(rested)
	kept := map[string]keptDay{dayfile.DateOf(dayfile.DayStart(first, -1)): {known: true}}
	var naming []string
	var root Digest
	for i := range length {
		date := dayfile.DateOf(dayfile.DayStart(first, i))
		naming, kept[date] = append(naming, date), keptDay{lines: 1, known: true}
		restsOn := make(map[string]int, len(naming))
		for _, on := range naming {
			restsOn[on] = 1
		}
		on := ""
		if i > 0 {
			on = naming[i-1]
		}
		written, err := d.writeDigest(Digest{Head: headOf(date, 1), Sessions: map[string]DigestEntry{"work": {RestsOn: restsOn, State: json.RawMessage(`{}`)}}},
			builtOf(t, map[string]givenPart{"work": pagedPart(on, date)}))
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			root = written
		}
	}
	damaged(t, partsFile(d.files.Dir, rested), root.Sessions["work"].Part.Member)
	l := newSessionsLookup(d, &countingLook{daysLook: looks()["a reader's"](d), lines: kept})
	judged := make(map[string]int)
	l.judged = func(date string) { judged[date]++ }
	s := &sessionAsked{naming: naming}

	l.rest("work", s, RestOnPage)

	once := !slices.ContainsFunc(naming, func(date string) bool { return judged[date] != 1 })
	if s.base != nil || !once || len(judged) != length {
		t.Errorf("over a chain of %d states broken at its root, the session rests on %+v, the states judged as links %v; want it on none, each of the %d judged once",
			length, s.base, judged, length)
	}
}

func damaged(t *testing.T, path string, m Member) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data[m.Offset+m.Length/2] ^= 0xff
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestALookupRestingASessionOnItsStateReadsNoPart(t *testing.T) {
	d := digestDays(t)
	pagedDigests(t, d, olderPaged(statesVersion))
	l := newSessionsLookup(d, &countingLook{daysLook: looks()["a reader's"](d), lines: keeping(withDayBeforeRested(nil))})
	read := readsOf(l)
	s := &sessionAsked{naming: []string{rested, digested}}

	l.rest("work", s, RestOnState)

	if s.base == nil || s.base.Date != digested || len(*read) > 0 || s.parts != nil {
		t.Errorf("the session rests on %+v, of the parts %q, the lookup having read %+v; want it on %s's state, none read", s.base, partsDated(s.parts), *read, digested)
	}
}

// With no lines the day before rested, the older digest stands alone.
func withDayBeforeRested(kept map[string]int) map[string]int {
	over := map[string]int{"2026-10-01": 0}
	maps.Copy(over, kept)
	return over
}

// stored is written if digest is nil.
func writeNewer(t *testing.T, d days, digest *Digest, stored *storedDigest) {
	t.Helper()
	if digest != nil {
		if _, err := d.writeDigest(*digest, nil); err != nil {
			t.Fatal(err)
		}
		return
	}
	data, err := gzippedJSON(*stored, storedMax)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(digestFile(d.files.Dir, stored.Day), data, 0o600); err != nil {
		t.Fatal(err)
	}
}
