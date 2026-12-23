package ledger

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
)

// A digest of another Version doesn't stand, nor a day head or rows of another RowsVersion. Builder
// and Day each give a new builder for one read.
type Digester interface {
	Version() int
	Builder() DigestBuilder
	RowsVersion() int
	Day() DayBuilder
}

// Every line of the day is taken, in Follower.Day's order, before Built is called.
type DayBuilder interface {
	Take(l Line)
	Built() (DayBuilt, error)
}

// Side is a JSON value the ledger never reads. Chunks are in the order of the lines they're built
// of, empty for a day with no rows.
type DayBuilt struct {
	Side   json.RawMessage
	Chunks []BuiltChunk
}

// Rows are kept as given and never read. Meta is JSON kept in the day's head, so a reader can tell
// what a chunk holds without reading it; nil for none.
type BuiltChunk struct {
	Rows  []byte
	Count int
	Meta  json.RawMessage
}

// Every line of the read is taken, of whichever session, with the date of the file it's in, before
// Digest is called. Digest is called many times: for some of the day's sessions at a time, then
// once a pool for those in more than one. A session it leaves out that rested on a state is handed
// again, read whole, to a new builder; left out again, the day is built again at each start.
type DigestBuilder interface {
	Take(date string, l Line)
	Digest(ctx context.Context, day DigestDay) (map[string]Folded, error)
}

// JSON values of the Digester's own. Part is what this day's fold added, nil for none. Times is the
// part of it a later fold doesn't need, kept apart so it isn't read, nil for none.
type Folded struct {
	State json.RawMessage
	Part  json.RawMessage
	Times json.RawMessage
}

// Each session rests on its newest state that stands, or none, with its lines since. In is nil if
// they're folded in every pool. Otherwise each rests on its state in one pool, its Lines are that
// pool's, and a builder must also count only lines In reports as the session's own.
type DigestDay struct {
	Date       string
	Start, End time.Time
	Sessions   map[string]SessionFrom
	In         RoutedIn
}

type Option func(*options)

type options struct {
	digester  Digester
	firstPool func() string
	held      func() bool
	idlePools func(account string) (string, bool)
}

func optionsOf(opts []Option) options {
	var o options
	for _, opt := range opts {
		opt(&o)
	}
	return o
}

// A nil digester digests none.
func Digesting(digester Digester) Option {
	return func(o *options) { o.digester = digester }
}

// While held reports true, rounds neither summarise nor prune. nil holds none.
func Holding(held func() bool) Option {
	return func(o *options) { o.held = held }
}

// What passes found is held between them, so one that finds nothing changed reads no digest or
// head.
type digesting struct {
	digester Digester
	days     days
	now      func() time.Time
	// One kick at most: it stands for every kick since the pass under way began.
	kicks chan struct{}
	// Run's goroutine and DigestEnded's caller may each make a pass. passing guards every field
	// below.
	passing     sync.Mutex
	held        map[string]writtenDay
	judged      map[string]judgement
	heads       map[string]seenHead
	warned      warnings
	headsWarned warnings
	unlisted    failing
}

func newDigesting(digester Digester, d days, now func() time.Time) *digesting {
	return &digesting{digester: digester, days: d, now: now, kicks: make(chan struct{}, 1),
		held: make(map[string]writtenDay), judged: make(map[string]judgement), heads: make(map[string]seenHead),
		warned: make(warnings), headsWarned: make(warnings)}
}

// There's no pass before the first kick, which the first round gives once its summaries are
// written: a day whose summary is to be remade can't be told against its lines.
func (d *digesting) run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-d.kicks:
		}
		d.pass(ctx, d.now(), true)
	}
}

func (d *digesting) kick() {
	select {
	case d.kicks <- struct{}{}:
	default:
	}
}

// paced pauses after each build. Files built of a day are deleted once its lines are gone, even if
// the ledger holds no day.
func (d *digesting) pass(ctx context.Context, now time.Time, paced bool) {
	d.passing.Lock()
	defer d.passing.Unlock()
	if ctx.Err() != nil {
		return
	}
	listing, ok := d.days.listedNoting(&d.unlisted)
	d.prune(listing)
	if !ok {
		return
	}
	d.letGoBefore(listing.first)
	first, _, _ := dayfile.Day(listing.first)
	dates := d.days.datesBefore(dayfile.DateOf(now), first, nil, now)
	d.digestDue(ctx, dates, now, paced)
	d.logdayDue(ctx, dates, now, paced)
}

