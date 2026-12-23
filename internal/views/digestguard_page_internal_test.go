package views

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/status"
)

// A page over digests must show what a page read raw shows. What the two hold
// may differ.

const pageSession = "s"

const (
	pagedOnYesterdayLate  = "at 23:59, a page opened resting on its state at the day before's end and the chain of parts behind it"
	pagedYesterdayRaw     = "past midnight, a page opened resting on an older state's chain of parts, the day before read raw"
	pagedOnYesterdayEarly = "at 01:30, a page opened resting on its state at the day before's end and the chain of parts behind it"
	pagedHeldAcross       = "a page opened at 23:59 on its chain of parts, held open to half past one, its store fed at each moment"
	pagedRepriced         = "a page held open across a midnight its table's prices change at, resting on its chain of parts"
	pagedTurnAcross       = "a page resting on a chain of parts two days of which a turn of it ran on"
	pagedAgentAcross      = "a page resting on a chain of parts a subagent of it was first seen on a day of, its requests going on a day after"
	pagedPinnedAcross     = "a page pinned by a request in flight across midnight, given its state at the day before's end, read whole"
	pagedRunResumed       = "a page resting on its state of a run of days broken, its session making requests again since"
	pagedIdless           = "a page resting on its chain of parts, the days it's read of holding an answer without an id"
	pagedIdlessOwn        = "a page resting on a chain of parts one of which holds a request of its own without an id"
	pagedFlightAgain      = "a page resting on a state a request of it was in flight at the end of the day of, a line of that request arriving after it, in its flight"
	pagedTurnOpened       = "a page resting on its chain of parts, a turn of it open, its requests read"
	pagedNamedIdle        = "a page resting on a chain of parts of a day naming its session, which made no request of its own on it"
	pagedZoneEarly        = "a page of a session a zone change's early line of is filed on a near day of, asked on its chain of parts, resting on none"
	pagedZoneLate         = "a page of a session a zone change's late line of is filed on a day of, arrived the day after, resting on none or an older state"
	pagedReadWhole        = "a page given its state and its chain of parts, refused, read whole"
	sessionsPrinted       = "sessions <id> read among sessions resting on states of several days, its page on its chain of parts"
)

var pageMoments = []string{
	pagedOnYesterdayLate, pagedYesterdayRaw, pagedOnYesterdayEarly, pagedHeldAcross, pagedRepriced, pagedTurnAcross, pagedAgentAcross, pagedPinnedAcross,
	pagedRunResumed, pagedIdless, pagedIdlessOwn, pagedFlightAgain, pagedTurnOpened, pagedZoneEarly, pagedZoneLate, pagedReadWhole, sessionsPrinted,
}

func pagePricedEither(prices []pricedAs) []string {
	var moments []string
	for _, p := range prices {
		moments = append(moments, pagePriced(p.name))
	}
	return moments
}

func pagePriced(prices string) string {
	return prices + ": a page resting on its chain of parts, built with the built-in table"
}

type shownPage struct {
	BuiltPage
	Built bool
}

func shownPageOf(h HeldPage, live PageLive) shownPage {
	built, ok := h.Build(live)
	built.Story.Sent = SentAt(slices.Collect(built.Story.Sent.All())...)
	return shownPage{BuiltPage: built, Built: ok}
}

func (w *spread) checkPages(m moment) map[string]openedPage {
	w.t.Helper()
	pages := make(map[string]openedPage)
	for _, id := range w.pagesAt(m) {
		o := w.openPage(m, id)
		shown := shownPageOf(o.based, o.live)
		w.alike(m.now, id+"'s page, opened", shown, shownPageOf(o.raw, o.live))
		w.notePage(m, o, shown)
		pages[id] = o
	}
	w.holdPage(m, pages[pageSession])
	w.checkPrinted(m)
	return pages
}

func (w *spread) pagesAt(m moment) []string {
	if !pagesOpenAt(m.now) {
		return nil
	}
	begun := sessionsIn(slices.DeleteFunc(slices.Clone(w.lines), func(l ledger.Line) bool { return l.At.After(m.now) }))
	others := slices.DeleteFunc(slices.Clone(begun), func(id string) bool { return id == pageSession })
	pages := slices.DeleteFunc(begun, func(id string) bool { return id != pageSession })
	if len(others) > 0 && yesterdayStands(m.now) {
		pages = append(pages, others[(m.i+int(w.seed))%len(others)])
		if id := w.agentAcrossOf(m.now); id != "" && !slices.Contains(pages, id) {
			pages = append(pages, id)
		}
	}
	if u := w.made; u != nil && u.page != "" && !slices.Contains(pages, u.page) {
		pages = append(pages, u.page)
	}
	return pages
}

