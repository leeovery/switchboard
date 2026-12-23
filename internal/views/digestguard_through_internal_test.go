package views

import (
	"fmt"
	"iter"
	"maps"
	"math/rand/v2"
	"reflect"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/events"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/score"
	"github.com/leeovery/switchboard/internal/status"
)

// The Log read back through filters must show what it shows with every day read
// whole. What was read is told by what the ledger was asked.

const (
	filteredSkipped       = "a past day read through a filter from its rows, standing in more than one chunk, some read and others skipped by their metas"
	filteredRuledOut      = "a past day of lines read through a filter its summaries and those beside it rule out, neither its rows nor its lines read"
	filteredBeside        = "a past day read through a filter its own summary rules out but one beside it doesn't, read of its rows, none of their chunks"
	filteredToldHidden    = "a past day read whole through a filter hiding the line of a request the stream tells of, filed there, the line held"
	filteredToldElsewhere = "a past day read whole through a filter of an account, the stream telling of a request filed there on another account than its line's"
	filteredToldAcross    = "a past day read whole through a filter hiding the line of a request the stream tells of as sent half a minute into the next, on another account, the next read whole too"
	filteredLate          = "a late line filed onto a day the Log holds through a filter, the day read again whole and taken in through it"
	filteredLateTold      = "a late line of a request the stream tells of, filed onto a day the Log holds through a filter keeping none like it"
	filteredYesterdayRaw  = "at 00:01, the day before read through a filter from its lines, its head yet to be built"
	filteredYesterdayLate = "at 00:59, the day before read through a filter from its lines, its head yet to be built"
	filteredRowsAside     = "a day before yesterday read through a filter from its lines, its head or its rows not standing"
	filteredOtherZone     = "a past day read through a filter from its lines, its head built in another time zone"
	filteredDamaged       = "a past day read through a filter from its lines, its rows standing, a chunk of them the filter chose won't read"
	filteredFacetsApart   = "a chunk read through a filter of an account and a model, its meta counting each, none of its rows of both"
	filteredFailedAlone   = "the failed alone, no past day of lines ruled out by its summaries, a chunk of a day's rows counting no failure skipped by its meta"
	filteredIDAcross      = "a line with an id given twice across an edge of a day's chunks, read through a filter keeping it, both chunks read"
	filteredIdlessAcross  = "a line without an id given twice across an edge of a day's chunks, read through a filter keeping it, both chunks read"
	filteredCopyElsewhere = "a line given twice in a chunk, on one account and then another, read through a filter of the second's alone"
)

// Not the filter's changes or today becoming yesterday, which the watch's tests
// hold.
var filteredMoments = []string{
	filteredSkipped, filteredRuledOut, filteredBeside, filteredToldHidden, filteredToldElsewhere, filteredToldAcross, filteredLate, filteredLateTold,
	filteredYesterdayRaw, filteredYesterdayLate, filteredRowsAside, filteredOtherZone, filteredDamaged, filteredFacetsApart, filteredFailedAlone,
	filteredIDAcross, filteredIdlessAcross, filteredCopyElsewhere,
}

type throughKind func(r *rand.Rand, ids filterIDs) LogFilter

var (
	ofASession throughKind = func(r *rand.Rand, ids filterIDs) LogFilter {
		return LogFilter{Sessions: oneOf(r, ids.sessions)}
	}
	ofAnAccount throughKind = func(r *rand.Rand, ids filterIDs) LogFilter {
		return LogFilter{Accounts: oneOf(r, ids.accounts)}
	}
	ofAModel throughKind = func(r *rand.Rand, ids filterIDs) LogFilter {
		return LogFilter{Models: oneOf(r, ids.models)}
	}
	ofAnAccountsModel throughKind = func(r *rand.Rand, ids filterIDs) LogFilter {
		return LogFilter{Accounts: oneOf(r, ids.accounts), Models: oneOf(r, ids.models)}
	}
	failedAlone throughKind = func(*rand.Rand, filterIDs) LogFilter {
		return LogFilter{Failed: true}
	}
	failedOfASession throughKind = func(r *rand.Rand, ids filterIDs) LogFilter {
		return LogFilter{Sessions: oneOf(r, ids.sessions), Failed: true}
	}
)

