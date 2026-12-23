package dashboard

import (
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/dashboard/flex"
	"github.com/leeovery/switchboard/internal/setup"
)

type SetupStep = setup.Step

const (
	SetupAccounts = setup.StepAccounts
	SetupPriming  = setup.StepPriming
	SetupService  = setup.StepService
	SetupLink     = setup.StepLink
	SetupSkill    = setup.StepSkill
	SetupDone     = setup.StepDone
)

func SetupSteps() []SetupStep {
	return setup.Steps()
}

func stepNumbered(step SetupStep) bool {
	return step != SetupDone
}

type Setup struct {
	Now time.Time
	setup.Summary
	Passed []SetupStep
	Status []setup.Part
	// UnderWay is set while the step showing is doing its work.
	UnderWay bool
	// Accounts is nil on every other step.
	Accounts *SetupAccountsPage
	// Priming is nil until its day is read.
	Priming *SetupPrimingPage
	Linking SetupLinkPage
	Scroll  int
}

const (
	setupTitleRow = iota
	setupStatusRow
	setupBodyRows
	setupKeyRow
)

// With the chrome, this makes setup at least 25 rows tall.
const leastSetupBody = 19

const tooSmall = "Make the terminal larger."

func (s Setup) Draw(width, height int, look Look) []string {
	c, _ := s.page(width, height, look)
	return c.rows(look)
}

func (s Setup) Scrolling(width, height int) Scrolling {
	_, scrolling := s.page(width, height, Look{})
	return scrolling
}

func (s Setup) ScrolledToChosen(width, height int) int {
	if s.Scrolling(width, height).Page == 0 {
		return s.Scroll
	}
	rows, _ := setupRows(height)
	return s.shown(Look{}).revealing(rows[setupBodyRows].Size, width, s.Scroll)
}

func (s Setup) SpinDelay() (time.Duration, bool) {
	if s.shown(Look{}).underWay == nil && !s.cardSpins() {
		return 0, false
	}
	return spinDelay(s.Now), true
}

func (s Setup) page(width, height int, look Look) (*canvas, Scrolling) {
	c := newCanvas(width, height)
	wide := s.title(c, width)
	rows, tall := setupRows(height)
	if !wide || !tall {
		c = newCanvas(width, height)
		c.line(0, 0, line{{tooSmall, secondaryInk}}.fit(width))
		return c, Scrolling{}
	}
	s.statusLine(c, rows[setupStatusRow].At, width)
	shown := s.shown(look)
	if s.UnderWay || s.Failure != "" {
		shown.onward = []Key{Quit}
	}
	body := rows[setupBodyRows]
	scrolling := shown.draw(c, body.At, body.Size, width, s.Scroll)
	if card := s.card(width); card != nil {
		card.draw(c)
		return c, scrolling
	}
	shown.keyLine(c, rows[setupKeyRow].At, width)
	return c, scrolling
}

func setupRows(height int) ([]flex.Span, bool) {
	one := flex.Part{Least: 1, Natural: 1, Gap: 1}
	return flex.Lay(height, []flex.Part{
		setupTitleRow:  {Least: 1, Natural: 1},
		setupStatusRow: one,
		setupBodyRows:  {Least: leastSetupBody, Natural: leastSetupBody, Grows: true, Gap: 1},
		setupKeyRow:    one,
	}...)
}

func (s Setup) passed(step SetupStep) bool {
	return slices.Contains(s.Passed, step)
}

func (s Setup) shown(look Look) setupPage {
	switch s.At {
	case SetupAccounts:
		return s.accountsPage(look)
	case SetupPriming:
		return s.primingPage()
	case SetupService:
		return s.servicePage()
	case SetupLink:
		return s.linkPage()
	case SetupSkill:
		return s.skillPage()
	}
	return s.donePage()
}
