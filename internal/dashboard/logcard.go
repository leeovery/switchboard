package dashboard

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/theme"
	"github.com/leeovery/switchboard/internal/views"
)

// Stream is as the card is drawn: a request in flight is drawn from it, while the page behind
// stands still. Placed is the rows LogFitted gave the card, which keep it on one side of its line
// as it grows; 0 till placed.
type LogCard struct {
	Request *views.RequestDetails
	Event   *views.EventDetails
	Stream  views.Stream
	Scroll  int
	Placed  int
}

const logCardWidth = 128

var logCardColumns = [3]int{0, 50, 75}

const (
	itemName = 13
	itemLead = 2 + itemName
)

type cardForm struct {
	width, content int
	wide           bool
}

func (f Frame) logCardForm() cardForm {
	width, wide := f.cardOn(logCardWidth)
	return cardForm{width: width, content: width - 2*cardInset, wide: wide}
}

func (c LogCard) card(f Frame) Card {
	form := f.logCardForm()
	m := f.heldMoment()
	if c.Request != nil {
		d := *c.Request
		d.Row = d.Row.Live(c.Stream, m.Now)
		c.Request = &d
	}
	body := c.body(form, m)
	h := len(body) + chrome(true)
	k := Card{titled: c.title(m), width: form.width}
	room := f.bodyRoom(2, true)
	if y, ok := f.cardLine(); ok {
		k.of = &ofLine{row: y}
		if from, to, up, placed := f.logCardSpan(y, cmp.Or(c.Placed, h)); placed {
			rows := min(h, to-from+1)
			k.of.top, k.of.placed, room = from, true, rows-chrome(true)
			if up {
				k.of.top = to - rows + 1
			}
		}
	}
	shown := min(max(room, 0), len(body))
	from := min(max(c.Scroll, 0), len(body)-shown)
	k.body, k.scroll = body[from:from+shown], cardScroll{above: from, below: len(body) - from - shown}
	k.keys = c.keys(form.content, k.scroll != cardScroll{}, f.Shown() != SessionPage)
	return k
}

// The zero Moment, which names each account by its id, if the frame was laid out but not drawn.
func (f Frame) heldMoment() status.Moment {
	if f.held == nil {
		return status.Moment{}
	}
	return f.held.Moment()
}

func (c LogCard) body(form cardForm, m status.Moment) []line {
	tree := c.tree(m)
	var body []line
	if form.wide {
		body = wideTree(tree, form.content)
	} else {
		body = treeColumn(slices.Concat(tree[:]...), form.content)
	}
	if c.Request != nil {
		body = append(body, neverKept.wrap(form.content)...)
	}
	return body
}

var neverKept = line{{"never kept: " + ledgerNeverKeeps, faintInk}}

func (c LogCard) tree(m status.Moment) [3][]cardSection {
	if c.Event != nil {
		return eventTree(*c.Event, m)
	}
	if c.Request != nil {
		return requestTree(*c.Request, m)
	}
	return [3][]cardSection{}
}

func (c LogCard) title(m status.Moment) line {
	switch {
	case c.Event != nil:
		l := line{{"EVENT · " + prose.ToTheSecond(m.Now, c.Event.Row.At) + " · ", headingInk}}
		for _, p := range c.Event.Headline {
			if p.Kind == status.PartAccount {
				l = append(l, span{named(m, p.Text), accountInk})
				continue
			}
			l = append(l, span{p.Text, headingInk})
		}
		return l
	case c.Request != nil:
		r := c.Request.Row
		title := "REQUEST · " + prose.ToTheSecond(m.Now, r.At)
		if prose.Clean(r.Session) != "" {
			title += " · " + sessionNamed(r.Session, r.Dir)
		}
		return line{{title, headingInk}}
	}
	return nil
}

func (c LogCard) Session() string {
	if c.Event != nil {
		return sessionOfLine(nil, &c.Event.Row)
	}
	if c.Request != nil {
		return sessionOfLine(&c.Request.Row, nil)
	}
	return ""
}

func sessionOfLine(row *views.RequestRow, event *views.LogEvent) string {
	var id string
	switch {
	case event != nil:
		id = event.Session
	case row != nil:
		id = row.CountedSession
	}
	if prose.Clean(id) == "" {
		return ""
	}
	return id
}