// Neither of a pair serves the other. An account with the failed alone is
// crowdedSeed's, which gives a line again on another account.
var throughPairs = [][2]throughKind{
	{ofASession, ofASession},
	{ofAnAccount, failedAlone},
	{ofASession, ofAModel},
	{ofAnAccountsModel, failedOfASession},
}

func oneOf(r *rand.Rand, ids []string) []string {
	return []string{ids[r.IntN(len(ids))]}
}

func (k throughKind) drawn(r *rand.Rand, ids filterIDs) LogFilter {
	f := k(r, ids)
	f.Kinds = slices.DeleteFunc(RowKinds(), func(RowKind) bool { return r.IntN(2) == 0 })
	return f
}

func (b backThrough) crossingOf(r *rand.Rand, k throughKind, f LogFilter) LogFilter {
	b.w.t.Helper()
	ids := idsOf(b.w.lines)
	for range 100 {
		if c := k.drawn(r, ids); !f.through().serves(c) && !c.through().serves(f) {
			return c
		}
	}
	b.w.t.Fatalf("%s at %v: of a hundred filters drawn, none crosses %+v", b.w.name, b.now, f)
	return LogFilter{}
}

func (b backThrough) widerThan(r *rand.Rand, f LogFilter, ids filterIDs) LogFilter {
	b.w.t.Helper()
	for range 100 {
		if wider := widened(r, f, ids); !f.through().serves(wider) {
			return wider
		}
	}
	b.w.t.Fatalf("%s at %v: of a hundred filters drawn serving %+v, it serves each", b.w.name, b.now, f)
	return LogFilter{}
}

func (w *spread) sameFiltered(m moment) {
	w.t.Helper()
	r := rand.New(rand.NewPCG(w.seed, uint64(m.i)))
	b := backThrough{w: w, l: readingOnce().through(w.based), now: m.now, from: threeBack(m.now), s: w.throughStream(m)}
	ids, turn := b.ids(), (m.i+m.i/4)%2
	pair := throughPairs[slices.Index(spreadSeeds, w.seed)]
	f := pair[turn].drawn(r, ids)
	crossing := b.crossingOf(r, pair[1-turn], f)
	read := b.read(HoldSessions(w.prices.read), f)
	var held HeldSessions
	b.whole, held = readBeside(readRaw{b.l}, read.held, wholly, b.from, b.s, m.now)
	b.toldHeld(read, f)
	across := b.read(held, crossing)
	w.noteThrough(m, b, f, read)
	w.noteThrough(m, b, crossing, across)
	want := b.shown(b.whole, f)
	b.alike("its past days read through it", f, read, want)
	b.alike("its past days read through it", crossing, across, b.shown(b.whole, crossing))
	b.alike("its past days read through a wider one", f, b.read(held, b.widerThan(r, f, ids)), want)
	b.unserved(across, f, crossing)
	refiltered := b.refiltered(across, f, crossing)
	b.alike(fmt.Sprintf("its past days read through %+v, then again through their join", crossing), f, filteredRead{read: refiltered, asked: across.asked}, want)
	b.sameNewSince(across.read, refiltered, f, crossing)
	w.sameLate(b, held, f, want)
	b.sameEvents(read, f, held)
}

func (b backThrough) unserved(fr filteredRead, f, crossing LogFilter) {
	w := b.w
	w.t.Helper()
	if len(b.filteredOn(crossing)) == 0 {
		return
	}
	said := fmt.Sprintf("%s at %v: the Log through %+v, its past days read through %+v", w.name, b.now, f, crossing)
	if fr.read.Serves(f) {
		w.t.Errorf("%s, serves it", said)
	}
	if through := fr.read.Through(f, crossing); !through.Equal(crossing) {
		w.t.Errorf("%s, has its Requests built through %+v", said, through)
	}
}

