package views_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/views"
)

func on(date string) time.Time {
	day, err := time.ParseInLocation(time.DateOnly, date, time.Local)
	if err != nil {
		panic(err)
	}
	return day
}

const (
	// $4 of input, $2 of output, $1 of five-minute cache writes and $0.60 of cache
	// reads: $7.60 of Claude Opus 5.5.
	opusUsage = `{"input_tokens":1000000,"output_tokens":100000,"cache_creation_input_tokens":200000,` +
		`"cache_creation":{"ephemeral_5m_input_tokens":200000},"cache_read_input_tokens":3000000}`
	// $4 of Claude Opus 5.5, $2 of Claude Sonnet 5.5, $1 of Claude Haiku 4.5.
	inputUsage = `{"input_tokens":1000000}`
	// $8 of Claude Opus 5.5.
	cacheHourUsage = `{"cache_creation_input_tokens":1000000,"cache_creation":{"ephemeral_1h_input_tokens":1000000}}`
)

type ledgerOf []ledger.Summary

func (l ledgerOf) Days(time.Time) []ledger.Summary { return l }

func (ledgerOf) Today(mark ledger.Mark) ([]ledger.Held, ledger.Mark, bool) { return nil, mark, false }

func daysFrom(first string, given ...ledger.Summary) []ledger.Summary {
	return daysTo(first, now, given...)
}

func daysTo(first string, last time.Time, given ...ledger.Summary) []ledger.Summary {
	var days []ledger.Summary
	for day := on(first); !day.After(last); day = day.AddDate(0, 0, 1) {
		date := day.Format(time.DateOnly)
		summary := ledger.Summary{Version: 2, Day: date}
		for _, s := range given {
			if s.Day == date {
				summary = s
			}
		}
		days = append(days, summary)
	}
	return days
}

func day(date string, accounts ...ledger.AccountDay) ledger.Summary {
	return ledger.Summary{Version: 2, Day: date, Accounts: accounts}
}

func onAt(date, clock string) time.Time {
	t, err := time.ParseInLocation(time.DateOnly+" 15:04", date+" "+clock, time.Local)
	if err != nil {
		panic(err)
	}
	return t
}

func reset(key, date, clock string, before float64) ledger.Reset {
	return ledger.Reset{Window: key, At: onAt(date, clock).UTC(), Before: before}
}

func limit(key, date, clock string) ledger.Limit {
	return ledger.Limit{Window: key, At: onAt(date, clock).UTC()}
}

func account(id string, models ...ledger.ModelDay) ledger.AccountDay {
	return ledger.AccountDay{Account: id, Models: models}
}

func sent(model string, n int, usage string) ledger.ModelDay {
	m := ledger.ModelDay{Model: model, Upstream: n}
	if usage != "" {
		m.Usage = json.RawMessage(usage)
	}
	return m
}

func family(model string) string {
	return strings.Split(strings.TrimPrefix(model, "claude-"), "-")[0]
}

var accounts = config.Accounts{{ID: "work", Plan: "ultra"}, {ID: "side", Plan: "pro"}, {ID: "spare"}}

// Asked from a day before the ledger began, so its first day cuts no period
// short.
func input(days []ledger.Summary) views.HistoryInput {
	return views.HistoryInput{
		Ledger: ledgerOf(days), From: on("2026-01-01"), Now: now, Prices: ledger.Pricing,
		Accounts: accounts, WeekStarts: time.Monday, WeekWindow: "7d", Family: family,
	}
}

func jsonOf(t *testing.T, v any) string {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func overridden(t *testing.T, prices config.Prices) ledger.Table {
	t.Helper()
	table, passed := ledger.Pricing.With(prices)
	if len(passed) > 0 {
		t.Fatalf("the config's prices pass over %q", passed)
	}
	return table
}
