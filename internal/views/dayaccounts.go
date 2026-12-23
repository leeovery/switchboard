package views

import (
	"maps"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/status"
)

type DayAccounts struct {
	Date string
	// An account that served no request is left out unless its day was eventful,
	// so idle accounts don't crowd the table.
	Accounts []DayAccount
}

type DayAccount struct {
	// "" for the requests no account answered.
	Account string
	status.AccountName
	// Quota checks and token counts aren't requests, and make no model.
	Models                      []DayModel
	Sessions, MovedOn, MovedOff int
	Limits, WeeksReset          []WindowAt
	Highest                     []WindowUse
}

// Model is "" if the requests' bodies couldn't be read, and Geo "" if they
// asked for none.
type DayModel struct {
	Model, Geo                 string
	Requests, Tokens, Sessions int
	Worth
}

type WindowAt struct {
	Window string
	At     time.Time
}

type WindowUse struct {
	Window string
	Use    float64
}

func (a DayAccount) Noted() bool {
	return a.Account != "" && (a.Sessions > 0 || a.MovedOn > 0 || a.MovedOff > 0 || len(a.Limits) > 0 || len(a.WeeksReset) > 0 || len(a.Highest) > 0)
}

func DayAccountsOf(days []Day, n status.Namer) []DayAccounts {
	var shown []DayAccounts
	for _, d := range days {
		day := DayAccounts{Date: d.Day}
		for _, a := range d.Accounts {
			if account := dayAccountOf(a, n); len(account.Models) > 0 || eventful(account) {
				day.Accounts = append(day.Accounts, account)
			}
		}
		if slices.ContainsFunc(day.Accounts, func(a DayAccount) bool { return len(a.Models) > 0 || a.Noted() }) {
			shown = append(shown, day)
		}
	}
	return shown
}

func dayAccountOf(a ledger.PricedAccount, n status.Namer) DayAccount {
	account := DayAccount{Account: a.Account, AccountName: namedOf(n, a.Account), Sessions: a.Sessions, MovedOn: a.MovedOn, MovedOff: a.MovedOff}
	for _, m := range a.Models {
		if !used(m.ModelDay) {
			continue
		}
		tokens := m.Tokens()
		model := DayModel{Model: m.Model, Geo: m.InferenceGeo, Requests: m.Requests(), Sessions: m.Sessions,
			Tokens: tokens.Input + tokens.CacheRead + tokens.CacheWrite + tokens.Output}
		model.addModel(m)
		account.Models = append(account.Models, model)
	}
	for _, l := range a.Limits {
		account.Limits = append(account.Limits, WindowAt{Window: l.Window, At: l.At})
	}
	for _, r := range a.Resets {
		if quota.WeekLong(r.Window) {
			account.WeeksReset = append(account.WeeksReset, WindowAt{Window: r.Window, At: r.At})
		}
	}
	for _, key := range slices.SortedFunc(maps.Keys(a.Highest), status.CompareWindows(claude.Policy())) {
		account.Highest = append(account.Highest, WindowUse{Window: key, Use: a.Highest[key]})
	}
	return account
}

func eventful(a DayAccount) bool {
	return len(a.Limits) > 0 || len(a.WeeksReset) > 0
}