func (b backThrough) refiltered(fr filteredRead, f, crossing LogFilter) LogRead {
	w := b.w
	w.t.Helper()
	read, held := fr.read, fr.held
	for _, day := range read.Unserved(f) {
		var fresh *HeldSessions
		read, fresh, _ = read.Refiltered(fr.asked, ReadDay(fr.asked, day.Date, read.RefilterThrough(day.Date, f, b.s), PoolRead{}), held, b.s, b.now)
		if fresh != nil {
			held = held.With(*fresh)
		}
		said := fmt.Sprintf("%s at %v: the Log through %+v, its past days read through %+v, %s read again", w.name, b.now, f, crossing, day.Date)
		if i, _ := read.dayAt(day.Date); !read.days[i].through.serves(f) || !read.days[i].through.serves(crossing) {
			w.t.Errorf("%s, is held through %+v, which doesn't serve both", said, read.days[i].through)
		}
		if shown := read.Through(f, crossing); !read.Serves(shown) {
			w.t.Errorf("%s, serves not %+v, which its Requests are built through", said, shown)
		}
	}
	return read
}

func (b backThrough) sameNewSince(across, refiltered LogRead, f, crossing LogFilter) {
	b.w.t.Helper()
	start, _, _ := dayfile.Day(b.from)
	table := func(read LogRead, f LogFilter) LogTable {
		return LogRows(LogSources{From: start, Read: read, Stream: b.s, Filter: f, Now: b.now})
	}
	got := table(refiltered, f).NewSince(table(across, crossing).Mark())
	if want := table(b.whole, f).NewSince(table(b.whole, crossing).Mark()); got != want {
		b.w.t.Errorf("%s at %v: the Log paused through %+v, its past days read through it, then again for %+v, counts %d rows come since; want %d, as with every day whole",
			b.w.name, b.now, crossing, f, got, want)
	}
}

func (b backThrough) filteredOn(f LogFilter) []string {
	var dates []string
	for day := dayfile.DayStart(b.now, -1); dayfile.DateOf(day) >= b.from; day = dayfile.DayStart(day, -1) {
		if date := dayfile.DateOf(day); !f.ThroughOn(b.s, date).whole() {
			dates = append(dates, date)
		}
	}
	return dates
}

func (b backThrough) ids() filterIDs {
	w := b.w
	for _, date := range slices.Sorted(maps.Keys(w.spoiled)) {
		if date < b.from || !w.stillSpoiled(date) {
			continue
		}
		rows, ok := b.l.DayRows(date, RowsVersion)
		if !ok || len(rows.Chunks) == 0 {
			continue
		}
		meta, err := chunkMetaOf(rows.Chunks[0].Meta)
		if err != nil {
			w.t.Fatalf("%s at %v: the meta of the first chunk of %s's rows won't read: %v", w.name, b.now, date, err)
		}
		c := &meta.lines
		ids := filterIDs{accounts: slices.Sorted(maps.Keys(c.Accounts)), models: slices.Sorted(maps.Keys(c.Models)), sessions: slices.Sorted(maps.Keys(c.Sessions))}
		if len(ids.accounts) > 0 && len(ids.models) > 0 && len(ids.sessions) > 0 {
			return ids
		}
	}
	if _, t, ok := b.toldAcrossMidnight(); ok {
		return filterIDs{accounts: []string{t.Account}, models: []string{t.Model}, sessions: []string{t.Session}}
	}
	return idsOf(w.lines)
}

func wholly(string) LogFilter {
	return LogFilter{}
}

type backThrough struct {
	w     *spread
	l     Ledger
	now   time.Time
	from  string
	s     Stream
	whole LogRead
}

type filteredRead struct {
	read  LogRead
	held  HeldSessions
	asked *daysAsked
}

