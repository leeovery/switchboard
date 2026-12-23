package accounts

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/identity"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/tokens"
)

type Question struct {
	// Named: the answer named an organization, which none of Choices is known to
	// have. Otherwise it named none.
	Named   bool
	Choices []identity.Entry
}

// The zero Answer is none.
type Answer struct {
	New bool
	ID  string
}

type Ask func(Question) (Answer, error)

// Returning: one this Mac has had, back under its id with its history.
type Added struct {
	ID        string
	Returning bool
	Primary   bool
}

type QuestionError struct {
	Question Question
}

func (e *QuestionError) Error() string {
	if e.Question.Named {
		return "the token's subscription is none this Mac's accounts are known to have, but may be one removed before switchboard made ids, so which it is is yours to say"
	}
	return "the API named no organization for the token, so whether it's a new account or one this Mac had is yours to say"
}

type NotAChoiceError struct {
	ID       string
	Question Question
}

func (e *NotAChoiceError) Error() string {
	return prose.Quoted(e.ID) + " isn't one of the accounts the token may be"
}

type ConfiguredError struct {
	ID, Label string
}

func (e *ConfiguredError) Error() string {
	return "the token is for " + prose.Quoted(e.Label) + " (" + e.ID + "), configured already, so nothing is saved"
}

// ask is called with nothing held.
func (r Registry) Add(ctx context.Context, account config.NewAccount, ask Ask) (Added, error) {
	draft, err := config.Edit(r.ConfigPath, r.HomeDir)
	if err != nil {
		return Added{}, err
	}
	adding, label, err := checkNew(draft, Adding{Account: account}, checkedID)
	if err != nil {
		return Added{}, err
	}
	upstream, err := draft.Upstream()
	if err != nil {
		return Added{}, err
	}
	token, err := r.Input.read(prose.Clean(label))
	if err != nil {
		return Added{}, err
	}
	checked, err := r.check(ctx, upstream, token)
	if err != nil {
		return Added{}, err
	}
	known, err := r.known(ctx, checked)
	if err != nil {
		return Added{}, err
	}
	added, err := r.AddChecked(ctx, adding, token, checked, known, Answer{})
	question, asking := errors.AsType[*QuestionError](err)
	if !asking || ask == nil {
		return added, err
	}
	answer, err := ask(question.Question)
	if err != nil {
		return Added{}, err
	}
	return r.AddChecked(ctx, adding, token, checked, known, answer)
}

func (r Registry) known(ctx context.Context, checked Checked) (Organizations, error) {
	if checked.Organization == "" || r.Others == nil {
		return nil, nil
	}
	known, err := r.Others(ctx, "")
	if err != nil {
		return nil, fmt.Errorf("compare the token with the other accounts': %w", err)
	}
	return known, nil
}

// It doesn't ask the API. checked must be what Check gave for this token:
// nothing ties the two.
//
// The token is written first, then the record, then the config, all under the
// record's lock. A failure undoes them; if that fails too, the record is left
// ahead of the config, which adding the account again puts right.
func (r Registry) AddChecked(ctx context.Context, adding Adding, token tokens.Token, checked Checked, known Organizations, answer Answer) (Added, error) {
	if err := checked.Answered(); err != nil {
		return Added{}, fmt.Errorf("%w: an account is added only once it has, to know its subscription, so try again", err)
	}
	record, err := r.Record.Read()
	if err != nil {
		return Added{}, err
	}
	// Decided once without the lock, so a refusal changes nothing, not even the
	// lock; then again under it.
	if _, _, _, err := r.decided(record, adding, false, known, checked.Organization, answer); err != nil {
		return Added{}, err
	}
	var added Added
	var account config.NewAccount
	var made config.Pool
	err = r.Record.Change(func(record *identity.Record, commit func() error) error {
		draft, placed, d, err := r.decided(*record, adding, true, known, checked.Organization, answer)
		if err != nil {
			return err
		}
		account = placed
		if adding.NewPool != nil {
			made, _ = draft.Config().Pools.ByID(account.Pool)
		}
		if err := draft.AddAccount(account); err != nil {
			return err
		}
		if err := r.write(ctx, account.ID, token, checked); err != nil {
			return err
		}
		if d.Returning {
			record.Return(account.ID, checked.Organization)
		} else {
			record.Add(account.ID, checked.Organization, r.now())
		}
		if err := saved(commit, draft.Save); err != nil {
			return errors.Join(err, r.unwrite(account.ID))
		}
		added = d.Added
		added.Primary = account.Primary
		return nil
	})
	if err != nil {
		return Added{}, err
	}
	if adding.NewPool != nil {
		poolAdded(made)
	}
	logger.Info("added an account", "account", account.ID, "primary", account.Primary, "returning", added.Returning)
	return added, nil
}

