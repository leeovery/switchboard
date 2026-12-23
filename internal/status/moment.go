package status

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/score"
)

// Moment is a document as it stands at Now. Every fact a view shows is worked
// out here, once.
type Moment struct {
	// ReadAt is when the document was read, where projections, even paces and
	// allowances go from.
	Now, ReadAt time.Time
	// Neither is set before any document is read.
	Routed, Probed bool
	Fallback       Fallback
	Health         Health
	Restart        Restart
	Moving         Moving
	Pin            Pin
	Events         []Event
	Sessions       int
	EventsKept     EventsKept
	// "" if the config has no pools.
	PoolID, PoolLabel string
	// Only what comes after Now, soonest first.
	ComingUp []Upcoming
	// The account ▲ marks, "" if there's none to mark.
	Next     string
	Accounts []AccountNow
	// Includes a window a probe expected but couldn't read. Listed gives those
	// to show.
	Windows []WindowName
	Coming  []Coming
	// The router has under a day of answers, so its forecast uses the default
	// hold curve.
	Learning bool

	doc    Document
	policy score.Policy
	judged []judgedAccount
	pool   func() Pool
}

type AccountNow struct {
	// Place counts from 1, in the document's order.
	ID, Label string
	Place     int
	Primary   bool
	// Cap is where the reserve starts, whether or not it holds the account
	// back. Floor is where the account runs out: Cap if ReserveHolds, else 1.
	Reserve, Cap, Floor float64
	ReserveHolds        bool
	// Elsewhere is false if new sessions go nowhere. InPool and OutOfPool are
	// both false if there's no pool.
	Pinned, Next, Elsewhere, InPool, OutOfPool bool
	// ReadAt is zero if it was never read.
	TokenSet, TokenForeign, Read bool
	ReadAt                       time.Time
	Error                        string
	Failures                     []quota.Failure
	Sessions                     int
	TokenYear                    TokenYear
	// Zero if no answer or probe has given it.
	Extra   quota.ExtraUsage
	Routing Routing
	// Held is set by a window read spent too, LimitHolds only by the limit the
	// router saw reached. LimitSince is zero if nothing tells. LimitMoved
	// counts the sessions it moved.
	Hold       Hold
	Held       bool
	LimitHolds bool
	LimitSince time.Time
	LimitMoved int
	// ReachedReserve is given even if a pin spends the reserve, when CapHolds
	// is false. CapSince and CapBack are zero if not known.
	ReachedReserve    []string
	CapHolds          bool
	CapSince, CapBack time.Time
	// Refusal can be of one model family's requests. TokenRefused is one of
	// every request.
	Refusal      Refusal
	RefusedSince time.Time
	TokenRefused bool
	RefusedRead  StaleCause
	Pressure     PressureNow
	// Idle is set once the window a request starts has lapsed. NextPrime is
	// zero if the document doesn't say.
	Idle      bool
	NextPrime time.Time
	// OutOfQuota is a limit or the cap holding back every request, whatever the
	// token. CanRise is set if some request can still be taken.
	OutOfQuota, CanRise bool
	// When the last of the limit, the cap and the token's refusal lifts. Zero
	// if none holds, or if one has no known end, as a refused read has.
	Back    time.Time
	Windows []WindowNow

	// unreported is the kind of a window the account hasn't reported.
	unreported WindowKind
	lacks      []string
	now        time.Time
}

// reserveNow judges a past cap whose reading recorded no reserve.
func (a AccountNow) reserveNow() float64 {
	if a.ReserveHolds {
		return a.Reserve
	}
	return 0
}

type PressureNow struct {
	Under bool
	// Out.At is zero if the window doesn't run out before its reset.
	Window string
	Out    RunOut
}

type WindowName struct {
	Key string
	// The key, if no account labels it.
	Label string
	Name  string
}

