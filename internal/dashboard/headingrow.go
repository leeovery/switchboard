package dashboard

import (
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/leeovery/switchboard/internal/dashboard/flex"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/theme"
)

const (
	headingGap = 3
	ruleGap    = 2
	// Three cells, so the readout's faint - stands clear of the rule.
	readoutGap = 3
	compactGap = 2
	// The cell the rule starts after and one of rule, so the readout never floats on blanks.
	ruleKept = 2
)

var shownSubTabInk = ink{token: theme.TextPrimary, on: hue{token: theme.BgSubtle}, bold: true}

// least and shortest are the widest that the state's kept and shortest forms take as keys step
// them, shown yet or not. free marks a state of unbounded length, such as the Log's filter.
type heading struct {
	name         string
	subTabs      []string
	shown        int
	state        line
	shorter      []line
	least        string
	shortest     string
	free         bool
	reading      bool
	period       dialed
	right        line
	compactRight line
}

// click has no place until target gives it one. A zero On does nothing.
type piece struct {
	x, y  int
	line  line
	click Target
}

func (p piece) target() Target {
	t := p.click
	t.X, t.Y, t.Width = p.x, p.y, p.line.width()
	return t
}

const loadingWord = "loading" + prose.Ellipsis

func (f Frame) heading() heading {
	h := f.tabHeading()
	if f.Loading {
		h = h.loading()
	}
	return h
}

func (h heading) loading() heading {
	h.reading = true
	return h
}

func (h heading) quietForms() []line {
	if h.state == nil {
		return nil
	}
	return slices.Concat([]line{h.state}, h.shorter)
}

func (h heading) stateForms() []line {
	forms := h.quietForms()
	if !h.reading {
		return forms
	}
	said := line{{loadingWord, dimInk}}
	loading := make([]line, 0, len(forms)+1)
	for _, form := range forms {
		loading = append(loading, slices.Concat(said, line{spaces(headingGap)}, form))
	}
	return append(loading, said)
}

func (h heading) leastState() int {
	return max(h.ruledLeast(), ansi.StringWidth(h.least))
}

func (f Frame) tabHeading() heading {
	switch f.Shown() {
	case Accounts:
		return f.accountsHeading()
	case Projects:
		return f.Projects.heading(f.Dial)
	case Sessions:
		return f.SessionsTab.heading(f.Dial)
	case Runway:
		return f.Runway.heading()
	case Log:
		return f.Log.heading(f.Width, func(id string) string { return named(f.heldMoment(), id) })
	}
	return heading{name: strings.ToUpper(f.Shown().Title())}
}

func (f Frame) headingRow(c *canvas) {
	for _, p := range f.headingPieces() {
		c.line(p.x, p.y, p.line)
	}
}

func (f Frame) headingPieces() []piece {
	if shown := f.Shown(); shown.headsItself() || shown == SessionPage || f.cramped() {
		return nil
	}
	return f.heading().pieces(f.headingY(), f.Width, f.phone())
}

func (h heading) rows(width int, phone bool) int {
	if state, right := h.under(width, phone); state || right {
		return 2
	}
	return 1
}

func (h heading) compact(phone bool) bool {
	return phone && len(h.subTabs) > 0
}

const (
	periodNamed = iota
	periodState
	periodBeside
)

// Neither loading nor a step may move the heading between one row and two, except a step between
// now and a past period, whose widest readouts differ.
func (h heading) under(width int, phone bool) (state, right bool) {
	var laid laying
	named := h.named(&laid, 0, phone)
	if !h.compact(phone) {
		return false, h.period.shown() && !h.ruledBeside(named, width)
	}
	least := h.leastState()
	parts := []flex.Part{
		periodNamed: {Least: named, Natural: named},
		periodState: {Least: least, Natural: least, Gap: headingGap, Leaves: 2},
	}
	beside := ends(h.widestRight())
	if beside > 0 {
		parts = append(parts, flex.Part{Least: beside, Natural: beside, Leaves: 1, Gap: ruleGap})
	}
	spans, fits := flex.Lay(width, parts...)
	state = !fits || spans[periodState].Left
	return state, beside > 0 && (state || spans[periodBeside].Left)
}

func (h heading) ruledBeside(x, width int) bool {
	return x+headingGap+h.ruledLeast()+ruleKept+readoutGap+ends(h.widestRight()) <= width
}

// loading… is kept room for whether it shows or not, as a read can start at any moment. A free
// state's length is its data's, so it isn't held, or the heading's rows would hang on it.
func (h heading) ruledLeast() int {
	least := max(ansi.StringWidth(loadingWord), ansi.StringWidth(h.shortest))
	if forms := h.quietForms(); forms != nil && !h.free {
		least = max(least, forms[len(forms)-1].width())
	}
	return least
}