// Nothing else would let go of these: a prune leaves a day's summary, so the ledger's first day
// moves only if someone removes both.
func (d *digesting) letGoBefore(first string) {
	maps.DeleteFunc(d.held, func(date string, _ writtenDay) bool { return date < first })
	maps.DeleteFunc(d.heads, func(date string, _ seenHead) bool { return date < first })
	maps.DeleteFunc(d.judged, func(_ string, j judgement) bool {
		for date := range j.on {
			if date < first {
				return true
			}
		}
		return false
	})
}

func (d *digesting) prune(listing dayListing) {
	dir := d.days.files.Dir
	for _, date := range listing.built {
		if _, lined := slices.BinarySearch(listing.lines, date); lined {
			continue
		}
		if err := errors.Join(removed(digestFile(dir, date)), removed(partsFile(dir, date)), removed(logdayFile(dir, date)), removed(rowsFile(dir, date))); err != nil {
			d.warned.warn(d.days.logger, date, d.days.lookAt(date), "can't prune what the request ledger built of a day's lines", "error", err)
			continue
		}
		delete(d.judged, date)
		delete(d.heads, date)
		delete(d.warned, date)
		delete(d.headsWarned, date)
	}
}

// dates are from the ledger's first day to yesterday, oldest first, as a day's digest rests on
// earlier ones. It stops at a day whose lines can't be told against its summary: it might name any
// session, so no later state could be trusted.
func (d *digesting) digestDue(ctx context.Context, dates []string, now time.Time, paced bool) {
	view := d.view()
	for i, date := range dates {
		if ctx.Err() != nil {
			return
		}
		day := view.day(date)
		if _, known := day.kept(); !known {
			if i < len(dates)-1 {
				d.warned.warn(d.days.logger, date, day.look, "can't digest the request ledger's days after one whose lines can't be told against its summary")
			}
			return
		}
		if !day.look.none && d.due(dates[:i+1], view) {
			builtPaced(ctx, paced, func() { d.build(ctx, dates[:i+1], view, now) })
		}
	}
}

// It pauses as long as the build took, so builds never take more than half a core.
func builtPaced(ctx context.Context, paced bool, build func()) {
	began := time.Now()
	build()
	if paced {
		pause(ctx, time.Since(began))
	}
}

func (d *digesting) view() writerLook {
	return writerLook{days: d.days, body: d.digester.Version(), looked: make(map[string]writtenDay), find: d.find}
}

// The date is dates' last. A digest judged not due is skipped unread while it and its parts file
// look the same: forget and letGoBefore drop judgements anything else changes.
func (d *digesting) due(dates []string, view writerLook) bool {
	date := dates[len(dates)-1]
	file := d.days.digestInfo(date)
	if file == nil {
		return true
	}
	if j, judged := d.judged[date]; judged && dayfile.SameAs(j.digest, file) && d.days.partsHeld(date, j.parts) {
		return false
	}
	delete(d.judged, date)
	digest, ok := view.digest(date)
	if !ok || !holds(digest, dates, view) {
		return true
	}
	d.judged[date] = judgementOf(digest, file)
	return false
}

// It leaves out one thing stands asks: whether lines arrived on a neighbour's day. A digest that
// fails that never stands, and building it again would change nothing.
func holds(digest Digest, dates []string, view writerLook) bool {
	grounds := digestGrounds{kept: view.kept}
	named, _ := view.day(digest.Head.Day).named()
	switch {
	case !grounds.current(digest.Head.against()):
		return false
	case digest.Oversized:
		return maps.Equal(digest.RestsOn, restsOnFor(dates, view))
	case !digest.entering(named):
		return false
	}
	asked := newSessionsLookup(view.days, view).namingEach(dates, nil, wanting(make(map[string]bool), slices.Collect(maps.Keys(digest.Sessions))))
	for id, entry := range digest.Sessions {
		if !grounds.restsOn(entry.RestsOn) || !restsOnEach(entry, asked[id].naming) {
			return false
		}
	}
	return true
}

