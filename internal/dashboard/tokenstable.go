package dashboard

import (
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/dashboard/flex"
	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/views"
)

type TokensSplit int

const (
	TokensByAccount TokensSplit = iota
	TokensByModel
	TokensByAccountAndModel
	TokensByAsker
	TokensUnsplit
)

var (
	tokensSplitNames = []string{"account", "model", "account+model", "asker", "none"}
	tokensSplitWords = []string{"by account", "by model", "by account and model", "by who asked", "none"}
)

const (
	tokensName = iota
	tokensOf
	tokensInput
	tokensOutput
	tokensCacheWrite
	tokensCacheRead
	tokensTotal
	tokensWorth
	tokensAgainst
	tokensPartsCount
)

const (
	ofLeaves = iota + 1
	askersNarrow
	cacheWriteLeaves
	inputLeaves
	outputLeaves
	againstLeaves
	cacheReadLeaves
	namesNarrow
)

const (
	// Room for a period's name, and a version's id after its branch, └ sonnet-5-5.
	tokensNamesCells = 12
	tokensOfCells    = 18
	tokensWorthCells = 9
	tokensOfGap      = 2
	tokensTotalGap   = 1
	tokensWorthGap   = 2
	tokensAgainstGap = 1
	tokensNameGap    = 1
	tokensShareCells = len(shareHead)
)

// 99.9× is the widest prose.Ratio writes below 10000×: from 100× it writes whole.
const tokensRatioMost = 99.9

const (
	tokensBranch = "└ "
	tokensNested = "  └ "
)

type tokensCount struct {
	head  string
	part  int
	cells int
	// after is cells kept clear past the count, which leave with it: cache read's
	// keep total apart from it.
	after  int
	count  func(views.Tokens) int
	leaves int
}

var tokensCounts = []tokensCount{
	{"input", tokensInput, 10, 0, func(t views.Tokens) int { return t.Input }, inputLeaves},
	{"output", tokensOutput, 12, 0, func(t views.Tokens) int { return t.Output }, outputLeaves},
	{"cache write", tokensCacheWrite, 12, 0, func(t views.Tokens) int { return t.CacheWrite }, cacheWriteLeaves},
	{"cache read", tokensCacheRead, 14, 3, func(t views.Tokens) int { return t.CacheRead }, cacheReadLeaves},
	{"total", tokensTotal, 10, 0, func(t views.Tokens) int { return t.Total }, 0},
}

type tokensColumns struct {
	spans []flex.Span
	width int
}

type tokensTable struct {
	page *views.TokensPage
	// rows is what each row is: a day, a week or a month.
	rows views.TokensPeriod
	// period is the dial's, its length naming the total's unit.
	period   views.Period
	dial     views.Dial
	split    TokensSplit
	accounts config.Accounts

	width, viewRows, scroll int
}

func (t tokensTable) columns() tokensColumns {
	parts := t.parts()
	if t.split == TokensByAsker {
		parts[tokensAgainst].Kept = tokensShareCells
	}
	spans, fits := flex.Lay(t.width, parts...)
	if !fits {
		parts[tokensAgainst].Kept = 0
		spans, _ = flex.Lay(t.width, parts...)
	}
	return tokensColumns{spans: spans, width: t.width}
}

// An asker's name runs on into the first count's cells once the split's column has left, so its
// column may narrow then with nothing cut.
func (t tokensTable) namesPart() flex.Part {
	names := t.namesNatural()
	if t.split == TokensByAsker {
		return flex.Part{Least: tokensNamesCells, Natural: names, Narrows: askersNarrow}
	}
	return flex.Part{Least: labelsLeast(names), Natural: names, Narrows: namesNarrow}
}

