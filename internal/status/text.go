package status

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/score"
)

// A zero since is from a router from before it gave one, and means the half
// hour.
func Over(since, now time.Time) string {
	if since.IsZero() {
		since = now.Add(-score.Recent)
	}
	return prose.Over(now.Sub(since))
}

const notStarted = "not started"

// Text counts down from Now and shows times in its zone. What came from
// elsewhere, such as labels and errors, shows cleaned.
func (m Moment) Text(sessions ...Session) string {
	d, now := m.doc, m.Now
	width := m.nameWidth()
	var b strings.Builder
	for i, a := range m.Accounts {
		j := m.judged[i]
		m.writeAccount(&b, a, j, width)
		m.writeNotes(&b, a, j.states.account)
		b.WriteString("\n")
	}
	m.writePool(&b, width)
	if len(sessions) > 0 {
		b.WriteString("sessions\n")
		for _, s := range sessions {
			fmt.Fprintf(&b, "  %s\n", s.Line(now, m))
		}
		b.WriteString("\n")
	}
	m.writePriming(&b)
	if next, ok := m.Account(m.Next); ok {
		fmt.Fprintf(&b, "best next: %s\n", next.Title())
	}
	fmt.Fprintf(&b, "%s\n", d.origin())
	if d.Restart.Due() {
		fmt.Fprintf(&b, "%s\n", d.Restart.Text(now))
	}
	if m.Moving != (Moving{}) {
		fmt.Fprintf(&b, "%s\n", m.Moving.Said())
	}
	return b.String()
}

func (m Moment) writePool(b *strings.Builder, width int) {
	pool := m.Pool()
	i := slices.IndexFunc(pool.Windows, func(w PoolWindowNow) bool { return w.Key == m.policy.Perishable })
	if i < 0 {
		return
	}
	w := pool.Windows[i]
	room := fmt.Sprintf("%-*s %4s of %d left", width, m.NameOf(w.Key), prose.Tenths(w.Room), w.Of)
	if pool.Pinned {
		room += " · pinned"
	}
	if margin := m.PoolMargin().Words(); len(margin) > 0 {
		room += " · " + margin.String()
	}
	fmt.Fprintf(b, "Σ pool\n  %s\n\n", room)
}

func (m Moment) writePriming(b *strings.Builder) {
	prime := m.doc.Prime
	if len(prime.Slots) == 0 {
		return
	}
	slots := make([]string, len(prime.Slots))
	for i, s := range prime.Slots {
		slots[i] = m.Named(s.Account).Said() + " at " + prose.Clean(s.At)
	}
	fmt.Fprintf(b, "priming %s: %s\n", prose.Clean(prime.Day), prose.List(slots))
	if len(m.Coming) > 0 {
		parts := make([]string, len(m.Coming))
		for i, c := range m.Coming {
			parts[i] = c.What + ": " + c.Account.Title() + ", " + prose.Clock(m.Now, c.At)
		}
		fmt.Fprintf(b, "%s\n", strings.Join(parts, prose.Separator))
	}
}

func (m Moment) writeNotes(b *strings.Builder, an AccountNow, a Account) {
	notes := an.heldBy(m.Now)
	if said := reserved(an.ReachedReserve, an.Pinned, an.Reserve); said != "" {
		notes = append(notes, said)
	}
	if pressed := m.pressureNote(a, an.Pressure); pressed != "" {
		notes = append(notes, pressed)
	}
	if an.Sessions > 0 {
		notes = append(notes, prose.SessionCount(an.Sessions))
	}
	for _, note := range notes {
		fmt.Fprintf(b, "  %s\n", note)
	}
}

func (d Document) reservedOf(a Account, now time.Time) string {
	return reserved(a.reachedReserve(now), d.Pin.Has(a.ID), a.Reserve)
}

func reserved(reached []string, pinned bool, reserve float64) string {
	switch {
	case len(reached) == 0:
		return ""
	case pinned:
		return "spending its reserve (pinned)"
	default:
		return "at its reserve (" + prose.Percent(1-reserve) + ")"
	}
}

func pressureLine(p PressureNow, now time.Time) (string, bool) {
	switch out := p.Out; {
	case !p.Under:
		return "", false
	case out.At.IsZero():
		return "under pressure", false
	case out.Reserve:
		return "under pressure: at its reserve ~" + prose.TimeOfDay(now, out.At), true
	default:
		return "under pressure: runs out ~" + prose.TimeOfDay(now, out.At), true
	}
}

