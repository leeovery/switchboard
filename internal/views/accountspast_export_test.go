package views

import "github.com/leeovery/switchboard/internal/dayfile"

func (p Past) WeeksOver(n int) WeeksPage {
	return p.weeksOver(n, weekOf(dayfile.CivilOf(p.in.Now), p.in.WeekStarts))
}