// If Kind is WindowTokenless or WindowUnread, everything about the window's use
// is zero.
type WindowNow struct {
	WindowName
	Shared, Started, Pressure bool
	// At is when what Kind says comes, or came. Unheld is the kind it will be
	// once any limit or hold on its account lifts.
	Kind, Unheld WindowKind
	At           time.Time
	TokenForeign bool
	// Zero unless Kind is WindowStale.
	Stale StaleCause
	// As it stands at Now: Used is 0 once the window has reset since it was
	// read. Pace is nil, and Next zero, if it isn't running or its reset isn't
	// known. Allowance is zero while a limit or its account's hold lasts until
	// the reset.
	Used      float64
	Pace      *float64
	Allowance quota.Allowance
	Next      time.Time
	// In accounts' worth, as the pool counts it.
	Room float64
	// Zero if it isn't running, or that isn't known.
	Start  time.Time
	Length time.Duration
	// A window that has reset runs on into its next period. A lapsed one waits
	// for a request to start it.
	ResetSinceRead, Lapsed bool
	// Held by a limit, its own or its account's. Since is zero if no event
	// tells.
	Held        bool
	Back, Since time.Time
	// Kind is its account's hold, not its own: it would offer room, but the
	// hold lasts until its next reset.
	WithAccount bool
	// CappedAsRead is what the router noted, and stays set after the window
	// resets.
	Capped, CappedAsRead bool
	// RunsOut is false while anything holds the window. RunsOutAhead is set if
	// it runs out once the hold lifts.
	RunsOut, RunsOutAhead bool
	// Worked out whatever holds the window, so RunsOut or RunsOutAhead says
	// whether to show it.
	Out RunOut
	// A limit names it, or it reads spent. A limit naming no window holds them
	// all alike, so doesn't count.
	HeldAsOwn bool
	// A model's own window its account is known not to have used. A hold on the
	// account doesn't change that. A stale reading does, as more may have been
	// used since.
	Unused bool
	Read   AsRead
}

type AsRead struct {
	Used     float64
	ResetsAt time.Time
	At       time.Time
}

func (d Document) At(now time.Time, policy score.Policy) Moment {
	d = d.withWeeks(policy)
	judged := d.judgeAll(now, policy)
	m := Moment{
		Now: now, ReadAt: d.readAt(now), Routed: d.Source == SourceRouter, Probed: d.Source == SourceProbe,
		Fallback: d.Fallback, Health: d.Router, Restart: d.Restart, Moving: d.Moving, Pin: d.Pin, Events: d.Events, Sessions: d.Sessions, EventsKept: d.EventsKept,
		PoolID: d.PoolID, PoolLabel: d.PoolLabel, ComingUp: comingAfter(d.ComingUp, now), Next: d.next(), Learning: d.Demand != nil && d.Demand.Learning,
		doc: d, policy: policy, judged: judged,
		pool: sync.OnceValue(func() Pool { return d.pool(judged) }),
	}
	names := d.windowNames()
	m.Accounts = make([]AccountNow, len(judged))
	for i, j := range judged {
		m.Accounts[i] = m.accountNow(i+1, j, names)
	}
	m.Windows = slices.SortedFunc(maps.Values(names), func(a, b WindowName) int { return quota.CompareKeys(a.Key, b.Key) })
	m.Coming = m.coming()
	return m
}

func (m Moment) Policy() score.Policy {
	return m.policy
}

func (m Moment) At(now time.Time) Moment {
	return m.doc.At(now, m.policy)
}

// HeldMoment shares one moment, worked out when first asked for, between looks
// at the same document, time and policy. Has and AnyHas answer without working
// it out.
type HeldMoment struct {
	generated, now time.Time
	policy         score.Policy
	lacks          map[string][]string
	moment         func() Moment
}

func (d Document) HoldAt(now time.Time, policy score.Policy) *HeldMoment {
	return &HeldMoment{
		generated: d.GeneratedAt, now: now, policy: policy, lacks: d.lacking(policy),
		moment: sync.OnceValue(func() Moment { return d.At(now, policy) }),
	}
}

func (m Moment) Held() *HeldMoment {
	return &HeldMoment{
		generated: m.doc.GeneratedAt, now: m.Now, policy: m.policy, lacks: m.lacking(),
		moment: func() Moment { return m },
	}
}

