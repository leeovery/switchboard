package ledger

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"iter"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/readings"
)

const (
	// Raise it when a day is summarised differently: days whose lines are kept are summarised again.
	//
	// 2: accounts' session ids, rises, resets and minutes at cap and at a limit.
	// 3: accounts the readings history alone tells of; windows climbed by Climb.
	// 4: models' session ids.
	// 5: quota checks' usage left out of a model's. A day remade from an older summary keeps theirs.
	// 6: models' requests by hour.
	// 7: work split by pool. Before it, all work is in no pool.
	// 8: models' use by asker. Before it, all use is of unknown askers.
	summaryVersion = 8
	// The longest a window runs, so one read before then has reset since.
	readingsBefore = 7 * 24 * time.Hour
)

// Fields may be added, never renamed: summaries are kept for good. Version says which wrote it.
type Summary struct {
	Version int    `json:"version"`
	Day     string `json:"day"`
	// Lines that couldn't be read count too.
	Lines int `json:"lines"`
	// The day's files as they were when the summary was made, or last found to hold no more lines.
	// Zero if it was never written.
	Bytes Bytes `json:"bytes,omitzero"`
	// In the order of their ids. An account with no id holds the requests the router answered
	// without one.
	Accounts []AccountDay `json:"accounts,omitempty"`
}

type Bytes struct {
	Plain      int64 `json:"plain"`
	Compressed int64 `json:"compressed"`
}

func bytesOf(stat dayfile.DayStat) Bytes {
	return Bytes{Plain: stat.PlainSize, Compressed: stat.CompressedSize}
}

// Work is the account's in every pool. Rise, Resets and the minutes are the account's as a whole,
// and nil if never read, not none: in version 1, and if the readings history held none of its
// windows in the day or the week before.
type AccountDay struct {
	Account string `json:"account,omitempty"`
	// "" if the requests named none, as before pools, or named several: Pools has those. On a day
	// of no work it's the pool the account was in as the day was summarised.
	Pool string `json:"pool,omitempty"`
	Work
	// Set only for more than one pool, that of requests naming none first.
	Pools []PoolDay `json:"pools,omitempty"`
	// It includes the use the window began the day at, unless it had reset by then.
	Highest map[string]float64 `json:"highest,omitempty"`
	// Points of each window the day used.
	Rise           map[string]float64 `json:"rise,omitzero"`
	Resets         []Reset            `json:"resets,omitzero"`
	Limits         []Limit            `json:"limits,omitempty"`
	MinutesAtCap   *int               `json:"minutes_at_cap,omitzero"`
	MinutesAtLimit *int               `json:"minutes_at_limit,omitzero"`
	// The windows read in the week before the day. If a limit is found with no reading before it,
	// this tells a later summary whether there was one, since pruned.
	ReadBefore []string `json:"read_before,omitempty"`
}

type Work struct {
	Models []ModelDay `json:"models,omitempty"`
	// SessionIDs lets a session on several days or accounts count once. nil means never named, as
	// in version 1; empty means none.
	Sessions   int      `json:"sessions"`
	SessionIDs []string `json:"session_ids,omitzero"`
	MovedOn    int      `json:"moved_on"`
	MovedOff   int      `json:"moved_off"`
}

// Pool is "" for the requests that named none.
type PoolDay struct {
	Pool string `json:"pool,omitempty"`
	Work
}

// How many sessions it counts without their ids.
func (w Work) Unnamed() int {
	return unnamed(w.Sessions, w.SessionIDs)
}

func unnamed(sessions int, ids []string) int {
	return max(sessions-len(ids), 0)
}

func (s Summary) Unnamed() int {
	n := 0
	for _, a := range s.Accounts {
		n += a.Unnamed()
	}
	return n
}

