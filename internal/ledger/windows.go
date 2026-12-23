package ledger

import (
	"cmp"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/readings"
	"github.com/leeovery/switchboard/internal/score"
)

type Caps struct {
	// The config's now, by account id: used only for a reading recorded without its reserve. An
	// account with none has no cap.
	Reserves map[string]float64
	// A window of one model's own, as Fable's week, holds back only that model, so counts toward
	// neither minute.
	Shared []string
}

func CapsOf(accounts []config.Account, shared []string) Caps {
	reserves := make(map[string]float64, len(accounts))
	for _, a := range accounts {
		reserves[a.ID] = a.Reserve
	}
	return Caps{Reserves: reserves, Shared: shared}
}

// An account with no reserve is the same as one not named: neither has a cap.
func (c Caps) Same(d Caps) bool {
	for id, reserve := range c.Reserves {
		if d.Reserves[id] != reserve {
			return false
		}
	}
	for id, reserve := range d.Reserves {
		if c.Reserves[id] != reserve {
			return false
		}
	}
	return slices.Equal(c.Shared, d.Shared)
}

// Each reading stands from when it was read until the next, its reset, or until. A window first
// read that day, with none in the week before, began at the use it first read, or at nothing if the
// window itself began that day.
type windowDay struct {
	start, until time.Time
	climb        *Climb
	reserve      *float64
	stood        []stood
}

func newWindowDay(key string, start, until time.Time) *windowDay {
	return &windowDay{start: start, until: until, climb: NewClimb(key, func(w quota.Window) float64 { return beganAt(w, start) })}
}

// reserve is nil if the reading recorded none.
type stood struct {
	from, to time.Time
	window   quota.Window
	reserve  *float64
}

// r mustn't have reset by the day's start. under is the reserve its run's peak stood under.
func (d *windowDay) carry(r readings.Reading, under *float64) {
	d.climb.Carry(r.Window(), d.start)
	d.climb.under, d.reserve = under, r.Reserve
}

// The window was read in the week before, but had reset by the day's start.
func (d *windowDay) afresh() {
	d.climb.BeginAt(0)
}

func (d *windowDay) read() bool {
	return d.climb.read
}

// false for a late reading, of a run that has since reset: the window never stood at it.
func (d *windowDay) take(r readings.Reading) bool {
	if !r.At.Before(d.until) {
		return true
	}
	last, from, read, reserve := d.climb.last, d.climb.at, d.climb.read, d.reserve
	_, took := d.climb.take(r.Window(), r.At, r.Reserve)
	if took == taken {
		if read {
			d.stand(stood{from: from, to: r.At, window: last, reserve: reserve})
		}
		d.reserve = r.Reserve
	}
	return took != late
}

func (d *windowDay) end() {
	d.stand(stood{from: d.climb.at, to: d.until, window: d.climb.last, reserve: d.reserve})
	d.climb.End(d.until)
}

func (d *windowDay) stand(s stood) {
	if s.window.ResetBy(s.to) {
		s.to = s.window.ResetsAt
	}
	if s.from.Before(s.to) {
		d.stood = append(d.stood, s)
	}
}

// A run is a window from one reset to the next. It climbs from the use it began at to its highest,
// so a lower reading climbs nothing, and Rise is every run's climb summed. Days' summaries and
// session pages must both climb by it.
type Climb struct {
	key string
	// Used if neither BeginAt nor Carry gives the use the run began at.
	began func(first quota.Window) float64
	// at is when last was read, top the highest use this run, set once based is, and latest the
	// latest reset read.
	last   quota.Window
	at     time.Time
	read   bool
	top    float64
	based  bool
	latest time.Time
	rise   float64
	// The highest reserve top stood under, nil if none was recorded.
	under *float64
	// Only runs that read above nothing. ended[i] is the reset the readings of resets[i]'s run
	// gave.
	resets []Reset
	ended  []time.Time
}

// A nil began takes the first reading's own use.
func NewClimb(key string, began func(first quota.Window) float64) *Climb {
	if began == nil {
		began = func(w quota.Window) float64 { return w.Utilization }
	}
	return &Climb{key: key, began: began}
}

func (c *Climb) Clone() *Climb {
	d := *c
	d.resets, d.ended = slices.Clone(c.resets), slices.Clone(c.ended)
	return &d
}

// Call it before any reading is taken.
func (c *Climb) BeginAt(use float64) {
	c.top, c.based, c.under = use, true, nil
}

func (c *Climb) Carry(w quota.Window, at time.Time) {
	c.last, c.at, c.read, c.latest = w, at, true, w.ResetsAt
	c.BeginAt(w.Utilization)
}

// It returns how far w rose above the run's highest. It reports false, and takes nothing, for an
// answer that came late: w past its own reset, or its reset earlier than the latest read.
func (c *Climb) Take(w quota.Window, at time.Time) (float64, bool) {
	climbed, took := c.take(w, at, nil)
	return climbed, took == taken
}

type taking int

const (
	taken taking = iota
	pastReset
	late
)