func (m Moment) lacking() map[string][]string {
	lacks := make(map[string][]string, len(m.judged))
	for _, j := range m.judged {
		lacks[j.states.account.ID] = j.states.lacks
	}
	return lacks
}

func (d Document) lacking(policy score.Policy) map[string][]string {
	lacks := make(map[string][]string, len(d.Accounts))
	for _, a := range d.Accounts {
		lacks[a.ID] = a.lacking(policy)
	}
	return lacks
}

// An account the document doesn't hold may have any window, as may any if h is
// nil.
func (h *HeldMoment) Has(key, id string) bool {
	return h == nil || !slices.Contains(h.lacks[id], key)
}

func (h *HeldMoment) AnyHas(key string) bool {
	return h == nil || !lackedByEvery(maps.Values(h.lacks), key)
}

// Of knows d by GeneratedAt only, never by its contents. That's sound only
// while every producer stamps it as it builds a document, and a holder holds a
// new one whenever a document lands.
func (h *HeldMoment) Of(d Document, now time.Time, policy score.Policy) bool {
	return h != nil && h.generated.Equal(d.GeneratedAt) && h.now.Equal(now) && h.policy.Equal(policy)
}

func (h *HeldMoment) Moment() Moment {
	return h.moment()
}

type PoolNow struct {
	Accounts []string
	Pinned   bool
	Windows  []PoolWindowNow
}

// PoolWindowNow is a PoolWindow as it stands at Now, not as the document was
// built.
type PoolWindowNow struct {
	Key        string
	Of         int
	Room       float64
	Used, Pace *float64
}

// Pool is zero with one account, whose own windows say the same.
func (m Moment) Pool() PoolNow {
	if m.pool == nil {
		return PoolNow{}
	}
	p := m.pool()
	now := PoolNow{Accounts: p.Accounts, Pinned: p.Pinned}
	for _, w := range p.Windows {
		now.Windows = append(now.Windows, PoolWindowNow{Key: w.Key, Of: w.Of, Room: w.Room, Used: w.Used, Pace: w.Pace})
	}
	return now
}

// PoolLacks is false for a window nothing has been read of, as every account
// may have it.
func (m Moment) PoolLacks(key string) bool {
	return m.doc.poolLacks(m.judged, key)
}

func (m Moment) Destination(ids []string) string {
	return m.doc.destination(ids)
}

func (m Moment) Account(id string) (AccountNow, bool) {
	i := slices.IndexFunc(m.Accounts, func(a AccountNow) bool { return a.ID == id })
	if i < 0 {
		return AccountNow{}, false
	}
	return m.Accounts[i], true
}

func (m Moment) HeldByRead(id string) bool {
	a, ok := m.Account(id)
	return ok && a.heldByRead()
}

func (m Moment) HeldByReadIDs() []string {
	var ids []string
	for _, a := range m.Accounts {
		if a.heldByRead() {
			ids = append(ids, a.ID)
		}
	}
	return ids
}

func (a AccountNow) heldByRead() bool {
	return a.RefusedRead != 0
}

func (a AccountNow) Title() string {
	return title(a.ID, a.Label)
}

// Window returns false if the account hasn't reported the window. What it
// returns still says why, by its Kind.
func (a AccountNow) Window(key string) (WindowNow, bool) {
	i := slices.IndexFunc(a.Windows, func(w WindowNow) bool { return w.Key == key })
	switch {
	case i >= 0:
		return a.Windows[i], true
	case a.lacksWindow(key):
		return WindowNow{Key: key, Label: key, Name: NameOfKey(key), Kind: WindowNone}, false
	}
	return WindowNow{Key: key, Kind: a.unreported, TokenForeign: a.unreported == WindowTokenless && a.TokenForeign}, false
}

func (a AccountNow) lacksWindow(key string) bool {
	return slices.Contains(a.lacks, key)
}

// A lone account takes new sessions whatever its room. A probed document of
// several can't say, as only the router knows the pin.
func (d Document) next() string {
	switch {
	case len(d.Accounts) == 1:
		return d.Accounts[0].ID
	case d.Source != SourceRouter:
		return ""
	}
	return d.Best
}

