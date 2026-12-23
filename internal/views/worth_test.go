package views_test

import (
	"math"
	"testing"

	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/views"
)

func usd(dollars float64) *ledger.Picodollars {
	p := ledger.Picodollars(math.Round(dollars * 1e12))
	return &p
}

func TestAWorthIsSaidToTheCent(t *testing.T) {
	tests := []struct {
		name  string
		worth views.Worth
		want  string
	}{
		{name: "priced", worth: views.Worth{Amount: usd(0.15)}, want: "$0.15"},
		{name: "half a cent, rounded up", worth: views.Worth{Amount: usd(0.005)}, want: "$0.01"},
		{name: "under half a cent", worth: views.Worth{Amount: usd(0.0049)}, want: "<$0.01"},
		{name: "a millionth of a cent", worth: views.Worth{Amount: usd(1e-8)}, want: "<$0.01"},
		{name: "priced at nothing", worth: views.Worth{Amount: usd(0)}, want: "$0.00"},
		{name: "nothing", worth: views.Worth{}, want: "$0.00"},
		{name: "a thousand or more", worth: views.Worth{Amount: usd(1234.5)}, want: "$1234.50"},
		{name: "part unpriced", worth: views.Worth{Amount: usd(17.856), Unpriced: []string{"no_usage"}}, want: "$17.86+"},
		{name: "under half a cent, part unpriced", worth: views.Worth{Amount: usd(0.001), Unpriced: []string{"no_usage"}}, want: "<$0.01+"},
		{name: "wholly unpriced", worth: views.Worth{Unpriced: []string{"claude-opus-9"}}, want: "unpriced"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.worth.Cents(); got != tt.want {
				t.Errorf("Cents() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestAWorthIsSaidToTheCentItsThousandsSetApart(t *testing.T) {
	tests := []struct {
		name  string
		worth views.Worth
		want  string
	}{
		{name: "under a thousand", worth: views.Worth{Amount: usd(412.53)}, want: "$412.53"},
		{name: "a thousand or more", worth: views.Worth{Amount: usd(3257.86)}, want: "$3,257.86"},
		{name: "under half a cent", worth: views.Worth{Amount: usd(0.0049)}, want: "<$0.01"},
		{name: "part unpriced", worth: views.Worth{Amount: usd(1234.5), Unpriced: []string{"no_usage"}}, want: "$1,234.50+"},
		{name: "wholly unpriced", worth: views.Worth{Unpriced: []string{"claude-opus-9"}}, want: "unpriced"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.worth.GroupedCents(); got != tt.want {
				t.Errorf("GroupedCents() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestAWorthIsSaidToTheDollar(t *testing.T) {
	tests := []struct {
		name  string
		worth views.Worth
		want  string
	}{
		{name: "priced", worth: views.Worth{Amount: usd(634.5)}, want: "$635"},
		{name: "a thousand or more", worth: views.Worth{Amount: usd(27479.5)}, want: "$27,480"},
		{name: "part unpriced", worth: views.Worth{Amount: usd(184), Unpriced: []string{"no_usage"}}, want: "$184" + views.PartUnpriced},
		{name: "wholly unpriced", worth: views.Worth{Unpriced: []string{"claude-opus-9"}}, want: "unpriced"},
		{name: "nothing", worth: views.Worth{}, want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.worth.Dollars(); got != tt.want {
				t.Errorf("Dollars() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestAWorthRoundedIsToTheCentUnderAHundredDollars(t *testing.T) {
	tests := []struct {
		name  string
		worth views.Worth
		want  string
	}{
		{name: "under a hundred", worth: views.Worth{Amount: usd(48.2)}, want: "$48.20"},
		{name: "a cent under a hundred", worth: views.Worth{Amount: usd(99.99)}, want: "$99.99"},
		{name: "rounding to a hundred", worth: views.Worth{Amount: usd(99.996)}, want: "$100"},
		{name: "a hundred", worth: views.Worth{Amount: usd(100)}, want: "$100"},
		{name: "a thousand or more", worth: views.Worth{Amount: usd(2388.6)}, want: "$2,389"},
		{name: "part unpriced, under a hundred", worth: views.Worth{Amount: usd(17.856), Unpriced: []string{"no_usage"}}, want: "$17.86+"},
		{name: "wholly unpriced", worth: views.Worth{Unpriced: []string{"claude-opus-9"}}, want: "unpriced"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.worth.Rounded(); got != tt.want {
				t.Errorf("Rounded() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestAPlansPriceAMonthSetsItsThousandsApart(t *testing.T) {
	tests := []struct {
		name string
		plan views.PlanCost
		want string
	}{
		{name: "a plan's", plan: views.PlanCost{Price: usd(200)}, want: "$200/mo"},
		{name: "a thousand or more", plan: views.PlanCost{Price: usd(2000)}, want: "$2,000/mo"},
		{name: "not known", plan: views.PlanCost{}, want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.plan.Monthly(); got != tt.want {
				t.Errorf("Monthly() = %q, want %q", got, tt.want)
			}
		})
	}
	if got := views.PerMonth(*usd(1000)); got != "$1,000/mo" {
		t.Errorf("PerMonth($1,000) = %q, want $1,000/mo", got)
	}
}

func TestAWeeksPeakIsMarkedSoFarWhileItsWeekRuns(t *testing.T) {
	tests := []struct {
		share float64
		open  bool
		want  string
	}{
		{share: 0.6, want: "60%"},
		{share: 1, want: "100%"},
		{share: 0.34, open: true, want: "34%…"},
	}
	for _, tt := range tests {
		if got := views.Peak(tt.share, tt.open); got != tt.want {
			t.Errorf("Peak(%v, %v) = %q, want %q", tt.share, tt.open, got, tt.want)
		}
	}
}
