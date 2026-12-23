package dashboard

import (
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/dashboard/flex"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/setup"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/theme"
)

type SetupAccountsPage struct {
	FirstRun bool
	// Chosen is an account's place among them, or one past the last for + add an
	// account.
	Chosen  int
	Add     *SetupAddCard
	Edit    *SetupEditCard
	NewPool *SetupNewPoolCard
	Remove  *SetupRemoveCard
	Token   *SetupTokenCard
	Paste   *SetupPasteCard
	Which   *SetupWhichCard
	Reserve *SetupReserveCard
	Failed  AccountsFailed
}

type AccountsFailed int

const (
	AccountsNotRead AccountsFailed = iota
	AccountsNotSaved
	AccountsNotDeleted
	// AccountsNotChecked is checking an account to add failing for a reason no one
	// field's value gives.
	AccountsNotChecked
)

var accountsFailedLabels = map[AccountsFailed]string{
	AccountsNotRead:    setup.NotRead,
	AccountsNotSaved:   setup.NotSaved,
	AccountsNotDeleted: setup.NotDeleted,
	AccountsNotChecked: setup.NotChecked,
}

const (
	reviewIntro     = "Each token was checked with the API just now."
	firstRunIntro   = "Add each Claude subscription you want switchboard to route across."
	noAccountsIntro = "No accounts yet. " + firstRunIntro
	addAccount      = "add an account"
	notSet          = "not set"
)

var (
	selectKey   = Key{Key: "↑↓", Does: "select"}
	accountKeys = []Key{selectKey, {Key: "t", Does: "new token"}, {Key: "e", Does: "edit"}, {Key: "r", Does: "remove"}, {Key: "p", Does: "make primary"}}
	addingKeys  = []Key{{Key: "enter", Does: addAccount}, Quit}
)

func (s Setup) accountsPage(look Look) setupPage {
	p := setupPage{name: "ACCOUNTS"}
	switch {
	case s.Failure != "":
		var failed AccountsFailed
		if s.Accounts != nil {
			failed = s.Accounts.Failed
		}
		p.facts = []setup.Said{{Mark: setup.Failed, Label: accountsFailedLabels[failed], Detail: s.Failure}}
	case s.Review != nil:
		t := reviewTable{review: *s.Review, chosen: min(max(s.chosen(), 0), len(s.Review.Accounts)), look: look}
		if len(t.review.Accounts) > 0 {
			p.tail = prose.Counted(len(t.review.Accounts), "account")
		}
		p.purpose, p.table = []line{{{s.accountsIntro(len(t.review.Accounts)), mutedInk}}}, &t
		p.keys, p.onward = t.keys()
	}
	return p
}

func (s Setup) accountsIntro(accounts int) string {
	switch {
	case accounts == 0:
		return noAccountsIntro
	case s.Accounts != nil && s.Accounts.FirstRun:
		return firstRunIntro
	}
	return reviewIntro
}

func (s Setup) chosen() int {
	if s.Accounts == nil {
		return 0
	}
	return s.Accounts.Chosen
}

type reviewTable struct {
	review setup.Review
	chosen int
	look   Look
}

func (t reviewTable) adding() bool {
	return t.chosen == len(t.review.Accounts)
}

func (t reviewTable) keys() (left, right []Key) {
	switch {
	case t.adding():
		return []Key{selectKey}, addingKeys
	case t.review.Unmarked:
		return accountKeys, []Key{Quit}
	}
	return accountKeys, onward("next: " + t.next().Title())
}

func (t reviewTable) next() SetupStep {
	if t.review.SkipsPriming() {
		return SetupService
	}
	return SetupPriming
}

const (
	reviewRowsApart = 2
	notesUnderAdd   = 3
)

// chosen is the row to scroll into view, 0 for the first account so what's over
// the table shows with it.
func (t reviewTable) draw(c *canvas, y, width int) (next int, kept []keptHeading, chosen int) {
	cols := t.columns(width)
	t.heads(c, y, cols)
	first := y + reviewRowsApart
	rowAt := func(slot int) int { return first + reviewRowsApart*slot }
	accounts, headings, add := t.laid()
	c.heading(y, first)
	for _, h := range headings {
		c.line(cols[reviewAccount].At, rowAt(h.slot), poolLabel(h.pool).fit(width-cols[reviewAccount].At))
	}
	for i, a := range t.review.Accounts {
		t.row(c, rowAt(accounts[i]), width, cols, i, a)
	}
	t.addRow(c, rowAt(add), width, cols)
	next = t.notes(c, rowAt(add)+notesUnderAdd, width)
	switch {
	case t.adding() && t.chosen > 0:
		chosen = rowAt(add)
	case t.chosen > 0:
		chosen = rowAt(accounts[t.chosen])
	}
	return next, []keptHeading{{at: y, end: rowAt(add) + 1}}, chosen
}

type poolHeaded struct {
	slot int
	pool config.Pool
}

