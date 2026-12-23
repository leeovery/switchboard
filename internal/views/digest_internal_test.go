package views

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/readings"
)

const chainSeeds = 8

var chainWorlds = append(slices.Clip(storedWorlds), struct {
	name  string
	lines func(seed uint64) []ledger.Line
}{name: "a week of days", lines: everyDay})

func everyDay(seed uint64) []ledger.Line {
	return dayAfterDay(generatedSession(seed), 5)
}

func dayAfterDay(lines []ledger.Line, days int) []ledger.Line {
	all := slices.Clone(lines)
	for day := 1; day < days; day++ {
		for _, l := range lines {
			l = movedOn(l, day)
			l.Request = fmt.Sprintf("%s-%d", l.Request, day)
			all = append(all, l)
		}
	}
	slices.SortStableFunc(all, func(a, b ledger.Line) int { return ended(&a).Compare(ended(&b)) })
	return all
}

func TestChainedDigestsAreTheSessionsReadWhole(t *testing.T) {
	t.Parallel()
	prices := digestPrices(t, changingPrices())
	checked := make([]chainChecked, len(chainWorlds)*chainSeeds)
	t.Run("worlds", func(t *testing.T) {
		for i, w := range chainWorlds {
			for seed := range uint64(chainSeeds) {
				t.Run(fmt.Sprintf("%s %d", w.name, seed), func(t *testing.T) {
					t.Parallel()
					c := newDigestChain(t, fmt.Sprintf("%s %d", w.name, seed), seed, w.lines(seed))
					c.digestDayByDay(func(day LedgerDay) { c.checkFollowed(day.Start.Add(12*time.Hour), prices) })
					was := chainChecked{chain: c}
					was.chained = c.checkChained()
					was.restored = c.checkRestored(prices)
					was.paged = c.checkPaged()
					checked[i*chainSeeds+int(seed)] = was
				})
			}
		}
	})
	var restored, paged, followed, pagesFollowed, based, chained int
	var refused, pagesRefused []string
	for _, was := range checked {
		if was.chain == nil {
			continue
		}
		c := was.chain
		chained = max(chained, was.chained)
		restored += was.restored
		paged += was.paged
		followed += c.followed
		pagesFollowed += c.pagesFollowed
		based += c.based
		refused = append(refused, c.refused...)
		pagesRefused = append(pagesRefused, c.pagesRefused...)
	}
	if restored == 0 || paged == 0 || followed == 0 || pagesFollowed == 0 || based == 0 || chained < 4 {
		t.Errorf("%d states restored onto a later day, %d pages restored from their chains, %d sessions followed resting on a state, %d on a page, "+
			"%d states folded on another, %d states the longest chain: want some of each, and a chain of four",
			restored, paged, followed, pagesFollowed, based, chained)
	}
	for what, sessions := range map[string][]string{"the Digests gave no state of": refused, "a Follower's held paged refused": pagesRefused} {
		if got := slices.Compact(slices.Sorted(slices.Values(sessions))); !slices.Equal(got, takesSplits) {
			t.Errorf("%s %q resting on a state, want the sessions the worlds build a split their points can't take, %q", what, got, takesSplits)
		}
	}
}

type chainChecked struct {
	chain                    *digestChain
	chained, restored, paged int
}

// takesSplits are the pages whose points can't take a day in: a model first
// reads a window only some models share.
var takesSplits = []string{"pagedRun 6, session s"}