func (p LogPage) ChosenSession() string {
	row, event, ok := p.Chosen()
	switch {
	case !ok:
		return ""
	case event != nil:
		return sessionOfLine(nil, event)
	}
	return sessionOfLine(&row, nil)
}

func (c LogCard) keys(content int, scrolls, sessions bool) []Key {
	noun := "request"
	var middle []Key
	if c.Event != nil {
		noun = "event"
		middle = append(middle, Key{Key: "g", Does: "in Requests"})
	}
	if c.Session() != "" && sessions {
		middle = append(middle, Key{Key: "s", Does: "its session"})
	}
	if scrolls {
		middle = append(middle, Key{Key: "j k", Does: "scroll"})
	}
	closing := Key{Key: "esc", Does: "close"}
	for _, steps := range []string{"previous/next " + noun, noun} {
		if keys := slices.Concat([]Key{{Key: "↑↓", Does: steps}}, middle, []Key{closing}); keyRow(keys).width() <= content {
			return keys
		}
	}
	keys := append(middle, closing)
	for len(keys) > 1 && keyRow(keys).width() > content {
		keys = keys[1:]
	}
	return keys
}

type cardSection struct {
	heading line
	items   []cardItem
}

// value is nil while it isn't known. costs says it ends in a move's cost, kept whole as what comes
// before it is cut.
type cardItem struct {
	name  string
	value line
	costs bool
}

func sectionHeading(text string) line {
	return line{{text, headingInk}}
}

func (it cardItem) row(last bool, width int) line {
	branch := "├ "
	if last {
		branch = "└ "
	}
	name := line{{it.name, dimInk}}.fit(itemName - 1)
	lead := slices.Concat(line{{branch, faintInk}}, name, line{spaces(itemName - name.width())})
	return slices.Concat(lead, costKept(it.value, it.costs, width-itemLead))
}

func treeColumn(sections []cardSection, width int) []line {
	var rows []line
	for i, s := range sections {
		if i > 0 {
			rows = append(rows, nil)
		}
		rows = append(rows, s.heading.fit(width))
		for j, it := range s.items {
			rows = append(rows, it.row(j == len(s.items)-1, width))
		}
	}
	return rows
}

func wideTree(tree [3][]cardSection, content int) []line {
	var columns [3][]line
	height := 0
	for i, sections := range tree {
		width := content - logCardColumns[i]
		if i+1 < len(logCardColumns) {
			width = logCardColumns[i+1] - logCardColumns[i] - 1
		}
		columns[i] = treeColumn(sections, width)
		height = max(height, len(columns[i]))
	}
	rows := make([]line, height)
	for y := range rows {
		for i, column := range columns {
			if y < len(column) && len(column[y]) > 0 {
				rows[y] = slices.Concat(rows[y], line{spaces(logCardColumns[i] - rows[y].width())}, column[y])
			}
		}
	}
	return rows
}

func valued(text string) line {
	if text == "" {
		return line{{"—", faintInk}}
	}
	return line{{text, secondaryInk}}
}

// lineGives says whether the request's line has come: what only the line tells is blank till then.
type lineGives bool

func (lined lineGives) said(text string) line {
	if !lined {
		return nil
	}
	return valued(text)
}

func windowUse(used float64) span {
	return span{prose.Percent(used), useInk(used)}
}

func useInk(used float64) ink {
	return usedInk(used, ink{token: theme.VizRamp1, bold: true})
}

func givenAs(n int, say func(int) string) string {
	if n == 0 {
		return ""
	}
	return say(n)
}

func requestTree(d views.RequestDetails, m status.Moment) [3][]cardSection {
	r := d.Row
	lined := lineGives(r.Stage == views.RowLined)
	moved := len(d.Left) > 0
	request := cardSection{heading: sectionHeading("REQUEST"), items: []cardItem{
		{name: "id", value: valued(prose.Clean(r.Request))},
		{name: "Anthropic's", value: lined.said(prose.Clean(d.Answer))},
		{name: "from", value: lined.said(prose.Clean(r.Agent))},
		{name: "betas", value: lined.said(strings.Join(cleanedAll(d.Betas), ", "))},
	}}
	routed := cardSection{heading: sectionHeading("ROUTED"), items: []cardItem{{name: "to", value: valued(named(m, r.Account))}}}
	if moved {
		routed.items = append(routed.items, cardItem{name: "from", value: accountsSaid(d.Left, m)})
	}
	routed.items = append(routed.items, cardItem{name: "upstream", value: lined.said(givenAs(r.Attempts, prose.Times))})
	windows := cardSection{heading: windowsHeading(named(m, r.Account))}
	for _, w := range d.Windows {
		windows.items = append(windows.items, cardItem{name: w.Name, value: line{windowUse(w.Use)}})
	}
	windows.items = append(windows.items, cardItem{name: "status", value: lined.said(prose.Clean(string(d.LimitStatus)))})
	return [3][]cardSection{{request, routed, windows}, {askedSection(d, lined)}, {answeredSection(d, lined, m), tokensSection(d, lined, moved)}}
}

