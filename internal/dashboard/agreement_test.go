package dashboard

import (
	"cmp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/status/statustest"
	"github.com/leeovery/switchboard/internal/views"
)

// A view that says a fact otherwise by design is left out of it. Runway's pool's
// count at now is held to none: it counts a run-out till it runs out.
func TestTheViewsAgreeAtEachHardMoment(t *testing.T) {
	for _, hm := range statustest.HardMoments(claudeLike) {
		t.Run(hm.Name, func(t *testing.T) {
			d := drawnAt(t, hm.Doc, hm.Now)
			agree(t, "new sessions go to", d.destination())
			for _, a := range d.moment.Accounts {
				agree(t, a.ID+" stands", d.stands(a))
				agree(t, a.ID+" is back", d.back(a))
				for _, w := range a.Windows {
					of := a.ID + "'s " + w.Key
					agree(t, of+" is", d.running(a, w))
					agree(t, of+" is used", d.used(a, w))
					agree(t, of+" is read", d.stale(a, w))
					agree(t, of+" runs out", d.runsOut(a, w))
					agree(t, of+" resets", d.resets(a, w))
				}
			}
		})
	}
}

type viewSays struct {
	view, says string
}

func agree(t *testing.T, fact string, says []viewSays) {
	t.Helper()
	for _, s := range says[min(len(says), 1):] {
		if s.says != says[0].says {
			t.Errorf("%s: %s says %q, but %s says %q", fact, says[0].view, says[0].says, s.view, s.says)
		}
	}
}

type drawn struct {
	now        time.Time
	moment     status.Moment
	usage      usageBlock
	routing    routingTable
	card       []RoutingRow
	coming     []happening
	statusLine statusLine
	runway     Frame
}

func drawnAt(t *testing.T, doc status.Document, now time.Time) drawn {
	t.Helper()
	f := frameOf(160, 40).At(doc, now)
	m := f.Moment(doc, now)
	d := drawn{
		now: now, moment: m,
		usage:      newUsageBlock(m, 160, Look{}, ByWindow, usageWindows(m.Listed(), labelsOf(m))),
		routing:    f.routingTableOf(doc, now),
		card:       RoutingRows(m, nil, views.Stream{}),
		coming:     f.upcoming(doc, now),
		statusLine: f.pageStatus(doc, now),
	}
	if len(d.coming) != len(m.ComingUp) {
		t.Fatalf("COMING UP says %d things, want the moment's %d", len(d.coming), len(m.ComingUp))
	}
	tl := views.LiveTimeline(now, RunwayShown{}.Columns(f.Width))
	lanes := views.Lanes{}.Look(views.LanesFrom{Moment: m, Timeline: tl})
	d.runway = f
	d.runway.View, d.runway.Runway = Runway, RunwayShown{Timeline: tl, Lanes: &lanes}
	return d
}

func (d drawn) lane(a status.AccountNow) laidLane {
	lanes := d.runway.laidLanes(d.moment, runwayFit{fits: true, shown: len(d.moment.Accounts)})
	return lanes[slices.IndexFunc(lanes, func(ln laidLane) bool { return ln.ID == a.ID })]
}

func (d drawn) runwaySays(a status.AccountNow) []string {
	var phrases []string
	for _, words := range d.runway.Runway.view().wordsUnder(d.lane(a), d.now, 0) {
		phrases = append(phrases, words.said.plain())
	}
	return phrases
}

func (d drawn) destination() []viewSays {
	usage, next := "none", cmp.Or(d.moment.Next, "none")
	var routing string
	for i, a := range d.moment.Accounts {
		if strings.Contains(d.usage.name(d.usage.rows[i]).plain(), "▲") {
			usage = a.ID
		}
		if strings.Contains(standingWords(d.routing.accounts[i].standing, false, 200).plain(), "new sessions come here") {
			routing = a.ID
		}
	}
	says := []viewSays{{"the document's best, as the moment reads it", next}, {"USAGE", usage}}
	if routing != "" {
		says = append(says, viewSays{"ROUTING", routing})
	}
	if d.moment.Probed {
		return says
	}
	marked := "none"
	if to, ok := strings.CutPrefix(d.statusLine.destination.plain(), "▲ "); ok {
		marked = d.named(to)
	}
	return append(says, viewSays{"the status line", marked})
}