// reserve is what the reading was recorded under, nil for none. A reading below the peak says
// nothing of the reserve the peak stood under.
func (c *Climb) take(w quota.Window, at time.Time, reserve *float64) (float64, taking) {
	switch {
	case w.ResetBy(at):
		return 0, pastReset
	case !w.ResetsAt.IsZero() && w.ResetsAt.Before(c.latest):
		c.readLate(w, reserve)
		return 0, late
	}
	if c.read {
		if reset, ok := score.ResetBetween(c.last, w, at); ok {
			c.reset(reset)
		}
	}
	if !c.based {
		c.BeginAt(c.began(w))
	}
	switch {
	case w.Utilization > c.top:
		c.under = reserve
	case w.Utilization == c.top:
		c.under = higherReserve(c.under, reserve)
	}
	climbed := max(w.Utilization-c.top, 0)
	c.top, c.rise = max(c.top, w.Utilization), c.rise+climbed
	c.last, c.at, c.read = w, at, true
	if w.ResetsAt.After(c.latest) {
		c.latest = w.ResetsAt
	}
	return climbed, taken
}

// An answer that began before a reset and ended after it is a true reading of the run that ended,
// so it may raise that reset's Before.
func (c *Climb) readLate(w quota.Window, reserve *float64) {
	i := slices.IndexFunc(c.ended, w.ResetsAt.Equal)
	if i < 0 {
		return
	}
	switch r := &c.resets[i]; {
	case w.Utilization > r.Before:
		r.Before, r.Reserve = w.Utilization, reserve
	case w.Utilization == r.Before:
		r.Reserve = higherReserve(r.Reserve, reserve)
	}
}

// nil only if both are.
func higherReserve(a, b *float64) *float64 {
	if a == nil || b != nil && *b > *a {
		return b
	}
	return a
}

func (c *Climb) End(until time.Time) {
	if c.read && c.last.ResetBy(until) {
		c.reset(c.last.ResetsAt)
	}
}

func (c *Climb) Rise() float64 {
	return c.rise
}

func (c *Climb) Resets() []Reset {
	return slices.Clone(c.resets)
}

// A run that never read above nothing notes no reset: a window no request has opened gives a reset
// time that moves on with each reading.
func (c *Climb) reset(at time.Time) {
	if c.top != 0 {
		c.resets = append(c.resets, Reset{Window: c.key, At: at.UTC(), Before: c.top, Reserve: c.under})
		c.ended = append(c.ended, c.last.ResetsAt)
	}
	c.top, c.under = 0, nil
}

// Climb's began, a function, isn't stored: read back, a run whose start is unknown begins at its
// first reading's use. Nor are reserves, which Take never records.
type storedClimb struct {
	Key    string        `json:"k,omitempty"`
	Last   storedReading `json:"l,omitzero"`
	At     storedTime    `json:"t,omitzero"`
	Read   bool          `json:"r,omitzero"`
	Top    float64       `json:"tp,omitzero"`
	Based  bool          `json:"b,omitzero"`
	Latest storedTime    `json:"lt,omitzero"`
	Rise   float64       `json:"rs,omitzero"`
	Resets []storedReset `json:"rr,omitempty"`
	Ended  []storedTime  `json:"e,omitempty"`
}

type storedReading struct {
	Key            string       `json:"k,omitempty"`
	Label          string       `json:"lb,omitempty"`
	Utilization    float64      `json:"u,omitzero"`
	ResetsAt       storedTime   `json:"r,omitzero"`
	Status         quota.Status `json:"s,omitempty"`
	RestartedAt    storedTime   `json:"rs,omitzero"`
	Pace           *float64     `json:"p,omitempty"`
	AllowanceShare float64      `json:"as,omitzero"`
	AllowancePer   string       `json:"ap,omitempty"`
}

type storedReset struct {
	Window string     `json:"w,omitempty"`
	At     storedTime `json:"t,omitzero"`
	Before float64    `json:"b,omitzero"`
}

// Seconds since the zero time, so a zero time is left out. It's exact for any year, and read back
// in UTC.
type storedTime struct {
	Sec  int64 `json:"s,omitzero"`
	Nsec int32 `json:"n,omitzero"`
}

var zeroUnix = time.Time{}.Unix()

// It refuses a time not in UTC, which would read back in another zone.
func (c *Climb) MarshalJSON() ([]byte, error) {
	if !c.inUTC() {
		return nil, fmt.Errorf("encode the climb of %s: a time not in UTC", c.key)
	}
	b, err := json.Marshal(c.stored())
	if err != nil {
		return nil, fmt.Errorf("encode the climb of %s: %w", c.key, err)
	}
	return b, nil
}

func (c *Climb) UnmarshalJSON(b []byte) error {
	var stored storedClimb
	if err := json.Unmarshal(b, &stored); err != nil {
		return fmt.Errorf("decode a climb: %w", err)
	}
	*c = stored.climb()
	return nil
}

func (c *Climb) inUTC() bool {
	times := append([]time.Time{c.at, c.latest, c.last.ResetsAt, c.last.RestartedAt}, c.ended...)
	for _, r := range c.resets {
		times = append(times, r.At)
	}
	return !slices.ContainsFunc(times, func(t time.Time) bool { return t.Location() != time.UTC })
}

