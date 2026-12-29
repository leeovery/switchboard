package forecast

import (
	"fmt"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/quota"
)

func poolOf(accounts ...Account) Pool {
	return Pool{Now: now, Policy: policy, Accounts: accounts, Held: holding(0)}
}

func TestThePaceAPoolCanTakeIsTheMostThatLastsToEveryTopUp(t *testing.T) {
	tests := []struct {
		name string
		pool Pool
		want float64
		// Zero if no room comes back within the play.
		wantUntil time.Duration
	}{
		{
			name: "the next top-up the tight one",
			pool: poolOf(
				account("work", week(0.04, hours(144.6))),
				account("personal", week(0.66, hours(101.6))),
				account("spare", week(0.04, hours(133.6))),
			),
			want: 2.26 / 101.6, wantUntil: hours(101.6),
		},
		{
			name: "a later top-up the tight one, counting what comes back before it",
			pool: poolOf(account("work", week(0.99, 10*time.Hour)), account("personal", week(0.2, 120*time.Hour))),
			want: 1.81 / 120, wantUntil: 120 * time.Hour,
		},
		{
			name: "a later top-up the tight one, room lost at the reset before it",
			pool: poolOf(account("work", week(0, 10*time.Hour)), account("personal", week(0.9, 100*time.Hour))),
			want: 1.1 / 90, wantUntil: 100 * time.Hour,
		},
		{
			name: "accounts of different sizes",
			pool: poolOf(account("work", week(0.5, 100*time.Hour), sized(ultra)), account("personal", week(0, 100*time.Hour))),
			want: 6.0 / 100, wantUntil: 100 * time.Hour,
		},
		{
			name: "one account",
			pool: poolOf(account("work", week(0.04, 96*time.Hour))),
			want: 0.96 / 96, wantUntil: 96 * time.Hour,
		},
		{
			name: "a cap",
			pool: poolOf(account("work", week(0.04, 100*time.Hour), reserved(0.2))),
			want: 0.76 / 100, wantUntil: 100 * time.Hour,
		},
		{
			name: "an account whose reset brings back no room under its cap",
			pool: poolOf(account("work", week(0.5, 100*time.Hour)), account("personal", week(0, 60*time.Hour), reserved(1))),
			want: 0.5 / 100, wantUntil: 100 * time.Hour,
		},
		{
			name: "an account refused for good",
			pool: poolOf(account("work", week(0, 50*time.Hour), refused), account("personal", week(0.5, 100*time.Hour))),
			want: 0.5 / 100, wantUntil: 100 * time.Hour,
		},
		{
			name: "an account refused for now, the top-up when it takes requests again",
			pool: poolOf(account("work", week(0, 160*time.Hour), barredUntil(40*time.Hour)), account("personal", week(0.8, 150*time.Hour))),
			want: 0.2 / 40, wantUntil: 40 * time.Hour,
		},
		{
			name: "an account that resets while refused, the top-up when it takes requests again",
			pool: poolOf(account("work", week(1, 30*time.Hour), barredUntil(40*time.Hour)), account("personal", week(0.8, 150*time.Hour))),
			want: 0.2 / 40, wantUntil: 40 * time.Hour,
		},
		{
			name: "an account that resets between the pool running out and taking requests again",
			pool: poolOf(account("work", week(1, 39*time.Hour+59*time.Minute), barredUntil(40*time.Hour+5*time.Minute)), account("personal", week(0.8, 150*time.Hour))),
			want: 0.2 / 40, wantUntil: 40*time.Hour + 5*time.Minute,
		},
		{
			name: "an account spent as its refusal lifts, the top-up its reset",
			pool: poolOf(account("work", week(1, 40*time.Hour), barredUntil(20*time.Hour)), account("personal", week(0.8, 150*time.Hour))),
			want: 0.2 / 40, wantUntil: 40 * time.Hour,
		},
		{
			name: "nothing coming back within the play",
			pool: poolOf(account("work", week(0, time.Hour))),
			want: 1.0 / 167,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, until, ok := Steady(tt.pool)

			// A step off the hours to the top-up, on top of the search's own.
			within := (steadyWithin + playStep.Hours()/40) * tt.want
			if !ok || math.Abs(got-tt.want) > within {
				t.Errorf("Steady() = %v, %t, want %v, within %v", got, ok, tt.want, within)
			}
			var want time.Time
			if tt.wantUntil > 0 {
				want = now.Add(tt.wantUntil)
			}
			if !until.Equal(want) {
				t.Errorf("Steady() lasts until %v, want %v", until, want)
			}
		})
	}
}

