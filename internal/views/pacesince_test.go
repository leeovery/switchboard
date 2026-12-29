package views_test

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/readings"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

// A Max week is 5 Pro weeks and an Ultra week 10, so its rises count half.
func TestPaceSinceCountsEachAccountsRisesByItsPlan(t *testing.T) {
	to := time.Date(2026, 10, 7, 12, 0, 0, 0, time.UTC)
	from := to.Add(-4 * time.Hour)
	reset := to.Add(2 * time.Hour)
	week := func(account string, at time.Time, used float64, reset time.Time) readings.Reading {
		return readings.Reading{At: at, Account: account, Key: "7d", Utilization: used, ResetsAt: reset}
	}
	read := []readings.Reading{
		week("work", from.Add(-time.Hour), 0.2, reset), week("side", from.Add(-time.Hour), 0.9, from.Add(time.Hour)),
		// side's week resets part-way, so rises 2 points before it and 8 after.
		week("side", from.Add(30*time.Minute), 0.92, from.Add(time.Hour)), week("work", from.Add(2*time.Hour), 0.3, reset),
		{At: from.Add(2 * time.Hour), Account: "work", Key: "5h", Utilization: 0.9, ResetsAt: reset}, week("side", from.Add(3*time.Hour), 0.08, reset.AddDate(0, 0, 7)),
	}
	// $20 a million tokens out.
	line := ledger.Held{
		At: from.Add(time.Hour), Kind: ledger.KindMessage, Session: "0b5c6f2e", Model: "claude-opus-5-5", Status: 200, Attempts: 1,
		Usage: json.RawMessage(fmt.Sprintf(`{"output_tokens":%d}`, 30*50_000)),
	}

	got := views.PoolPaceOf(views.PoolRead{}.PaceSince(status.Pace{Unknown: status.PaceTooLittleUse}, views.PaceSpan{
		From: from, To: to, Lines: slices.Values([]ledger.Held{line}), Readings: historyOf(read),
		Accounts: config.Accounts{{ID: "work", Plan: "ultra"}, {ID: "side", Plan: "max"}}, Prices: ledger.Pricing,
	}))

	// 10 points of an Ultra week and 10 of a Max one are 15 of the Ultra, over 4 hours.
	if got.Used == nil || !near(*got.Used, 0.15/4) || !near(got.PercentWorth, 2) {
		t.Errorf("PaceSince() = %+v, want 15 points over 4 hours, worth $2 each", got)
	}
}

// work spent $16 in the pool over 4 hours and rose 16 points, and the router has a point at $2. Where
// some of its rises, or the pool's dollars, belong elsewhere, $16 is 8 points by the router's.
func TestPaceSinceGoesByTheRoutersWorthWhereAnAccountLeftOrJoined(t *testing.T) {
	to := time.Date(2026, 10, 7, 12, 0, 0, 0, time.UTC)
	from := to.Add(-4 * time.Hour)
	line := func(account, pool string, dollars int) ledger.Held {
		return ledger.Held{
			At: from.Add(time.Hour), Kind: ledger.KindMessage, Session: "0b5c6f2e", Model: "claude-opus-5-5", Status: 200, Attempts: 1,
			Account: account, Pool: pool, Usage: json.RawMessage(fmt.Sprintf(`{"output_tokens":%d}`, dollars*50_000)),
		}
	}
	check := line("work", "q7mt", 0)
	check.Kind = ledger.KindCheck
	tests := []struct {
		name  string
		lines []ledger.Held
		want  float64
	}{
		{name: "every request where its account is now", lines: []ledger.Held{line("work", "b2n8", 16), line("side", "q7mt", 5)}, want: 0.04},
		{name: "only a quota check elsewhere", lines: []ledger.Held{line("work", "b2n8", 16), check}, want: 0.04},
		{name: "one the router answered itself", lines: []ledger.Held{line("work", "b2n8", 16), line("", "b2n8", 0)}, want: 0.04},
		{name: "an account that joined part-way", lines: []ledger.Held{line("work", "q7mt", 32), line("work", "b2n8", 16)}, want: 0.02},
		{name: "an account that left", lines: []ledger.Held{line("side", "b2n8", 10), line("work", "b2n8", 6)}, want: 0.02},
		{name: "an account since removed", lines: []ledger.Held{line("spare", "b2n8", 10), line("work", "b2n8", 6)}, want: 0.02},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			accounts := config.Accounts{{ID: "work", Pool: "b2n8"}, {ID: "side", Pool: "q7mt"}}
			read := views.PoolRead{ID: "b2n8", First: "b2n8", PoolOf: func(account string) (string, bool) {
				if account == "side" {
					return "q7mt", true
				}
				// The record keeps a removed account's last pool.
				return "b2n8", true
			}}
			week := func(at time.Time, used float64) readings.Reading {
				return readings.Reading{At: at, Account: "work", Key: "7d", Utilization: used, ResetsAt: to.Add(time.Hour)}
			}

			got := views.PoolPaceOf(read.PaceSince(status.Pace{PercentWorth: 2}, views.PaceSpan{
				From: from, To: to, Lines: slices.Values(tt.lines), Accounts: accounts, Prices: ledger.Pricing,
				Readings: historyOf{week(from.Add(-time.Hour), 0.2), week(from.Add(2*time.Hour), 0.36)},
			}))

			if got.Used == nil || !near(*got.Used, tt.want) {
				t.Errorf("PaceSince() = %+v, want %v an hour used", got, tt.want)
			}
		})
	}
}