// The days naming any session of dates' last day, with the lines each keeps.
func restsOnFor(dates []string, view writerLook) map[string]int {
	named, _ := view.day(dates[len(dates)-1]).named()
	wanted := wanting(make(map[string]bool), named)
	on := make(map[string]int)
	for _, date := range dates {
		if len(view.naming(date, wanted)) > 0 {
			on[date], _ = view.kept(date)
		}
	}
	return on
}

func (d Digest) entering(ids []string) bool {
	return !slices.ContainsFunc(ids, func(id string) bool {
		_, entered := d.Sessions[id]
		return !entered
	})
}

// on are the days it was judged on: its own and those its entries rest on.
type judgement struct {
	digest fs.FileInfo
	parts  int64
	on     map[string]bool
}

func judgementOf(digest Digest, file fs.FileInfo) judgement {
	on := map[string]bool{digest.Head.Day: true}
	for date := range digest.RestsOn {
		on[date] = true
	}
	for _, e := range digest.Sessions {
		for date := range e.RestsOn {
			on[date] = true
		}
	}
	return judgement{digest: file, parts: digest.Head.PartsSize, on: on}
}

// A day not found before counts as having had nothing, as no judgement was made on it.
func (d *digesting) find(date string) writtenDay {
	l := d.days.lookAt(date)
	was, held := d.held[date]
	if !held {
		was = writtenDay{look: look{none: true}, known: true}
	} else if was.look.same(l) {
		return was
	}
	is := d.days.written(date, l)
	d.forget(date, was, is)
	d.held[date] = is
	return is
}

// If the sessions a day names change, or whether its lines can be told, every later judgement goes,
// as each walked the days naming its sessions. If only its lines change, those resting on it go.
func (d *digesting) forget(date string, was, is writtenDay) {
	wasNamed, wasEvery := was.named()
	isNamed, isEvery := is.named()
	wasLines, wasKnown := was.kept()
	isLines, isKnown := is.kept()
	switch {
	case wasEvery != isEvery || wasKnown != isKnown || !slices.Equal(wasNamed, isNamed):
		maps.DeleteFunc(d.judged, func(judged string, _ judgement) bool { return judged >= date })
	case wasLines != isLines:
		maps.DeleteFunc(d.judged, func(_ string, j judgement) bool { return j.on[date] })
	}
}

// If the day changed while it was built, nothing is written and it's due again.
func (d *digesting) build(ctx context.Context, dates []string, view writerLook, now time.Time) {
	date := dates[len(dates)-1]
	looked := view.day(date).look
	digest, parts, err := d.digestOf(ctx, dates, view, now)
	head := digest.Head
	switch {
	case ctx.Err() != nil || !d.days.lookAt(date).same(looked):
		return
	case err == nil:
		digest, err = d.days.writeDigest(digest, parts)
	}
	if errors.Is(err, errStoredTooLarge) {
		digest, err = d.days.writeDigest(Digest{Head: head, Oversized: true, RestsOn: restsOnFor(dates, view)}, nil)
	}
	if err != nil {
		d.warned.warn(d.days.logger, date, looked, "can't digest a day of the request ledger", "error", err)
		return
	}
	delete(d.warned, date)
	if file := d.days.digestInfo(date); file != nil {
		d.judged[date] = judgementOf(digest, file)
	}
	d.days.logger.Info("digested a day of the request ledger", "day", date, "sessions", len(digest.Sessions), "oversized", digest.Oversized)
}

