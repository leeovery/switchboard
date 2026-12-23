package capture

import (
	"testing"

	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/quota"
)

func TestTheYearsAskersAddUpToTheirModels(t *testing.T) {
	var unasked []string
	for _, s := range autoWorld().records().days {
		for _, a := range s.Accounts {
			for _, m := range a.Models {
				if m.Askers == nil {
					if len(unasked) == 0 || unasked[len(unasked)-1] != s.Day {
						unasked = append(unasked, s.Day)
					}
					continue
				}
				requests, tokens := 0, quota.Tokens{}
				for _, asked := range m.Askers {
					used := ledger.ModelDay{Usage: asked.Usage}.Tokens()
					requests += asked.Upstream
					tokens.Input, tokens.Output = tokens.Input+used.Input, tokens.Output+used.Output
					tokens.CacheWrite, tokens.CacheRead = tokens.CacheWrite+used.CacheWrite, tokens.CacheRead+used.CacheRead
				}
				if requests != m.Upstream || tokens != m.Tokens() {
					t.Errorf("%s's askers of %s on %s come to %d requests, %+v; want %d, %+v", s.Day, m.Model, a.Account, requests, tokens, m.Upstream, m.Tokens())
				}
			}
		}
	}
	if len(unasked) != 1 || unasked[0] != dateOf(0) {
		t.Errorf("the days that kept no askers are %v, want the oldest, %s, alone", unasked, dateOf(0))
	}
}

func TestTodaysSubagentsReadTheMost(t *testing.T) {
	now := worldsNow().now
	read := make(map[string]int)
	for _, l := range sessionsLines(now) {
		if l.Kind == ledger.KindMessage && l.At.After(dayStart(now, today)) {
			read[l.Class] += tokensOf(l).read
		}
	}
	if read[classSubagent] <= read[classMain] || read[classMain] == 0 {
		t.Errorf("today's subagents read %d tokens and its conversations %d, want the subagents the most", read[classSubagent], read[classMain])
	}
}