func (d drawn) named(n string) string {
	for _, a := range d.moment.Accounts {
		if name(a) == n {
			return a.ID
		}
	}
	return n
}

// ROUTING's "can't read it" is a state, not a hold: a pin to the account is kept.
func (d drawn) stands(a status.AccountNow) []viewSays {
	i := d.place(a)
	return []viewSays{
		{"ROUTING", routingStands(d.routing.accounts[i].standing.Kind)},
		{"the routing card", cardStands(d.card[i+1])},
	}
}

func (d drawn) place(a status.AccountNow) int {
	return a.Place - 1
}

// Runway is left out where a run-out carries the hold on to the window's reset: it
// says back then, as ROUTING doesn't.
func (d drawn) back(a status.AccountNow) []viewSays {
	routing := d.routing.accounts[d.place(a)].standing
	said := backSaid(standingWords(routing, false, 200).plain())
	if routing.Kind != status.RoutingLimited && routing.Kind != status.RoutingCapped || said == "no back" {
		return nil
	}
	says := []viewSays{{"ROUTING", said}}
	if slices.ContainsFunc(a.Windows, func(w status.WindowNow) bool { return w.RunsOutAhead && !w.Out.At.After(routing.Back) }) {
		return says
	}
	runway := "not held at now"
	if ln := d.lane(a); ln.heldAt(d.runway.Runway.Timeline.NowColumn()) {
		runway = runBack(d.runwaySays(a))
	}
	return append(says, viewSays{"Runway", runway})
}

func runBack(phrases []string) string {
	for _, p := range phrases {
		p = strings.Replace(p, prose.Separator+"resets ", prose.Separator+"back ", 1)
		if said := backSaid(p); said != "no back" {
			return said
		}
	}
	return "no back"
}

func backSaid(words string) string {
	_, back, ok := strings.Cut(words, "back ")
	if !ok {
		return "no back"
	}
	if end := strings.IndexAny(back, "·,"); end >= 0 {
		back = back[:end]
	}
	return "back " + strings.TrimSpace(back)
}

const (
	takes       = "takes new sessions"
	heldNoToken = "held: no token"
	heldLimit   = "held: limit"
	heldRefused = "held: token refused"
	heldLapsed  = "held: subscription lapsed"
	heldCap     = "held: cap"
)

func routingStands(k status.RoutingKind) string {
	switch k {
	case status.RoutingTokenless:
		return heldNoToken
	case status.RoutingLimited:
		return heldLimit
	case status.RoutingRefused:
		return heldRefused
	case status.RoutingLapsed:
		return heldLapsed
	case status.RoutingCapped:
		return heldCap
	default:
		return takes
	}
}

func cardStands(r RoutingRow) string {
	switch {
	case r.Open:
		return takes
	case r.Capped:
		return heldCap
	case r.Reason == "no token":
		return heldNoToken
	case strings.HasPrefix(r.Reason, "at its limit"):
		return heldLimit
	case strings.HasPrefix(r.Reason, "token refused"):
		return heldRefused
	case r.Reason == "subscription lapsed":
		return heldLapsed
	default:
		return r.Reason
	}
}

func (d drawn) running(a status.AccountNow, w status.WindowNow) []viewSays {
	chart := "running"
	if !chartOf(a, w.Key, Trail{}, d.now).spanned {
		chart = "not started"
	}
	says := []viewSays{{"Graphs' card", chart}}
	if g, ok := d.gauge(a, w); ok {
		usage := "running"
		if strings.HasPrefix(g.words.full.plain(), "not started") {
			usage = "not started"
		}
		says = append(says, viewSays{"USAGE", usage})
	}
	if w.Started && d.routing.accounts[d.place(a)].standing.Kind == status.RoutingIdle {
		says = append(says, viewSays{"ROUTING", "not started"})
	}
	return says
}

func (d drawn) gauge(a status.AccountNow, w status.WindowNow) (gauge, bool) {
	for j, shown := range d.usage.windows {
		if shown.key == w.Key {
			return d.usage.rows[d.place(a)].gauges[j], true
		}
	}
	return gauge{}, false
}