func (t tokensTable) parts() []flex.Part {
	parts := make([]flex.Part, tokensPartsCount)
	parts[tokensName] = t.namesPart()
	parts[tokensOf] = flex.Part{Least: tokensOfCells, Natural: t.ofNatural(), Leaves: ofLeaves, Gap: tokensOfGap}
	for _, count := range tokensCounts {
		parts[count.part] = flex.Part{Least: count.cells + count.after, Natural: count.cells + count.after, Leaves: count.leaves}
	}
	parts[tokensTotal].Gap = tokensTotalGap
	parts[tokensWorth] = flex.Part{Least: tokensWorthCells, Natural: tokensWorthCells, Gap: tokensWorthGap}
	against := t.againstLeast()
	parts[tokensAgainst] = flex.Part{Least: against, Natural: against, Grows: true, Leaves: againstLeaves, Gap: tokensAgainstGap}
	return parts
}

// Column widths come from what's configured, never from the rows shown, so they
// hold still.
func (t tokensTable) namesNatural() int {
	natural := tokensNamesCells
	if t.split == TokensByAsker {
		for _, asker := range ledger.Askers() {
			natural = max(natural, ansi.StringWidth(tokensBranch+askerNamed(asker)))
		}
	}
	if t.split == TokensByAccountAndModel {
		natural += ansi.StringWidth(tokensNested) - ansi.StringWidth(tokensBranch)
	}
	if t.split == TokensByAccount || t.split == TokensByAccountAndModel {
		for _, a := range t.accounts {
			natural = max(natural, ansi.StringWidth(tokensBranch)+labelColumnCells(labelled(a.Label, a.ID)))
		}
	}
	return natural
}

func (t tokensTable) ofNatural() int {
	if t.split != TokensByModel || len(t.accounts) == 0 {
		return tokensOfCells
	}
	listed := len(t.accounts) - 1
	for _, a := range t.accounts {
		listed += labelColumnCells(labelled(a.Label, a.ID))
	}
	return max(listed, tokensOfCells)
}

// A least of its widest words, so where they don't fit it leaves, never cut.
func (t tokensTable) againstLeast() int {
	least := ansi.StringWidth(againstHead)
	widest := func(cost *ledger.Picodollars, unit string) {
		said := againstItsPrice(views.Against{Ratio: new(float64(tokensRatioMost)), Cost: cost}, unit, 0)
		least = max(least, partsWidth(said))
	}
	if t.page == nil {
		return least
	}
	if t.page.PeriodCost != nil {
		widest(t.page.PeriodCost, t.rows.Name())
	}
	if total := t.page.Total; total != nil && pricedAgainst(total.Against) {
		widest(total.Cost, t.period.Length().Unit())
	}
	return least
}

// lit marks the period still running, split a row a period is split into, and
// total the dial's period as a whole.
type tokensRow struct {
	name              []part
	of                []part
	ofIs              string
	tokens            views.Tokens
	worth             views.Worth
	ink               ink
	against, share    []part
	lit, split, total bool
	account, id       string
	byAsker           bool
}

func (r tokensRow) number(column string) Number {
	of := strings.TrimSpace(r.id + " " + column)
	switch {
	case !r.lit:
		return Number{}
	case r.total && r.split:
		return Number{Kind: NumberPeriod, Account: r.account, Of: "tokens split " + of}
	case r.total:
		return Number{Kind: NumberPeriod, Of: "tokens " + of}
	case r.split:
		return Number{Kind: NumberTokensSplit, Account: r.account, Of: of}
	}
	return Number{Kind: NumberTokens, Of: column}
}

type tokensBlock struct {
	period       views.TokenPeriod
	total, ruled bool
}

func (t tokensTable) blocks() []tokensBlock {
	if t.page == nil {
		return nil
	}
	var blocks []tokensBlock
	if total := t.page.Total; total != nil {
		blocks = append(blocks, tokensBlock{period: *total, total: true, ruled: len(t.page.Periods) > 0})
	}
	for _, p := range t.page.Periods {
		blocks = append(blocks, tokensBlock{period: p})
	}
	return blocks
}

func (t tokensTable) height(b tokensBlock) int {
	h := tokensHeight(b.period, t.split)
	if worth := t.worthRows(b); len(worth) > 0 {
		h += worthLineGap + len(worth)
	}
	if b.ruled {
		h++
	}
	return h
}