func cleanedAll(texts []string) []string {
	cleaned := make([]string, len(texts))
	for i, t := range texts {
		cleaned[i] = prose.Clean(t)
	}
	return cleaned
}

func windowsHeading(account string) line {
	if account == "" {
		return sectionHeading("WINDOWS AFTER IT")
	}
	return line{{strings.ToUpper(account), accountInk}, {"'S WINDOWS AFTER IT", headingInk}}
}

func accountsSaid(w status.Words, m status.Moment) line {
	l := make(line, len(w))
	for i, p := range w {
		l[i] = span{p.Text, mutedInk}
		if p.Kind == status.PartAccount {
			l[i] = span{named(m, p.Text), secondaryInk}
		}
	}
	return l
}

func askedSection(d views.RequestDetails, lined lineGives) cardSection {
	r := d.Row
	return cardSection{heading: sectionHeading("ASKED"), items: []cardItem{
		{name: "model", value: valued(modelNamed(r.Model))},
		{name: "size", value: lined.said(givenAs(r.Size, prose.Bytes))},
		{name: "messages", value: lined.said(givenAs(r.Messages, prose.Grouped))},
		{name: "system", value: lined.said(givenAs(d.System, systemBlocks))},
		{name: "tools", value: lined.said(givenAs(r.Tools, prose.Grouped))},
		{name: "max_tokens", value: lined.said(givenAs(d.MaxTokens, prose.Grouped))},
		{name: "thinking", value: lined.said(givenAs(r.Thinking, prose.Grouped))},
		{name: "effort", value: lined.said(prose.Clean(d.Effort))},
		{name: "stream", value: lined.said(yesOrNo(d.Stream))},
	}}
}

func systemBlocks(n int) string {
	return prose.Counted(n, "block")
}

func yesOrNo(asked *bool) string {
	switch {
	case asked == nil:
		return ""
	case *asked:
		return "yes"
	}
	return "no"
}

func answeredSection(d views.RequestDetails, lined lineGives, m status.Moment) cardSection {
	r := d.Row
	return cardSection{heading: sectionHeading("ANSWERED"), items: []cardItem{
		{name: "status", value: statusSaid(r)},
		{name: "model", value: lined.said(modelNamed(d.Served))},
		{name: "first byte", value: firstSaid(r)},
		{name: "ended", value: endedSaid(r)},
		{name: "stopped", value: stoppedSaid(r, lined, m)},
		{name: "blocks", value: lined.said(blocksSaid(d.Blocks))},
	}}
}

func statusSaid(r views.RequestRow) line {
	switch {
	case r.Stage.InFlight():
		return nil
	case r.Stage == views.RowLost:
		return valued("")
	case r.Failed:
		return line{{r.Outcome(), exhaustedInk}}
	}
	return valued(r.Outcome())
}

func firstSaid(r views.RequestRow) line {
	switch {
	case r.First != nil:
		return valued(prose.Seconds(*r.First))
	case r.Stage.InFlight():
		return nil
	}
	return valued("")
}

func endedSaid(r views.RequestRow) line {
	switch {
	case r.Stage.InFlight():
		return nil
	case r.Took != nil:
		return valued(prose.Seconds(*r.Took))
	}
	return valued("")
}

func stoppedSaid(r views.RequestRow, lined lineGives, m status.Moment) line {
	w := r.StopReason()
	if len(w) == 0 {
		return lined.said("")
	}
	l := make(line, len(w))
	for i, p := range w {
		l[i] = span{p.Text, cardPartInks[p.Kind]}
		if p.Kind == views.RowAccount {
			l[i].text = asLabelled(named(m, p.Text))
		}
	}
	return l
}