func (d drawn) used(a status.AccountNow, w status.WindowNow) []viewSays {
	var says []viewSays
	if g, ok := d.gauge(a, w); ok {
		usage := "none"
		if !g.bar.empty {
			usage = prose.Percent(g.bar.used)
		}
		says = append(says, viewSays{"USAGE", usage})
	}
	if f, ok := d.figure(a, w); ok {
		card := "none"
		if f.Read {
			card = prose.Percent(f.Used)
		}
		says = append(says, viewSays{"the routing card", card})
	}
	return says
}

func (d drawn) figure(a status.AccountNow, w status.WindowNow) (Figure, bool) {
	return cardFigure(d.card[d.place(a)+1], w.Key)
}

func (d drawn) stale(a status.AccountNow, w status.WindowNow) []viewSays {
	var says []viewSays
	if g, ok := d.gauge(a, w); ok {
		says = append(says, viewSays{"USAGE", staleness(staleSaid(g.words.full.plain()) != 0)})
	}
	if f, ok := d.figure(a, w); ok {
		says = append(says, viewSays{"the routing card", staleness(f.Stale)})
	}
	return says
}

func staleness(stale bool) string {
	if stale {
		return "stale"
	}
	return "fresh"
}

// ROUTING's pressure is left out of a stale reading: the router's goes by the
// window's projection, stale or not.
func (d drawn) runsOut(a status.AccountNow, w status.WindowNow) []viewSays {
	var says []viewSays
	if g, ok := d.gauge(a, w); ok {
		usage := "nowhere"
		if g.runsOut {
			usage = outSaid(g.words.full.plain())
		}
		says = append(says, viewSays{"USAGE", usage})
	}
	burnDown := "nowhere"
	if cd := burnCardOf(a, w.Key, Trail{}, d.now); !cd.out.IsZero() {
		burnDown = "out ~" + prose.RunOut(d.now, cd.out)
	}
	says = append(says, viewSays{"Graphs' card", burnDown})
	if built, _ := d.moment.At(d.moment.ReadAt).Account(a.ID); built.CanRise {
		says = append(says, viewSays{"COMING UP", d.comingOut(a, w)})
	}
	routing := d.routing.accounts[d.place(a)].standing
	if routing.Kind == status.RoutingPressed && w.Pressure && w.Kind != status.WindowStale {
		says = append(says, viewSays{"ROUTING", outSaid(standingWords(routing, false, 200).plain())})
	}
	if out, said := d.runwayOut(a, w); w.Shared && a.CanRise && said {
		says = append(says, viewSays{"Runway", out})
	}
	return says
}

func (d drawn) runwayOut(a status.AccountNow, w status.WindowNow) (string, bool) {
	for _, phrase := range d.runwaySays(a) {
		head, back, _ := strings.Cut(phrase, prose.Separator)
		_, out, runsOut := strings.Cut(head, " ~")
		if runsOut && back == "resets "+prose.Dated(d.now, w.Next) {
			return "out ~" + out, true
		}
	}
	drawn := slices.ContainsFunc(d.lane(a).Stretches, func(s views.LaneStretch) bool { return s.Projected && s.Back.Equal(w.Next) })
	return "nowhere", !drawn
}

func outSaid(words string) string {
	_, out, ok := strings.Cut(words, "out ~")
	if !ok {
		return "nowhere"
	}
	out, _, _ = strings.Cut(out, prose.Separator)
	return "out ~" + out
}

func (d drawn) comingOut(a status.AccountNow, w status.WindowNow) string {
	for i, u := range d.moment.ComingUp {
		if u.Account == a.ID && u.Window == w.Key && d.coming[i].runsOut {
			return "out ~" + prose.RunOut(d.now, d.coming[i].at)
		}
	}
	return "nowhere"
}

func (d drawn) resets(a status.AccountNow, w status.WindowNow) []viewSays {
	var says []viewSays
	if ch := chartOf(a, w.Key, Trail{}, d.now); ch.spanned {
		says = append(says, viewSays{"Graphs' card", prose.Dated(d.now, ch.start.Add(ch.length))})
	}
	for i, u := range d.moment.ComingUp {
		if u.Account == a.ID && u.Window == w.Key && u.Kind == status.UpcomingReset {
			says = append(says, viewSays{"COMING UP", prose.Dated(d.now, d.coming[i].at)})
		}
	}
	return says
}