func (b backThrough) read(held HeldSessions, f LogFilter) filteredRead {
	asked := askingDays(b.l)
	return b.readOf(asked, asked, held, f)
}

func (b backThrough) readOf(l Ledger, asked *daysAsked, held HeldSessions, f LogFilter) filteredRead {
	read, held := readBeside(l, held, func(date string) LogFilter { return f.ThroughOn(b.s, date) }, b.from, b.s, b.now)
	return filteredRead{read: read, held: held, asked: asked}
}

func (b backThrough) shown(read LogRead, f LogFilter) []any {
	return shownThrough(b.l, read, f, b.from, b.s, b.w.prices.read, b.now)
}

func (b backThrough) alike(how string, f LogFilter, fr filteredRead, want []any) {
	w := b.w
	w.t.Helper()
	said := fmt.Sprintf("%s at %v: the Log through %+v, %s, back to %s", w.name, b.now, f, how, b.from)
	if !fr.read.Serves(f) {
		w.t.Errorf("%s, serves it not", said)
		return
	}
	if got := b.shown(fr.read, f); !reflect.DeepEqual(got, want) {
		w.t.Errorf("%s, shows otherwise than with every day whole\n%s", said, unlike(got, want))
	}
	b.sameWritten(said, fr)
}

func (b backThrough) sameWritten(said string, fr filteredRead) {
	b.w.t.Helper()
	if wrote, want := fr.read.WrittenTo(), fr.asked.handedEnd(); !wrote.Equal(want) {
		b.w.t.Errorf("%s, tells the ledger last wrote at %v, want %v, as the records it was handed end", said, wrote, want)
	}
}

func (b backThrough) sameEvents(fr filteredRead, f LogFilter, held HeldSessions) {
	w := b.w
	w.t.Helper()
	happened := ReadEvents(w.eventsBy(b.from, b.now), dayOf(b.from).Start, b.now)
	shown := func(from string, read LogRead, held HeldSessions) []any {
		return eventsShown(LogEventSources{
			From: dayOf(from).Start, Events: happened, Held: held, Read: read, Oldest: OldestDay{Day: dayOf(b.from), Keep: 30 * 24 * time.Hour}, Now: b.now,
		})
	}
	said := fmt.Sprintf("%s at %v: the Log's Events, back to %s", w.name, b.now, b.from)
	first := b.from
	if filtered := b.filteredOn(f); len(filtered) > 0 {
		first = nextDate(filtered[0])
	}
	without, _ := readBeside(readRaw{b.l}, fr.held, wholly, first, b.s, b.now)
	if got, want := shown(first, fr.read, fr.held), shown(first, without, fr.held); !reflect.DeepEqual(got, want) {
		w.t.Errorf("%s, of a read holding a day before %s through a filter, show otherwise than of the read whole from it\n%s", said, first, unlike(got, want))
	}
	refiltered, _ := refilteredAll(fr.asked, fr.read, held, LogFilter{}, b.s, b.now)
	if got, want := shown(b.from, refiltered, held), shown(b.from, b.whole, held); !reflect.DeepEqual(got, want) {
		w.t.Errorf("%s, each day held through a filter read again whole, show otherwise than of the read with every day whole\n%s", said, unlike(got, want))
	}
	b.sameWritten(said+", each day held through a filter read again whole", filteredRead{read: refiltered, asked: fr.asked})
}

