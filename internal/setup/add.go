package setup

import (
	"errors"

	"github.com/leeovery/switchboard/internal/accounts"
	"github.com/leeovery/switchboard/internal/config"
)

// Adding is what the add card gives. Plan "" is none chosen. Pool "" is accounts add's default
// pool, and NewPool takes the place of Pool.
type Adding struct {
	Label   string
	Plan    string
	Pool    string
	NewPool *accounts.NewPool
}

func (s *Setup) CheckAdding(adding Adding) (accounts.Adding, error) {
	plan, err := planChosen(adding.Plan)
	if err != nil {
		return accounts.Adding{}, refusedValue(PlanField, err)
	}
	account := config.NewAccount{Label: adding.Label, Plan: plan, Pool: adding.Pool}
	checked, err := s.Accounts.CheckNew(accounts.Adding{Account: account, NewPool: adding.NewPool})
	if err != nil {
		return accounts.Adding{}, refusedAccount(err)
	}
	if plan == "" {
		return accounts.Adding{}, &Refused{Field: PlanField, Why: PlanUnchosen, err: errors.New(PlanUnchosen)}
	}
	return checked, nil
}

// An unchosen plan passes here and is refused last, so refusals come in the card's field order.
func planChosen(chosen string) (string, error) {
	if chosen == "" {
		return "", nil
	}
	return config.ParsePlan(chosen)
}

// Missing directories are a warning, never a refusal, as one may be made later.
type CheckedPool struct {
	Dirs, Missing []string
}

func (s *Setup) CheckPool(pool accounts.NewPool) (CheckedPool, error) {
	checked, err := s.Accounts.CheckNewPool(pool)
	if err != nil {
		return CheckedPool{}, refusedPool(err)
	}
	return CheckedPool{Dirs: checked.WrittenDirs, Missing: checked.Missing(s.Root)}, nil
}

func refusedPool(err error) error {
	if _, ok := errors.AsType[*accounts.NewPoolError](err); !ok {
		return err
	}
	if wrong, ok := errors.AsType[*config.WrongLabel](err); ok {
		return &Refused{Field: PoolLabelField, Why: wrong.Why, err: err}
	}
	if dir, ok := errors.AsType[*config.DirError](err); ok {
		return &Refused{Field: DirsField, Dir: dir.Dir, Why: dir.Why, err: err}
	}
	if unfenced, ok := errors.AsType[*accounts.UnfencedError](err); ok {
		return &Refused{Field: DirsField, Why: unfenced.Error(), err: err}
	}
	if taken, ok := errors.AsType[*accounts.PoolLabelTakenError](err); ok {
		return &Refused{Field: PoolLabelField, Why: taken.Error(), err: err}
	}
	if errors.Is(err, accounts.ErrNoPoolLabel) {
		return &Refused{Field: PoolLabelField, Why: accounts.ErrNoPoolLabel.Error(), err: err}
	}
	return err
}

func refusedAccount(err error) error {
	if errors.Is(err, config.ErrPoolNotConfigured) {
		return &Refused{Field: PoolField, Why: err.Error(), err: err}
	}
	return refusedLabel(chosenPoolRefused(err))
}

func chosenPoolRefused(err error) error {
	if refused, ok := errors.AsType[*Refused](refusedPool(err)); ok {
		return &Refused{Field: PoolField, Why: refused.Why, err: err}
	}
	return err
}

func refusedLabel(err error) error {
	// A new pool's refused label is already the Refused of Pool.
	if _, ok := errors.AsType[*Refused](err); ok {
		return err
	}
	if wrong, ok := errors.AsType[*config.WrongLabel](err); ok {
		return &Refused{Field: LabelField, Why: wrong.Why, err: err}
	}
	if errors.Is(err, accounts.ErrNoLabel) || errors.Is(err, accounts.ErrLabelTaken) {
		return &Refused{Field: LabelField, Why: err.Error(), err: err}
	}
	return err
}