// "" once some world has met the moment, as each page opened slows the run.
func (w *spread) agentAcrossOf(now time.Time) string {
	if w.met[pagedAgentAcross] {
		return ""
	}
	today := Today(now).Date
	for _, id := range sessionsIn(w.lines) {
		if id != pageSession && w.agentToday(id, today, now) {
			return id
		}
	}
	return ""
}

func (w *spread) agentToday(id, today string, now time.Time) bool {
	last, first, todays := "", make(map[string]string), make(map[string]bool)
	for _, l := range w.arrivedBy(id, now) {
		if !isRequest(&l) {
			continue
		}
		date := w.filedUnder(l)
		if date < today {
			last = max(last, date)
		}
		if l.AgentID == "" {
			continue
		}
		if f, seen := first[l.AgentID]; !seen || date < f {
			first[l.AgentID] = date
		}
		todays[l.AgentID] = todays[l.AgentID] || date == today
	}
	for agent, date := range first {
		if todays[agent] && date < last {
			return true
		}
	}
	return false
}

func pagesOpenAt(now time.Time) bool {
	return now.Hour() != 0 || now.Minute() < 30
}

type openedPage struct {
	id         string
	got        *basesGot
	live       PageLive
	based, raw HeldPage
}

func (w *spread) openPage(m moment, id string) openedPage {
	read := readingThrough(w.based)
	o := openedPage{id: id, got: read.got, live: PageLive{Routed: Routed(m.running, id), Stream: m.stream.Of(id), Now: m.now}}
	o.based, o.raw = ReadPage(read, id, m.stream, w.prices.read, 0, m.now), ReadPage(m.raw, id, m.stream, w.prices.read, 0, m.now)
	if id == pageSession && m.now.Hour() == 23 && Today(m.now).Start.YearDay()%2 == 0 {
		n := o.turnToOpen()
		o.based, o.raw = turnRead(o.based, n, o.live, w.based), turnRead(o.raw, n, o.live, everyLine{l: w.raw})
	}
	return o
}

func (o openedPage) turnToOpen() int {
	page, ok := o.raw.Page(o.live)
	if !ok || len(page.Turns) == 0 {
		return 0
	}
	if from := o.got.pages[o.id]; from.Base != nil {
		_, end, _ := dayfile.Day(from.Base.Date)
		if i := slices.IndexFunc(page.Turns, func(t Turn) bool { return t.Started.Before(end) }); i >= 0 {
			return page.Turns[i].Turn
		}
	}
	return page.Turns[0].Turn
}

func turnRead(h HeldPage, n int, live PageLive, l LedgerSession) HeldPage {
	h = h.Opening(n, live)
	return h.Turned(h.ReadTurn(l, live))
}

func (w *spread) notePage(m moment, o openedPage, shown shownPage) {
	id, now, got := o.id, m.now, o.got
	yesterday := yesterdayOf(Today(now))
	from, rested := got.restedPage(id)
	var base string
	var chain []string
	if rested {
		base, chain = from.Base.Date, partDates(from)
	}
	given := got.pages[id].BaseDate()
	for _, moment := range []struct {
		name string
		met  bool
	}{
		{name: pagedOnYesterdayLate, met: now.Hour() == 23 && rested && base == yesterday},
		{name: pagedYesterdayRaw, met: now.Hour() == 0 && rested && base < yesterday && w.filedBy(id, yesterday, now)},
		{name: pagedOnYesterdayEarly, met: now.Hour() == 1 && rested && base == yesterday},
		{name: pagedTurnAcross, met: rested && w.turnAcross(id, chain, now)},
		{name: pagedAgentAcross, met: rested && w.agentAcross(id, chain, base, now)},
		{name: pagedPinnedAcross, met: now.Hour() == 1 && got.refusedPage(id) && given == yesterday && pinnedBy(m.stream, id)},
		{name: pagedRunResumed, met: rested && w.resumed(id, base, now)},
		{name: pagedIdless, met: rested && w.idlessOn(slices.Concat(chain, datesAfter(base, now)), now)},
		{name: pagedIdlessOwn, met: rested && w.idlessOf(id, chain)},
		{name: pagedFlightAgain, met: rested && w.flightAgain(id, chain, base, now)},
		{name: pagedTurnOpened, met: rested && shown.Open != 0 && len(shown.Requests) > 0},
		{name: pagedNamedIdle, met: rested && w.namedIdle(id, chain)},
		{name: pagedZoneEarly, met: id == w.early.Session && !w.early.At.After(now) && got.paged[id] && got.none[id] && given == "" &&
			w.digestHolds(dayfile.DateOf(w.early.At), id)},
		{name: pagedZoneLate, met: id == w.late.Session && !w.late.At.After(now) && got.paged[id] && (got.none[id] || given != "") &&
			given < w.filedUnder(w.late) && w.digested(w.filedUnder(w.late))},
		{name: pagedReadWhole, met: got.refusedPage(id)},
		{name: pagePriced(w.prices.name), met: rested},
	} {
		w.met[moment.name] = w.met[moment.name] || moment.met
	}
}

