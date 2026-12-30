package views_test

import (
	"testing"

	"github.com/leeovery/switchboard/internal/pace"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

func TestPaceLineTellsASessionWhatItUsedAndWhatToComeTo(t *testing.T) {
	const used = "Switchboard: the pool is being used at 2.71% of an account an hour, and can take 2.22%. This session used 0.95 in the last hour"
	const pooled = used + ": "
	tests := []struct {
		name string
		of   func(p *status.PaceTold)
		want string
	}{
		{
			name: "too fast, with subagents",
			want: pooled + "ease to about 0.78. Its subagents used 0.11 to 0.17 each. For each one's use: `switchboard pace --session 0b5c6f2e`. What to do: `switchboard agent`.",
		},
		{
			name: "too fast, with one subagent",
			of:   func(p *status.PaceTold) { p.Subagents, p.Lowest = 1, p.Highest },
			want: pooled + "ease to about 0.78. Its subagent used 0.17. For each one's use: `switchboard pace --session 0b5c6f2e`. What to do: `switchboard agent`.",
		},
		{
			name: "too fast, its subagents' uses reading alike",
			of:   func(p *status.PaceTold) { p.Lowest = 0.00168 },
			want: pooled + "ease to about 0.78. Its subagents used 0.17 each. For each one's use: `switchboard pace --session 0b5c6f2e`. What to do: `switchboard agent`.",
		},
		{
			name: "too fast, with no subagents",
			of:   func(p *status.PaceTold) { p.Subagents, p.Lowest, p.Highest = 0, 0, 0 },
			want: pooled + "ease to about 0.78. What to do: `switchboard agent`.",
		},
		{
			name: "too fast, the only long-running session",
			of:   func(p *status.PaceTold) { p.Subagents, p.Rank, p.LongRunning = 0, 1, 1 },
			want: pooled + "ease to about 0.78. What to do: `switchboard agent`.",
		},
		{
			name: "too fast, using the most",
			of:   func(p *status.PaceTold) { p.Subagents, p.Rank, p.LongRunning = 0, 1, 3 },
			want: used + ", the most of 3 long-running sessions: ease to about 0.78. What to do: `switchboard agent`.",
		},
		{
			name: "too fast, using the second most",
			of:   func(p *status.PaceTold) { p.Subagents, p.Rank, p.LongRunning = 0, 2, 3 },
			want: used + ", the second most of 3 long-running sessions: ease to about 0.78. What to do: `switchboard agent`.",
		},
		{
			name: "too fast by less than a tenth of a percent",
			of: func(p *status.PaceTold) {
				*p = status.PaceTold{Advice: pace.AdviceEase, PoolUsed: 0.0102, CanTake: 0.0096, Used: 0.0075, ComeTo: 0.0069}
			},
			want: "Switchboard: the pool is being used at 1.02% of an account an hour, and can take 0.96%. This session used 0.75 in the last hour: " +
				"ease to about 0.69. What to do: `switchboard agent`.",
		},
		{
			name: "with room for more",
			of: func(p *status.PaceTold) {
				*p = status.PaceTold{Advice: pace.AdviceRoom, PoolUsed: 0.017, CanTake: 0.02, Used: 0.0075, ComeTo: 0.0088, Rank: 1, LongRunning: 3}
			},
			want: "Switchboard: the pool is being used at 1.70% of an account an hour, and can take 2.00%. This session used 0.75 in the last hour: " +
				"there's room to go up to about 0.88. What to do: `switchboard agent`.",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			told := status.PaceTold{Advice: pace.AdviceEase, PoolUsed: 0.02713, CanTake: 0.0222, Used: 0.0095, ComeTo: 0.00778, Subagents: 6, Lowest: 0.0011, Highest: 0.0017}
			if tt.of != nil {
				tt.of(&told)
			}
			if got := views.PaceLine(told, "0b5c6f2e-7d41-4a3b-9c8e-1f2a3b4c5d6e"); got != tt.want {
				t.Errorf("PaceLine() is\n%s\nwant\n%s", got, tt.want)
			}
		})
	}
}