var cardPartInks = map[views.RowPartKind]ink{
	views.RowSaid: secondaryInk, views.RowBetween: faintInk, views.RowNamed: secondaryInk, views.RowDoing: keyInk, views.RowCost: warningInk,
	views.RowAccount: secondaryInk,
}

func blocksSaid(blocks []views.DetailBlock) string {
	said := make([]string, len(blocks))
	for i, b := range blocks {
		said[i] = prose.Grouped(b.Count) + " " + strings.ReplaceAll(prose.Clean(b.Kind), "_", " ")
	}
	return strings.Join(said, ", ")
}

func tokensSection(d views.RequestDetails, lined lineGives, moved bool) cardSection {
	r := d.Row
	s := cardSection{heading: sectionHeading("TOKENS"), items: []cardItem{
		{name: "in", value: metered(r, r.Input, secondaryInk, lined)},
		{name: "from cache", value: metered(r, r.Read, secondaryInk, lined)},
		{name: "cached", value: cachedSaid(d, lined)},
		{name: "out", value: metered(r, r.Out, secondaryInk, lined)},
		{name: "worth", value: worthAtAPIPrices(r, lined)},
	}}
	if moved {
		s.items = append(s.items, cardItem{name: "the move", value: theMove(r.Routing)})
	}
	return s
}

func metered(r views.RequestRow, n int, k ink, lined lineGives) line {
	if !r.Metered {
		return lined.said("")
	}
	return line{{prose.Grouped(n), k}}
}

var cacheLives = map[time.Duration]string{ledger.ShortCache: " for 5 minutes", ledger.LongCache: " for an hour"}

func cachedSaid(d views.RequestDetails, lined lineGives) line {
	r, k := d.Row, secondaryInk
	if r.Rewrote {
		k = alertInk
	}
	l := metered(r, r.Written, k, lined)
	if life, ok := cacheLives[d.CacheLife]; ok && r.Metered && r.Written > 0 {
		l = append(l, span{life, mutedInk})
	}
	return l
}

func worthAtAPIPrices(r views.RequestRow, lined lineGives) line {
	if !lined {
		return nil
	}
	return line{{r.Worth.Cents(), strongInk}, {" at API prices", mutedInk}}
}

func theMove(r views.RoutingSaid) line {
	switch cost := r.CostSaid(); {
	case cost == "":
		return valued("")
	case r.Cost == nil:
		return line{{cost, alertInk}}
	default:
		return line{{cost, alertInk}, {" of it", mutedInk}}
	}
}

func eventTree(d views.EventDetails, m status.Moment) [3][]cardSection {
	var tree [3][]cardSection
	happened := cardSection{heading: sectionHeading("WHAT HAPPENED")}
	for _, it := range d.Happened {
		happened.items = append(happened.items, cardItem{name: it.Name, value: detailSaid(it.Value, m)})
	}
	tree[0] = []cardSection{happened}
	if d.Then != nil {
		tree[1] = []cardSection{thenSection(*d.Then, d.Row.At, m)}
	}
	if followed := followedSection(d.Followed, m); len(followed.items) > 0 {
		tree[2] = []cardSection{followed}
	}
	return tree
}

func detailSaid(w views.DetailWords, m status.Moment) line {
	l := make(line, len(w))
	for i, p := range w {
		switch p.Kind {
		case views.DetailValue:
			l[i] = span{p.Text, secondaryInk}
		case views.DetailAccount:
			l[i] = span{named(m, p.Text), secondaryInk}
		case views.DetailUse:
			l[i] = span{p.Text, useInk(p.Use)}
		default:
			l[i] = span{p.Text, mutedInk}
		}
	}
	return l
}

func thenSection(t views.AccountThen, at time.Time, m status.Moment) cardSection {
	s := cardSection{heading: line{{strings.ToUpper(named(m, t.Account)), accountInk}, {" THEN", headingInk}}}
	for _, w := range t.Windows {
		s.items = append(s.items, cardItem{name: w.Name, value: line{windowUse(w.Use)}})
	}
	if !t.Resets.IsZero() {
		s.items = append(s.items, cardItem{name: "resets", value: valued(prose.Dated(at, t.Resets))})
	}
	s.items = append(s.items, cardItem{name: "sessions", value: line{{prose.Grouped(t.Sessions), secondaryInk}, {" on it", mutedInk}}})
	return s
}