func TestADigestPastASpoiledStateHoldsTheSessionReadWhole(t *testing.T) {
	prices := digestPrices(t, changingPrices())
	var lines []ledger.Line
	for day := range 5 {
		lines = append(lines, ledger.Line{
			At: time.Date(2026, 10, 7+day, 12, 0, 0, 0, time.Local).UTC(), Request: fmt.Sprintf("r%d", day), Kind: ledger.KindMessage, Session: "s",
			Model: foldOpus, Account: "work", Reason: "sticky", Status: 200, Attempts: 1, TotalMS: 3000, Class: ledger.ClassMain, Usage: json.RawMessage(foldUsages[2]),
		})
	}
	c := newDigestChain(t, "a request a day", 0, lines)
	spoiled := dayfile.DateOf(lines[2].At)
	c.digests.spoiled = spoiled
	c.digestDayByDay(func(LedgerDay) {})
	for _, l := range lines[3:] {
		if date := dayfile.DateOf(l.At); c.digests.states[date]["s"] == nil {
			t.Errorf("the digest of %s holds no state of s, after the state of %s spoiled", date, spoiled)
		}
	}
	if after := dayfile.DateOf(lines[3].At); c.digests.handed[after].Sessions["s"].Base != nil {
		t.Errorf("the digest of %s, the day after the spoiled state's, was handed s last resting on %+v, want it read whole", after, c.digests.handed[after].Sessions["s"].Base)
	}
	c.checkRestored(prices)
	c.checkFollowed(c.at, prices)
	if c.followed == 0 {
		t.Errorf("no session followed at %v rests on a state", c.at)
	}
	calls := c.digests.calls
	c.ledger.DigestEnded(t.Context(), c.at)
	if c.digests.calls != calls {
		t.Errorf("a pass after every day's digest was built handed the Digests %d more days, want none due", c.digests.calls-calls)
	}
}

type digestChain struct {
	t             *testing.T
	name          string
	seed          uint64
	lines         []ledger.Line
	state         string
	at            time.Time
	ledger        *ledger.Ledger
	digests       *recordedDigests
	followed      int
	pagesFollowed int
	pagesRefused  []string
	based         int
	refused       []string
}

type recordedDigests struct {
	Digests
	handed  map[string]ledger.DigestDay
	states  map[string]map[string]json.RawMessage
	parts   map[string]map[string]json.RawMessage
	times   map[string]map[string]json.RawMessage
	bases   map[string]map[string]*ledger.SessionBase
	refused map[string]map[string]refusal
	calls   int
	alter   func(date string, folded map[string]ledger.Folded)
	spoiled string
}

type refusal struct {
	base      string
	takes     bool
	restoring error
}

func newRecordedDigests() *recordedDigests {
	return &recordedDigests{
		handed: make(map[string]ledger.DigestDay), states: make(map[string]map[string]json.RawMessage), parts: make(map[string]map[string]json.RawMessage),
		times: make(map[string]map[string]json.RawMessage), bases: make(map[string]map[string]*ledger.SessionBase), refused: make(map[string]map[string]refusal),
	}
}

// A state of another day than its digest's won't restore.
const spoiledState = `{"d":"2000-01-01"}`

func (r *recordedDigests) Builder() ledger.DigestBuilder {
	return recordedDay{DigestBuilder: r.Digests.Builder(), r: r}
}

type recordedDay struct {
	ledger.DigestBuilder
	r *recordedDigests
}

func (b recordedDay) Digest(ctx context.Context, day ledger.DigestDay) (map[string]ledger.Folded, error) {
	if day.In != nil {
		return b.DigestBuilder.Digest(ctx, day)
	}
	r := b.r
	r.calls++
	r.handed[day.Date] = day
	folded, err := b.DigestBuilder.Digest(ctx, day)
	if r.alter != nil {
		r.alter(day.Date, folded)
	}
	if day.Date == r.spoiled {
		for id, f := range folded {
			f.State = json.RawMessage(spoiledState)
			folded[id] = f
		}
		return folded, err
	}
	for id, from := range day.Sessions {
		f, given := folded[id]
		if !given {
			recorded(r.refused, day.Date)[id] = b.refusalOf(id, from, day)
			continue
		}
		recorded(r.states, day.Date)[id], recorded(r.parts, day.Date)[id], recorded(r.bases, day.Date)[id] = f.State, f.Part, from.Base
		recorded(r.times, day.Date)[id] = f.Times
	}
	return folded, err
}

func (b recordedDay) refusalOf(id string, from ledger.SessionFrom, day ledger.DigestDay) refusal {
	r := refusal{base: from.BaseDate()}
	if from.Base != nil {
		r.takes, r.restoring = takesSince(id, from, b.DigestBuilder.(*dayDigest).answers, LedgerDay{Start: day.Start, Date: day.Date})
	}
	return r
}

func recorded[T any](byDate map[string]map[string]T, date string) map[string]T {
	if byDate[date] == nil {
		byDate[date] = make(map[string]T)
	}
	return byDate[date]
}

var quiet = slog.New(slog.DiscardHandler)

