package views

import (
	"iter"
	"maps"
	"slices"
	"strings"
	"time"
	"unique"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/score"
)

// LogRead grows as the ledger is read, never read again whole. A line is
// priced once, at the prices of the day it's taken in. A row's story
// comes from the store, not the table's lines, or a session begun the day
// before would look new. Growing returns a new LogRead sharing what didn't
// change, so a frame holding one never sees it change.
type LogRead struct {
	prices ledger.Table
	// Set only by tests, to count the lines priced.
	price func(r *lineRecord, date string) Worth
	days  []loggedDay
	seq   int
	// The latest end of any line, those counted and dropped among them.
	written time.Time
	// grew is shared by reads grown from one another, and nil on a read never grown.
	grew    *int
	gen     int
	changes []readChange
}

// backTo is the read's seq once the day was last read back, 0 if never.
type loggedDay struct {
	day LedgerDay
	// In the order taken in, so sorted by seq, which retell and NewSince search.
	lines   chunked[*loggedLine]
	keys    *stacked[loggedKeys]
	names   *stacked[interning]
	through LogFilter
	backTo  int
}

type loggedKeys struct {
	byID      map[string][]loggedKey
	idless    map[idlessAt][]loggedKey
	bySession map[string][]int
}

// The session too, as two sessions' lines may arrive at one moment.
type idlessAt struct {
	session string
	at      instant
}

type loggedKey struct {
	flight flight
	sum    uint64
	seq    int
}

type readChange struct {
	gen    int
	retold []*loggedLine
}

// A table built further back than these changes is built afresh.
const readChangesKept = 8

func ReadLog(prices ledger.Table) LogRead {
	return LogRead{prices: prices}
}

type LogTaking struct {
	Held   HeldSessions
	Gains  SessionGains
	Stream Stream
	Now    time.Time
	// Set of a day read back, by TakenBack.
	back bool
}

// Taken takes lines in once each. A line with an id already held is passed
// over. One without an id is matched by arrival and record sum, only where
// whole says day is every line of its day, not a tail. It returns r itself
// where nothing changed, so tables of it stand.
func (r LogRead) Taken(day LogDay, whole bool, t LogTaking) LogRead {
	grown := r
	grown.days = slices.Clone(r.days)
	took := grown.take(day, whole, t)
	retold := grown.retell(t, r.seq)
	if !took && len(retold) == 0 {
		return r
	}
	return grown.changed(retold)
}

// Sessions of the lines kept that held lacks are read whole into a store of
// their own, returned for the watch's to take in, so no story is told from the
// day's lines alone.
func (r LogRead) TakenBack(l LedgerSessions, day LogDay, held HeldSessions, s Stream, now time.Time) (LogRead, *HeldSessions) {
	var found *HeldSessions
	telling := held
	if ids := held.Unheld(r.keptSessions(s, day)); len(ids) > 0 {
		want := StreamWanted(s)
		want.Log = ids
		fresh, _ := HoldSessions(r.prices).Fed(l, Taken{}, want, now)
		found, telling = &fresh, held.With(fresh)
	}
	return r.Taken(day, true, LogTaking{Held: telling, Stream: s, Now: now, back: true}), found
}

func (r LogRead) From(day LedgerDay) LogRead {
	i := slices.IndexFunc(r.days, func(d loggedDay) bool { return d.day.Date >= day.Date })
	if i == 0 || len(r.days) == 0 {
		return r
	}
	if i < 0 {
		i = len(r.days)
	}
	r.days = slices.Clone(r.days[i:])
	return r.changed(nil)
}

func (r LogRead) Serves(f LogFilter) bool {
	return !slices.ContainsFunc(r.days, func(d loggedDay) bool { return !d.through.serves(f) })
}

// These are read again, a day a read, before the table is built through f.
func (r LogRead) Unserved(f LogFilter) []LedgerDay {
	var days []LedgerDay
	for _, d := range slices.Backward(r.days) {
		if !d.through.serves(f) {
			days = append(days, d.day)
		}
	}
	return days
}

// Until then the table stays built through was.
func (r LogRead) Through(f, was LogFilter) LogFilter {
	if r.Serves(f) {
		return f
	}
	return was
}

func (r LogRead) RefilterThrough(date string, f LogFilter, s Stream) LogFilter {
	through := f.ThroughOn(s, date)
	if i, held := r.dayAt(date); held {
		return r.days[i].through.joined(through)
	}
	return through
}

