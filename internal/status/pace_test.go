package status_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/pace"
	"github.com/leeovery/switchboard/internal/status"
)

// The largest account is eight Pro weeks, so every share is an eighth.
func pacedReading() pace.Reading {
	return pace.Reading{
		At: time.Date(2026, 12, 29, 9, 0, 40, 0, time.UTC), Capacity: pace.Capacity{Rate: 2, Largest: 8}, Used: 4, Recent: 3, ProWeek: 500,
		Sessions: []pace.SessionUse{
			{
				ID: "s1", Name: "api-build", Dollars: 1000, Used: 2, Kind: pace.SessionLongRunning, ComeTo: 1, Main: 1.5,
				Subagents: []pace.SubagentUse{{ID: "a1", Dollars: 250, Used: 0.5}},
			},
			{ID: "s2", Dollars: 750, Used: 1.5, Kind: pace.SessionNew, Main: 1.5},
			{ID: "s4", Dollars: 250, Used: 0.5, Kind: pace.SessionLongRunning, Lighter: true, Main: 0.5},
			{ID: "s3", Kind: pace.SessionSmall},
		},
	}
}

func TestAPaceIsInSharesOfTheLargestAccount(t *testing.T) {
	tests := []struct {
		name  string
		of    func(r *pace.Reading)
		until time.Time
		want  string
	}{
		{
			name:  "judged",
			until: time.Date(2026, 12, 31, 1, 0, 0, 0, time.UTC),
			want: `{"from":"2026-12-29T08:00:00Z","to":"2026-12-29T09:00:00Z","used":0.5,"recent":0.375,"can_take":0.25,"until":"2026-12-31T01:00:00Z","percent_worth":40,"sessions":[` +
				`{"id":"s1","name":"api-build","used":0.25,"worth":1000,"come_to":0.125,"main":0.1875,"subagents":[{"id":"a1","used":0.0625,"worth":250}]},` +
				`{"id":"s2","used":0.1875,"worth":750,"untold":"new","main":0.1875},` +
				`{"id":"s4","used":0.0625,"worth":250,"untold":"lighter","main":0.0625},` +
				`{"id":"s3","used":0,"worth":0,"untold":"small","main":0}]}`,
		},
		{
			name: "too little used to measure by, the dollars still given",
			of: func(r *pace.Reading) {
				*r = pace.Reading{At: r.At, Capacity: r.Capacity, Sessions: []pace.SessionUse{{ID: "s1", Dollars: 3}}}
			},
			want: `{"from":"2026-12-29T08:00:00Z","to":"2026-12-29T09:00:00Z","unknown":"too little use","used":0,"can_take":0.25,"sessions":[{"id":"s1","used":0,"worth":3,"main":0}]}`,
		},
		{
			name: "nothing judged yet",
			of:   func(r *pace.Reading) { *r = pace.Reading{} },
			want: `{"unknown":"starting","used":0,"can_take":0,"sessions":[]}`,
		},
		{
			name: "no account's size known",
			of:   func(r *pace.Reading) { *r = pace.Reading{At: r.At, Used: 1, Recent: 1, ProWeek: 500} },
			want: `{"from":"2026-12-29T08:00:00Z","to":"2026-12-29T09:00:00Z","used":0,"recent":0,"can_take":0,"sessions":[]}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := pacedReading()
			if tt.of != nil {
				tt.of(&r)
			}
			got, err := json.Marshal(status.PaceOf(r, tt.until))
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tt.want {
				t.Errorf("PaceOf() is\n%s\nwant\n%s", got, tt.want)
			}
		})
	}
}

func TestAPaceToldIsInSharesOfTheLargestAccount(t *testing.T) {
	got := status.PaceToldOf(pace.Telling{
		Advice: pace.AdviceRoom, Capacity: pace.Capacity{Rate: 2, Largest: 8}, PoolUsed: 4, Used: 1, ComeTo: 0.5, Rank: 2, LongRunning: 3, Subagents: 3, Lowest: 0.25, Highest: 0.75,
	})
	want := status.PaceTold{Advice: pace.AdviceRoom, PoolUsed: 0.5, CanTake: 0.25, Used: 0.125, ComeTo: 0.0625, Rank: 2, LongRunning: 3, Subagents: 3, Lowest: 0.03125, Highest: 0.09375}
	if got != want {
		t.Errorf("PaceToldOf() = %+v, want %+v", got, want)
	}
}
