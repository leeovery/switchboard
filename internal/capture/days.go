package capture

import (
	"cmp"
	"encoding/json"
	"fmt"
	"math"
	"slices"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/ledger"
)

// Every request in the worlds is a share of sampleWeek, work's tokens this week,
// so its worth at the frames' prices follows its tokens.
var sampleWeek = struct {
	input, output, written, read float64
	worth                        float64
}{1.2e6, 0.8e6, 11.0e6, 178e6, 183.75}

func (y year) summaries(h history, accounts config.Accounts) []ledger.Summary {
	caps := ledger.CapsOf(accounts, claude.SharedWindows())
	none := func(func(ledger.Line) bool) {}
	days := make([]ledger.Summary, 0, today)
	for d := range today {
		date := dateOf(d)
		s, err := ledger.Summarise(date, none, h.Between, nil, caps, dayStart(y.now, d+1))
		if err != nil {
			panic(fmt.Sprintf("summarise %s: %v", date, err))
		}
		for _, a := range accounts {
			if use := y.days[a.ID][d]; use.requests > 0 || use.movedOn > 0 {
				s.Lines += use.requests
				s.Accounts = withUse(s.Accounts, a.ID, use, d)
			}
		}
		days = append(days, s)
	}
	return days
}

func withUse(days []ledger.AccountDay, id string, use accountDay, d int) []ledger.AccountDay {
	i, found := slices.BinarySearchFunc(days, id, func(a ledger.AccountDay, id string) int { return cmp.Compare(a.Account, id) })
	if !found {
		days = slices.Insert(days, i, ledger.AccountDay{Account: id})
	}
	day := &days[i]
	day.Sessions, day.SessionIDs = len(use.sessions), slices.Clone(use.sessions)
	day.MovedOn, day.MovedOff = use.movedOn, use.movedOff
	day.Models = modelsOf(use, d)
	return days
}

func modelsOf(use accountDay, d int) []ledger.ModelDay {
	versions := ids(use.versions)
	counts := apportion(use.requests, weightsOf(indexes(len(versions)), func(i int) float64 { return use.versions[versions[i]] }))
	most := slices.Index(counts, slices.Max(counts))
	worths := make([]float64, len(versions))
	for i, v := range versions {
		worths[i] = use.worth * use.versions[v]
	}
	for i, n := range counts {
		if n == 0 {
			worths[most] += worths[i]
		}
	}
	var models []ledger.ModelDay
	for i, v := range versions {
		if counts[i] > 0 {
			of := slices.Clone(use.sessions[:min(len(use.sessions), counts[i])])
			models = append(models, ledger.ModelDay{Model: v, Upstream: counts[i], Hours: hoursOf(counts[i], d), Sessions: len(of), SessionIDs: of,
				Usage: usageWorth(worths[i])})
		}
	}
	slices.SortFunc(models, func(a, b ledger.ModelDay) int { return cmp.Compare(a.Model, b.Model) })
	return models
}

// The weights of a day's requests by local hour, as the design's WHEN YOU WORK
// was drawn.
var (
	weekdayHours = [24]float64{8: 6, 9: 80, 10: 80, 11: 80, 12: 40, 13: 80, 14: 80, 15: 80, 16: 80, 17: 80, 18: 40,
		19: 18, 20: 18, 21: 18, 22: 18, 23: 6}
	weekendHours = [24]float64{10: 22, 11: 22, 12: 22, 13: 22, 14: 22, 15: 22, 16: 22, 17: 6, 18: 6, 19: 6, 20: 6}
)

// hoursOf varies each weight by a draw from the date and hour, the same every
// run. Day 0 of the year is a Monday.
func hoursOf(n, d int) *[24]int {
	weights := weekdayHours
	if d%7 >= 5 {
		weights = weekendHours
	}
	for h := range weights {
		weights[h] *= 0.55 + 0.9*float64(drawn(fmt.Appendf(nil, "%s/%02d", dateOf(d), h)))/math.MaxUint64
	}
	var hours [24]int
	copy(hours[:], apportion(n, weights[:]))
	return &hours
}

func indexes(n int) []int {
	held := make([]int, n)
	for i := range held {
		held[i] = i
	}
	return held
}

func usageWorth(dollars float64) json.RawMessage {
	share := dollars / sampleWeek.worth
	written := int64(math.Round(sampleWeek.written * share))
	usage, _ := json.Marshal(map[string]any{
		"input_tokens":                int64(math.Round(sampleWeek.input * share)),
		"output_tokens":               int64(math.Round(sampleWeek.output * share)),
		"cache_creation_input_tokens": written,
		"cache_creation":              map[string]int64{"ephemeral_5m_input_tokens": written},
		"cache_read_input_tokens":     int64(math.Round(sampleWeek.read * share)),
	})
	return usage
}
