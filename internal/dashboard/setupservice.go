package dashboard

const (
	servicePurpose  = "launchd keeps the router running: it starts at login, and restarts it if it stops."
	serviceUnderWay = "Seeing to the service and its router"
)

func (s Setup) servicePage() setupPage {
	p := setupPage{
		name:    "THE SERVICE",
		purpose: []line{{{servicePurpose, mutedInk}}},
		onward:  onward("next: " + SetupLink.Title()),
	}
	switch {
	case s.UnderWay:
		p.underWay = waiting(s.Now, serviceUnderWay)
	case s.Service != nil:
		p.facts = s.Service.Said
	}
	return p
}