func (d Document) elsewhere(id string) bool {
	next := d.next()
	return next != "" && next != id
}

func comingAfter(upcoming []Upcoming, now time.Time) []Upcoming {
	return slices.DeleteFunc(slices.Clone(upcoming), func(u Upcoming) bool { return !u.At.After(now) })
}

type judgedAccount struct {
	states  windowStates
	windows []judged
}

func (d Document) judgeAll(now time.Time, policy score.Policy) []judgedAccount {
	all := make([]judgedAccount, len(d.Accounts))
	for i, a := range d.Accounts {
		all[i] = d.judgeAccount(a, now, policy)
	}
	return all
}

func (d Document) judgeAccount(a Account, now time.Time, policy score.Policy) judgedAccount {
	j := judgedAccount{states: d.windowStatesOf(a, now, policy), windows: make([]judged, len(a.Windows))}
	for i, w := range a.Windows {
		j.windows[i] = j.states.judge(w)
	}
	return j
}

func (j judgedAccount) window(key string) (judged, bool) {
	i := slices.IndexFunc(j.windows, func(w judged) bool { return w.window.Key == key })
	if i < 0 {
		return judged{}, false
	}
	return j.windows[i], true
}

func (j judgedAccount) measured() []quota.Window {
	return withMeasures(j.states.account.Windows, j.windows)
}

func (s windowStates) measuredWindows() []quota.Window {
	measured := make([]judged, len(s.account.Windows))
	for i, w := range s.account.Windows {
		measured[i] = s.measured(w)
	}
	return withMeasures(s.account.Windows, measured)
}

func withMeasures(read []quota.Window, measured []judged) []quota.Window {
	windows := slices.Clone(read)
	for i, w := range measured {
		windows[i].Pace, windows[i].Allowance = w.pace, w.allowance
	}
	return windows
}

func (m Moment) accountNow(place int, j judgedAccount, names map[string]WindowName) AccountNow {
	d, s, a := m.doc, j.states, j.states.account
	limit, _ := d.LimitEvent(a, m.Now)
	capped, capTold := d.capEvent(a, m.Now, m.policy)
	refused, _ := d.refusalEvent(a, m.Now)
	an := AccountNow{
		ID: a.ID, Label: a.Label, Place: place, Primary: a.Primary,
		Reserve: a.Reserve, Cap: 1 - a.Reserve, Floor: d.floor(a), ReserveHolds: d.reserveHolds(a),
		Pinned: d.Pin.Has(a.ID), Next: a.ID == m.Next, Elsewhere: d.elsewhere(a.ID), InPool: d.pooled() && d.inPool(a.ID), OutOfPool: d.pooled() && !d.inPool(a.ID),
		TokenSet: a.TokenSet, TokenForeign: a.TokenForeign, Read: !a.FetchedAt.IsZero(), ReadAt: a.FetchedAt, TokenYear: a.TokenYear(), Error: prose.Clean(a.Error), Failures: a.Failures, Sessions: a.Sessions,
		Extra: a.Extra, Hold: s.stood.held, Held: s.stood.limited, LimitHolds: a.Limit.holds(m.Now), LimitMoved: limit.Count,
		ReachedReserve: s.reached, CapHolds: s.stood.capped, CapSince: m.ranOn(a.ID, WasCapped, s.capSince(capped, capTold)), CapBack: s.capBack,
		RefusedSince: refused.At, TokenRefused: s.stood.refused, RefusedRead: s.stood.refusedRead,
		Idle: s.idle, NextPrime: d.primeOf(a.ID), OutOfQuota: s.stood.outOfQuota(), Back: s.back,
		Pressure: PressureNow{Under: s.pressed, Window: a.Pressure.Window},
	}
	an.CanRise = an.TokenSet && an.Read && !s.stood.shut()
	an.unreported, _ = s.unknown(false)
	an.lacks, an.now = s.lacks, m.Now
	if s.refusing {
		an.Refusal = a.Refused
	}
	if w, ok := j.window(a.Pressure.Window); ok {
		an.Pressure.Out = w.out
	}
	an.Routing = s.routing(an.Pressure.Out)
	an.Windows = make([]WindowNow, len(j.windows))
	for i, w := range j.windows {
		an.Windows[i] = m.windowNow(s, w, names[w.window.Key])
	}
	an.LimitSince = limitSince(an.Hold, an.Windows)
	if an.Hold.Every {
		an.LimitSince = m.ranOn(a.ID, WasLimited, an.LimitSince)
	}
	for i, w := range an.Windows {
		if w.Held && w.WithAccount {
			an.Windows[i].Since = an.LimitSince
		}
	}
	return an
}