// A session whose state couldn't be folded onto is read again whole, so a spoiled state isn't
// rested on day after day. With errStoredTooLarge, the head alone is given.
func (d *digesting) digestOf(ctx context.Context, dates []string, view writerLook, now time.Time) (Digest, map[stateKey]builtPart, error) {
	date := dates[len(dates)-1]
	day := view.day(date)
	start, end, _ := dayfile.Day(date)
	head := DigestHead{Body: view.body, Day: date, Start: start, End: end, SummaryLines: day.lines}
	var err error
	if head.Lines, head.Early, head.Late, err = d.days.arrivals(date, start, end); err != nil {
		return Digest{}, nil, err
	}
	named, _ := day.named()
	lookup := newSessionsLookup(d.days, view)
	sessions, folded, err := d.readFolded(ctx, lookup, head, dates, named, func(string) Rest { return RestToFold }, now)
	if err != nil {
		return Digest{Head: head}, nil, err
	}
	if spoiled := unfolded(sessions, folded); len(spoiled) > 0 {
		whole, again, err := d.readFolded(ctx, lookup, head, dates, spoiled, func(string) Rest { return RestWhole }, now)
		if err != nil {
			return Digest{Head: head}, nil, err
		}
		for id, f := range again {
			sessions[id], folded[id] = whole[id], f
		}
	}
	return Digest{Head: head, Sessions: entriesOf(sessions, folded)}, partsOf(folded), nil
}

// Each call makes its own builder, as one must take only its own read's lines.
func (d *digesting) readFolded(ctx context.Context, lookup *sessionsLookup, head DigestHead, dates, ids []string, rest func(id string) Rest, now time.Time) (map[string]SessionFrom, map[string]sessionFolded, error) {
	build := d.digester.Builder()
	sessions := lookup.foldable(dates, ids, rest, now, build.Take)
	folded, err := d.fold(ctx, build, head, sessions)
	if err == nil {
		err = d.foldApart(ctx, lookup, build, head, sessions, folded)
	}
	return sessions, folded, err
}

// A nil restsOn means a day it rests on can't be told, so its state can't be kept.
func (l *sessionsLookup) foldable(dates, ids []string, rest func(id string) Rest, now time.Time, take func(date string, l Line)) map[string]SessionFrom {
	sessions := l.asOf(dates, nil, wanting(make(map[string]bool), ids), rest, newSessionsRead(now, take))
	maps.DeleteFunc(sessions, func(_ string, s SessionFrom) bool { return s.restsOn == nil })
	return sessions
}

// apart is in pool order, and empty for a session in one pool.
type sessionFolded struct {
	state json.RawMessage
	part  builtPart
	apart []poolFolded
}

type poolFolded struct {
	pools []string
	state json.RawMessage
	part  builtPart
}

// A session still resting on the day's own digest is kept as it's folded there. One build gives
// nothing of is left out.
func (d *digesting) fold(ctx context.Context, build DigestBuilder, head DigestHead, sessions map[string]SessionFrom) (map[string]sessionFolded, error) {
	handing := maps.Clone(sessions)
	maps.DeleteFunc(handing, func(_ string, s SessionFrom) bool { return s.restingOn(head.Day) })
	given, err := d.foldSome(ctx, build, head, handing)
	if err != nil {
		return nil, err
	}
	folded := make(map[string]sessionFolded, len(sessions))
	for id, s := range sessions {
		if s.restingOn(head.Day) {
			if f, ok := d.keptFolded(head.Day, s); ok {
				folded[id] = f
			}
			continue
		}
		f, ok := given[id]
		if !ok {
			continue
		}
		part, err := builtPartOf(s.BaseDate(), f.Part, f.Times)
		if err != nil {
			return nil, fmt.Errorf("fold %s of %s: %w", id, head.Day, err)
		}
		folded[id] = sessionFolded{state: f.State, part: part}
	}
	return folded, nil
}

// A few at a time, so their size is weighed before the rest are folded: each fold reads every
// answer of the session's days.
const foldAtOnce = 256

func (d *digesting) foldSome(ctx context.Context, build DigestBuilder, head DigestHead, sessions map[string]SessionFrom) (map[string]Folded, error) {
	given := make(map[string]Folded, len(sessions))
	var size int64
	for ids := range slices.Chunk(slices.Sorted(maps.Keys(sessions)), foldAtOnce) {
		some := make(map[string]SessionFrom, len(ids))
		for _, id := range ids {
			some[id] = sessions[id]
		}
		gave, err := build.Digest(ctx, DigestDay{Date: head.Day, Start: head.Start, End: head.End, Sessions: some})
		if err != nil {
			return nil, err
		}
		for id, f := range gave {
			given[id] = f
			size += int64(len(f.State))
		}
		if most := d.days.storedMost(); size > most {
			return nil, tooLargeFor(most)
		}
	}
	return given, nil
}

