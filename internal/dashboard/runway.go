package dashboard

import (
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/dashboard/flex"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/theme"
	"github.com/leeovery/switchboard/internal/views"
)

const (
	runwayLabelColumn = iota
	runwayLaneColumns
)

const runwayWeek = "week"

// RunwayShown is Runway's state as the watch gives it. Back is the first day
// of the week stepped back to, zero in the live view, and is never kept. Lanes
// is nil, and the name column unsized, till the watch builds them.
type RunwayShown struct {
	Collapsed bool
	Back      time.Time
	Timeline  views.Timeline
	Lanes     *views.Lanes
	Coming    []status.Upcoming
	Lately    []views.Sentence
	labels    flex.Part
}

func (r RunwayShown) Labelled(m status.Moment) RunwayShown {
	r.labels = runwayLabelsOf(namesOf(m))
	return r
}

func RunwayKept(kept theme.RunwayPrefs) RunwayShown {
	return RunwayShown{Collapsed: kept.Collapsed}
}

func (r RunwayShown) Kept() theme.RunwayPrefs {
	return theme.RunwayPrefs{Collapsed: r.Collapsed}
}

func (r RunwayShown) Collapsing() RunwayShown {
	r.Collapsed = !r.Collapsed
	return r
}

func (r RunwayShown) TimelineAt(now time.Time, starts time.Weekday, width int) views.Timeline {
	return views.Stepped(r.Back, now, starts, r.Columns(width))
}

func (r RunwayShown) Columns(width int) int {
	return max(width-r.lanesFrom(width), 0)
}

func (r RunwayShown) lanesFrom(width int) int {
	if r.Collapsed {
		return 0
	}
	s, _ := flex.Lay(width, r.runwayParts()...)
	return s[runwayLaneColumns].At
}

func (r RunwayShown) runwayParts() []flex.Part {
	return []flex.Part{
		runwayLabelColumn: r.labelsColumn(),
		runwayLaneColumns: {Grows: true},
	}
}

func (r RunwayShown) labelsColumn() flex.Part {
	labels := r.labels
	labels.Natural = max(labels.Natural, runwayUseCells())
	labels.Most = max(labels.Most, labels.Natural)
	return labels
}

// Sized for the widest use, so the lanes hold still as the figures change.
func runwayUseCells() int {
	return runwayUseFrom + len(runwayWeek) + 1 + widestFigure + 1
}

func (r RunwayShown) Live() RunwayShown {
	r.Back = time.Time{}
	return r
}

// Stepped keeps the first day of the week stepped back to, not how far back,
// so it stays put as the clock passes midnight.
func (r RunwayShown) Stepped(by int, now time.Time, starts time.Weekday) (RunwayShown, bool) {
	latest := dayOf(views.WeekStart(now, starts))
	switch {
	case r.Back.IsZero() && by > 0:
		return r, false
	case r.Back.IsZero():
		r.Back = latest
	case by > 0 && !r.Back.Before(latest):
		r.Back = time.Time{}
	default:
		r.Back = r.Back.AddDate(0, 0, by*7)
	}
	return r, true
}

func dayOf(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

func (r RunwayShown) heading() heading {
	h := heading{name: strings.ToUpper(Runway.Title())}
	if first, last, ok := r.Timeline.Named(); ok {
		h.state = line{{weekNamed(first, last), faintInk}}
	}
	return h
}

func weekNamed(first, last time.Time) string {
	return prose.Day(first) + " – " + prose.Day(last)
}

// A nil func in runwayForm draws nothing, never scrolls, or scrolls the whole
// view.
type runwayForm struct {
	draw      func(c *canvas, top int)
	scrolling func(offset int) Scrolling
	scrolls   func() (x, y, width, rows int)
}

type runwayLaid struct {
	x      int
	m      status.Moment
	lanes  []laidLane
	fit    runwayFit
	coming []flex.Span
	lately flex.Span
}

func (f Frame) runwayLaidOut(m status.Moment, x int, fit runwayFit) runwayLaid {
	laid := runwayLaid{x: x, m: m, lanes: f.laidLanes(m, fit), fit: fit}
	laid.coming, laid.lately = f.runwayColumns(fit)
	return laid
}

func (f Frame) runwayForm(doc status.Document, now time.Time) runwayForm {
	return f.runwayFormed(doc, now, f.Runway.lanesFrom(f.Width), f.runwayFitted)
}

func (f Frame) runwayFormed(doc status.Document, now time.Time, x int, fitted func(top int) runwayFit) runwayForm {
	return runwayForm{
		draw: func(c *canvas, top int) {
			laid := f.runwayLaidOut(f.Moment(doc, now), x, fitted(top))
			f.runwayLearning(c, laid)
			f.runwayAxis(c, laid)
			f.runwayLanes(c, laid)
			f.runwayWords(c, laid)
			f.runwayPool(c, laid)
			f.runwayLegend(c, laid)
			f.runwayComing(c, laid)
			f.runwayLately(c, laid)
			f.runwayOut(c, laid)
			f.runwayNow(c, laid)
		},
		scrolling: fitted(f.top()).scrolling,
	}
}

func (f Frame) runway(c *canvas, doc status.Document, now time.Time, top int) {
	if form := f.runwayForm(doc, now); form.draw != nil {
		form.draw(c, top)
	}
}

func (f Frame) runwayScrolling(doc status.Document, now time.Time) func(offset int) Scrolling {
	if form := f.runwayForm(doc, now); form.scrolling != nil {
		return form.scrolling
	}
	return func(int) Scrolling { return Scrolling{} }
}

func (f Frame) runwayScrolls(doc status.Document, now time.Time) (x, y, width, rows int) {
	if form := f.runwayForm(doc, now); form.scrolls != nil {
		return form.scrolls()
	}
	return 0, f.top(), f.Width, f.viewRows()
}

var learningLine = line{{"run-outs firm up once switchboard has a day of your sessions", mutedInk}}

func (f Frame) runwayLearning(c *canvas, laid runwayLaid) {
	if fit := laid.fit; fit.draws(fit.learning) {
		c.line(0, fit.learning, learningLine)
	}
}