func (c *Climb) stored() storedClimb {
	stored := storedClimb{
		Key: c.key, Last: storedReadingOf(c.last), At: storedTimeOf(c.at), Read: c.read, Top: c.top, Based: c.based,
		Latest: storedTimeOf(c.latest), Rise: c.rise,
	}
	for _, r := range c.resets {
		stored.Resets = append(stored.Resets, storedReset{Window: r.Window, At: storedTimeOf(r.At), Before: r.Before})
	}
	for _, t := range c.ended {
		stored.Ended = append(stored.Ended, storedTimeOf(t))
	}
	return stored
}

func (s *storedClimb) climb() Climb {
	c := NewClimb(s.Key, nil)
	c.last, c.at, c.read, c.top, c.based = s.Last.reading(), s.At.time(), s.Read, s.Top, s.Based
	c.latest, c.rise = s.Latest.time(), s.Rise
	for _, r := range s.Resets {
		c.resets = append(c.resets, Reset{Window: r.Window, At: r.At.time(), Before: r.Before})
	}
	for _, t := range s.Ended {
		c.ended = append(c.ended, t.time())
	}
	return *c
}

func storedReadingOf(w quota.Window) storedReading {
	return storedReading{
		Key: w.Key, Label: w.Label, Utilization: w.Utilization, ResetsAt: storedTimeOf(w.ResetsAt), Status: w.Status,
		RestartedAt: storedTimeOf(w.RestartedAt), Pace: w.Pace, AllowanceShare: w.Allowance.Share, AllowancePer: w.Allowance.Per,
	}
}

func (s storedReading) reading() quota.Window {
	return quota.Window{
		Key: s.Key, Label: s.Label, Utilization: s.Utilization, ResetsAt: s.ResetsAt.time(), Status: s.Status,
		RestartedAt: s.RestartedAt.time(), Pace: s.Pace, Allowance: quota.Allowance{Share: s.AllowanceShare, Per: s.AllowancePer},
	}
}

func storedTimeOf(t time.Time) storedTime {
	return storedTime{Sec: t.Unix() - zeroUnix, Nsec: int32(t.Nanosecond())}
}

func (s storedTime) time() time.Time {
	return time.Unix(s.Sec+zeroUnix, int64(s.Nsec)).UTC()
}

// w is the window's first reading that day, with none in the week before.
func beganAt(w quota.Window, start time.Time) float64 {
	if began, _, ok := w.Span(); ok && !began.Before(start) {
		return 0
	}
	return w.Utilization
}

// A millionth, finer than any reading, takes off the floating point's error.
const risesIn = 1e6

// Never nil: a summary's nil is never read.
func risesOf(windows map[string]*windowDay) map[string]float64 {
	rises := make(map[string]float64, len(windows))
	for key, d := range windows {
		rises[key] = math.Round(d.climb.Rise()*risesIn) / risesIn
	}
	return rises
}

// Never nil: a summary's nil is never read.
func resetsOf(windows map[string]*windowDay) []Reset {
	resets := []Reset{}
	for _, d := range windows {
		resets = append(resets, d.climb.resets...)
	}
	slices.SortFunc(resets, byWhen)
	return resets
}

func byWhen(a, b Reset) int {
	return cmp.Or(a.At.Compare(b.At), strings.Compare(a.Window, b.Window))
}

// n is 1 where a hold begins, -1 where it ends.
type edge struct {
	at   time.Time
	hold score.Hold
	n    int
}

// A minute at both the cap and a limit counts as at a limit. reserve is used only for readings
// recorded without one.
func minutesAt(windows map[string]*windowDay, reserve float64, shared []string) (atCap, atLimit int) {
	var edges []edge
	for key, d := range windows {
		if !slices.Contains(shared, key) {
			continue
		}
		for _, s := range d.stood {
			if h := score.HoldOf(s.window, readings.ReserveThen(s.reserve, reserve)); h != score.NotHeld {
				edges = append(edges, edge{at: s.from, hold: h, n: 1}, edge{at: s.to, hold: h, n: -1})
			}
		}
	}
	// Edges at one time, in whatever order, have no time between them.
	slices.SortFunc(edges, func(a, b edge) int { return a.at.Compare(b.at) })
	var holding [score.HeldAtLimit + 1]int
	var held [score.HeldAtLimit + 1]time.Duration
	for i, e := range edges {
		if i > 0 {
			held[heldMost(holding)] += e.at.Sub(edges[i-1].at)
		}
		holding[e.hold] += e.n
	}
	return wholeMinutes(held[score.HeldAtCap]), wholeMinutes(held[score.HeldAtLimit])
}

// holding counts the windows at each hold.
func heldMost(holding [score.HeldAtLimit + 1]int) score.Hold {
	switch {
	case holding[score.HeldAtLimit] > 0:
		return score.HeldAtLimit
	case holding[score.HeldAtCap] > 0:
		return score.HeldAtCap
	}
	return score.NotHeld
}

func wholeMinutes(d time.Duration) int {
	return int(d.Round(time.Minute) / time.Minute)
}