func (h heading) widestRight() []piece {
	if h.period.shown() {
		return periodPieces(h.period.atWidest())
	}
	return h.rightPieces(true)
}

func (h heading) pieces(y, width int, phone bool) []piece {
	var laid laying
	x := h.named(&laid, y, phone)
	stateUnder, rightUnder := h.under(width, phone)
	right, rightY, gap := h.rightPieces(h.compact(phone)), y, h.rightGap(phone)
	switch {
	case rightUnder:
		rightY++
	case width-ends(right) < x+gap:
		right = nil
	}
	if h.period.shown() && ends(right) > width {
		right = nil
	}
	stateX, stateY := x+headingGap, y
	if stateUnder {
		stateX, stateY = 0, y+1
	}
	end := width
	if right != nil && rightY == stateY {
		end = width - ends(right) - gap
	}
	forms := h.stateForms()
	if stateUnder && end-stateX < h.leastState() {
		if h.period.shown() {
			forms = nil
		} else {
			right, end = nil, width
		}
	}
	room := end - stateX
	if h.period.shown() && !h.compact(phone) && right != nil && rightY == stateY {
		room -= ruleKept
	}
	ruled := x + ruleGap
	if forms != nil {
		ruled = laid.put(stateX, stateY, firstFit(room, forms...), Target{}) + 1
	}
	if !h.compact(phone) {
		laid.put(ruled, y, line{{rule(end - ruled), borderInk}}, Target{})
	}
	from := width - ends(right)
	for _, p := range right {
		from = laid.put(from, rightY, p.line, p.click)
	}
	return laid
}

func (h heading) rightGap(phone bool) int {
	if h.period.shown() && !h.compact(phone) {
		return readoutGap
	}
	return ruleGap
}

func (h heading) named(laid *laying, y int, phone bool) int {
	x := laid.put(0, y, line{{h.name, headingInk}}, Target{})
	if len(h.subTabs) == 0 {
		return x
	}
	gap := headingGap
	if h.compact(phone) {
		gap = compactGap
	}
	x += gap
	for i := range h.subTabs {
		x = laid.put(x, y, h.subTab(i), Target{On: OnSubTab, SubTab: i})
	}
	if h.compact(phone) || len(h.subTabs) == 1 {
		return x
	}
	return laid.put(x+1, y, line{{"[ ]", faintInk}}, Target{})
}

type laying []piece

func (l *laying) put(x, y int, ln line, click Target) int {
	if ln.width() > 0 {
		*l = append(*l, piece{x: x, y: y, line: ln, click: click})
	}
	return x + ln.width()
}

func (h heading) subTab(i int) line {
	name := " " + h.subTabs[i] + " "
	if i == h.shown {
		return line{{name, shownSubTabInk}}
	}
	return line{{name, tabInk}}
}

func (h heading) rightPieces(compact bool) []piece {
	switch {
	case h.period.shown():
		return periodPieces(h.period)
	case compact && h.compactRight != nil:
		return []piece{{line: h.compactRight}}
	case h.right != nil:
		return []piece{{line: h.right}}
	default:
		return nil
	}
}

func widestOf(forms []string) string {
	widest := ""
	for _, form := range forms {
		if ansi.StringWidth(form) > ansi.StringWidth(widest) {
			widest = form
		}
	}
	return widest
}

var stepOffInk = ink{token: theme.TextFaint, bold: true}

// A period gone by is in the attention colour, so it never reads as now.
func periodPieces(d dialed) []piece {
	when := mutedInk
	if d.gone {
		when = warningInk
	}
	return []piece{
		{line: line{{"-", signInk(d.shorterOff)}}, click: Target{On: OnPress, Key: "-"}},
		{line: line{{" " + d.ranged + " ", mutedInk}}},
		{line: line{{"+", signInk(d.longerOff)}}, click: Target{On: OnPress, Key: "+"}},
		{line: line{spaces(2)}},
		{line: line{{"<", signInk(d.backOff)}}, click: Target{On: OnStep, Step: -1}},
		{line: line{{" " + d.when + " ", when}}},
		{line: line{{">", signInk(d.onOff)}}, click: Target{On: OnStep, Step: 1}},
	}
}

func signInk(off bool) ink {
	if off {
		return stepOffInk
	}
	return keyInk
}

func ends(pieces []piece) int {
	n := 0
	for _, p := range pieces {
		n += p.line.width()
	}
	return n
}