func newDigestChain(t *testing.T, name string, seed uint64, lines []ledger.Line) *digestChain {
	t.Helper()
	c := &digestChain{t: t, name: name, seed: seed, lines: lines, state: t.TempDir(), digests: newRecordedDigests()}
	for _, dir := range []string{ledger.Dir(c.state), readings.Dir(c.state)} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	filed := make(map[string][]ledger.Line)
	for _, l := range lines {
		date := dayfile.DateOf(l.At)
		filed[date] = append(filed[date], l)
	}
	for date, lines := range filed {
		c.file(date, lines...)
	}
	c.ledger = c.opened()
	return c
}

func (c *digestChain) opened() *ledger.Ledger {
	return ledger.Open(ledger.Dir(c.state), 400*24*time.Hour, func() time.Time { return c.at }, ledger.HistoryIn(readings.Files(readings.Dir(c.state), quiet)),
		ledger.CapsOf(nil, nil), quiet, ledger.Digesting(c.digests))
}

func (c *digestChain) cloned(t *testing.T) *digestChain {
	t.Helper()
	clone := &digestChain{t: t, name: c.name, seed: c.seed, lines: c.lines, state: t.TempDir(), at: c.at, digests: newRecordedDigests()}
	if err := os.CopyFS(clone.state, os.DirFS(c.state)); err != nil {
		t.Fatal(err)
	}
	clone.ledger = clone.opened()
	return clone
}

func (c *digestChain) file(date string, lines ...ledger.Line) {
	c.t.Helper()
	var data []byte
	for _, l := range lines {
		line, err := json.Marshal(l)
		if err != nil {
			c.t.Fatal(err)
		}
		data = append(append(data, line...), '\n')
	}
	f, err := os.OpenFile(c.dayPath(date), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		c.t.Fatal(err)
	}
	_, err = f.Write(data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		c.t.Fatal(err)
	}
}

func (c *digestChain) dayPath(date string) string {
	return filepath.Join(ledger.Dir(c.state), "requests-"+date+".jsonl")
}

func (c *digestChain) digestPath(date string) string {
	return filepath.Join(ledger.Dir(c.state), "digest-"+date+".json.gz")
}

func gunzipped(t *testing.T, data []byte) []byte {
	t.Helper()
	r, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	plain, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return plain
}