func (t tokensTable) draw(c *canvas, top int) {
	if len(t.blocks()) == 0 {
		c.line(0, top, line{{nothingRecorded, dimInk}}.fit(t.width))
		return
	}
	cols := t.columns()
	t.heads(c, top, cols)
	placed, note := t.placed(top)
	for i, l := range note {
		c.line(0, top+t.viewRows-len(note)+i, l)
	}
	if placed.rows > 0 {
		t.byRows(c, cols, placed)
	}
}

func (t tokensTable) byRows(c *canvas, cols tokensColumns, placed tokensPlaced) {
	paged := placed.paged()
	from, to := paged.shown(t.scroll)
	body := c.within(bounds{y: placed.first, width: c.width, rows: to - from})
	y := placed.first - from
	for i, b := range t.blocks() {
		if height := placed.heights[i]; y+height > placed.first && y < placed.first+to-from {
			t.drawBlock(body, cols, y, b)
		}
		y += placed.heights[i] + 1
	}
	paged.said(c, placed.first, from, to, t.width, rowsOutOfView...)
}

func (t tokensTable) drawBlock(c *canvas, cols tokensColumns, y int, b tokensBlock) {
	rows := t.rowsOf(b)
	for i, r := range rows {
		cols.draw(c, y+i, r)
	}
	for i, l := range t.worthRows(b) {
		c.line(0, y+len(rows)+worthLineGap+i, l)
	}
	if b.ruled {
		c.line(0, y+t.height(b)-1, line{{rule(cols.headsEnd()), borderInk}})
	}
}

func (t tokensTable) heads(c *canvas, y int, cols tokensColumns) {
	c.line(0, y, line{{t.rows.Name(), dimInk}}.fit(cols.cells(tokensName)))
	if cols.shows(tokensOf) {
		of := "models"
		if t.split == TokensByModel {
			of = "on"
		}
		c.line(cols.at(tokensOf), y, line{{of, dimInk}}.fit(cols.cells(tokensOf)))
	}
	for _, count := range cols.counts() {
		c.rightFit(cols.countEnd(count), cols.width, y, wordsIn(count.head, dimInk))
	}
	c.line(cols.at(tokensWorth), y, line{{worthHead, dimInk}}.fit(cols.worthCells()))
	if cols.shows(tokensAgainst) {
		c.line(cols.at(tokensAgainst), y, line{{againstHead, dimInk}}.fit(cols.cells(tokensAgainst)))
	}
	if cols.sharesAlone() {
		c.line(cols.at(tokensAgainst), y, line{{shareHead, dimInk}})
	}
}

const (
	worthHead   = "worth"
	againstHead = "against its price"
	shareHead   = "share"
)

// The date is a figure, so it's never cut or broken across rows.
func (t tokensTable) footnote(asOf string) []part {
	note := []part{wordsIn("worth: what the same tokens would cost through the API, at its prices as of ", faintInk), figureIn(pricesDated(asOf), faintInk)}
	if t.split == TokensByModel || t.split == TokensByAccountAndModel {
		note = append(note, wordsIn(", each version at its own price", faintInk))
	}
	return note
}

func pricesDated(asOf string) string {
	if day, ok := dayfile.Civil(asOf); ok {
		return prose.DayMonthYear(day)
	}
	return asOf
}

func (cols tokensColumns) draw(c *canvas, y int, r tokensRow) {
	if cols.shows(tokensOf) && r.of != nil {
		c.line(cols.at(tokensOf), y, fitParts(cols.cells(tokensOf), r.numbered(r.ofIs, r.of...)...))
	}
	c.line(0, y, fitParts(cols.nameCells(r), r.name...))
	for _, count := range cols.counts() {
		c.rightFit(cols.countEnd(count), cols.width, y, figurePart(line{{prose.Millions(count.count(r.tokens)), r.ink}}, r.number(count.head)))
	}
	c.line(cols.at(tokensWorth), y, fitParts(cols.worthCells(), r.numbered("worth", worthPart(r.worth, r.ink))...))
	if cols.shows(tokensAgainst) && r.against != nil {
		c.line(cols.at(tokensAgainst), y, fitParts(cols.cells(tokensAgainst), r.numbered("against", r.against...)...))
	}
	if cols.sharesAlone() && r.share != nil {
		c.rightFit(cols.end(tokensAgainst), cols.width, y, r.numbered("against", r.share...)...)
	}
}

