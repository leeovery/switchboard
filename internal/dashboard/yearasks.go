package dashboard

import (
	"slices"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/views"
)

const allUse = "all"

// A version is "" till the last 12 months are read, as a kept one is checked
// against the versions they used.
func yearShownOf(ask views.YearAsk, accounts config.Accounts, read bool) string {
	switch {
	case ask.Account != "":
		return accountLabel(accounts, ask.Account)
	case read:
		return versionShown(ask.Version)
	}
	return ""
}

func versionShown(version string) string {
	return prose.Clean(version)
}

func accountLabel(accounts config.Accounts, id string) string {
	var label string
	if i := slices.IndexFunc(accounts, func(a config.Account) bool { return a.ID == id }); i >= 0 {
		label = accounts[i].Label
	}
	return labelled(label, id)
}

func cycledAsk(ask views.YearAsk, page views.YearPage) (views.YearAsk, bool) {
	choices := yearChoices(page)
	next := choices[(slices.Index(choices, ask)+1)%len(choices)]
	return next, next != ask
}

func yearChoices(page views.YearPage) []views.YearAsk {
	choices := []views.YearAsk{{}}
	for _, v := range page.Versions {
		choices = append(choices, views.YearAsk{Version: v})
	}
	for _, a := range page.Accounts {
		choices = append(choices, views.YearAsk{Account: a})
	}
	return choices
}

func movedAsk(ask views.YearAsk, accounts config.Accounts, by int) (views.YearAsk, bool) {
	ids := accounts.IDs()
	i := slices.Index(ids, ask.Account)
	if i < 0 || len(ids) < 2 {
		return ask, false
	}
	ask.Account = ids[round(i+by, len(ids))]
	return ask, true
}