// SessionIDs is nil if never named, as before version 4, or if a remade day found fewer ids than
// sessions counted. Hours is nil if never counted, as before version 6.
type ModelDay struct {
	// Requests asking for another geo are a day of their own, as US-only inference costs more.
	Model        string `json:"model,omitempty"`
	InferenceGeo string `json:"inference_geo,omitempty"`
	// Upstream are the messages sent on, NoUsage those of them answered without usage, so what they
	// spent is unknown. Unsent are those the router answered itself. Checks and Counts are apart
	// from all three.
	Upstream int `json:"upstream"`
	NoUsage  int `json:"no_usage"`
	Unsent   int `json:"unsent"`
	Checks   int `json:"checks"`
	Counts   int `json:"counts"`
	// Upstream by the local hour each arrived. An hour the clocks repeat counts both.
	Hours      *[24]int `json:"hours,omitzero"`
	Sessions   int      `json:"sessions"`
	SessionIDs []string `json:"session_ids,omitzero"`
	// Counts summed as the API nests them, a list's objects by their types. Checks' usage is left
	// out since version 5.
	Usage json.RawMessage `json:"usage,omitempty"`
	// By name, each only if it used any. What they leave of Upstream, NoUsage and Usage is of
	// unknown askers: all of it, before version 8.
	Askers []AskerDay `json:"askers,omitempty"`
}

// Quota checks and counts of tokens are never among them.
func (m ModelDay) Requests() int {
	return m.Upstream + m.Unsent
}

func (m ModelDay) Unnamed() int {
	return unnamed(m.Sessions, m.SessionIDs)
}

func (m ModelDay) Tokens() quota.Tokens {
	tokens, _ := tokensIn(m.Usage)
	return tokens
}

// ResetsAt is as the reading gave it.
type Limit struct {
	Window   string    `json:"window"`
	At       time.Time `json:"at"`
	ResetsAt time.Time `json:"resets_at,omitzero"`
}

// Before is the highest use of the run it ended. Reserve is the highest reserve that use stood
// under, nil if none was recorded.
type Reset struct {
	Window  string    `json:"window"`
	At      time.Time `json:"at"`
	Before  float64   `json:"before"`
	Reserve *float64  `json:"reserve,omitempty"`
}

// In the order they were read.
type Readings func(from, to time.Time) iter.Seq[readings.Reading]

type History interface {
	// Days whose files can't be read for now are noted in faults, which may be nil.
	Between(from, to time.Time, faults *dayfile.Faults) iter.Seq[readings.Reading]
	// Oldest first. A failed listing must return an error, never no dates.
	Dates() ([]string, error)
}

// The history is read once for each run of days near together, so at most eight days of readings
// are held. Each read keeps the history's files from pruning, so each mustn't lock them, as listing
// them does: with a prune waiting, both would wait for good.
func readingAhead[T any](history History, due []dueDay, each func(dueDay, *ahead) T, listed func(date string) bool) []T {
	made := make([]T, 0, len(due))
	for len(due) > 0 {
		if !due[0].reach.reached {
			made = append(made, each(due[0], &ahead{}))
			due = due[1:]
			continue
		}
		run := due[:runOf(due)]
		made = append(made, readRun(history, run, each, listed)...)
		due = due[len(run):]
	}
	return made
}

func readRun[T any](history History, run []dueDay, each func(dueDay, *ahead) T, listed func(date string) bool) []T {
	start, _, _ := dayfile.Day(run[0].date)
	_, end, _ := dayfile.Day(run[len(run)-1].date)
	read := &ahead{faults: dayfile.NewFaults(listed)}
	next, stop := iter.Pull(history.Between(start.Add(-readingsBefore), end, read.faults))
	defer stop()
	read.next = next
	made := make([]T, len(run))
	for i, day := range run {
		made[i] = each(day, read)
	}
	return made
}

// A run is days whose weeks before overlap or meet.
func runOf(due []dueDay) int {
	n := 1
	for ; n < len(due) && due[n].reach.reached; n++ {
		_, before, _ := dayfile.Day(due[n-1].date)
		if start, _, _ := dayfile.Day(due[n].date); start.Add(-readingsBefore).After(before) {
			break
		}
	}
	return n
}

// Days must ask for their readings oldest first: each ask lets go of those before it. A nil next
// gives none.
type ahead struct {
	next   func() (readings.Reading, bool)
	held   []readings.Reading
	faults *dayfile.Faults
}

