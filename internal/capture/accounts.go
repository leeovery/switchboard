package capture

import (
	"slices"

	"github.com/leeovery/switchboard/internal/config"
)

var tenAccounts = config.Accounts{
	{ID: "work", Label: "work", Reserve: 0.05, Plan: config.PlanUltra},
	{ID: "personal", Label: "personal", Primary: true, Plan: config.PlanUltra},
	{ID: "side", Label: "side", Plan: config.PlanUltra},
	{ID: "client", Label: "client", Plan: config.PlanUltra},
	{ID: "spare", Label: "spare", Plan: config.PlanMax},
	{ID: "lab", Label: "lab", Plan: config.PlanUltra},
	{ID: "team", Label: "team", Plan: config.PlanUltra},
	{ID: "extra", Label: "extra", Plan: config.PlanMax},
	{ID: "ops", Label: "ops", Plan: config.PlanMax},
	{ID: "studio", Label: "studio", Plan: config.PlanUltra},
}

// Where none is marked, the first is primary, as the config makes it.
func firstAccounts(n int) config.Accounts {
	accounts := slices.Clone(tenAccounts[:n])
	if !slices.ContainsFunc(accounts, func(a config.Account) bool { return a.Primary }) {
		accounts[0].Primary = true
	}
	return accounts
}