// Parts are copied without inflating them. false means one is missing or damaged, so the session
// must be folded afresh.
func (d *digesting) keptFolded(date string, s SessionFrom) (sessionFolded, bool) {
	part, ok := d.keptPartOf(date, s.Base.Part)
	if !ok {
		return sessionFolded{}, false
	}
	f := sessionFolded{state: s.Base.State, part: part}
	for _, st := range s.Base.Apart {
		part, ok := d.keptPartOf(date, st.Part)
		if !ok {
			return sessionFolded{}, false
		}
		f.apart = append(f.apart, poolFolded{pools: st.Pools, state: st.State, part: part})
	}
	return f, true
}

func (d *digesting) keptPartOf(date string, ref *PartRef) (builtPart, bool) {
	if ref == nil {
		return builtPart{}, false
	}
	part, err := d.days.keptPart(date, *ref)
	return part, err == nil
}

// For sessions in more than one pool. One that can't be folded in one of its pools is removed from
// folded, to be read again whole.
func (d *digesting) foldApart(ctx context.Context, lookup *sessionsLookup, build DigestBuilder, head DigestHead, sessions map[string]SessionFrom, folded map[string]sessionFolded) error {
	folds, apart, failed := d.pooledFolds(lookup, head, sessions, folded)
	given := make(map[string]map[string]poolFolded, len(folds))
	for _, pool := range slices.Sorted(maps.Keys(folds)) {
		f := folds[pool]
		maps.DeleteFunc(f.sessions, func(id string, _ SessionFrom) bool { return failed[id] })
		gave, err := build.Digest(ctx, DigestDay{Date: head.Day, Start: head.Start, End: head.End, Sessions: f.sessions, In: f.in})
		if err != nil {
			return err
		}
		given[pool] = make(map[string]poolFolded, len(gave))
		for id, s := range f.sessions {
			g, ok := gave[id]
			if !ok {
				failed[id] = true
				continue
			}
			part, err := builtPartOf(s.BaseDate(), g.Part, g.Times)
			if err != nil {
				return fmt.Errorf("fold %s of %s in %q: %w", id, head.Day, pool, err)
			}
			given[pool][id] = poolFolded{state: g.State, part: part}
		}
	}
	maps.DeleteFunc(folded, func(id string, _ sessionFolded) bool { return failed[id] })
	for id, pools := range apart {
		f, ok := folded[id]
		if !ok {
			continue
		}
		for _, p := range pools {
			in := given[p.pool][id]
			in.pools = p.pools
			f.apart = append(f.apart, in)
		}
		folded[id] = f
	}
	return nil
}

// The sessions each rest on their state in the pool.
type pooledFold struct {
	in       RoutedIn
	sessions map[string]SessionFrom
}

type poolApart struct {
	pool  string
	pools []string
}

type sessionIn struct {
	poolApart
	in   RoutedIn
	from SessionFrom
}

// split asks for the first pool's id only if a line named no pool. The last result holds sessions
// whose state in a pool can't be rested on.
func (d *digesting) pooledFolds(lookup *sessionsLookup, head DigestHead, sessions map[string]SessionFrom, folded map[string]sessionFolded) (map[string]pooledFold, map[string][]poolApart, map[string]bool) {
	split := make(map[string][]string)
	for id, s := range sessions {
		if _, ok := folded[id]; ok && !s.restingOn(head.Day) {
			if pools := s.pools(); len(pools) > 1 {
				split[id] = pools
			}
		}
	}
	var first string
	for _, pools := range split {
		if slices.Contains(pools, "") {
			first = d.days.firstPoolID()
			break
		}
	}
	folds, apart, failed := make(map[string]pooledFold), make(map[string][]poolApart), make(map[string]bool)
	for id, pools := range split {
		groups := poolsApart(pools, first)
		if len(groups) < 2 {
			continue
		}
		in, ok := lookup.apartIn(id, sessions[id], groups, first)
		if !ok {
			failed[id] = true
			continue
		}
		for _, p := range in {
			f, ok := folds[p.pool]
			if !ok {
				f = pooledFold{in: p.in, sessions: make(map[string]SessionFrom)}
				folds[p.pool] = f
			}
			f.sessions[id] = p.from
			apart[id] = append(apart[id], p.poolApart)
		}
	}
	return folds, apart, failed
}