// Call it once the day has had its readings.
func (a *ahead) whole(date string) bool {
	return !a.faults.Any(readingDates(date))
}

// The week before the day, and a day more.
const readingsReach = 8

// A change of time zone can file a reading a day either side.
func readingDates(date string) []string {
	start, _, ok := dayfile.Day(date)
	if !ok {
		return nil
	}
	return dayfile.Span(dayfile.DayStart(start, -readingsReach), dayfile.DayStart(start, 1))
}

type readingsHeld []string

func (h readingsHeld) holds(date string) bool {
	_, found := slices.BinarySearch(h, date)
	return found
}

// kept is the first date a prune keeps, "" for none.
func (h readingsHeld) readsBefore(date, kept string) bool {
	return slices.ContainsFunc(readingDates(date), func(d string) bool { return d < kept && h.holds(d) })
}

func (h readingsHeld) reach(date string) reach {
	dates := readingDates(date)
	if len(dates) == 0 {
		return reach{}
	}
	i, _ := slices.BinarySearch(h, dates[0])
	reached := i < len(h) && h[i] <= dates[len(dates)-1]
	return reach{reached: reached, covered: reached && h[0] <= dates[0]}
}

// reached: it holds some of the readings the day's summary reads. covered: it began before all of
// them, and has pruned none.
type reach struct {
	reached, covered bool
}

// For when the history can't be listed.
var everyReach = reach{reached: true, covered: true}

// A day without lines needs all its readings: otherwise a window already at a limit as the history
// began would read as reaching it that day.
func (r reach) reads(none bool) bool {
	return r.covered || r.reached && !none
}

func (a *ahead) readings(from, to time.Time) iter.Seq[readings.Reading] {
	if a.next == nil {
		return readNone
	}
	a.held = a.held[firstAt(a.held, from):]
	for len(a.held) == 0 || a.held[len(a.held)-1].At.Before(to) {
		r, ok := a.next()
		if !ok {
			break
		}
		a.held = append(a.held, r)
	}
	return slices.Values(a.held[:firstAt(a.held, to)])
}

func readNone(func(readings.Reading) bool) {}

func firstAt(read []readings.Reading, t time.Time) int {
	i, _ := slices.BinarySearchFunc(read, t, func(r readings.Reading, t time.Time) int { return r.At.Compare(t) })
	return i
}

// asOf ends a day that hasn't ended. history is called only once every line is read. held is the
// summary being replaced, nil for none: a limit with no reading before it counts only if held read
// none either, as that reading may have been pruned since.
func Summarise(date string, lines iter.Seq[Line], history Readings, held *Summary, caps Caps, asOf time.Time) (Summary, error) {
	start, end, ok := dayfile.Day(date)
	if !ok {
		return Summary{}, fmt.Errorf("summarise %q: not a date", date)
	}
	t, n := make(tally), 0
	for line := range lines {
		t.line(&line)
		n++
	}
	read := func() iter.Seq[readings.Reading] { return history(start.Add(-readingsBefore), end) }
	return t.day(date, n, read, held, caps, asOf), nil
}

func (t tally) day(date string, n int, read func() iter.Seq[readings.Reading], held *Summary, caps Caps, asOf time.Time) Summary {
	start, until, _ := dayfile.Day(date)
	if asOf.Before(until) {
		until = asOf
	}
	t.readings(read(), start, until, held.readBefore)
	return t.summary(date, n, caps)
}

func (s *Summary) readBefore(w accountWindow) bool {
	if s == nil {
		return false
	}
	for _, a := range s.Accounts {
		if a.Account == w.account {
			return slices.Contains(a.ReadBefore, w.key)
		}
	}
	return false
}

// By account id, "" for requests no account answered.
type tally map[string]*accountTally

// pools is by pool id, "" for none. read is set by any reading in the day or the week before.
type accountTally struct {
	pools      map[string]*workTally
	highest    map[string]float64
	limits     []Limit
	readBefore map[string]bool
	windows    map[string]*windowDay
	read       bool
}