func followedSection(f *views.Followed, m status.Moment) cardSection {
	s := cardSection{heading: sectionHeading("WHAT FOLLOWED")}
	if f == nil {
		return s
	}
	if move := f.Move; move != nil {
		s.items = append(s.items, cardItem{name: "request", value: valued(prose.Clean(move.Request))})
		if move.Written > 0 {
			s.items = append(s.items, cardItem{name: "cached again", value: valued(prose.Grouped(move.Written))})
		}
		if cost := move.CostSaid(); cost != "" {
			s.items = append(s.items, cardItem{name: "the move", value: line{{cost, alertInk}}})
		}
	}
	for _, move := range f.Moves {
		value := line{{"moved to ", mutedInk}, {named(m, move.To), secondaryInk}}
		var cost string
		if move.Move != nil {
			cost = move.Move.CostSaid()
		}
		if cost != "" {
			value = append(value, spaces(movedApart), span{cost, warningInk})
		}
		s.items = append(s.items, cardItem{name: status.ShownID(move.Session), value: value, costs: cost != ""})
	}
	if f.Till != "" {
		name := "new sessions"
		if f.Family != "" {
			name = f.Family
		}
		s.items = append(s.items, cardItem{name: name, value: valued("go elsewhere " + f.Till)})
	}
	if inAll := f.InAllSaid(); inAll != "" {
		s.items = append(s.items, cardItem{name: "in all", value: line{{inAll, alertInk}, {" to cache them again", mutedInk}}})
	}
	return s
}

func (f Frame) logTableRows() (first, last int) {
	first = f.top() + 1
	return first, first + f.LogRows() - 1
}

func (f Frame) logLitRow() (int, bool) {
	p := f.Log
	if f.cramped() || !p.Read {
		return 0, false
	}
	lines, s := p.lines(), p.stand()
	at, ok := p.lit(lines, s)
	first, last := p.window(lines, s, f.LogRows())
	if !ok || at < first || at > last {
		return 0, false
	}
	top, _ := f.logTableRows()
	return top + at - first, true
}

func (f Frame) cardLine() (int, bool) {
	if f.Shown() == SessionPage {
		return f.turnLitRow()
	}
	return f.logLitRow()
}

func (f Frame) cardRows() (first, last int) {
	if f.Shown() == SessionPage {
		return f.turnCardRows()
	}
	return f.logTableRows()
}

func (f Frame) logCardSpan(y, placed int) (from, to int, up, ok bool) {
	first, last := f.cardRows()
	switch {
	case y+1+placed <= last:
		return y + 2, last, false, true
	case y-1-placed >= first:
		return first, y - 2, true, true
	}
	return 0, 0, false, false
}

// LogFitted places c over the Log. Where c fits on neither side of the chosen line, the table
// scrolls the line up till c fits under it, unless it has too few rows, and c is then centred. Over
// a session's page nothing scrolls.
func (f Frame) LogFitted(c LogCard) (LogPage, LogCard) {
	y, ok := f.cardLine()
	c.Placed = len(c.body(f.logCardForm(), f.heldMoment())) + chrome(true)
	first, last := f.cardRows()
	to := last - 1 - c.Placed
	if _, _, _, fits := f.logCardSpan(y, c.Placed); !ok || fits || to < first || f.Shown() == SessionPage {
		return f.Log, c
	}
	return f.Log.lifted(y-first, to-first, f.LogRows()), c
}

func (p LogPage) lifted(from, to, rows int) LogPage {
	lines, s := p.lines(), p.stand()
	first, _ := p.window(lines, s, rows)
	s.top = lines.at(first + from - to).key
	return p.standing(s)
}

// Unlifted is p as the card that lifted it closes: a paused table scrolls back to end at its foot.
func (p LogPage) Unlifted(rows int) LogPage {
	lines, s, rows := p.lines(), p.stand(), placedRows(rows)
	if !s.paused || lines.len() == 0 {
		return p
	}
	lowest := max(p.footOf(lines, s)-rows+1, 0)
	if first, _ := p.window(lines, s, rows); first <= lowest {
		return p
	}
	s.top = lines.at(lowest).key
	return p.standing(s)
}

func (p LogPage) ChosenRequest() (views.LogLine, bool) {
	if p.Shown != LogRequests {
		return views.LogLine{}, false
	}
	i, ok := p.lit(p.lines(), p.stand())
	if !ok || i >= p.Requests.Len() {
		return views.LogLine{}, false
	}
	return p.Requests.Line(i), true
}
