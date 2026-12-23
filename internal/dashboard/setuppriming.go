package dashboard

import "github.com/leeovery/switchboard/internal/setup"

type SetupPrimingPage struct {
	Day     Field
	Refused string
}

var primingPurpose = []line{
	{{"Priming starts each account's 5-hour window on a schedule, so their resets are spread through your day", secondaryInk}},
	{{"instead of all arriving at once. It's optional.", secondaryInk}},
}

const (
	dayName    = "Your day"
	dayHint    = "start and end, as HH:MM-HH:MM"
	primingOff = "Leave it empty to keep priming off."
)

func (s Setup) primingPage() setupPage {
	p := setupPage{name: "PRIMING", purpose: primingPurpose, onward: onward("next: " + SetupService.Title())}
	switch pr := s.Priming; {
	case s.Failure != "":
		p.facts = []setup.Said{{Mark: setup.Failed, Label: setup.NotSet, Detail: s.Failure}}
	case pr == nil:
	default:
		p.fields = []textField{{name: dayName, hint: dayHint, wrong: pr.Refused, field: pr.Day}}
		p.notes = []line{{{primingOff, mutedInk}}}
	}
	return p
}