type workTally struct {
	models                      map[modelKey]*modelTally
	sessions, movedOn, movedOff sessions
}

func newWorkTally() *workTally {
	return &workTally{models: make(map[modelKey]*modelTally), sessions: make(sessions), movedOn: make(sessions), movedOff: make(sessions)}
}

// US-only inference is priced apart.
type modelKey struct {
	model, geo string
}

func keyOf(l *Line) modelKey {
	return modelKey{model: l.Model, geo: l.Shape.InferenceGeo}
}

// day has only what's counted once for every asker, as the rest is their sum.
type modelTally struct {
	day      ModelDay
	hours    [24]int
	sessions sessions
	askers   askerUses
}

func (t tally) account(id string) *accountTally {
	if a, ok := t[id]; ok {
		return a
	}
	a := &accountTally{pools: make(map[string]*workTally), highest: make(map[string]float64), readBefore: make(map[string]bool),
		windows: make(map[string]*windowDay)}
	t[id] = a
	return a
}

func (a *accountTally) pool(id string) *workTally {
	if w, ok := a.pools[id]; ok {
		return w
	}
	w := newWorkTally()
	a.pools[id] = w
	return w
}

// For a tally with no readings taken yet: they aren't copied.
func (t tally) clone() tally {
	c := make(tally, len(t))
	for id, a := range t {
		ca := c.account(id)
		for pool, w := range a.pools {
			ca.pools[pool] = w.clone()
		}
	}
	return c
}

func (w *workTally) clone() *workTally {
	c := &workTally{models: make(map[modelKey]*modelTally, len(w.models)), sessions: maps.Clone(w.sessions),
		movedOn: maps.Clone(w.movedOn), movedOff: maps.Clone(w.movedOff)}
	for key, m := range w.models {
		c.models[key] = &modelTally{day: m.day, hours: m.hours, sessions: maps.Clone(m.sessions), askers: m.askers.clone()}
	}
	return c
}

func (w *workTally) model(key modelKey) *modelTally {
	if m, ok := w.models[key]; ok {
		return m
	}
	m := &modelTally{day: ModelDay{Model: key.model, InferenceGeo: key.geo}, sessions: make(sessions), askers: make(askerUses)}
	w.models[key] = m
	return m
}

// A move counts on both accounts, in the pool the request named.
func (t tally) line(l *Line) {
	t.account(l.Account).pool(l.Pool).line(l)
	if l.From != "" {
		t.account(l.From).pool(l.Pool).movedOff.add(l.Session)
	}
}

func (w *workTally) line(l *Line) {
	w.model(keyOf(l)).line(l)
	w.sessions.add(l.CountedSession())
	if l.From != "" {
		w.movedOn.add(l.Session)
	}
}

func (w *workTally) plus(o *workTally) {
	for key, m := range o.models {
		w.model(key).plus(m)
	}
	maps.Copy(w.sessions, o.sessions)
	maps.Copy(w.movedOn, o.movedOn)
	maps.Copy(w.movedOff, o.movedOff)
}

func (m *modelTally) plus(o *modelTally) {
	m.day.Unsent, m.day.Checks, m.day.Counts = m.day.Unsent+o.day.Unsent, m.day.Checks+o.day.Checks, m.day.Counts+o.day.Counts
	for hour, n := range o.hours {
		m.hours[hour] += n
	}
	maps.Copy(m.sessions, o.sessions)
	m.askers.plus(o.askers)
}

func (m *modelTally) line(l *Line) {
	switch {
	case l.Kind == KindCheck:
		m.day.Checks++
	case l.Kind == KindCount:
		m.day.Counts++
	case l.Upstream():
		m.hours[l.At.Local().Hour()]++
	default:
		m.day.Unsent++
	}
	m.sessions.add(l.CountedSession())
	m.askers.of(askerOf(l.Class)).line(l)
}