// The hold may have begun in another window, before the ones holding now came
// to be held at from.
func (m Moment) ranOn(id string, kind WasKind, from time.Time) time.Time {
	if from.IsZero() {
		return from
	}
	return ranFrom(m.Told(id), kind, m.policy.IsShared, from)
}

func limitSince(hold Hold, windows []WindowNow) time.Time {
	var since []time.Time
	for _, w := range windows {
		if w.Held && !w.WithAccount && (w.Shared || !hold.Every) {
			since = append(since, w.Since)
		}
	}
	return firstHeld(since...)
}

func (s windowStates) capSince(e Event, told bool) time.Time {
	if !told {
		return time.Time{}
	}
	var since []time.Time
	for _, w := range s.account.Windows {
		if s.policy.IsShared(w.Key) && slices.Contains(s.reached, w.Key) {
			from, _ := e.heldFrom(w)
			since = append(since, from)
		}
	}
	return firstHeld(since...)
}

// A hold whose parts aren't all dated has no known start, as the undated one
// may have come first.
func firstHeld(since ...time.Time) time.Time {
	if len(since) == 0 {
		return time.Time{}
	}
	return slices.MinFunc(since, time.Time.Compare)
}

func (m Moment) windowNow(s windowStates, w judged, name WindowName) WindowNow {
	a, key, policy := s.account, w.window.Key, m.policy
	wn := WindowNow{
		WindowName: name, Shared: policy.IsShared(key), Started: key == policy.Started, Pressure: key == policy.Pressure,
		Read: AsRead{Used: w.window.Utilization, ResetsAt: w.window.ResetsAt, At: a.FetchedAt},
	}
	wn.Unheld, _ = s.unheldOf(w)
	if wn.Kind, wn.At = s.kindOf(w); wn.Kind == WindowTokenless || wn.Kind == WindowUnread {
		wn.TokenForeign = wn.Kind == WindowTokenless && a.TokenForeign
		return wn
	}
	wn.Used, wn.Pace, wn.Allowance, wn.Next, wn.Room = w.stands.Utilization, w.pace, w.allowance, w.stands.ResetsAt, w.room
	wn.Start, wn.Length, _ = w.stands.Span()
	wn.ResetSinceRead, wn.Lapsed = w.window.ResetBy(m.Now), w.lapsed
	if wn.Kind == WindowStale {
		wn.Stale = s.stale
	}
	wn.Held, wn.WithAccount = wn.Kind == WindowLimited, s.withAccount(w, wn.Unheld)
	if wn.Held {
		wn.Back, wn.Since = wn.At, m.doc.reachedIn(a, w.window, m.Now)
	}
	wn.Capped, wn.CappedAsRead = s.capped(key), m.doc.reserveHolds(a) && slices.Contains(a.AtReserve, key)
	wn.RunsOut, wn.Out = wn.Kind == WindowRunsOut, w.out
	wn.RunsOutAhead = wn.Unheld == WindowRunsOut
	wn.HeldAsOwn = s.stood.holds(key)
	wn.Unused = !wn.Shared && !wn.readStale() && !wn.shows()
	return wn
}

func (w WindowNow) used() bool {
	return w.Used > 0
}

func (w WindowNow) readStale() bool {
	return w.Unheld == WindowStale
}

// Without reports whether a list of windows leaves the account out: it has no
// such window, or hasn't used it.
func (w WindowNow) Without() bool {
	return w.Kind == WindowNone || w.Unused
}