// Once the split's column has left, the total's name and an asker's may run on into the first
// count's cells, short of its figure.
func (cols tokensColumns) nameCells(r tokensRow) int {
	cells := cols.cells(tokensName)
	if !r.runsOn() || cols.shows(tokensOf) {
		return cells
	}
	first := cols.counts()[0]
	figure := ansi.StringWidth(prose.Millions(first.count(r.tokens)))
	return max(cells, min(cols.countEnd(first), cols.width)-figure-tokensNameGap)
}

func (r tokensRow) runsOn() bool {
	return r.total && !r.split || r.byAsker
}

func (cols tokensColumns) shows(part int) bool {
	return !cols.spans[part].Left
}

// By who asked, against its price keeps cells for each asker's share where its phrase doesn't fit.
func (cols tokensColumns) sharesAlone() bool {
	return !cols.shows(tokensAgainst) && cols.spans[tokensAgainst].Size > 0
}

func (cols tokensColumns) at(part int) int {
	return cols.spans[part].At
}

func (cols tokensColumns) end(part int) int {
	return cols.spans[part].At + cols.spans[part].Size
}

func (cols tokensColumns) countEnd(count tokensCount) int {
	return cols.at(count.part) + count.cells
}

func (cols tokensColumns) cells(part int) int {
	return max(min(cols.end(part), cols.width)-cols.at(part), 0)
}

func (cols tokensColumns) headsEnd() int {
	end := cols.at(tokensWorth) + ansi.StringWidth(worthHead)
	if cols.shows(tokensAgainst) {
		end = cols.at(tokensAgainst) + ansi.StringWidth(againstHead)
	}
	if cols.sharesAlone() {
		end = cols.end(tokensAgainst)
	}
	return min(end, cols.width)
}

func (cols tokensColumns) worthCells() int {
	if cols.shows(tokensAgainst) || cols.sharesAlone() {
		return cols.cells(tokensWorth)
	}
	return max(cols.width-cols.at(tokensWorth), 0)
}

func (cols tokensColumns) counts() []tokensCount {
	return slices.DeleteFunc(slices.Clone(tokensCounts), func(count tokensCount) bool { return !cols.shows(count.part) })
}

func (r tokensRow) numbered(column string, parts ...part) []part {
	numbered := slices.Clone(parts)
	for i := range numbered {
		numbered[i].number = r.number(column)
	}
	return numbered
}

func (t tokensTable) rowsOf(b tokensBlock) []tokensRow {
	p := b.period
	name, unit := periodName(p.First, t.rows), t.rows.Name()
	if b.total {
		name, unit = t.totalName(p.Tokens), t.period.Length().Unit()
	}
	split := tokensRow{ink: mutedInk, lit: p.SoFar, split: true, total: b.total}
	rows := []tokensRow{{
		name: []part{figureIn(name, titleInk)}, of: countedParts(p.Versions, "model", mutedInk), ofIs: "models",
		tokens: p.Tokens, worth: p.Worth, ink: titleInk, against: againstItsPrice(p.Against, unit, t.columns().cells(tokensAgainst)), lit: p.SoFar, total: b.total,
	}}
	switch t.split {
	case TokensByAccount:
		for _, a := range p.ByAccount {
			rows = append(rows, split.ofAccount(a))
		}
	case TokensByModel:
		named := tokensAccounts(p.ByAccount)
		for _, m := range p.ByModel {
			rows = append(rows, split.ofModel(m, tokensBranch).on(m.On, named))
		}
	case TokensByAccountAndModel:
		for _, a := range p.ByAccount {
			nested := split
			nested.account = a.Account
			rows = append(rows, split.ofAccount(a))
			for _, m := range a.ByModel {
				rows = append(rows, nested.ofModel(m, tokensNested))
			}
		}
	case TokensByAsker:
		for _, a := range p.ByAsker {
			rows = append(rows, split.ofAsker(a))
		}
	}
	return rows
}