func datesAfter(date string, now time.Time) []string {
	var dates []string
	for d, today := nextDate(date), Today(now).Date; d <= today; d = nextDate(d) {
		dates = append(dates, d)
	}
	return dates
}

func pinnedBy(s Stream, id string) bool {
	return slices.ContainsFunc(slices.Collect(maps.Values(s.Requests)), func(t Told) bool { return t.Session == id })
}

func (w *spread) arrivedBy(id string, now time.Time) []ledger.Line {
	var lines []ledger.Line
	for _, i := range arrivalOrder(w.lines) {
		if l := w.lines[i]; l.Session == id && !l.At.After(now) {
			lines = append(lines, l)
		}
	}
	return lines
}

func (w *spread) filedBy(id, date string, now time.Time) bool {
	return slices.ContainsFunc(w.arrivedBy(id, now), func(l ledger.Line) bool { return w.filedUnder(l) == date })
}

func (w *spread) turnAcross(id string, dates []string, now time.Time) bool {
	days := make(map[string]map[string]bool)
	for _, l := range w.arrivedBy(id, now) {
		date := w.filedUnder(l)
		if !isRequest(&l) || l.Prompt == "" || l.AgentID != "" || !slices.Contains(dates, date) {
			continue
		}
		if days[l.Prompt] == nil {
			days[l.Prompt] = make(map[string]bool)
		}
		days[l.Prompt][date] = true
	}
	return slices.ContainsFunc(slices.Collect(maps.Values(days)), func(on map[string]bool) bool { return len(on) > 1 })
}

func (w *spread) agentAcross(id string, chain []string, base string, now time.Time) bool {
	first, after := make(map[string]string), make(map[string]bool)
	for _, l := range w.arrivedBy(id, now) {
		if !isRequest(&l) || l.AgentID == "" {
			continue
		}
		date := w.filedUnder(l)
		if seen, ok := first[l.AgentID]; !ok || date < seen {
			first[l.AgentID] = date
		}
		after[l.AgentID] = after[l.AgentID] || date > base
	}
	for agent, date := range first {
		if after[agent] && date < base && slices.Contains(chain, date) {
			return true
		}
	}
	return false
}

func (w *spread) resumed(id, date string, now time.Time) bool {
	next := ""
	for _, l := range w.arrivedBy(id, now) {
		if on := w.filedUnder(l); isRequest(&l) && on > date && (next == "" || on < next) {
			next = on
		}
	}
	return next > nextDate(date)
}

func (w *spread) idlessOn(dates []string, now time.Time) bool {
	return slices.ContainsFunc(w.lines, func(l ledger.Line) bool {
		return l.Request == "" && isAnswer(&l) && !l.At.After(now) && slices.Contains(dates, w.filedUnder(l))
	})
}

func (w *spread) idlessOf(id string, dates []string) bool {
	return slices.ContainsFunc(w.lines, func(l ledger.Line) bool {
		return l.Session == id && l.Request == "" && isRequest(&l) && slices.Contains(dates, w.filedUnder(l))
	})
}

func (w *spread) flightAgain(id string, chain []string, base string, now time.Time) bool {
	_, end, _ := dayfile.Day(base)
	arrived := w.arrivedBy(id, now)
	return slices.ContainsFunc(arrived, func(a ledger.Line) bool {
		if a.Request == "" || !slices.Contains(chain, w.filedUnder(a)) || !flightOf(&a).inFlightAt(end) {
			return false
		}
		return slices.ContainsFunc(arrived, func(b ledger.Line) bool {
			return b.Request == a.Request && !b.At.Before(end) && flightOf(&a).inFlightAt(b.At)
		})
	})
}

func (w *spread) namedIdle(id string, dates []string) bool {
	return slices.ContainsFunc(dates, func(date string) bool {
		named, requested := false, false
		for i := range w.lines {
			if l := &w.lines[i]; l.CountedSession() == id && w.filedUnder(*l) == date {
				named, requested = true, requested || isRequest(l)
			}
		}
		return named && !requested
	})
}

