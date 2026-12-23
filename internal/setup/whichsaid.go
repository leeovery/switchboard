package setup

import (
	"time"

	"github.com/leeovery/switchboard/internal/accounts"
	"github.com/leeovery/switchboard/internal/prose"
)

type WhichAsk struct {
	Says    []string
	Choices []WhichChoice
}

// Seen is "" for an account that wasn't removed.
type WhichChoice struct {
	Label, Seen string
}

const newAccountChoice = "new account"

func (a *Asked) Asking(now time.Time) WhichAsk {
	ask := WhichAsk{Says: []string{
		"This subscription's organization matches no account this Mac has had.",
		"Is it a new account, or one removed before switchboard made ids?",
	}}
	if !a.Question.Named {
		ask.Says = []string{
			"The API didn't name this subscription's organization.",
			"Is it a new account, or one this Mac had?",
		}
	}
	ask.Choices = []WhichChoice{{Label: newAccountChoice}}
	for _, e := range a.Question.Choices {
		choice := WhichChoice{Label: prose.LabelOr(e.Label, e.ID)}
		if !e.Removed.IsZero() {
			choice.Seen = "last seen " + prose.DayMonthYear(e.Removed.In(now.Location()))
		}
		ask.Choices = append(ask.Choices, choice)
	}
	return ask
}

// choice is an index into Asking's Choices.
func (a *Asked) Answered(choice int) accounts.Answer {
	if choice == 0 {
		return accounts.Answer{New: true}
	}
	return accounts.Answer{ID: a.Question.Choices[choice-1].ID}
}

// Logged never names the account by its label, which may be an email.
func (f TokenFor) Logged(args ...any) []any {
	named := []any{"account", f.Account.ID}
	if f.Add {
		named = []any{"adding", true}
	}
	return append(named, args...)
}

func (f TokenFor) Name() string {
	return prose.LabelOr(f.Account.Label, f.Account.ID)
}
