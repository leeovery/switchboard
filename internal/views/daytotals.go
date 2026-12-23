package views

import (
	"time"

	"github.com/leeovery/switchboard/internal/ledger"
)

type DayTotals struct {
	Date                       string
	Requests, Sessions, Limits int
	Worth
}

type LedgerDates interface {
	// DaysOn gives the summaries of the dates given, oldest first, each once,
	// with none for a date before the ledger's first day or after today.
	DaysOn(dates []string) []ledger.Summary
}

func TotalsOn(days LedgerDates, dates []string, now time.Time, prices ledger.Table) []DayTotals {
	if len(dates) == 0 {
		return nil
	}
	today, v := Today(now).Date, versions{table: prices}
	var totals []DayTotals
	for _, s := range days.DaysOn(dates) {
		// With no account configured, every account's totals are the only ones.
		all := accountTotalsOf(nil, []Day{{Priced: prices.Priced(s, today)}}, nil, nil, v).Accounts[0]
		totals = append(totals, DayTotals{Date: s.Day, Requests: all.Requests, Sessions: all.Sessions, Limits: all.LimitCount(), Worth: all.Worth})
	}
	return totals
}