func gzipped(t *testing.T, data []byte) []byte {
	t.Helper()
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	_, err := w.Write(data)
	if closeErr := w.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func (c *digestChain) days() []LedgerDay {
	first := slices.MinFunc(c.lines, func(a, b ledger.Line) int { return a.At.Compare(b.At) }).At
	last := slices.MaxFunc(c.lines, func(a, b ledger.Line) int { return a.At.Compare(b.At) }).At
	var days []LedgerDay
	for at := dayfile.DayStart(first.Local(), 1); !at.After(dayfile.DayStart(last.Local(), 3)); at = dayfile.DayStart(at, 1) {
		days = append(days, Today(at))
	}
	return days
}

func (c *digestChain) by(at time.Time) {
	c.at = at
	c.ledger.SummariseEnded(at)
	c.ledger.DigestEnded(c.t.Context(), at)
}

func (c *digestChain) digestDayByDay(then func(day LedgerDay)) {
	c.t.Helper()
	for _, day := range c.days() {
		c.by(day.Start.Add(90 * time.Minute))
		yesterday := dayfile.DateOf(dayfile.DayStart(day.Start, -1))
		if _, built := c.digests.handed[yesterday]; !built && c.filedOn(yesterday) {
			c.t.Fatalf("%s: %s, its lines filed, isn't digested by %v", c.name, yesterday, c.at)
		}
		then(day)
	}
}

func (c *digestChain) filedOn(date string) bool {
	return slices.ContainsFunc(c.lines, func(l ledger.Line) bool { return dayfile.DateOf(l.At) == date })
}

func (c *digestChain) checkChained() int {
	c.t.Helper()
	last := make(map[string]string)
	chains := make(map[string]int)
	for _, date := range slices.Sorted(maps.Keys(c.digests.states)) {
		for _, id := range slices.Sorted(maps.Keys(c.digests.states[date])) {
			base, was := c.digests.bases[date][id], last[id]
			refused, again := c.digests.refused[date][id]
			switch {
			case again && (refused.base != was || base != nil):
				c.t.Errorf("%s, session %s on %s: given no state resting on the state of %q, then folded on %+v; want it handed on the state of %q, then read whole",
					c.name, id, date, refused.base, base, was)
			case again && (refused.takes || refused.restoring != nil):
				c.t.Errorf("%s, session %s on %s: given no state resting on the state of %s, its points taking the answers since %t, restored with error %v; "+
					"want it given none only as they can't", c.name, id, date, refused.base, refused.takes, refused.restoring)
			case !again && was == "" && base != nil:
				c.t.Errorf("%s, session %s on %s: folded on the state of %s, want none, as no day before named it", c.name, id, date, base.Date)
			case !again && was != "" && (base == nil || base.Date != was || !bytes.Equal(base.State, c.digests.states[was][id])):
				c.t.Errorf("%s, session %s on %s: folded on %+v, want the state given of it on %s", c.name, id, date, base, was)
			case c.digests.parts[date][id] == nil:
				c.t.Errorf("%s, session %s on %s: no part given", c.name, id, date)
			}
			if base != nil {
				c.based++
			}
			if again && refused.base != "" {
				c.refused = append(c.refused, fmt.Sprintf("%s, session %s", c.name, id))
			}
			last[id] = date
			chains[id]++
		}
	}
	for _, date := range slices.Sorted(maps.Keys(c.digests.refused)) {
		for _, id := range slices.Sorted(maps.Keys(c.digests.refused[date])) {
			if _, given := c.digests.states[date][id]; !given {
				c.t.Errorf("%s, session %s on %s: no state given", c.name, id, date)
			}
		}
	}
	return slices.Max(slices.Concat([]int{0}, slices.Collect(maps.Values(chains))))
}

func (c *digestChain) checkRestored(prices []pricedAs) int {
	c.t.Helper()
	rng := rand.New(rand.NewPCG(c.seed, 13))
	restored := 0
	for _, on := range c.days() {
		horizon := instantOf(on.Start.Add(time.Duration(rng.Int64N(int64(dayfile.DayStart(on.Start, 1).Sub(on.Start))))))
		for _, date := range slices.Sorted(maps.Keys(c.digests.states)) {
			if date >= on.Date {
				continue
			}
			for _, id := range slices.Sorted(maps.Keys(c.digests.states[date])) {
				base := baseOf(date, c.digests.states[date][id])
				for _, p := range prices {
					got, err := heldAsOf(id, ledger.SessionFrom{Base: base, Lines: c.filed(id, date, on.Date)}, nil, p.read, on, horizon, false)
					if err != nil {
						c.t.Fatalf("%s, session %s, its state of %s held on %s: %v", c.name, id, date, on.Date, err)
					}
					c.same(fmt.Sprintf("session %s, its state of %s restored on %s, %s", id, date, on.Date, p.name), got,
						readOf(c.filed(id, "", on.Date), nil, p.read, on, horizon, false), date)
					restored++
				}
			}
		}
	}
	return restored
}

func (c *digestChain) checkPaged() int {
	c.t.Helper()
	restored := 0
	for _, date := range slices.Sorted(maps.Keys(c.digests.states)) {
		day := dayOf(date)
		end := endOfDay(day)
		for _, id := range slices.Sorted(maps.Keys(c.digests.states[date])) {
			if c.digests.parts[date][id] == nil {
				continue
			}
			from := ledger.SessionFrom{Base: baseOf(date, c.digests.states[date][id]), Parts: c.chainOf(date, id)}
			got, err := restoredFrom(from, ledger.Pricing, Today(end.time()), pageWhole)
			if err != nil {
				c.t.Fatalf("%s, session %s, its page of %s restored with %d parts: %v", c.name, id, date, len(from.Parts), err)
			}
			want := readOf(arrivedBefore(c.filed(id, "", date), end.time()), c.answers(id, date), ledger.Pricing, day, end, true)
			if !samePage(got.page, want.page) {
				c.t.Errorf("%s, session %s, its page of %s restored with %d parts, is\n%s\nwant, as folded whole\n%s",
					c.name, id, date, len(from.Parts), pageSaid(got.page), pageSaid(want.page))
			}
			restored++
		}
	}
	return restored
}

func (c *digestChain) chainOf(date, id string) []ledger.SessionPart {
	var chain []ledger.SessionPart
	for date != "" {
		chain = append(chain, ledger.SessionPart{Date: date, Part: c.digests.parts[date][id], Times: c.digests.times[date][id]})
		date = ledger.SessionFrom{Base: c.digests.bases[date][id]}.BaseDate()
	}
	slices.Reverse(chain)
	return chain
}

func (c *digestChain) answers(id, through string) map[string][]answered {
	byDate := linesByDate(c.lines)
	maps.DeleteFunc(byDate, func(date string, _ []ledger.Line) bool { return date > through })
	return answersOf(byDate, id)
}

func baseOf(date string, state json.RawMessage) *ledger.SessionBase {
	return &ledger.SessionBase{Date: date, State: state}
}

func (c *digestChain) filed(id, from, through string) []ledger.Line {
	return slices.DeleteFunc(slices.Clone(c.lines), func(l ledger.Line) bool {
		date := dayfile.DateOf(l.At)
		return l.Session != id || date <= from || date > through
	})
}

func (c *digestChain) checkFollowed(now time.Time, prices []pricedAs) {
	c.t.Helper()
	ids := sessionsIn(c.lines)
	follower := ledger.NewFollower(c.state, func() time.Time { return now }, ledger.CapsOf(nil, nil), DigestVersion, quiet)
	based := follower.SessionsOf(nil, ids, nil, nil)
	pagedAnswers, wholeAnswers := make(takenAnswers), make(takenAnswers)
	paged := follower.SessionsOf(nil, ids, onPage, pagedAnswers.take)
	whole := follower.SessionsOf(nil, ids, eachWhole, wholeAnswers.take)
	day, horizon := Today(now), horizonAt(now, nil)
	for _, id := range slices.Sorted(maps.Keys(whole)) {
		from, through := based[id], ""
		if from.Base != nil {
			through = from.Base.Date
			c.followed++
		}
		for _, p := range prices {
			got, err := heldAsOf(id, from, nil, p.read, day, horizon, false)
			if err != nil {
				c.t.Fatalf("%s, session %s, followed at %v: %v", c.name, id, now, err)
			}
			c.same(fmt.Sprintf("session %s followed at %v, resting on the state of %q, %s", id, now, through, p.name), got,
				readOf(whole[id].Lines, nil, p.read, day, horizon, false), through)
		}
		p := prices[0]
		want := readOf(whole[id].Lines, wholeAnswers.of(id, ""), p.read, day, horizon, true)
		c.samePaged(id, fmt.Sprintf("session %s followed at %v, resting on its page, %s", id, now, p.name), paged[id],
			pagedAnswers, p.read, day, horizon, want)
	}
}

func (c *digestChain) samePaged(id, what string, from ledger.SessionFrom, answers takenAnswers, prices ledger.Table, day LedgerDay, horizon instant, want *heldSession) {
	c.t.Helper()
	through := from.BaseDate()
	got, err := heldAsOf(id, from, answers, prices, day, horizon, true)
	switch {
	case err != nil && from.Base == nil:
		c.t.Fatalf("%s, %s, read whole: %v", c.name, what, err)
	case err != nil:
		if takes, restoring := takesSince(id, from, answers, day); takes || restoring != nil {
			c.t.Fatalf("%s, %s, on the state of %s and %d parts, refused: %v; its points take the answers since %t, restored with error %v; "+
				"want it refused only as they can't", c.name, what, through, len(from.Parts), err, takes, restoring)
		}
		c.pagesRefused = append(c.pagesRefused, fmt.Sprintf("%s, session %s", c.name, id))
		return
	case !sameHeld(unpaged(got, true), unpaged(want, true), through) || !samePage(got.page, want.page):
		q := queryOf(c.lines)
		c.t.Errorf("%s, %s, on the state of %q, holds\n%s\nits page\n%s\nwant, as read whole\n%s\nits page\n%s",
			c.name, what, through, heldSaid(got, q), pageSaid(got.page), heldSaid(want, q), pageSaid(want.page))
	}
	if from.Base != nil {
		c.pagesFollowed++
	}
}

func takesSince(id string, from ledger.SessionFrom, answers takenAnswers, d LedgerDay) (bool, error) {
	s, err := restoredFrom(from, ledger.Pricing, d, pageToFold)
	if err != nil {
		return false, err
	}
	_, takes := s.page.points.tookDays(answers.of(id, from.BaseDate()), d)
	return takes, nil
}

func (c *digestChain) same(what string, got, want *heldSession, through string) {
	c.t.Helper()
	if !sameHeld(got, want, through) {
		q := queryOf(c.lines)
		c.t.Errorf("%s, %s, holds\n%s\nwant, as read whole\n%s", c.name, what, heldSaid(got, q), heldSaid(want, q))
	}
}

func TestASessionAsOfADayIsHeldAsReadWhole(t *testing.T) {
	lines := generatedSession(2)
	day, end := digestDay()
	on := Today(dayfile.DayStart(day.Start, 2))
	horizon := instantOf(on.Start.Add(9 * time.Hour))
	id, byDate := lines[0].Session, linesByDate(lines)
	answers, taken := answersOf(byDate, id), answersTaken(byDate)
	f, err := foldedAsOf(id, ledger.SessionFrom{Lines: arrivedBefore(lines, end)}, answersTaken(datesThrough(byDate, day.Date)), day)
	if err != nil {
		t.Fatal(err)
	}
	since := slices.DeleteFunc(slices.Clone(lines), func(l ledger.Line) bool { return l.At.Before(end) })
	if len(since) == 0 {
		t.Fatalf("session 2 has no request after %v, to tell on", end)
	}
	twice := slices.Insert(slices.Clone(since), 1, since[0])
	base, chain := baseOf(day.Date, f.State), []ledger.SessionPart{{Date: day.Date, Part: f.Part, Times: f.Times}}
	tests := []struct {
		name  string
		from  ledger.SessionFrom
		whole []ledger.Line
	}{
		{name: "resting on no base", from: ledger.SessionFrom{Lines: lines}, whole: lines},
		{name: "resting on its state at an earlier day's end", from: ledger.SessionFrom{Base: base, Parts: chain, Lines: since}, whole: lines},
		{
			name: "resting on its state, a line since filed twice", from: ledger.SessionFrom{Base: base, Parts: chain, Lines: twice},
			whole: append(arrivedBefore(lines, end), twice...),
		},
	}
	for _, tt := range tests {
		for _, paged := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, its page tallied %t", tt.name, paged), func(t *testing.T) {
				var given map[string][]answered
				if paged {
					given = answers
				}
				got, err := heldAsOf(id, tt.from, taken, changingPrices(), on, horizon, paged)
				if err != nil {
					t.Fatal(err)
				}
				want := readOf(tt.whole, given, changingPrices(), on, horizon, paged)
				if !sameHeld(unpaged(got, true), unpaged(want, true), day.Date) || paged && !samePage(got.page, want.page) {
					q := queryOf(lines)
					t.Errorf("holds\n%s\nits page %s\nwant, as read whole\n%s\nits page %s", heldSaid(got, q), pageSaid(got.page), heldSaid(want, q), pageSaid(want.page))
				}
			})
		}
	}
}