// The review lists accounts grouped by pool, which this relies on. A pool with no
// account still gets its heading.
func (t reviewTable) laid() (accounts []int, headings []poolHeaded, add int) {
	accounts = make([]int, len(t.review.Accounts))
	pools := t.review.Pools
	grouped := len(pools) >= 2
	slot, headed, last := 0, 0, -1
	head := func(p config.Pool) {
		headings = append(headings, poolHeaded{slot: slot, pool: p})
		slot++
	}
	for i, a := range t.review.Accounts {
		if at := t.review.PoolIndex(a.Pool); grouped && at >= 0 && at != last {
			for ; headed < at; headed++ {
				head(pools[headed])
			}
			head(pools[at])
			headed, last = max(headed, at+1), at
		}
		accounts[i] = slot
		slot++
	}
	for ; grouped && headed < len(pools); headed++ {
		head(pools[headed])
	}
	return accounts, headings, slot
}

func poolLabel(p config.Pool) line {
	return line{{prose.Clean(prose.LabelOr(p.Label, p.ID)), dimInk}, spaces(2), {setup.Places(p), mutedInk}}
}

const (
	reviewIndent = iota
	reviewAccount
	reviewAccountPad
	reviewPlan
	reviewPlanPad
	reviewReserve
	reviewReservePad
	reviewBar
	reviewWords
)

const (
	// The frames' widths: a narrower account, plan or reserve column is padded out to
	// these.
	framedLabel    = 14
	framedPlan     = 9
	framedReserve  = 9
	reviewGap      = 2
	yearBarCells   = 24
	leastYearCells = 12
)

const (
	padsNarrow = iota + 1
	barNarrows
	labelsNarrow
	wordsNarrow
)

const (
	accountHead = "ACCOUNT"
	planHead    = "PLAN"
	reserveHead = "RESERVE"
	tokenHead   = "TOKEN"
)

// The bar and words are never narrower than what's said in place of a bar, so a
// label narrows before that is cut.
func (t reviewTable) columns(width int) []flex.Span {
	account := ansi.StringWidth(accountHead)
	plan, reserve := ansi.StringWidth(planHead), ansi.StringWidth(reserveHead)
	var words, leastWords int
	for _, a := range t.review.Accounts {
		account = max(account, accountCells(a))
		plan, reserve = max(plan, planShown(a).width()), max(reserve, reserveShown(a).width())
		if forms := t.wordsOf(a); len(forms) > 0 {
			words, leastWords = max(words, forms[0].width()), max(leastWords, forms[len(forms)-1].width())
		}
		leastWords = max(leastWords, toldForBar(a).width()-leastYearCells-reviewGap)
	}
	spans, _ := flex.Lay(width, []flex.Part{
		reviewIndent:     {Least: setupIndent, Natural: setupIndent},
		reviewAccount:    {Least: ansi.StringWidth(accountHead), Natural: account, Narrows: labelsNarrow, Gap: reviewGap},
		reviewAccountPad: framedPad(framedLabel, account),
		reviewPlan:       reviewColumn(plan),
		reviewPlanPad:    framedPad(framedPlan, plan),
		reviewReserve:    reviewColumn(reserve),
		reviewReservePad: framedPad(framedReserve, reserve),
		reviewBar:        {Least: leastYearCells, Natural: yearBarCells, Narrows: barNarrows, Gap: reviewGap},
		reviewWords:      {Least: leastWords, Natural: words, Narrows: wordsNarrow, Gap: reviewGap},
	}...)
	return spans
}

func reviewColumn(cells int) flex.Part {
	return flex.Part{Least: cells, Natural: cells, Gap: reviewGap}
}

func framedPad(framed, cells int) flex.Part {
	return flex.Part{Natural: max(framed-cells, 0), Narrows: padsNarrow}
}

func (t reviewTable) heads(c *canvas, y int, cols []flex.Span) {
	for _, h := range []struct {
		at   int
		head string
	}{{reviewAccount, accountHead}, {reviewPlan, planHead}, {reviewReserve, reserveHead}, {reviewBar, tokenHead}} {
		c.line(cols[h.at].At, y, line{{h.head, dimInk}}.fit(cols[h.at].Size))
	}
}

var reviewChosenOn = hue{token: theme.BgSelection}

func (t reviewTable) row(c *canvas, y, width int, cols []flex.Span, i int, a setup.Reviewed) {
	c.line(cols[reviewAccount].At, y, accountShown(a, cols[reviewAccount].Size))
	c.line(cols[reviewPlan].At, y, planShown(a))
	c.line(cols[reviewReserve].At, y, reserveShown(a))
	t.token(c, y, width, cols, a)
	if i == t.chosen {
		reviewChosen(c, y, width)
	}
}

var primaryMark = line{{" ◆", mutedInk}}

