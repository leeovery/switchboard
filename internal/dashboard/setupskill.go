package dashboard

import "github.com/leeovery/switchboard/internal/setup"

const skillPurpose = "The skill tells Claude about switchboard, so it can answer questions about your accounts, usage and sessions."

func (s Setup) skillPage() setupPage {
	p := setupPage{name: "SKILL", purpose: []line{{{skillPurpose, secondaryInk}}}, onward: onward("finish")}
	if s.Skill != nil {
		p.facts = []setup.Said{*s.Skill}
	}
	return p
}