func (w *spread) eventsBy(from string, now time.Time) eventFiles {
	run, accounts := dayOf(from).Start, idsOf(w.lines).accounts
	var filed eventFiles
	for day := run; ; day = dayfile.DayStart(day, 1) {
		at := day.Add(30 * time.Second)
		if at.After(now) {
			return filed
		}
		var last *ledger.Line
		for i := range w.lines {
			if l := &w.lines[i]; isRequest(l) && l.At.Before(at) && (last == nil || l.At.After(last.At)) {
				last = l
			}
		}
		if last == nil {
			continue
		}
		to := accounts[(slices.Index(accounts, last.Account)+1)%len(accounts)]
		for _, e := range []status.Event{
			{At: at, Kind: status.EventCap, Account: last.Account},
			{At: at.Add(time.Second), Kind: status.EventMoved, Session: last.Session, From: last.Account, To: to},
		} {
			e.ID = len(filed) + 1
			filed = append(filed, events.Line{Event: e, Run: run})
		}
	}
}

func threeBack(now time.Time) string {
	return dayfile.DateOf(dayfile.DayStart(now, -3))
}

func (w *spread) throughStream(m moment) Stream {
	if (m.i/4+int(w.seed))%2 == 0 {
		if _, t, ok := w.acrossMidnight(m.now); ok {
			return Stream{Requests: map[string]Told{t.Request: t}}
		}
		return Stream{}
	}
	s, told := logStream(m), toldBack(w.lines, []string{threeBack(m.now)})
	for id, t := range told.Requests {
		t.Account = w.nextAccount(t.Account)
		told.Requests[id] = t
	}
	maps.Copy(told.Requests, s.Requests)
	s.Requests = told.Requests
	return s
}

func (w *spread) acrossMidnight(now time.Time) (ledger.Line, Told, bool) {
	from, today := threeBack(now), Today(now)
	for _, l := range w.lines {
		midnight := dayfile.DayStart(l.At, 1)
		sent := midnight.Add(30 * time.Second)
		if l.Request == "" || !isRequest(&l) || midnight.Sub(l.At) > 10*time.Minute || !ended(&l).After(sent) || Today(l.At).Date < from ||
			!sent.Before(today.Start) {
			continue
		}
		t := toldOf(&l)
		t.Sent, t.Account = sent, spareAccount
		return l, t, true
	}
	return ledger.Line{}, Told{}, false
}

func (b backThrough) toldHeld(fr filteredRead, f LogFilter) {
	w := b.w
	w.t.Helper()
	_, t, ok := b.toldAcrossMidnight()
	if !ok {
		return
	}
	said := fmt.Sprintf("%s at %v: %s, told as sent at %v", w.name, b.now, t.Request, t.Sent)
	for _, day := range []LedgerDay{Today(t.Sent.Add(-arrivesWithin)), Today(t.Sent)} {
		if i, held := fr.read.dayAt(day.Date); held && !fr.read.days[i].through.whole() {
			w.t.Errorf("%s, the Log through %+v holds %s through %+v", said, f, day.Date, fr.read.days[i].through)
		}
	}
	held := false
	for l := range b.whole.lines() {
		held = held || t.filedAs(l.flight)
	}
	if held && b.whole.ShowsTold(t, dayOf(b.from)) {
		w.t.Errorf("%s, the Log read with every day whole holds its line, yet shows the row the stream tells of it", said)
	}
}

// No line of a spread world names spare, so a filter of it rules out every day.
const spareAccount = "spare"

func (b backThrough) toldAcrossMidnight() (ledger.Line, Told, bool) {
	l, t, ok := b.w.acrossMidnight(b.now)
	told, tells := b.s.Requests[t.Request]
	return l, t, ok && tells && told.Sent.Equal(t.Sent)
}

func (w *spread) nextAccount(account string) string {
	accounts := idsOf(w.lines).accounts
	if i := slices.Index(accounts, account); i >= 0 {
		return accounts[(i+1)%len(accounts)]
	}
	return account
}