// false if its state in one of the pools can't be rested on.
func (l *sessionsLookup) apartIn(id string, from SessionFrom, groups [][]string, first string) ([]sessionIn, bool) {
	in := make([]sessionIn, len(groups))
	for i, g := range groups {
		pool := poolOf(g, first)
		routed := routedIn(pool, first)
		base, parts, ok := l.restingIn(id, from, routed)
		if !ok {
			return nil, false
		}
		in[i] = sessionIn{pool: pool, pools: g, in: routed, from: SessionFrom{Base: base, Parts: parts, Lines: linesIn(from.Lines, routed), restsOn: from.restsOn}}
	}
	return in, true
}

func linesIn(lines []Line, in RoutedIn) []Line {
	var kept []Line
	for i := range lines {
		if in(lines[i].Pool) {
			kept = append(kept, lines[i])
		}
	}
	return kept
}

func unfolded(sessions map[string]SessionFrom, folded map[string]sessionFolded) []string {
	var ids []string
	for id, s := range sessions {
		if _, ok := folded[id]; !ok && s.Base != nil {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids
}

func (s SessionFrom) restingOn(date string) bool {
	return s.Base != nil && s.Base.Date == date
}

func (s SessionFrom) BaseDate() string {
	if s.Base == nil {
		return ""
	}
	return s.Base.Date
}

func entriesOf(sessions map[string]SessionFrom, folded map[string]sessionFolded) map[string]DigestEntry {
	entries := make(map[string]DigestEntry, len(sessions))
	for id, s := range sessions {
		if f, ok := folded[id]; ok {
			entries[id] = DigestEntry{RestsOn: s.restsOn, Pools: s.pools(), State: f.state, Apart: listAs(f.apart, poolFolded.kept)}
		}
	}
	return entries
}

func (f poolFolded) kept() PoolState {
	return PoolState{Pools: f.pools, State: f.state}
}

// The base's pools and those of the lines after it.
func (s SessionFrom) pools() []string {
	var pools []string
	if s.Base != nil {
		pools = slices.Clone(s.Base.Pools)
	}
	for i := range s.Lines {
		pools = RecordingPool(pools, s.Lines[i].Pool)
	}
	return pools
}

func partsOf(folded map[string]sessionFolded) map[stateKey]builtPart {
	parts := make(map[stateKey]builtPart)
	add := func(key stateKey, part builtPart) {
		if part.part != nil {
			parts[key] = part
		}
	}
	for id, f := range folded {
		add(stateKey{id: id}, f.part)
		for i, p := range f.apart {
			add(stateKey{id: id, apart: i + 1}, p.part)
		}
	}
	return parts
}

// "" if the ledger wasn't told.
func (d days) firstPoolID() string {
	if d.firstPool == nil {
		return ""
	}
	return d.firstPool()
}

// Each day is warned of once while it looks as it did.
type warnings map[string]look

func (w warnings) warn(logger *slog.Logger, date string, l look, msg string, args ...any) {
	if was, warned := w[date]; !warned || !was.same(l) {
		logger.Warn(msg, append([]any{"day", date}, args...)...)
	}
	w[date] = l
}

func pause(ctx context.Context, d time.Duration) {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}

// lines counts unread lines too. early and late are lines a change of time zone filed under this
// day.
func (d days) arrivals(date string, start, end time.Time) (lines, early, late int, err error) {
	lines, _, err = dayfile.ReadDay(d.files, date, lineIn, func(line Line) bool {
		switch at := line.At; {
		case at.Before(start):
			early++
		case !at.Before(end):
			late++
		}
		return true
	})
	return lines, early, late, err
}