// save isn't called if the record isn't written.
func saved(commit, save func() error) error {
	if err := commit(); err != nil {
		return err
	}
	return save()
}

func (r Registry) unwrite(id string) error {
	if _, err := r.Tokens.Remove(id); err != nil {
		return fmt.Errorf("remove the token written for %s: %w", id, err)
	}
	return nil
}

type decision struct {
	Added
	random bool
}

// drawing is for under the record's lock: only then is a random id drawn, else
// the account's is left "".
func (r Registry) decided(record identity.Record, adding Adding, drawing bool, known Organizations, organization string, answer Answer) (*config.Draft, config.NewAccount, decision, error) {
	draft, err := config.Edit(r.ConfigPath, r.HomeDir)
	if err != nil {
		return nil, config.NewAccount{}, decision{}, err
	}
	d, err := decide(record, configuredIn(draft.Config()), known, organization, answer)
	if err != nil {
		return nil, config.NewAccount{}, decision{}, err
	}
	pool := poolID(checkedID)
	if drawing {
		if d.random {
			if d.ID, err = record.Random(r.random(), idsIn(draft.Config())); err != nil {
				return nil, config.NewAccount{}, decision{}, err
			}
		}
		pool = r.drawnFrom(record)
	}
	if adding, _, err = checkNew(draft, adding, pool.apartFrom(d.ID)); err != nil {
		return nil, config.NewAccount{}, decision{}, err
	}
	account := adding.Account
	account.ID = d.ID
	account.Primary = account.Primary || firstIn(draft.Config(), account.Pool)
	return draft, account, d, nil
}

func decide(record identity.Record, configured config.Accounts, known Organizations, organization string, answer Answer) (decision, error) {
	organizations := make(map[string]string, len(configured))
	for _, a := range configured {
		organizations[a.ID] = known[a.ID]
	}
	adding := record.Adding(organizations, organization)
	switch adding.Outcome {
	case identity.Configured:
		return decision{}, configuredError(configured, adding.ID)
	case identity.Returning:
		return decision{ID: adding.ID, Returning: true}, nil
	}
	question := Question{Named: organization != "", Choices: adding.Candidates}
	switch {
	case answer.New || answer.ID == "" && len(question.Choices) == 0:
		return decision{ID: adding.ID, random: adding.Outcome == identity.OrganizationUnknown}, nil
	case answer.ID == "":
		return decision{}, &QuestionError{Question: question}
	}
	i := slices.IndexFunc(question.Choices, func(e identity.Entry) bool { return strings.EqualFold(e.ID, answer.ID) })
	if i < 0 {
		return decision{}, &NotAChoiceError{ID: answer.ID, Question: question}
	}
	return decision{ID: question.Choices[i].ID, Returning: true}, nil
}

func configuredIn(cfg *config.Config) config.Accounts {
	if cfg == nil {
		return nil
	}
	return cfg.Accounts
}

func idsIn(cfg *config.Config) []string {
	if cfg == nil {
		return nil
	}
	return slices.Concat(cfg.Accounts.IDs(), cfg.Pools.IDs())
}

func (r Registry) random() io.Reader {
	if r.Random == nil {
		return rand.Reader
	}
	return r.Random
}

func configuredError(configured config.Accounts, id string) *ConfiguredError {
	label := id
	if a, ok := configured.ByID(id); ok {
		id, label = a.ID, a.Label
	}
	return &ConfiguredError{ID: id, Label: label}
}