func (b backThrough) toldAcross(read LogRead, f LogFilter) bool {
	l, t, ok := b.toldAcrossMidnight()
	if !ok {
		return false
	}
	rest := b.s
	rest.Requests = maps.Clone(b.s.Requests)
	delete(rest.Requests, t.Request)
	filed := Today(l.At).Date
	for _, date := range []string{filed, Today(t.Sent).Date} {
		if i, held := read.dayAt(date); !held || !read.days[i].through.whole() || f.ThroughOn(rest, date).whole() {
			return false
		}
	}
	if slices.ContainsFunc(ReadDay(b.l, filed, f.ThroughOn(rest, filed), PoolRead{}).records, func(r lineRecord) bool { return t.filedAs(r.flight) }) {
		return false
	}
	i, _ := read.dayAt(filed)
	told := rowChoice{account: t.Account, model: t.Model, session: t.Session}
	for _, line := range read.days[i].lines.all() {
		if t.filedAs(line.flight) && t.Account != line.row.Account && !f.chose(&line.row) && f.chosen(told) {
			return true
		}
	}
	return false
}

func (w *spread) sameLate(b backThrough, held HeldSessions, f LogFilter, want []any) {
	w.t.Helper()
	var dates []string
	for _, l := range w.filedLate {
		if date := Today(l.At).Date; date >= b.from {
			dates = append(dates, date)
		}
	}
	if len(dates) == 0 {
		return
	}
	asked := askingDays(b.l)
	before := b.readOf(unfiled{Ledger: asked, lines: w.filedLate}, asked, held, f)
	if told, ok := w.toldLate(before.read, b.s); ok {
		w.met[filteredLateTold] = true
		b.s = told
		b.whole, _ = readBeside(readRaw{b.l}, held, wholly, b.from, b.s, b.now)
		want = b.shown(b.whole, f)
	}
	taking := LogTaking{Held: before.held, Stream: b.s, Now: b.now}
	read := before.read
	for _, date := range slices.Compact(slices.Sorted(slices.Values(dates))) {
		if i, held := read.dayAt(date); held && !read.days[i].through.whole() {
			w.met[filteredLate] = true
		}
		read = read.Taken(read.RecordsToTake(asked.Day(date)), true, taking)
	}
	b.alike(fmt.Sprintf("read before the late lines on %v were filed, then taken in", dates), f, filteredRead{read: read, asked: asked}, want)
}

func (w *spread) toldLate(read LogRead, s Stream) (Stream, bool) {
	for _, l := range w.filedLate {
		i, held := read.dayAt(Today(l.At).Date)
		if rec := lineRecordOf(&l); l.Request == "" || !held || read.days[i].through.whole() || read.days[i].through.keeps(&rec) {
			continue
		}
		told := s
		told.Requests = maps.Clone(s.Requests)
		if told.Requests == nil {
			told.Requests = make(map[string]Told)
		}
		told.Requests[l.Request] = toldOf(&l)
		return told, true
	}
	return s, false
}

func (w *spread) noteThrough(m moment, b backThrough, f LogFilter, fr filteredRead) {
	today := Today(m.now)
	var past []string
	for _, d := range fr.read.days {
		if d.day.Date >= today.Date {
			continue
		}
		past = append(past, d.day.Date)
		if !d.through.whole() {
			w.noteDayThrough(m, b, f, fr, d.day.Date)
		}
	}
	if f.Failed && len(f.Sessions) == 0 {
		read := !slices.ContainsFunc(w.filedDates(), func(date string) bool { return date >= b.from && date < today.Date && fr.asked.unread(date) })
		w.met[filteredFailedAlone] = w.met[filteredFailedAlone] || read && slices.ContainsFunc(past, fr.asked.skipsAny)
	}
	w.met[filteredToldHidden] = w.met[filteredToldHidden] || toldHidden(fr.read, f, b.s, today)
	w.met[filteredToldElsewhere] = w.met[filteredToldElsewhere] || toldElsewhere(fr.read, f, b.s, today)
	w.met[filteredToldAcross] = w.met[filteredToldAcross] || b.toldAcross(fr.read, f)
}