// personal's first week resets at 50 hours, and what it hasn't used then is lost.
// The two weeks after it, less what work spent before it, last the 118 hours left.
func TestAPaceCountsUseHeldWhereItIsScaledDownToThePace(t *testing.T) {
	tests := []struct {
		name string
		fast float64
		held float64
		want float64
	}{
		{name: "none held", fast: 0.01, held: 0, want: 2.0 / 118},
		{name: "less held on work than the pace", fast: 0.01, held: 1, want: 1.5 / 118},
		{name: "more held on work than the pace, all of it there", fast: 0.05, held: 1, want: 2.0 / 168},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := poolOf(account("work", week(0, pastThePlay), fast(tt.fast)), account("personal", week(0, 50*time.Hour)))
			p.Held = holding(tt.held)

			got, _, ok := Steady(p)

			if !ok || math.Abs(got-tt.want) > 2*steadyWithin*tt.want {
				t.Errorf("Steady() = %v, %t, want about %v", got, ok, tt.want)
			}
		})
	}
}

func TestThePaceAPoolCanTakeIsTheSameHoweverFastItsDay(t *testing.T) {
	p := ownersPool()
	accounts := slices.Clone(p.Accounts)
	busier := p
	busier.Day *= 10

	rate, until, _ := Steady(p)
	busierRate, busierUntil, _ := Steady(busier)

	if rate != busierRate || !until.Equal(busierUntil) {
		t.Errorf("Steady() = %v until %v, at ten times the day's rate %v until %v, want the same", rate, until, busierRate, busierUntil)
	}
	if !slices.Equal(p.Accounts, accounts) {
		t.Errorf("Steady() left the pool's accounts %+v, want %+v", p.Accounts, accounts)
	}
}

func TestAPoolLastsAtThePaceItCanTakeAndNotJustAboveIt(t *testing.T) {
	pools := map[string]Pool{"the owner's": ownersPool(), "4 accounts": benchPool(4), "10 accounts": benchPool(10)}
	for name, p := range pools {
		t.Run(name, func(t *testing.T) {
			rate, _, ok := Steady(p)
			if !ok {
				t.Fatal("Steady() found nothing to play")
			}
			if out := playSteady(p, rate).ranOut; !out.IsZero() {
				t.Errorf("at %v, the pool runs out at %v, want it to last", rate, out)
			}
			if above := rate * (1 + steadyWithin); playSteady(p, above).ranOut.IsZero() {
				t.Errorf("at %v, just above %v, the pool lasts, want it to run out", above, rate)
			}
		})
	}
}

func TestAPoolWithNoRoomNowHasNoPace(t *testing.T) {
	tests := []struct {
		name     string
		accounts []Account
		// Zero if room never comes back.
		until time.Time
	}{
		{name: "no accounts"},
		{name: "every account refused for good", accounts: []Account{account("work", week(0, quota.Day), refused)}},
		{
			name:     "every account out, till the first resets",
			accounts: []Account{account("work", week(1, 2*quota.Day)), account("personal", week(1, quota.Day))}, until: now.Add(quota.Day),
		},
		{
			name:     "none taking requests yet, till the first does",
			accounts: []Account{account("work", week(0, quota.Day), barredUntil(time.Hour))}, until: now.Add(time.Hour),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if rate, until, ok := Steady(poolOf(tt.accounts...)); ok || rate != 0 || !until.Equal(tt.until) {
				t.Errorf("Steady() = %v, %v, %t, want nothing until %v", rate, until, ok, tt.until)
			}
		})
	}
}

func BenchmarkSteady(b *testing.B) {
	for _, n := range []int{4, 10} {
		b.Run(fmt.Sprintf("%d accounts", n), func(b *testing.B) {
			p := benchPool(n)
			b.ReportAllocs()
			for b.Loop() {
				Steady(p)
			}
		})
	}
}
