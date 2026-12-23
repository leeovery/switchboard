package dashboard

import (
	"time"

	"github.com/leeovery/switchboard/internal/status"
)

// Target is a zone of the page a click acts on. On says which of the fields after
// it are set.
type Target struct {
	X, Y, Width int
	On          Clicked
	Tab         View
	SubTab      int
	Step        int
	Key         string
	Row         int
	Section     Section
	// On OnColumn, "" is all accounts.
	Account string
	Session string
	Turn    int
	Project string
}

type Clicked int

const (
	OnTab Clicked = iota + 1
	OnSubTab
	OnStep
	OnKey
	// OnPress is something on the page whose click presses Key. Unlike OnKey, it acts
	// on nothing while the theme picker is open.
	OnPress
	OnRow
	OnSection
	OnAccount
	OnSession
	OnTurn
	OnRequest
	OnColumn
	OnProject
)

func (f Frame) Targets(doc status.Document, now time.Time) []Target {
	targets := append(f.tabTargets(), f.poolTarget()...)
	for _, p := range f.headingPieces() {
		if p.click.On != 0 {
			targets = append(targets, p.target())
		}
	}
	if !f.cramped() {
		targets = append(targets, f.viewTargets(doc, now)...)
	}
	return append(targets, f.keyTargets()...)
}

func (f Frame) viewTargets(doc status.Document, now time.Time) []Target {
	switch f.Shown() {
	case SessionPage:
		return f.At(doc, now).sessionTargets(doc, now)
	case Overview:
		return f.At(doc, now).overviewTargets(doc, now)
	case Accounts:
		return f.At(doc, now).accountsTargets(doc, now)
	case Projects:
		return f.At(doc, now).projectsLaying(doc, now).targets()
	case Sessions:
		return f.At(doc, now).sessionsTargets(doc, now)
	case Graphs:
		return f.At(doc, now).graphsTargets()
	case Log:
		return f.logTargets(now)
	}
	return nil
}

func (f Frame) tabTargets() []Target {
	tabs := f.tabsAt()
	targets := make([]Target, 0, len(tabs))
	for _, t := range tabs {
		targets = append(targets, Target{X: t.x, Y: t.y, Width: f.tab(t.view).width(), On: OnTab, Tab: t.view})
	}
	return targets
}

func (f Frame) poolTarget() []Target {
	cells := f.poolNameCells()
	if cells == 0 {
		return nil
	}
	return []Target{{X: pill.width() + poolGap, Y: 0, Width: cells, On: OnPress, Key: "P"}}
}

func (f Frame) keyTargets() []Target {
	y, keys, _ := f.keyLineRow()
	var targets []Target
	for _, k := range keys {
		// No click opens the routing card or quits.
		if k.key.Key == "p" || k.key.Key == "q" {
			continue
		}
		targets = append(targets, Target{X: k.x, Y: y, Width: k.key.words().width(), On: OnKey, Key: k.key.Key})
	}
	return targets
}