func (w *spread) noteDayThrough(m moment, b backThrough, f LogFilter, fr filteredRead, date string) {
	a := fr.asked
	yesterday := date == yesterdayOf(Today(m.now))
	unbuilt := yesterday && m.now.Hour() == 0 && a.ofLines(date) && !w.headBuilt(date)
	beside := a.rows[date] != nil && !a.ofLines(date) && len(a.chunks[date]) == 0 && !slices.ContainsFunc(b.l.DaysOn([]string{date}), f.through().mayKeep)
	id, idless := a.givenAcross(date, f)
	for _, moment := range []struct {
		name string
		met  bool
	}{
		{name: filteredSkipped, met: a.skipsSome(date)},
		{name: filteredRuledOut, met: a.unread(date) && w.filedOn(date)},
		{name: filteredBeside, met: beside},
		{name: filteredYesterdayRaw, met: unbuilt && m.now.Minute() < 30},
		{name: filteredYesterdayLate, met: unbuilt && m.now.Minute() >= 30},
		{name: filteredRowsAside, met: !yesterday && a.rowsAside(date)},
		{name: filteredOtherZone, met: a.rowsAside(date) && w.headMade != nil && *w.headMade == headUpset{date: date, moment: foundOtherZone}},
		{name: filteredDamaged, met: a.damaged(date)},
		{name: filteredFacetsApart, met: a.keptApart(date, f)},
		{name: filteredIDAcross, met: id},
		{name: filteredIdlessAcross, met: idless},
		{name: filteredCopyElsewhere, met: a.keptSecond(date, f)},
	} {
		w.met[moment.name] = w.met[moment.name] || moment.met
	}
}

func toldHidden(read LogRead, f LogFilter, s Stream, today LedgerDay) bool {
	for l := range toldOnWhole(read, s, today) {
		if !f.whole() && !f.chose(&l.row) {
			return true
		}
	}
	return false
}

func toldElsewhere(read LogRead, f LogFilter, s Stream, today LedgerDay) bool {
	for l, t := range toldOnWhole(read, s, today) {
		if len(f.Accounts) > 0 && t.Account != l.row.Account {
			return true
		}
	}
	return false
}

func toldOnWhole(read LogRead, s Stream, today LedgerDay) iter.Seq2[*loggedLine, Told] {
	return func(yield func(*loggedLine, Told) bool) {
		for _, d := range read.days {
			if d.day.Date >= today.Date || !d.through.whole() || !tellsOfLineOn(s, d.day.Date) {
				continue
			}
			for _, l := range d.lines.all() {
				if t, told := s.Requests[l.flight.request]; told && t.filedAs(l.flight) && !yield(l, t) {
					return
				}
			}
		}
	}
}

type daysAsked struct {
	Ledger
	rows   map[string]*ledger.DayRows
	chunks map[string]map[int64][]byte
	raw    map[string][]ledger.Held
}

func askingDays(l Ledger) *daysAsked {
	return &daysAsked{
		Ledger: l, rows: make(map[string]*ledger.DayRows), chunks: make(map[string]map[int64][]byte), raw: make(map[string][]ledger.Held),
	}
}

func (a *daysAsked) DayRows(date string, body int) (ledger.DayRows, bool) {
	rows, ok := a.Ledger.DayRows(date, body)
	a.rows[date] = nil
	if ok {
		a.rows[date] = &rows
	}
	return rows, ok
}

func (a *daysAsked) RowChunk(date string, chunk ledger.RowsChunk) ([]byte, error) {
	data, err := a.Ledger.RowChunk(date, chunk)
	if a.chunks[date] == nil {
		a.chunks[date] = make(map[int64][]byte)
	}
	a.chunks[date][chunk.Offset] = data
	return data, err
}

func (a *daysAsked) Day(date string) []ledger.Held {
	lines := a.Ledger.Day(date)
	a.raw[date] = lines
	return lines
}

func (a *daysAsked) ofLines(date string) bool {
	_, read := a.raw[date]
	return read
}

func (a *daysAsked) unread(date string) bool {
	_, asked := a.rows[date]
	return !asked && !a.ofLines(date)
}