func (m Moment) pressureNote(a Account, p PressureNow) string {
	now := m.Now
	pressed, timed := pressureLine(p, now)
	w, ok := a.Window(p.Window)
	if !timed || !ok {
		return pressed
	}
	over := "over the " + Over(a.Pressure.Since, now)
	if !a.Pressure.Recent {
		over = "since it started"
	}
	return pressed + " at " + InProse(m.NameOf(w.Key)) + "'s rate " + over + ", before its reset at " + prose.TimeOfDay(now, w.ResetsAt)
}

func (a Account) Window(key string) (quota.Window, bool) {
	i := slices.IndexFunc(a.Windows, func(w quota.Window) bool { return w.Key == key })
	if i < 0 {
		return quota.Window{}, false
	}
	return a.Windows[i], true
}

func (a AccountNow) heldBy(now time.Time) []string {
	var held []string
	if a.heldByRead() {
		held = append(held, refusedReadRouting(a.RefusedRead).String())
	}
	if a.Held {
		until := a.Hold.Until
		if a.Hold.Every {
			until = a.Back
		}
		held = append(held, limitLine(now, until))
	}
	if a.Refusal.holds(now) {
		held = append(held, a.Refusal.Text(now))
	}
	return held
}

func limitLine(now, until time.Time) string {
	if until.IsZero() {
		return "limit reached"
	}
	return "limit until " + prose.Clock(now, until)
}

func (d Document) origin() string {
	if d.Source == SourceRouter {
		health := "healthy"
		if !d.Router.Healthy {
			health = because("unhealthy", d.Router.Reason)
		}
		return "from the router: " + health + prose.Separator + prose.SessionCount(d.Sessions) + prose.Separator + d.Routing()
	}
	switch d.Fallback.Router {
	case RouterNotRunning:
		return "probed directly: the router isn't running"
	case RouterUnhealthy:
		return "probed directly: " + because("the router is unhealthy", d.Fallback.Reason)
	case RouterBeforePools:
		return "probed directly: " + BeforePoolsSaid
	default:
		return "probed directly"
	}
}

func because(what, why string) string {
	if why = prose.Clean(why); why == "" {
		return what
	}
	return what + ", " + why
}

func (d Document) Routing() string {
	if d.Pin.IsZero() {
		return "routing automatically"
	}
	return "pinned to " + d.Names(d.Pin.Accounts)
}

func (d Document) destination(ids []string) string {
	if len(ids) > 1 {
		return "the best of " + d.Names(ids)
	}
	return d.Names(ids)
}

func (d Document) Names(ids []string) string {
	names := make([]string, len(ids))
	for i, id := range ids {
		names[i] = prose.Clean(id)
		if account, ok := d.Account(id); ok {
			names[i] = account.Title()
		}
	}
	return prose.List(names)
}

func (r Restart) Text(now time.Time) string {
	due := "restart due since " + prose.Clock(now, r.Since) + " (" + prose.Clean(r.Reason) + ")"
	switch {
	case r.held():
		return due + ", put off: " + prose.Clean(r.Held)
	case r.ByHand:
		return due + ": run switchboard serve again to take it up"
	// service restart is refused during an export, so it isn't offered.
	case r.Exporting != "":
		return due + ", once the export into " + prose.Clean(r.Exporting) + " ends: an unanswered macOS prompt can keep it waiting"
	}
	return fmt.Sprintf("%s, once no request is in flight (%d now): switchboard service restart restarts it now, "+
		"cutting off requests still in flight after 30 seconds", due, r.InFlight)
}

func (r Restart) Label() string {
	state := "due"
	if r.held() {
		state = "put off"
	}
	return "restart " + state + " (" + prose.Clean(r.Reason) + ")"
}

func (r Restart) held() bool {
	return prose.Clean(r.Held) != ""
}

func (r Refusal) Text(now time.Time) string {
	return r.Answer() + " until " + prose.TimeOfDay(now, r.Until)
}

func (r Refusal) Answer() string {
	return RefusalAnswer(r.Status, r.Family)
}

func RefusalAnswer(code int, family string) string {
	var answer []string
	if code != 0 {
		answer = append(answer, strconv.Itoa(code))
	}
	if family = prose.Clean(family); family != "" {
		answer = append(answer, family)
	}
	if len(answer) == 0 {
		return "refused"
	}
	return "refused (" + strings.Join(answer, ", ") + ")"
}