// history is in the order it was read. The last reading before the day gives the use a window began
// at, unless it had reset by then, and its climb the reserve that stood under. A reading that comes
// late, of a run that has since reset, counts toward the highest use and limits but not the climb.
func (t tally) readings(history iter.Seq[readings.Reading], start, until time.Time, readBefore func(accountWindow) bool) {
	last := make(map[accountWindow]readings.Reading)
	climbs := make(map[accountWindow]*Climb)
	var day []readings.Reading
	for r := range history {
		if r.At.Before(start) {
			w := windowOf(r)
			if climbs[w] == nil {
				climbs[w] = NewClimb(w.key, nil)
			}
			climbs[w].take(r.Window(), r.At, r.Reserve)
			last[w] = r
			continue
		}
		day = append(day, r)
	}
	before := make(map[accountWindow]bool, len(last))
	for w := range last {
		before[w] = true
	}
	seen := maps.Clone(before)
	maps.DeleteFunc(last, func(_ accountWindow, r readings.Reading) bool { return r.Window().ResetBy(start) })
	days := windowDays{start: start, until: until, days: make(map[accountWindow]*windowDay)}
	for w := range before {
		if began, ok := last[w]; ok {
			days.of(w).carry(began, climbs[w].under)
			t.account(w.account).peak(began.Window())
		} else {
			days.of(w).afresh()
		}
	}
	for _, r := range day {
		a, w, read := t.account(r.Account), windowOf(r), r.Window()
		stands := days.of(w).take(r)
		a.peak(read)
		if reached(last[w].Window(), read, stands) && (seen[w] || !readBefore(w)) {
			a.limits = append(a.limits, Limit{Window: r.Key, At: r.At.UTC(), ResetsAt: r.ResetsAt.UTC()})
		}
		if stands {
			last[w] = r
		}
		seen[w], a.read = true, true
	}
	for w := range before {
		if a, ok := t[w.account]; ok {
			a.readBefore[w.key], a.read = true, true
		}
	}
	days.end(t)
}

type windowDays struct {
	start, until time.Time
	days         map[accountWindow]*windowDay
}

func (d windowDays) of(w accountWindow) *windowDay {
	day, ok := d.days[w]
	if !ok {
		day = newWindowDay(w.key, d.start, d.until)
		d.days[w] = day
	}
	return day
}

func (d windowDays) end(t tally) {
	for w, day := range d.days {
		if a, ok := t[w.account]; ok && day.read() {
			day.end()
			a.windows[w.key] = day
		}
	}
}

type accountWindow struct {
	account, key string
}

func windowOf(r readings.Reading) accountWindow {
	return accountWindow{account: r.Account, key: r.Key}
}

func turned(was, w quota.Window) bool {
	return w.Status == quota.StatusRejected && (was.Status != quota.StatusRejected || !was.ResetsAt.Equal(w.ResetsAt))
}

// stands is false for a late reading of a run that has reset: its reset time can't be compared, so
// only its status is.
func reached(was, w quota.Window, stands bool) bool {
	if stands {
		return turned(was, w)
	}
	return w.Status == quota.StatusRejected && was.Status != quota.StatusRejected
}

func (a *accountTally) peak(w quota.Window) {
	if highest, ok := a.highest[w.Key]; !ok || w.Utilization > highest {
		a.highest[w.Key] = w.Utilization
	}
}

func (t tally) summary(date string, lines int, caps Caps) Summary {
	s := Summary{Version: summaryVersion, Day: date, Lines: lines}
	for _, id := range slices.Sorted(maps.Keys(t)) {
		s.Accounts = append(s.Accounts, t[id].summary(id, caps))
	}
	return s
}

func (a *accountTally) summary(id string, caps Caps) AccountDay {
	work, pools := a.work()
	day := AccountDay{Account: id, Work: work, Highest: a.highest, Limits: a.limits, ReadBefore: slices.Sorted(maps.Keys(a.readBefore))}
	if a.read {
		atCap, atLimit := minutesAt(a.windows, caps.Reserves[id], caps.Shared)
		day.Rise, day.Resets, day.MinutesAtCap, day.MinutesAtLimit = risesOf(a.windows), resetsOf(a.windows), &atCap, &atLimit
	}
	return day.pooled(pools)
}

