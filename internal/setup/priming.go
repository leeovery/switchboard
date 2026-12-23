package setup

import (
	"slices"

	"github.com/leeovery/switchboard/internal/config"
)

// A zero Day is priming off.
type Primed struct {
	Day     config.Day
	Skipped bool
}

func (s *Setup) Priming() (Primed, error) {
	draft, err := config.Edit(s.Accounts.ConfigPath, s.Accounts.HomeDir)
	if err != nil || draft.Config() == nil {
		return Primed{}, err
	}
	cfg := draft.Config()
	plans := make([]string, len(cfg.Accounts))
	for i, a := range cfg.Accounts {
		plans[i] = a.Plan
	}
	return Primed{Day: cfg.Prime.Day, Skipped: SkipsPriming(plans)}, nil
}

// A verified Ultra account has no 5-hour window to start. An unverified one keeps a window for
// a while, and still isn't offered priming.
func SkipsPriming(plans []string) bool {
	return len(plans) > 0 && !slices.ContainsFunc(plans, func(plan string) bool { return plan != config.PlanUltra })
}

func (r Review) SkipsPriming() bool {
	plans := make([]string, len(r.Accounts))
	for i, a := range r.Accounts {
		plans[i] = a.Plan
	}
	return SkipsPriming(plans)
}

// SetDay turns priming off for "". It never makes the config file.
func (s *Setup) SetDay(day string) (config.Day, error) {
	parsed, err := config.ParseDay(day)
	if err != nil {
		return config.Day{}, err
	}
	draft, err := config.Edit(s.Accounts.ConfigPath, s.Accounts.HomeDir)
	if err != nil {
		return config.Day{}, err
	}
	cfg := draft.Config()
	switch {
	case cfg == nil && parsed == config.Day{}:
		return parsed, nil
	case cfg == nil:
		return config.Day{}, errNoAccount
	case cfg.Prime.Day == parsed:
		return parsed, nil
	}
	if err := draft.SetPrimeDay(day); err != nil {
		return config.Day{}, err
	}
	if err := draft.Save(); err != nil {
		return config.Day{}, err
	}
	s.wrote()
	logger.Info("set the priming day", "day", day)
	return parsed, nil
}