func (m Moment) writeAccount(b *strings.Builder, a AccountNow, j judgedAccount, width int) {
	title := a.Title()
	if a.Primary {
		title += " (primary)"
	}
	fmt.Fprintf(b, "%s\n", title)
	type listed struct{ key, line string }
	lines := make([]listed, 0, len(a.Windows)+len(j.states.lacks))
	for i, w := range a.Windows {
		lines = append(lines, listed{w.Key, m.accountWindow(a, w, j.windows[i], width)})
	}
	for _, key := range j.states.lacks {
		lines = append(lines, listed{key, lackingWindow(m.NameOf(key), width)})
	}
	slices.SortStableFunc(lines, func(x, y listed) int { return m.CompareWindows(x.key, y.key) })
	for _, l := range lines {
		fmt.Fprintf(b, "  %s\n", l.line)
	}
	for _, f := range a.Failures {
		fmt.Fprintf(b, "  %s offline: %s\n", prose.Clean(f.Label), prose.Clean(f.Error))
	}
	if a.Error != "" {
		fmt.Fprintf(b, "  %s\n", a.Error)
	}
}

// One word, as Week, is a common noun. More, as Fable week, lead with a model's
// name, which keeps its capital.
func InProse(label string) string {
	label = prose.Clean(label)
	if label == "" || strings.Contains(label, " ") {
		return label
	}
	first, size := utf8.DecodeRuneInString(label)
	return string(unicode.ToLower(first)) + label[size:]
}

// A model's own week, such as "Fable week", is "Fable wk".
func Short(label string) string {
	label = prose.Clean(label)
	if before, ok := strings.CutSuffix(label, " week"); ok && before != "" {
		return before + " wk"
	}
	return label
}

// "Fable week" is "Fable", as a model's only window of its own is a week.
func Headed(label string) string {
	label = prose.Clean(label)
	if before, ok := strings.CutSuffix(label, " week"); ok && before != "" {
		return before
	}
	return label
}

// A projected run-out is said only if RunsOut is set, so never of a window
// something holds. Short of floor, the figure is rounded so it never reads as
// reaching it.
func projection(now time.Time, w WindowNow, floor float64) string {
	switch p := w.Out.Projection; {
	case w.RunsOut:
		return "runs out ~" + prose.RunOut(now, w.Out.At)
	case p.Kind == score.OnPace && p.AtReset < floor-score.Tolerance:
		return "on pace for " + prose.PercentShort(p.AtReset, floor, w.Used)
	case p.Kind == score.OnPace:
		return "on pace for " + prose.Percent(p.AtReset)
	case p.Kind == score.Exhausted:
		return "exhausted"
	default:
		return ""
	}
}

func (a Account) Title() string {
	return title(a.ID, a.Label)
}

func title(id, label string) string {
	if prose.Clean(label) == "" {
		return prose.Clean(id)
	}
	return prose.Clean(id) + " · " + prose.Clean(label)
}

func (d Document) Account(id string) (Account, bool) {
	i := slices.IndexFunc(d.Accounts, func(a Account) bool { return a.ID == id })
	if i < 0 {
		return Account{}, false
	}
	return d.Accounts[i], true
}

func (m Moment) accountWindow(a AccountNow, wn WindowNow, w judged, width int) string {
	name := m.NameOf(w.window.Key)
	if wn.Kind == WindowNotStarted {
		return windowLine(name, wn.Used, width, []string{notStartedNote(a.NextPrime, m.Now)})
	}
	return windowLine(name, wn.Used, width, windowNotes(w.stands, wn, a.Floor, m.Now))
}

func lackingWindow(name string, nameWidth int) string {
	return fmt.Sprintf("%-*s  no %s window", nameWidth, name, InProse(name))
}

func windowLine(name string, used float64, nameWidth int, notes []string) string {
	line := fmt.Sprintf("%-*s %4s", nameWidth, name, prose.Percent(used))
	if len(notes) == 0 {
		return line
	}
	return line + "  " + strings.Join(notes, " · ")
}

func windowNotes(stands quota.Window, w WindowNow, floor float64, now time.Time) []string {
	var notes []string
	if reset := stands.ResetsAt; !reset.IsZero() {
		notes = append(notes, prose.Resets(now, reset)+" · "+prose.Clock(now, reset))
	}
	if heads := projection(now, w, floor); heads != "" {
		if h := w.Out.Heading; h.Recent {
			heads += " at its rate over the " + Over(h.Since, now)
		}
		notes = append(notes, heads)
	}
	return notes
}

func (m Moment) nameWidth() int {
	width := 0
	widen := func(key string) { width = max(width, utf8.RuneCountInString(m.NameOf(key))) }
	for i, account := range m.doc.Accounts {
		for _, w := range account.Windows {
			widen(w.Key)
		}
		for _, key := range m.judged[i].states.lacks {
			widen(key)
		}
	}
	return width
}