func answersOf(byDate map[string][]ledger.Line, id string) map[string][]answered {
	answers := make(map[string][]answered, len(byDate))
	for date, lines := range byDate {
		for i := range lines {
			if isAnswer(&lines[i]) {
				answers[date] = append(answers[date], answeredOf(&lines[i], id))
			}
		}
	}
	return answers
}

func answersTaken(byDate map[string][]ledger.Line) takenAnswers {
	taken := make(takenAnswers)
	for date, lines := range byDate {
		for _, l := range lines {
			taken.take(date, l)
		}
	}
	return taken
}

func linesByDate(lines []ledger.Line) map[string][]ledger.Line {
	byDate := make(map[string][]ledger.Line)
	for _, l := range lines {
		date := dayfile.DateOf(l.At)
		byDate[date] = append(byDate[date], l)
	}
	return byDate
}

func stateOf(t *testing.T, lines []ledger.Line, d LedgerDay) json.RawMessage {
	t.Helper()
	f, err := foldedAsOf(lines[0].Session, ledger.SessionFrom{Lines: lines}, nil, d)
	if err != nil {
		t.Fatal(err)
	}
	return f.State
}

func TestASessionAsOfADayIsHeldOnABaseOnlyFromTheBasesEnd(t *testing.T) {
	lines := generatedSession(2)
	day, end := digestDay()
	state := stateOf(t, arrivedBefore(lines, end), day)
	from := ledger.SessionFrom{Base: baseOf(day.Date, state), Lines: slices.DeleteFunc(slices.Clone(lines), func(l ledger.Line) bool { return l.At.Before(end) })}
	on := Today(end)
	tests := []struct {
		name    string
		after   time.Duration
		refused bool
	}{
		{name: "a minute before its end", after: -time.Minute, refused: true},
		{name: "half an hour before its end", after: -30 * time.Minute, refused: true},
		{name: "an hour before its end", after: -time.Hour, refused: true},
		{name: "six hours before its end", after: -6 * time.Hour, refused: true},
		{name: "at its end", after: 0},
		{name: "a minute after its end", after: time.Minute},
		{name: "six hours after its end", after: 6 * time.Hour},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			horizon := instantOf(end.Add(tt.after))
			got, err := heldAsOf("s", from, nil, ledger.Pricing, on, horizon, false)
			switch {
			case tt.refused:
				if err == nil {
					t.Errorf("held behind %v, want an error", horizon.time())
				}
			case err != nil:
				t.Fatal(err)
			default:
				if want := readOf(lines, nil, ledger.Pricing, on, horizon, false); !sameHeld(got, want, day.Date) {
					q := queryOf(lines)
					t.Errorf("holds\n%s\nwant, as read whole\n%s", heldSaid(got, q), heldSaid(want, q))
				}
			}
		})
	}
}