func (w *spread) ranBy(id, model string, then time.Time) bool {
	return slices.ContainsFunc(w.arrivedBy(id, then), func(l ledger.Line) bool { return isRequest(&l) && l.Model == model })
}

type pageAcross struct {
	opened     time.Time
	got        *basesGot
	tail       ledgerTail
	based, raw heldOpen
}

type heldOpen struct {
	store HeldSessions
	page  HeldPage
}

func (w *spread) holdPage(m moment, o openedPage) {
	w.t.Helper()
	if m.now.Hour() == 23 {
		w.paging = w.heldFrom(m, o)
		return
	}
	p := w.paging
	if p == nil {
		return
	}
	t := p.tail.at(m.now)
	p.based, p.raw = p.based.fed(w.based, t, m), p.raw.fed(m.raw, t, m)
	live := PageLive{Routed: Routed(m.running, pageSession), Stream: m.stream.Of(pageSession), Now: m.now}
	shown := shownPageOf(p.raw.page, live)
	w.alike(m.now, fmt.Sprintf("%s's page, held open since %v", pageSession, p.opened), shownPageOf(p.based.page, live), shown)
	_, rested := p.got.restedPage(pageSession)
	repriced := !w.prices.read.SamePrices(foldOpus, Today(p.opened).Date, Today(m.now).Date)
	w.met[pagedHeldAcross] = w.met[pagedHeldAcross] || m.now.Hour() == 1 && rested
	w.met[pagedRepriced] = w.met[pagedRepriced] || rested && shown.Built && repriced && w.ranBy(pageSession, foldOpus, p.opened)
}

func (w *spread) heldFrom(m moment, o openedPage) *pageAcross {
	if o.got == nil || !shownPageOf(o.raw, o.live).Built {
		return nil
	}
	_, mark, _ := w.raw.Today(ledger.Mark{})
	return &pageAcross{opened: m.now, got: o.got, tail: ledgerTail{l: w.raw, mark: mark, day: Today(m.now).Date}, based: w.heldOpen(o.based), raw: w.heldOpen(o.raw)}
}

func (w *spread) heldOpen(page HeldPage) heldOpen {
	store := HoldSessions(w.prices.read).With(page.Found())
	return heldOpen{store: store, page: page.Joined(store)}
}

func (h heldOpen) fed(l LedgerSessions, t Taken, m moment) heldOpen {
	store, _ := h.store.Fed(l, t, StreamWanted(m.stream).Paging(h.page, m.stream), m.now)
	page, _ := h.page.On(Today(m.now).Date)
	page, _ = page.TurnOf(page, tailLines(t)...).Held(store)
	return heldOpen{store: store, page: page}
}

func tailLines(t Taken) [][]ledger.Held {
	var lines [][]ledger.Held
	for _, date := range slices.Sorted(maps.Keys(t.read.days)) {
		lines = append(lines, t.read.days[date])
	}
	return append(lines, t.read.gained)
}

type printedPage struct {
	Page    SessionPage
	Printed bool
}

func (w *spread) checkPrinted(m moment) {
	w.t.Helper()
	day := Today(m.now).Start.YearDay()
	if m.now.Hour() != 1 || day%2 != 0 {
		return
	}
	listed := day%4 == 0
	read := readingThrough(w.based)
	w.alike(m.now, "s's page, as sessions <id> prints it", w.printed(read, m, listed), w.printed(m.raw, m, listed))
	from, rested := read.got.restedPage(pageSession)
	several := rested && slices.ContainsFunc(slices.Collect(maps.Values(read.got.states)), func(o *ledger.SessionBase) bool {
		return o.Date != from.Base.Date
	})
	w.met[sessionsPrinted] = w.met[sessionsPrinted] || several
}

func (w *spread) printed(l Ledger, m moment, listed bool) printedPage {
	var running []status.Session
	if listed {
		running = m.running
	}
	page, ok := SessionPageOf(pageSession, PageSources{
		Routed: Routed(running, pageSession), Unlisted: !listed, Read: ReadSessions(l, running, m.now, pageSession), Prices: w.prices.read, Now: m.now,
	})
	return printedPage{Page: page, Printed: ok}
}

const (
	partsGone     = "a day's parts file deleted, a page resting on the state of that day falling back on an older state's chain"
	memberDamaged = "a page's member of a day's parts file damaged, the file's size unchanged, the page falling back on an older state's chain"
	takesSplit    = "a model first reading a window only some models share in the run of a page's state, after it, the page given the state, read whole"
)