// It's a new read, so tables of r are built afresh. It reports false where r
// holds no such day, which only a read back adds.
func (r LogRead) Refiltered(l LedgerSessions, day LogDay, held HeldSessions, s Stream, now time.Time) (LogRead, *HeldSessions, bool) {
	i, found := r.dayAt(day.date)
	if !found {
		return r, nil, false
	}
	r.days = slices.Delete(slices.Clone(r.days), i, i+1)
	r.grew, r.gen, r.changes = new(int), 0, nil
	grown, fresh := r.TakenBack(l, day, held, s, now)
	return grown, fresh, true
}

func (r LogRead) Same(o LogRead) bool {
	return r.Gen() == o.Gen()
}

type LogGen struct {
	grew *int
	gen  int
}

func (r LogRead) Gen() LogGen {
	return LogGen{grew: r.grew, gen: r.gen}
}

// The sessions of lines a filter dropped are left out.
func (r LogRead) Wanted(s Stream, days ...LogDay) []string {
	ids := r.keptSessions(s, days...)
	for _, d := range r.days {
		for layer := d.keys; layer != nil; layer = layer.under {
			ids = slices.AppendSeq(ids, maps.Keys(layer.top.bySession))
		}
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

func (r LogRead) keptSessions(s Stream, days ...LogDay) []string {
	var ids []string
	for _, given := range days {
		through := r.throughsOf(given.through)
		for i := range given.records {
			if rec := &given.records[i]; rec.isRequest() && dayKeeps(through(rec), rec, s) {
				ids = append(ids, rec.session)
			}
		}
	}
	return ids
}

func (r LogRead) throughsOf(given LogFilter) func(rec *lineRecord) LogFilter {
	if !slices.ContainsFunc(r.days, func(d loggedDay) bool { return !d.through.Equal(given) }) {
		return func(*lineRecord) LogFilter { return given }
	}
	return func(rec *lineRecord) LogFilter { return r.throughOn(Today(rec.arrived()), given) }
}

// A late line onto a day already held is judged by that day's filter, not the
// one it was read through.
func (r LogRead) throughOn(day LedgerDay, given LogFilter) LogFilter {
	if i, held := r.dayAt(day.Date); held {
		return r.days[i].through
	}
	return given
}

// A request the stream tells of is kept whatever the filter, so its row is
// told of its line as on a day held whole.
func dayKeeps(through LogFilter, rec *lineRecord, s Stream) bool {
	if through.keeps(rec) {
		return true
	}
	_, told := s.sentOf(rec.flight)
	return told
}

// RecordsToTake keeps every line without an id, so Taken's whole still holds
// of the result.
func (r LogRead) RecordsToTake(lines []ledger.Held) LogDay {
	var unheld []int
	for i := range lines {
		if !r.holdsFlight(flightOf(&lines[i].Line)) {
			unheld = append(unheld, i)
		}
	}
	day := LogDay{records: make([]lineRecord, len(unheld))}
	for j, i := range unheld {
		day.records[j] = lineRecordOf(&lines[i].Line)
	}
	return day
}

func (r LogRead) holdsFlight(f flight) bool {
	k, ok := f.idKey()
	if !ok {
		return false
	}
	i, found := r.dayAt(Today(f.arrived()).Date)
	return found && idHeld(k, idsHeld(r.days[i].keys, k.lineKey))
}

func (r LogRead) Len() int {
	n := 0
	for _, d := range r.days {
		n += d.lines.len()
	}
	return n
}

// It knows nothing of the lines ReadDay passes over unread.
func (r LogRead) WrittenTo() time.Time {
	return r.written
}

func (r LogRead) changed(retold []*loggedLine) LogRead {
	if r.grew == nil {
		r.grew = new(int)
	}
	r.gen++
	r.changes = append(slices.Clone(r.changes[max(len(r.changes)-readChangesKept+1, 0):]), readChange{gen: r.gen, retold: retold})
	return r
}

// Each line counts toward duplicates and WrittenTo before the day's filter
// drops it, so a filtered day keeps what a whole one would. r's days slice must
// already be r's own.
func (r *LogRead) take(day LogDay, whole bool, t LogTaking) bool {
	held, wrote := len(r.days), r.written
	if !day.through.whole() {
		r.dayOf(dayOf(day.date), day.through)
	}
	today := Today(t.Now)
	read := countedOnceOf(len(day.records))
	added := make(map[string]*takenDay)
	for i := range day.records {
		rec := &day.records[i]
		at := r.dayOf(Today(rec.arrived()), day.through)
		if k := turnKeyOf(rec); read.again(k, loggedHeld(r.days[at].keys, rec.session, k, whole)) {
			continue
		}
		r.written = score.Later(r.written, rec.ended())
		if !dayKeeps(r.days[at].through, rec, t.Stream) {
			continue
		}
		r.seq++
		date := r.days[at].day.Date
		if added[date] == nil {
			added[date] = &takenDay{names: make(interning)}
		}
		a := added[date]
		logged := loggedLineOf(rec, r.seq, placeOf(rec, t.Stream), r.worthOf(rec, today.Date), r.storyOf(rec, t.Held), a.names)
		a.lines = append(a.lines, logged)
		a.keys.add(logged)
	}
	for i := range r.days {
		if a := added[r.days[i].day.Date]; a != nil {
			r.days[i].took(a)
			if t.back {
				r.days[i].backTo = r.seq
			}
		}
	}
	return len(r.days) > held || len(added) > 0 || !r.written.Equal(wrote)
}

type takenDay struct {
	lines []*loggedLine
	keys  loggedKeys
	names interning
}

func (d *loggedDay) took(a *takenDay) {
	d.lines = d.lines.appended(a.lines)
	d.keys = d.keys.with(a.keys, a.keys.size(), mergedLoggedKeys)
	maps.DeleteFunc(a.names, func(h unique.Handle[string], _ struct{}) bool { return heldName(d.names, h) })
	d.names = d.names.with(a.names, len(a.names), mergedNames)
}

// countedOnce knows a line without an id by arrival and sum alone. The sum
// holds the session, so that matches this.
func loggedHeld(held *stacked[loggedKeys], session string, k turnKey, whole bool) int {
	switch {
	case k.request != "":
		return idsHeld(held, k.lineKey)
	case !whole:
		return 0
	}
	return idlessCount(held, idlessAt{session: session, at: k.at}, k.sum)
}

func idsHeld(s *stacked[loggedKeys], k lineKey) int {
	if holdsKey(s, k) {
		return 1
	}
	return 0
}

func holdsKey(s *stacked[loggedKeys], k lineKey) bool {
	for layer := s; layer != nil; layer = layer.under {
		if slices.ContainsFunc(layer.top.byID[k.request], func(o loggedKey) bool { return o.flight.at == k.at }) {
			return true
		}
	}
	return false
}

func idlessCount(s *stacked[loggedKeys], at idlessAt, sum uint64) int {
	n := 0
	for layer := s; layer != nil; layer = layer.under {
		for _, o := range layer.top.idless[at] {
			if o.sum == sum {
				n++
			}
		}
	}
	return n
}

func (k *loggedKeys) add(l *loggedLine) {
	key := loggedKey{flight: l.flight, sum: l.sum, seq: l.seq}
	if l.flight.request != "" {
		k.byID = withKey(k.byID, l.flight.request, key)
	} else {
		k.idless = withKey(k.idless, idlessAt{session: l.row.Session, at: l.flight.at}, key)
	}
	if l.isRequest() {
		k.bySession = withKey(k.bySession, l.row.Session, l.seq)
	}
}

func withKey[K comparable, V any](m map[K][]V, k K, v V) map[K][]V {
	if m == nil {
		m = make(map[K][]V)
	}
	m[k] = append(m[k], v)
	return m
}

func (k loggedKeys) size() int {
	n := 0
	for _, keys := range k.byID {
		n += len(keys)
	}
	for _, keys := range k.idless {
		n += len(keys)
	}
	return n
}

func mergedLoggedKeys(under, over loggedKeys) loggedKeys {
	return loggedKeys{byID: mergedLists(under.byID, over.byID), idless: mergedLists(under.idless, over.idless), bySession: mergedLists(under.bySession, over.bySession)}
}

func mergedLists[K comparable, V any](under, over map[K][]V) map[K][]V {
	merged := make(map[K][]V, len(under)+len(over))
	maps.Copy(merged, under)
	for k, v := range over {
		merged[k] = append(slices.Clip(merged[k]), v...)
	}
	return merged
}

// r.days stay in date order, which dayAt searches.
func (r *LogRead) dayOf(day LedgerDay, through LogFilter) int {
	i, found := r.dayAt(day.Date)
	if !found {
		r.days = slices.Insert(r.days, i, loggedDay{day: day, through: through})
	}
	return i
}

func (r *LogRead) storyOf(rec *lineRecord, held HeldSessions) *story {
	if !rec.isRequest() {
		return nil
	}
	return held.storyOf(rec.session)
}

func placeOf(r *lineRecord, s Stream) time.Time {
	if sent, told := s.sentOf(r.flight); told {
		return sent
	}
	return r.arrived()
}

// r's days slice must already be r's own.
func (r *LogRead) retell(t LogTaking, before int) []*loggedLine {
	var retold []*loggedLine
	for id, gain := range t.Gains {
		s := t.Held.storyOf(id)
		for i := range r.days {
			d := &r.days[i]
			for _, seq := range d.retelling(id, gain) {
				// Lines taken in by this call were told of the changed story already.
				if seq > before {
					continue
				}
				at := d.lines.search(func(l *loggedLine) bool { return l.seq >= seq })
				told := d.lines.at(at).toldBy(s)
				d.lines = d.lines.set(at, told)
				retold = append(retold, told)
			}
		}
	}
	return retold
}

func (d *loggedDay) retelling(id string, gain SessionGain) []int {
	var seqs []int
	for layer := d.keys; layer != nil; layer = layer.under {
		if gain.whole {
			seqs = append(seqs, layer.top.bySession[id]...)
			continue
		}
		for _, f := range gain.retold {
			for _, k := range slices.Concat(layer.top.byID[f.request], layer.top.idless[idlessAt{session: id, at: f.at}]) {
				if k.flight == f {
					seqs = append(seqs, k.seq)
				}
			}
		}
	}
	slices.Sort(seqs)
	return slices.Compact(seqs)
}

func (r LogRead) worthOf(rec *lineRecord, date string) Worth {
	if r.price != nil {
		return r.price(rec, date)
	}
	return rec.worth(r.prices, date)
}

func (r LogRead) holdsLineOf(t Told) bool {
	return slices.ContainsFunc(t.linedOn(), func(day LedgerDay) bool { return r.holdsLineOn(t, day) })
}

func (r LogRead) holdsLineOn(t Told, day LedgerDay) bool {
	i, found := r.dayAt(day.Date)
	if !found {
		return false
	}
	for layer := r.days[i].keys; layer != nil; layer = layer.under {
		if slices.ContainsFunc(layer.top.byID[t.Request], func(k loggedKey) bool { return k.flight.is(t.Request, t.Sent) }) {
			return true
		}
	}
	return false
}

// A request sent just after midnight may be filed on the day before, and
// dropping that day would tell its row again.
func (r LogRead) HoldsTold(s Stream, day LedgerDay) bool {
	for t := range s.known() {
		if filed, ok := t.FiledOn(); ok && filed.Date < day.Date && toldOn(t).Date >= day.Date && r.holdsLineOn(t, filed) {
			return true
		}
	}
	return false
}

func (r LogRead) dayAt(date string) (int, bool) {
	return slices.BinarySearchFunc(r.days, date, func(d loggedDay, date string) int { return strings.Compare(d.day.Date, date) })
}

func (r LogRead) lines() iter.Seq[*loggedLine] {
	return r.linesFrom(LedgerDay{})
}

func (r LogRead) linesFrom(day LedgerDay) iter.Seq[*loggedLine] {
	return func(yield func(*loggedLine) bool) {
		for _, d := range r.days {
			if d.day.Date < day.Date {
				continue
			}
			for _, l := range d.lines.all() {
				if !yield(l) {
					return
				}
			}
		}
	}
}

func (r LogRead) ServedFrom(f LogFilter) (LedgerDay, bool) {
	unserved := r.Unserved(f)
	if len(unserved) == 0 {
		return LedgerDay{}, false
	}
	return Today(dayfile.DayStart(unserved[0].Start, 1)), true
}

// The Events take a day held through a filter, and every day before it, as not
// yet read.
func (r LogRead) wholeFrom() LedgerDay {
	day, _ := r.ServedFrom(LogFilter{})
	return day
}

func (r LogRead) firstsOn(d LedgerDay) map[string]time.Time {
	firsts := make(map[string]time.Time)
	i, found := r.dayAt(d.Date)
	if !found {
		return firsts
	}
	for _, l := range r.days[i].lines.all() {
		id := l.row.CountedSession
		if id == "" {
			continue
		}
		if at, ok := firsts[id]; !ok || l.row.At.Before(at) {
			firsts[id] = l.row.At.UTC()
		}
	}
	return firsts
}