// A pool named only by a move of no session did no work, and is left out.
func (a *accountTally) work() (Work, []PoolDay) {
	ids := slices.Sorted(maps.Keys(a.pools))
	var pools []PoolDay
	for _, id := range ids {
		if w := a.pools[id].summary(); !w.Idle() {
			pools = append(pools, PoolDay{Pool: id, Work: w})
		}
	}
	if len(pools) == 1 {
		return pools[0].Work, pools
	}
	whole := newWorkTally()
	for _, id := range ids {
		whole.plus(a.pools[id])
	}
	return whole.summary(), pools
}

func (w *workTally) summary() Work {
	work := Work{Sessions: len(w.sessions), SessionIDs: w.sessions.ids(), MovedOn: len(w.movedOn), MovedOff: len(w.movedOff)}
	for _, key := range slices.SortedFunc(maps.Keys(w.models), byModel) {
		work.Models = append(work.Models, w.models[key].summary())
	}
	return work
}

func byModel(a, b modelKey) int {
	return cmp.Or(strings.Compare(a.model, b.model), strings.Compare(a.geo, b.geo))
}

func (m *modelTally) summary() ModelDay {
	day, hours, whole := m.day, m.hours, m.askers.whole()
	day.Hours, day.Sessions, day.SessionIDs = &hours, len(m.sessions), m.sessions.ids()
	day.Upstream, day.NoUsage, day.Usage, day.Askers = whole.upstream, whole.noUsage, whole.usage.json(), m.askers.days()
	return day
}

func (s Summary) linesCounted() int {
	n := 0
	for _, a := range s.Accounts {
		for _, m := range a.Models {
			n += m.Upstream + m.Unsent + m.Checks + m.Counts
		}
	}
	return n
}

func (s Summary) leavesUnknown() bool {
	return slices.ContainsFunc(s.Accounts, func(a AccountDay) bool {
		return slices.ContainsFunc(a.Models, func(m ModelDay) bool {
			by := m.byAsker(m.use())
			return len(by) > 0 && by[len(by)-1].asker == AskerUnknown
		})
	})
}

type sessions map[string]bool

func (s sessions) add(id string) {
	if id != "" {
		s[id] = true
	}
}

// Never nil: a summary's nil is never read.
func (s sessions) ids() []string {
	ids := slices.AppendSeq(make([]string, 0, len(s)), maps.Keys(s))
	slices.Sort(ids)
	return ids
}

// As the API nests them, each value is an int64 or counts.
type counts map[string]any

// Whole numbers only. A list's objects go within their types, as an answer's iterations do.
func (c counts) add(usage json.RawMessage) {
	decoder := json.NewDecoder(bytes.NewReader(usage))
	decoder.UseNumber()
	var fields map[string]any
	if decoder.Decode(&fields) == nil {
		c.addFields(fields)
	}
}

func (c counts) addFields(fields map[string]any) {
	for name, v := range fields {
		switch v := v.(type) {
		case json.Number:
			if n, err := v.Int64(); err == nil {
				sum, _ := c[name].(int64)
				c[name] = sum + n
			}
		case map[string]any:
			c.within(name).addFields(v)
		case []any:
			c.within(name).addTyped(v)
		}
	}
}

func (c counts) addTyped(list []any) {
	for _, item := range list {
		fields, _ := item.(map[string]any)
		if kind, ok := fields["type"].(string); ok {
			c.within(kind).addFields(fields)
		}
	}
}

func (c counts) plus(o counts) {
	for name, v := range o {
		switch v := v.(type) {
		case int64:
			sum, _ := c[name].(int64)
			c[name] = sum + v
		case counts:
			c.within(name).plus(v)
		}
	}
}

// nil for no counts.
func (c counts) json() json.RawMessage {
	if len(c) == 0 {
		return nil
	}
	// A map of counts and maps of them always marshals.
	data, _ := json.Marshal(c)
	return data
}

func (c counts) within(name string) counts {
	within, ok := c[name].(counts)
	if !ok {
		within = make(counts)
		c[name] = within
	}
	return within
}