var pageUpsets = []upsetting{
	{moment: partsGone, upset: partsSpoiled(removeParts)},
	{moment: memberDamaged, upset: partsSpoiled(damageMember)},
	{moment: takesSplit, upset: (*spread).takesSplit},
	{moment: pagedNamedIdle, upset: (*spread).countedIdle},
}

func judgedLater(moment, map[string]openedPage) bool { return false }

func partsSpoiled(spoil func(w *spread, path string, member ledger.Member)) func(w *spread, now time.Time) (upsetJudged, string) {
	return func(w *spread, _ time.Time) (upsetJudged, string) {
		from := w.based.SessionsOf(nil, []string{pageSession}, onPage, nil)[pageSession]
		if len(from.Parts) < 2 {
			return nil, ""
		}
		date := from.Base.Date
		spoil(w, w.partsPath(date), from.Base.Part.Member)
		return func(m moment, pages map[string]openedPage) bool {
			o, opened := pages[pageSession]
			if !opened {
				return false
			}
			fell, listed := o.got.pages[pageSession].BaseDate(), m.based.got.states[pageSession]
			return fell != "" && fell < date && listed != nil && listed.Date >= date
		}, pageSession
	}
}

func (c *digestChain) partsPath(date string) string {
	return filepath.Join(ledger.Dir(c.state), "parts-"+date+".gz")
}

func removeParts(w *spread, path string, _ ledger.Member) {
	if err := os.Remove(path); err != nil {
		w.t.Fatal(err)
	}
}

func damageMember(w *spread, path string, member ledger.Member) {
	data, err := os.ReadFile(path)
	if err != nil {
		w.t.Fatal(err)
	}
	data[member.Offset+member.Length/2] ^= 0xff
	if err := os.WriteFile(path, data, 0o600); err != nil {
		w.t.Fatal(err)
	}
}

func (w *spread) takesSplit(now time.Time) (upsetJudged, string) {
	from := w.based.SessionsOf(nil, []string{pageSession}, onPage, nil)[pageSession]
	base := from.BaseDate()
	i := slices.IndexFunc(w.lines, func(l ledger.Line) bool {
		return l.Session == pageSession && l.Model == foldSonnet && l.Limits[sonnetWeek+"-reset"] != "" && w.filedUnder(l) == base
	})
	if base == "" || i < 0 || !w.ranEach(pageSession, base, yesterdayOf(Today(now)), now) {
		return nil, ""
	}
	l := w.lines[i]
	l.Request, l.Model, l.At, l.TotalMS, l.FirstMS = "split-"+now.Format("2006-01-02T15:04"), foldOpus, now.Add(-time.Minute).UTC(), 3000, nil
	l.Limits = map[string]string{sonnetWeek + "-utilization": l.Limits[sonnetWeek+"-utilization"], sonnetWeek + "-reset": l.Limits[sonnetWeek+"-reset"]}
	w.fileLine(l)
	return func(m moment, pages map[string]openedPage) bool {
		o, opened := pages[pageSession]
		return opened && o.got.refusedPage(pageSession) && o.got.pages[pageSession].BaseDate() == base && !pinnedBy(m.stream, pageSession)
	}, pageSession
}

func (w *spread) countedIdle(now time.Time) (upsetJudged, string) {
	today := Today(now).Date
	i := slices.IndexFunc(w.lines, func(l ledger.Line) bool { return l.Session == pageSession && isRequest(&l) })
	if i < 0 || slices.ContainsFunc(w.lines, func(l ledger.Line) bool { return l.Session == pageSession && w.filedUnder(l) == today }) ||
		w.namedIdle(pageSession, w.filedDates()) {
		return nil, ""
	}
	l := w.lines[i]
	l.Request, l.Kind, l.At, l.TotalMS, l.FirstMS, l.Limits = "count-"+now.Format("2006-01-02T15:04"), ledger.KindCount, now.Add(-time.Minute).UTC(), 300, nil, nil
	w.fileLine(l)
	return judgedLater, ""
}

func (w *spread) filedDates() []string {
	dates := make([]string, len(w.lines))
	for i, l := range w.lines {
		dates[i] = w.filedUnder(l)
	}
	return slices.Compact(slices.Sorted(slices.Values(dates)))
}

func (w *spread) ranEach(id, from, through string, now time.Time) bool {
	for date := from; date <= through; date = nextDate(date) {
		if !slices.ContainsFunc(w.arrivedBy(id, now), func(l ledger.Line) bool { return isRequest(&l) && w.filedUnder(l) == date }) {
			return false
		}
	}
	return true
}

const sonnetWeek = "7d_sonnet"
