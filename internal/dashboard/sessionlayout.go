package dashboard

import "github.com/leeovery/switchboard/internal/dashboard/flex"

// The page keeps rows for turnsNatural turns till its story's last column row
// has given way, for leastTurns till its story, accounts and blank rows have,
// and for one at the least. A turn open keeps turnsNatural, then openRows.
const (
	requestsNatural = 5
	turnsNatural    = 1 + 1 + requestsNatural + 1
	leastTurns      = 3
	openRows        = 1 + 1 + 1 + 1
)

const (
	wideStoryRows   = 1 + phoneStoryRows
	phoneStoryRows  = 3
	foldedStoryRows = 1
)

type sessionPart int

const (
	sessionHeadingPart sessionPart = iota
	underHeadingPart
	sessionNowPart
	underNowPart
	storyHeadingPart
	storyPart
	storyRowPart
	underStoryPart
	stayRowsPart
	overTurnsPart
	turnsHeadingPart
	underTurnsHeadingPart
	turnHeadsPart
	newestTurnPart
	turnsLowPart
	turnsHighPart
	turnsSparePart
	moreTurnsPart
)

const (
	storyRowGivesWay = iota + 1
	turnsHighGiveWay
	storyGivesWay
	staysGiveWay
	underTurnsHeadingGivesWay
	overTurnsGivesWay
	underStoryGivesWay
	underNowGivesWay
	underHeadingGivesWay
	turnsLowGiveWay
	staysLeave
	storyHeadingGivesWay
	nowGivesWay
)

// chrome is set where the page is too short for more than its chrome.
type sessionLayout struct {
	wide, chrome, story                            bool
	storyLeft, nowLeft                             bool
	heading, now, storyAt, body                    int
	accountsAt, accounts, more                     int
	turnsHeading, heads, turnsAt, turns, moreTurns int
}

func (f Frame) pageLayout() sessionLayout {
	return f.sessionLayout(len(f.Session.Page.Accounts), f.chromeWide(), f.Session.Open != 0)
}

func (f Frame) sessionLayout(accounts int, wide, open bool) sessionLayout {
	heading := f.headingY()
	at, fits := flex.Lay(f.Height-1-heading, sessionParts(accounts, wide, open)...)
	if !fits {
		return sessionLayout{wide: wide, chrome: true}
	}
	row := func(p sessionPart) int { return heading + at[p].At }
	l := sessionLayout{
		wide: wide, story: !at[storyPart].Left, storyLeft: wide && at[storyHeadingPart].Left, nowLeft: at[sessionNowPart].Left,
		heading: heading, now: row(sessionNowPart), storyAt: row(storyHeadingPart),
		accountsAt: row(stayRowsPart), turnsHeading: row(turnsHeadingPart), heads: row(turnHeadsPart),
		turnsAt: row(newestTurnPart), moreTurns: row(moreTurnsPart),
		turns: at[newestTurnPart].Size + at[turnsLowPart].Size + at[turnsHighPart].Size + at[turnsSparePart].Size,
	}
	if l.story {
		l.body = storyColumnRows - 1 + at[storyRowPart].Size
	}
	l.accounts = at[stayRowsPart].Size
	if l.accounts < accounts && !at[stayRowsPart].Left {
		l.accounts = max(l.accounts-1, 0)
		l.more = accounts - l.accounts
	}
	return l
}

func storyLeast(wide bool) int {
	besides := phoneStoryRows
	if wide {
		besides = wideStoryRows
	}
	return besides + storyColumnRows - 1
}

func storyHeadingRows(wide bool) int {
	if wide {
		return foldedStoryRows
	}
	return 0
}

// Under a phone's chrome the story leaves with the blank row under it, rather
// than folding.
func sessionParts(accounts int, wide, open bool) []flex.Part {
	least, floor := 1, leastTurns
	if open {
		least, floor = openRows, turnsNatural
	}
	fixed := func(rows int) flex.Part { return flex.Part{Least: rows, Natural: rows} }
	blank := func(givesWay int) flex.Part { return flex.Part{Least: 1, Natural: 1, Leaves: givesWay} }
	headed := storyHeadingRows(wide)
	story, underStory := flex.Part{Least: storyLeast(wide) - headed, Natural: storyLeast(wide) - headed, Leaves: storyGivesWay}, blank(underStoryGivesWay)
	if !wide {
		underStory.Leaves = storyGivesWay
	}
	return []flex.Part{
		sessionHeadingPart:    fixed(1),
		underHeadingPart:      blank(underHeadingGivesWay),
		sessionNowPart:        {Least: 2, Natural: 2, Leaves: nowGivesWay},
		underNowPart:          blank(underNowGivesWay),
		storyHeadingPart:      {Least: headed, Natural: headed, Leaves: storyHeadingGivesWay},
		storyPart:             story,
		storyRowPart:          {Natural: 1, Narrows: storyRowGivesWay},
		underStoryPart:        underStory,
		stayRowsPart:          {Least: min(accounts, 1), Natural: accounts, Narrows: staysGiveWay, Leaves: staysLeave},
		overTurnsPart:         blank(overTurnsGivesWay),
		turnsHeadingPart:      fixed(1),
		underTurnsHeadingPart: blank(underTurnsHeadingGivesWay),
		turnHeadsPart:         fixed(1),
		newestTurnPart:        fixed(least),
		turnsLowPart:          {Natural: floor - least, Narrows: turnsLowGiveWay},
		turnsHighPart:         {Natural: turnsNatural - floor, Narrows: turnsHighGiveWay},
		turnsSparePart:        {Grows: true},
		moreTurnsPart:         fixed(1),
	}
}

// chromeWide reads the breakpoint from where the chrome drew its tabs, rather
// than choosing again.
func (f Frame) chromeWide() bool {
	return f.tabsAt()[0].y == 0
}