// The columns never move for the dial: a name that doesn't fit is shortened.
func (t tokensTable) totalName(tokens views.Tokens) string {
	name := t.dial.Name()
	if ansi.StringWidth(name) > t.columns().nameCells(tokensRow{total: true, tokens: tokens}) {
		return t.dial.Short()
	}
	return name
}

func (r tokensRow) ofAccount(a views.AccountTokens) tokensRow {
	named := secondaryInk
	if a.Other {
		named = faintInk
	}
	r.name = []part{wordsPart(line{{tokensBranch, faintInk}, {tokensAccount(a), named}})}
	r.of, r.ofIs = countedParts(len(a.ByModel), "model", dimInk), "models"
	r.tokens, r.worth, r.account = a.Tokens, a.Worth, a.Account
	return r
}

func (r tokensRow) ofModel(m views.ModelTokens, branch string) tokensRow {
	r.name = []part{wordsPart(line{{branch, faintInk}, {modelNamed(m.Model), secondaryInk}})}
	r.tokens, r.worth, r.id = m.Tokens, m.Worth, m.Model
	return r
}

func (r tokensRow) ofAsker(a views.AskerTokens) tokensRow {
	r.name = []part{wordsPart(line{{tokensBranch, faintInk}, {askerNamed(a.Asker), secondaryInk}})}
	r.of, r.ofIs = countedParts(a.Versions, "model", dimInk), "models"
	r.tokens, r.worth, r.id, r.byAsker = a.Tokens, a.Worth, string(a.Asker), true
	r.share = shareParts(a.Share, r.ink)
	r.against = underRatio(r.share)
	return r
}

func askerNamed(asker ledger.Asker) string {
	return prose.Asker(string(asker))
}

func (r tokensRow) on(accounts []string, named map[string]span) tokensRow {
	var names line
	for i, id := range accounts {
		name, ok := named[id]
		if !ok {
			name = span{tokensAccount(views.AccountTokens{Account: id}), dimInk}
		}
		if i > 0 {
			names = append(names, span{" ", dimInk})
		}
		names = append(names, span{asLabelled(name.text), name.ink})
	}
	r.of, r.ofIs = []part{wordsPart(names)}, "on"
	return r
}

func tokensAccount(a views.AccountTokens) string {
	if a.Account == "" {
		return views.NoAccount
	}
	return labelled(a.Label, a.Account)
}

func tokensAccounts(accounts []views.AccountTokens) map[string]span {
	named := make(map[string]span, len(accounts))
	for _, a := range accounts {
		k := dimInk
		if a.Other {
			k = faintInk
		}
		named[a.Account] = span{tokensAccount(a), k}
	}
	return named
}

func periodName(first string, period views.TokensPeriod) string {
	if period == views.TokensByMonth {
		return monthName(first, true)
	}
	day, ok := dayfile.Civil(first)
	switch {
	case !ok:
		return first
	case period == views.TokensByDay:
		return prose.Day(day)
	}
	return prose.DayMonth(day)
}

func againstItsPrice(a views.Against, unit string, cells int) []part {
	said := againstPriced(a, unit)
	if !pricedAgainst(a) {
		return said
	}
	return append(said, knownParts(a.Plans, cells-partsWidth(said))...)
}

func againstPriced(a views.Against, unit string) []part {
	if !pricedAgainst(a) {
		return []part{figurePart(line{noFigure}, Number{})}
	}
	return []part{
		figurePart(againstSaid(a.Ratio), Number{}),
		wordsPart(line{{" its ", dimInk}}),
		figurePart(line{{a.Cost.GroupedDollars(), dimInk}}, Number{}),
		wordsPart(line{{" " + unit, dimInk}}),
	}
}