func accountShown(a setup.Reviewed, cells int) line {
	label := line{{labelled(a.Label, a.ID), titleInk}}
	if !a.Primary {
		return label.fit(cells)
	}
	return append(label.fit(cells-primaryMark.width()), primaryMark...)
}

func accountCells(a setup.Reviewed) int {
	cells := ansi.StringWidth(labelled(a.Label, a.ID))
	if a.Primary {
		cells += primaryMark.width()
	}
	return cells
}

func planShown(a setup.Reviewed) line {
	if name := a.PlanName(); name != "" {
		return line{{name, secondaryInk}}
	}
	return line{{notSet, faintInk}}
}

func reserveShown(a setup.Reviewed) line {
	if a.Reserve == 0 {
		return line{{"none", faintInk}}
	}
	return line{{prose.PercentSet(a.Reserve), secondaryInk}}
}

func (t reviewTable) token(c *canvas, y, width int, cols []flex.Span, a setup.Reviewed) {
	bar, words := cols[reviewBar], cols[reviewWords]
	if told := toldForBar(a); told != nil {
		c.line(bar.At, y, told.fit(width-bar.At))
		return
	}
	if told, _ := a.Token.Told(); told == setup.ToldUndated {
		c.line(bar.At, y, line{{strings.Repeat("╌", bar.Size), faintInk}})
	} else {
		t.yearOf(a).draw(c, t.look, bar.At, y, bar.Size)
	}
	c.line(words.At, y, firstFit(width-words.At, t.wordsOf(a)...))
}

func toldForBar(a setup.Reviewed) line {
	switch told, said := a.Token.Told(); told {
	case setup.ToldRefused:
		return line{{"✗ ", exhaustedInk}, {said, secondaryInk}}
	case setup.ToldInWords:
		return line{{said, mutedInk}}
	}
	return nil
}

func (t reviewTable) yearOf(a setup.Reviewed) yearShown {
	return yearShown{year: a.Token.Year, at: t.review.At}
}

func (t reviewTable) wordsOf(a setup.Reviewed) []line {
	switch told, said := a.Token.Told(); told {
	case setup.ToldByYear:
		return t.yearOf(a).forms()
	case setup.ToldUndated:
		return []line{{{said, mutedInk}}}
	}
	return nil
}

type yearShown struct {
	year status.TokenYear
	at   time.Time
}

func (s yearShown) draw(c *canvas, look Look, x, y, cells int) {
	filled := halfEven(s.year.Gone(s.at) * float64(cells))
	for i := range cells {
		eighths := 0
		if i < filled {
			eighths = len(blocks) - 1
		}
		glyph, k := barCell(look, eighths, along(i, cells))
		c.text(x+i, y, glyph, k)
	}
}

func (s yearShown) forms() []line {
	ending := s.year.Ending(s.at)
	verb, date := ending.Dated()
	said := line{{verb + " ", mutedInk}, {date, secondaryInk}}
	left, counted := ending.Left()
	if !counted {
		return []line{said}
	}
	days := line{{left, s.daysLeftInk()}}
	return []line{slices.Concat(said, line{{"  ·  ", faintInk}}, days), days}
}

func (s yearShown) daysLeftInk() ink {
	if days, warned := s.year.Warned(s.at); warned {
		return warnedInk(days)
	}
	return mutedInk
}

func reviewChosen(c *canvas, y, width int) {
	for x := range width {
		if here := c.at(x, y); here != nil && here.ink.on == (hue{}) {
			here.ink.on = reviewChosenOn
		}
	}
	c.line(0, y, line{{"▌", ink{token: theme.AccentKey, on: reviewChosenOn}}})
}

func (t reviewTable) addRow(c *canvas, y, width int, cols []flex.Span) {
	words := mutedInk
	if t.adding() {
		words = ink{token: theme.TextPrimary}
	}
	c.line(setupIndent, y, line{{"+", keyInk}})
	c.line(cols[reviewAccount].At, y, line{{addAccount, words}}.fit(width-cols[reviewAccount].At))
	if t.adding() {
		reviewChosen(c, y, width)
	}
}

func (t reviewTable) notes(c *canvas, y, width int) int {
	notes := t.review.Notes()
	for i, n := range notes {
		if i > 0 && (n.Account == "" || n.Account != notes[i-1].Account) {
			y++
		}
		for _, said := range noteLines(n) {
			for _, l := range said.wrap(width - setupIndent) {
				c.line(setupIndent, y, l)
				y++
			}
		}
	}
	return y
}

func noteLines(n setup.Note) []line {
	var lead line
	if n.Account != "" {
		lead = line{{labelled(n.Label, n.Account), titleInk}, {" ", mutedInk}}
	}
	if n.Need == setup.NeedToken || n.Need == setup.NeedPrimary {
		return []line{append(lead, span{n.Says, secondaryInk}), {{n.Press, mutedInk}}}
	}
	return []line{append(lead, span{n.Says + " " + n.Press, mutedInk})}
}
