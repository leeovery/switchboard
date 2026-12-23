package setup

import (
	"cmp"
	"errors"
	"slices"
	"strings"

	"github.com/leeovery/switchboard/internal/accounts"
	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/prose"
)

type Field int

const (
	// NoField is a refusal of no one value, as of a removal.
	NoField Field = iota
	LabelField
	PlanField
	PoolField
	PrimaryField
	ReserveField
	TokenField
	PoolLabelField
	DirsField
)

// Edit is a change to an account: a nil field is left as it is. NewPool takes the place of Pool.
type Edit struct {
	Label   *string
	Plan    *string
	Pool    *string
	NewPool *accounts.NewPool
	Primary bool
	// Reserve is a percentage or "none".
	Reserve *string
}

const reserveNone = "none"

func (r Reviewed) ReserveTyped() string {
	if r.Reserve == 0 {
		return reserveNone
	}
	return prose.PercentSet(r.Reserve)
}

// ReserveChange returns nil if typed leaves the reserve as it is.
func (r Reviewed) ReserveChange(typed string) *string {
	if typed == r.ReserveTyped() || r.Reserve == 0 && noReserve(typed) {
		return nil
	}
	return &typed
}

func noReserve(typed string) bool {
	typed = strings.TrimSpace(typed)
	return typed == "" || strings.EqualFold(typed, reserveNone)
}

func (r Reviewed) PlanChosen() string {
	return cmp.Or(r.Plan, config.PlanNone)
}

func (r Reviewed) PlanChoices() []string {
	if r.Plan == "" {
		return config.PlanChoices()
	}
	return AddPlans()
}

// Every account setup adds is a subscription's, on a plan (the owner's call, 11 November 2026).
func AddPlans() []string {
	return slices.Clone(config.Plans)
}

const PlanUnchosen = "choose the plan its subscription is on"

// Why is what a form shows beside the value. Dir is the index of the directory refused, if
// Field is DirsField.
type Refused struct {
	Field Field
	Dir   int
	Why   string
	err   error
}

func (r *Refused) Error() string {
	if r.err == nil {
		return r.Why
	}
	return r.err.Error()
}

func (r *Refused) Unwrap() error {
	return r.err
}

func (s *Setup) EditAccount(id string, edit Edit) (accounts.Edited, error) {
	change := accounts.Change{Label: edit.Label, Pool: edit.Pool, NewPool: edit.NewPool, Primary: edit.Primary}
	if edit.Plan != nil {
		plan, err := config.ParsePlan(*edit.Plan)
		if err != nil {
			return accounts.Edited{}, refusedValue(PlanField, err)
		}
		change.Plan = &plan
	}
	if edit.Reserve != nil {
		reserve, err := reserveOf(*edit.Reserve)
		if err != nil {
			return accounts.Edited{}, refusedValue(ReserveField, err)
		}
		change.Reserve = &reserve
	}
	edited, err := s.Accounts.Edit(id, change)
	if err != nil {
		return accounts.Edited{}, refusedAccount(err)
	}
	return edited, nil
}

func refusedValue(field Field, err error) *Refused {
	why := err.Error()
	if wrong, ok := errors.AsType[*config.WrongValue](err); ok {
		why = wrong.Why
	}
	return &Refused{Field: field, Why: why, err: err}
}

func reserveOf(typed string) (float64, error) {
	if noReserve(typed) {
		return 0, nil
	}
	return config.ParseReserve(typed)
}

func (s *Setup) RemoveAccount(id string) (accounts.Removed, error) {
	removed, err := s.Accounts.Remove(id)
	if errors.Is(err, config.ErrOnlyAccount) {
		return accounts.Removed{}, &Refused{Why: err.Error(), err: err}
	}
	return removed, err
}