// The share's % ends where the × of a ratio under 10 does, whatever the period's, so every
// period's shares line up.
func underRatio(share []part) []part {
	return append([]part{wordsPart(line{spaces(widestShare - partsWidth(share))})}, share...)
}

func pricedAgainst(a views.Against) bool {
	return a.Ratio != nil && a.Cost != nil
}

func knownParts(k views.PlansKnown, cells int) []part {
	for _, said := range knownForms(k) {
		if ansi.StringWidth(said) <= cells {
			return []part{wordsIn(said, dimInk)}
		}
	}
	return nil
}

func knownForms(k views.PlansKnown) []string {
	if k.Said() == "" {
		return nil
	}
	return []string{accountsApart + k.Said(), accountsApart + k.SaidShort(), accountsApart + k.SaidCompact()}
}

type tokensPlaced struct {
	heights     []int
	heads       []headed
	first, rows int
}

const (
	tokensHeadsRow = iota
	tokensUnderHeadsRow
	tokensPeriodsRows
	tokensNoteRows
	tokensRowsCount
)

const (
	tokensNoteLeaves = iota + 1
	tokensUnderHeadsLeaves
)

func (t tokensTable) placed(top int) (tokensPlaced, []line) {
	if t.page == nil {
		return tokensPlaced{}, nil
	}
	note := wrapParts(t.width, t.footnote(t.page.PricesAsOf)...)
	rows := make([]flex.Part, tokensRowsCount)
	rows[tokensHeadsRow] = flex.Part{Least: 1, Natural: 1}
	rows[tokensUnderHeadsRow] = flex.Part{Least: 1, Natural: 1, Leaves: tokensUnderHeadsLeaves}
	rows[tokensPeriodsRows] = flex.Part{Least: leastPaged, Natural: leastPaged, Grows: true}
	rows[tokensNoteRows] = flex.Part{Least: len(note), Natural: len(note), Leaves: tokensNoteLeaves, Gap: min(len(note), 1)}
	spans, _ := flex.Lay(t.viewRows, rows...)
	if spans[tokensNoteRows].Left {
		note = nil
	}
	periods := spans[tokensPeriodsRows]
	p := tokensPlaced{first: top + periods.At, rows: min(periods.Size, t.viewRows-periods.At)}
	y := 0
	for _, b := range t.blocks() {
		height := t.height(b)
		p.heights = append(p.heights, height)
		p.heads = append(p.heads, periodHeads(b.period, t.split, y)...)
		y += height + 1
	}
	return p, note
}

func (p tokensPlaced) paged() rowsPaged {
	content := max(len(p.heights)-1, 0)
	for _, height := range p.heights {
		content += height
	}
	return rowsPaged{rows: p.rows, content: content, heads: p.heads, says: true}
}

func periodHeads(t views.TokenPeriod, split TokensSplit, y int) []headed {
	if tokensHeight(t, split) < 2 {
		return nil
	}
	heads := []headed{{at: y, first: y + 1}}
	if split != TokensByAccountAndModel {
		return heads
	}
	for _, a := range t.ByAccount {
		y++
		if len(a.ByModel) > 0 {
			heads = append(heads, headed{at: y, first: y + 1})
		}
		y += len(a.ByModel)
	}
	return heads
}

// It must count the rows rowsOf makes, as periodHeads must place them.
func tokensHeight(t views.TokenPeriod, split TokensSplit) int {
	switch split {
	case TokensByAccount:
		return 1 + len(t.ByAccount)
	case TokensByModel:
		return 1 + len(t.ByModel)
	case TokensByAsker:
		return 1 + len(t.ByAsker)
	case TokensByAccountAndModel:
		n := 1
		for _, a := range t.ByAccount {
			n += 1 + len(a.ByModel)
		}
		return n
	}
	return 1
}

func (t tokensTable) scrolling(top int) func(offset int) Scrolling {
	placed, _ := t.placed(top)
	if len(placed.heights) == 0 || placed.rows < 1 {
		return func(int) Scrolling { return Scrolling{} }
	}
	return placed.paged().scrolling
}