func TestASessionAsOfADayIsntHeldOnABaseThatWontRestore(t *testing.T) {
	day, end := digestDay()
	state := stateOf(t, arrivedBefore(generatedSession(2), end), day)
	next := Today(end)
	tests := []struct {
		name  string
		date  string
		state string
		on    LedgerDay
	}{
		{name: "a state that isn't JSON", date: day.Date, state: `{"d":`, on: next},
		{name: "a state of none", date: day.Date, state: `null`, on: next},
		{name: "a state of another day than its digest's", date: next.Date, state: string(state), on: Today(dayfile.DayStart(day.Start, 2))},
		{name: "held on its own day", date: day.Date, state: string(state), on: day},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			from := ledger.SessionFrom{Base: baseOf(tt.date, json.RawMessage(tt.state))}
			if s, err := heldAsOf("s", from, nil, ledger.Pricing, tt.on, endOfDay(tt.on), false); err == nil {
				t.Errorf("held on %s as %+v, want an error", tt.on.Date, s)
			}
		})
	}
}

func TestDigestsLeaveOutASessionTheyCantHoldAsOfTheDaysEnd(t *testing.T) {
	day, end := digestDay()
	lines := generatedSession(2)
	ofDay := arrivedBefore(lines, end)
	after := slices.DeleteFunc(slices.Clone(lines), func(l ledger.Line) bool { return l.At.Before(end) })
	if len(after) == 0 {
		t.Fatalf("session 2 has no request after %v", end)
	}
	tests := []struct {
		name string
		from ledger.SessionFrom
	}{
		{name: "a base that isn't JSON", from: ledger.SessionFrom{Base: baseOf("2026-10-06", json.RawMessage(`{"d":`))}},
		{name: "a base of another day than its digest's", from: ledger.SessionFrom{Base: baseOf("2026-10-05", json.RawMessage(`{"d":"2026-10-06"}`))}},
		{name: "a request arrived after the day", from: ledger.SessionFrom{Lines: append(slices.Clone(ofDay), after[0])}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handed := ledger.DigestDay{Date: day.Date, Start: day.Start, End: end, Sessions: map[string]ledger.SessionFrom{"kept": {Lines: ofDay}, "left": tt.from}}
			states, err := Digests{}.Builder().Digest(t.Context(), handed)
			if _, kept := states["kept"]; err != nil || !kept || len(states) != 1 {
				t.Errorf("gave states of %v, %v; want one of kept alone, and no error", slices.Sorted(maps.Keys(states)), err)
			}
		})
	}
}

func TestDigestsFailOnceTheirContextEnds(t *testing.T) {
	day, end := digestDay()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	handed := ledger.DigestDay{Date: day.Date, Start: day.Start, End: end, Sessions: map[string]ledger.SessionFrom{"s": {Lines: arrivedBefore(generatedSession(2), end)}}}
	if states, err := (Digests{}).Builder().Digest(ctx, handed); err == nil || states != nil {
		t.Errorf("gave %d states, %v; want none, and the context's error", len(states), err)
	}
}