func (a *daysAsked) rowsAside(date string) bool {
	rows, asked := a.rows[date]
	return asked && rows == nil && a.ofLines(date)
}

func (a *daysAsked) damaged(date string) bool {
	return a.rows[date] != nil && a.ofLines(date)
}

func (a *daysAsked) fromRows(date string) (map[int64][]lineRecord, bool) {
	if a.rows[date] == nil || a.ofLines(date) {
		return nil, false
	}
	read := make(map[int64][]lineRecord)
	for offset, data := range a.chunks[date] {
		records, err := restoredRows(nil, data)
		if err != nil {
			return nil, false
		}
		read[offset] = records
	}
	return read, true
}

// A copy without an id counts, as it ends as its first does in every world.
func (a *daysAsked) handedEnd() time.Time {
	var last time.Time
	later := func(records []lineRecord) {
		given := make(map[lineKey]bool)
		for i := range records {
			if k, id := records[i].key(); id {
				if given[k] {
					continue
				}
				given[k] = true
			}
			last = score.Later(last, records[i].ended())
		}
	}
	for _, lines := range a.raw {
		later(RecordsOf(lines).records)
	}
	for date := range a.chunks {
		chunks, _ := a.fromRows(date)
		var records []lineRecord
		for _, offset := range slices.Sorted(maps.Keys(chunks)) {
			records = append(records, chunks[offset]...)
		}
		later(records)
	}
	return last
}

func (a *daysAsked) skipsAny(date string) bool {
	rows := a.rows[date]
	return rows != nil && !a.ofLines(date) && len(a.chunks[date]) < len(rows.Chunks)
}

func (a *daysAsked) skipsSome(date string) bool {
	rows := a.rows[date]
	return a.skipsAny(date) && len(rows.Chunks) > 1 && len(a.chunks[date]) > 0
}

func (a *daysAsked) keptApart(date string, f LogFilter) bool {
	read, ok := a.fromRows(date)
	through := f.through()
	return ok && len(f.Accounts) > 0 && len(f.Models) > 0 && slices.ContainsFunc(slices.Collect(maps.Values(read)), func(records []lineRecord) bool {
		return !slices.ContainsFunc(records, func(r lineRecord) bool { return through.keeps(&r) })
	})
}

func (a *daysAsked) keptSecond(date string, f LogFilter) bool {
	read, _ := a.fromRows(date)
	through := f.through()
	for _, records := range read {
		for i := 1; i < len(records); i++ {
			first, again := &records[i-1], &records[i]
			if first.request != "" && first.request == again.request && first.choice().account != again.choice().account && !through.keeps(first) &&
				through.keeps(again) {
				return true
			}
		}
	}
	return false
}

func (a *daysAsked) givenAcross(date string, f LogFilter) (id, idless bool) {
	read, ok := a.fromRows(date)
	if !ok {
		return false, false
	}
	chunks := a.rows[date].Chunks
	for i := 1; i < len(chunks); i++ {
		before, after := read[chunks[i-1].Offset], read[chunks[i].Offset]
		if len(before) == 0 || len(after) == 0 {
			continue
		}
		last, first := before[len(before)-1], after[0]
		if !reflect.DeepEqual(last, first) || !f.through().keeps(&last) {
			continue
		}
		id, idless = id || last.request != "", idless || last.request == ""
	}
	return id, idless
}

type readRaw struct {
	Ledger
}

func (readRaw) DayRows(string, int) (ledger.DayRows, bool) {
	return ledger.DayRows{}, false
}

type unfiled struct {
	Ledger
	lines []ledger.Line
}

func (u unfiled) Day(date string) []ledger.Held {
	return slices.DeleteFunc(slices.Clone(u.Ledger.Day(date)), func(h ledger.Held) bool {
		return slices.ContainsFunc(u.lines, func(l ledger.Line) bool { return flightOf(&l) == flightOf(&h.Line) })
	})
}