func (d Document) windowNames() map[string]WindowName {
	labels := make(map[string]string)
	for _, a := range d.Accounts {
		for _, w := range a.Windows {
			labels[w.Key] = cmp.Or(labels[w.Key], w.Label)
		}
		for _, f := range a.Failures {
			if _, ok := labels[f.Window]; !ok {
				labels[f.Window] = ""
			}
		}
	}
	names := make(map[string]WindowName, len(labels))
	for key, label := range labels {
		names[key] = WindowName{Key: key, Label: cmp.Or(label, key), Name: NameOfWindow(key, label)}
	}
	return names
}

// Such as "5-hour", "Week" or "Fable week".
func NameOfWindow(key, label string) string {
	if length, ok := quota.Length(key); ok && length%time.Hour == 0 && length < quota.Day {
		return fmt.Sprintf("%d-hour", length/time.Hour)
	}
	return prose.Clean(cmp.Or(label, key))
}

func NameOfKey(key string) string {
	return NameOfWindow(key, claude.WindowLabel(key))
}

func (m Moment) Window(key string) (WindowName, bool) {
	if i := slices.IndexFunc(m.Windows, func(w WindowName) bool { return w.Key == key }); i >= 0 {
		return m.Windows[i], true
	}
	return WindowName{}, false
}

func (m Moment) NameOf(key string) string {
	if w, ok := m.Window(key); ok {
		return w.Name
	}
	return NameOfKey(key)
}

func (d Document) reachedIn(a Account, w quota.Window, now time.Time) time.Time {
	e, ok := d.limitOf(a, w, now)
	if !ok {
		return time.Time{}
	}
	from, _ := e.heldFrom(w)
	return from
}

// With no limit from the router, or one with no ID, it's the newest limit event
// since the window last started. An older one says nothing of this period.
func (d Document) limitOf(a Account, w quota.Window, now time.Time) (Event, bool) {
	if a.Limit.ID != 0 && a.Limit.Bars(now, is(w.Key)) {
		return d.LimitEvent(a, now)
	}
	start, _, spanned := w.Span()
	if !spanned {
		return Event{}, false
	}
	return d.newestEvent(func(e Event) bool {
		from, held := e.heldFrom(w)
		return e.Kind == EventLimit && e.Account == a.ID && held && !from.Before(start) && !from.After(now)
	})
}

func (d Document) LimitEvent(a Account, now time.Time) (Event, bool) {
	if a.Limit.ID == 0 || !a.Limit.holds(now) {
		return Event{}, false
	}
	return d.newestEvent(func(e Event) bool {
		return e.Kind == EventLimit && e.Account == a.ID && e.Limit == a.Limit.ID
	})
}

// A cap has no identity, but the router tells of one only as it's reached
// afresh. So the newest is the one holding, unless it has lifted, when the one
// holding was never told.
func (d Document) capEvent(a Account, now time.Time, policy score.Policy) (Event, bool) {
	if !d.capHolds(a, now, policy) {
		return Event{}, false
	}
	e, ok := d.newestEvent(func(e Event) bool {
		return e.Kind == EventCap && e.Account == a.ID && !e.At.After(now)
	})
	if !ok || !e.Until.IsZero() && !e.Until.After(now) {
		return Event{}, false
	}
	return e, true
}

func (d Document) capHolds(a Account, now time.Time, policy score.Policy) bool {
	return d.reserveHolds(a) && slices.ContainsFunc(a.reachedReserve(now), policy.IsShared)
}

// The router moves an event's Until as its refusal is renewed, or lifts early.
func (d Document) refusalEvent(a Account, now time.Time) (Event, bool) {
	r := a.Refused
	return d.newestEvent(func(e Event) bool {
		return e.Kind == EventRefused && e.Account == a.ID && e.Status == r.Status && e.Family == r.Family && !e.At.After(now) && e.Until.After(now)
	})
}

// Events are newest first.
func (d Document) newestEvent(is func(Event) bool) (Event, bool) {
	i := slices.IndexFunc(d.Events, is)
	if i < 0 {
		return Event{}, false
	}
	return d.Events[i], true
}
