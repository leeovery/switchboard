// Package accounts adds, edits, re-tokens and removes accounts, keeping the
// config file, token files and accounts record together.
package accounts

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/identity"
	"github.com/leeovery/switchboard/internal/logs"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/redact"
	"github.com/leeovery/switchboard/internal/tokens"
)

var logger = logs.For("accounts")

var (
	ErrRefused = errors.New("the API refused the token")
	// The CLI exits 130 for it. Input.Hidden fails with it once it has put the
	// terminal back.
	ErrInterrupted = errors.New("interrupted")
)

const prompt = "Paste %s's token, from claude setup-token run while signed in to that subscription (it won't show): "

// An error whose Refused method reports true is the API refusing the token;
// any other means it didn't answer.
type Prober interface {
	Probe(ctx context.Context, token string) (quota.Probe, error)
}

type RefusedError struct {
	Why string
}

func (e *RefusedError) Error() string {
	return fmt.Sprintf("%v (%s), so nothing is saved: make another with claude setup-token, run while signed in to that subscription", ErrRefused, e.Why)
}

func (e *RefusedError) Unwrap() error {
	return ErrRefused
}

type SameSubscriptionError struct {
	Other string
}

func (e *SameSubscriptionError) Error() string {
	return HasThatSubscription(e.Other) + ", so nothing is saved: make another with claude setup-token, run while signed in to the other subscription"
}

func HasThatSubscription(id string) string {
	return id + " has that subscription already"
}

// "" where an organization isn't known.
type Organizations map[string]string

func (o Organizations) SameSubscription(organization, id string) *SameSubscriptionError {
	other := o.holder(organization, id)
	if other == "" {
		return nil
	}
	logger.Info("a token is another account's subscription's, so it isn't saved", "account", id, "other", other)
	return &SameSubscriptionError{Other: other}
}

func (o Organizations) holder(organization, except string) string {
	if organization == "" {
		return ""
	}
	for _, id := range slices.Sorted(maps.Keys(o)) {
		if id != except && o[id] == organization {
			return id
		}
	}
	return ""
}

type refusal interface {
	error
	Refused() bool
}

type Input struct {
	// nil when the user isn't at a terminal. Fails with ErrInterrupted if they
	// interrupt it.
	Hidden func() ([]byte, error)
	Prompt io.Writer
	// The token alone.
	Piped io.Reader
}

type Registry struct {
	ConfigPath string
	// nil knows of none.
	HomeDir func() (string, error)
	Tokens  tokens.Store
	// The zero File fails adding, re-tokening and removing.
	Record identity.File
	Prober func(upstream string) Prober
	Input  Input
	// nil compares with no other account. Asked only when the API names an
	// organization.
	Others func(ctx context.Context, id string) (Organizations, error)
	// nil reads the system's.
	Now func() time.Time
	// nil draws from crypto/rand.
	Random io.Reader
}

type Checked struct {
	Unchecked    bool
	Why          string
	Organization string
}

type UnansweredError struct {
	Why string
}

func (e *UnansweredError) Error() string {
	return "the API didn't answer for the token (" + e.Why + "), so nothing is saved"
}

// A token the user gave is saved only once the API has answered: the start of a
// token has the shape of a whole one, so a cut-short paste would replace a
// working token. One switchboard made is whole.
func (c Checked) Answered() error {
	if c.Unchecked {
		return &UnansweredError{Why: c.Why}
	}
	return nil
}

func (r Registry) Check(ctx context.Context, token tokens.Token) (Checked, error) {
	draft, err := config.Edit(r.ConfigPath, r.HomeDir)
	if err != nil {
		return Checked{}, err
	}
	upstream, err := draft.Upstream()
	if err != nil {
		return Checked{}, err
	}
	return r.check(ctx, upstream, token)
}

func (r Registry) SetToken(ctx context.Context, cfg *config.Config, id string) error {
	if _, err := configured(cfg, id); err != nil {
		return err
	}
	return r.take(ctx, id, cfg.Upstream)
}

// checked must be what Check gave for this token: nothing ties the two.
func (r Registry) SetTokenChecked(ctx context.Context, id string, token tokens.Token, checked Checked) error {
	if err := r.Configured(id); err != nil {
		return err
	}
	return r.replace(ctx, id, token, checked)
}

// OtherID is the account the record has of the token's organization, "" if
// there's none. OtherConfigured means it's configured here.
type OtherSubscriptionError struct {
	OtherID, OtherLabel string
	OtherConfigured     bool
}

func (e *OtherSubscriptionError) Error() string {
	if e.OtherID == "" {
		return "the token is for another subscription, so nothing is saved: add it as an account of its own"
	}
	of := "the token is for another subscription, that of " + prose.Quoted(e.OtherLabel) + " (" + e.OtherID + ")"
	if e.OtherConfigured {
		return of + ", an account configured here, so nothing is saved: it's that account's token, given the wrong one"
	}
	return of + ", so nothing is saved: add it as an account of its own"
}

// Checks and writes under the record's lock, token first. Nothing is recorded
// where the API named no organization or the record hasn't the account.
func (r Registry) replace(ctx context.Context, id string, token tokens.Token, checked Checked) error {
	return r.Record.Change(func(record *identity.Record, commit func() error) error {
		if err := r.owned(record, id, checked.Organization); err != nil {
			return err
		}
		if err := r.write(ctx, id, token, checked); err != nil {
			return err
		}
		if err := commit(); err != nil {
			return fmt.Errorf("%s's token is saved, but its organization isn't recorded: %w", id, err)
		}
		return nil
	})
}

func (r Registry) owned(record *identity.Record, id, organization string) error {
	switch held, other := record.Hold(id, organization); {
	case held == identity.HeldForeign && other.ID != "":
		return r.otherSubscription(other)
	case held == identity.HeldForeign:
		return &OtherSubscriptionError{}
	case held == identity.HeldNew:
		record.Organize(id, organization)
	}
	return nil
}

func (r Registry) otherSubscription(e identity.Entry) *OtherSubscriptionError {
	if draft, err := config.Edit(r.ConfigPath, r.HomeDir); err == nil {
		if a, err := configured(draft.Config(), e.ID); err == nil {
			return &OtherSubscriptionError{OtherID: e.ID, OtherLabel: a.Label, OtherConfigured: true}
		}
	}
	return &OtherSubscriptionError{OtherID: e.ID, OtherLabel: cmp.Or(e.Label, e.ID)}
}

type Removed struct {
	tokens.Removed
	Left
}

type Left struct {
	// "" if the one taken out wasn't the primary, or the pool has no account left.
	Primary string
	// Zero unless it was the pool's last account.
	Emptied struct{ ID, Label string }
}

type TokenFileLeft struct {
	ID  string
	err error
}

func (e *TokenFileLeft) Error() string {
	left := e.ID + " is taken out of the config, but its token file"
	if path, ok := errors.AsType[*fs.PathError](e.err); ok {
		return left + ", " + path.Path + ", isn't deleted: " + path.Err.Error()
	}
	return left + " isn't deleted: " + e.err.Error()
}

func (e *TokenFileLeft) Unwrap() error {
	return e.err
}

// All under the record's lock. If the config can't be saved, the record is put
// back; if that fails too, removing again puts it right.
func (r Registry) Remove(id string) (Removed, error) {
	var before, after *config.Config
	var file tokens.Removed
	var left error
	err := r.Record.Change(func(record *identity.Record, commit func() error) error {
		draft, err := config.Edit(r.ConfigPath, r.HomeDir)
		if err != nil {
			return err
		}
		before = draft.Config()
		if err := draft.RemoveAccount(id); err != nil {
			return err
		}
		was, _ := configured(before, id)
		record.Remove(id, was.Label, r.now())
		after = draft.Config()
		if err := saved(commit, draft.Save); err != nil {
			return err
		}
		if file, left = r.Tokens.Remove(id); left == nil {
			left = r.removeFormer(*record, id, file)
		}
		return nil
	})
	if err != nil {
		return Removed{}, err
	}
	if left != nil {
		return Removed{}, &TokenFileLeft{ID: id, err: left}
	}
	removed := Removed{Removed: file, Left: leftBy(before, after, id)}
	logger.Info("removed an account", "account", id, "token_file", file.File, "linked_to", file.LinkedTo, "linked_to_gone", file.LinkedToGone,
		"primary_now", removed.Primary, "pool_emptied", removed.Emptied.ID)
	return removed, nil
}

func leftBy(before, after *config.Config, id string) Left {
	was, _ := configured(before, id)
	if primary, _ := before.Accounts.PrimaryOf(was.Pool); primary.ID != was.ID {
		return Left{}
	}
	if now, ok := after.Accounts.PrimaryOf(was.Pool); ok {
		return Left{Primary: now.ID}
	}
	var left Left
	if emptied, ok := before.Pools.ByID(was.Pool); ok {
		left.Emptied.ID, left.Emptied.Label = emptied.ID, emptied.Label
	}
	return left
}

// The move onto made ids leaves the old name linked to the new until it drops
// it, so remove it too, or a copy of the token stays.
func (r Registry) removeFormer(record identity.Record, id string, file tokens.Removed) error {
	e, ok := record.ByID(id)
	if !ok || e.Was == "" || file.LinkedTo == "" || !sameFile(file.LinkedTo, r.Tokens.Path(e.Was)) {
		return nil
	}
	_, err := r.Tokens.Remove(e.Was)
	return err
}

func sameFile(a, b string) bool {
	infoA, errA := os.Stat(a)
	infoB, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(infoA, infoB)
}

func (r Registry) take(ctx context.Context, id, upstream string) error {
	token, err := r.Input.read(id)
	if err != nil {
		return err
	}
	checked, err := r.check(ctx, upstream, token)
	if err != nil {
		return err
	}
	if err := checked.Answered(); err != nil {
		return fmt.Errorf("%w: %s, so give it again in a moment", err, r.stillHas(id))
	}
	if err := r.unheld(ctx, id, checked.Organization); err != nil {
		return err
	}
	return r.replace(ctx, id, token, checked)
}

func (r Registry) stillHas(id string) string {
	if _, err := r.Tokens.Read(id); errors.Is(err, tokens.ErrMissing) {
		return id + " still has no token"
	}
	return id + " keeps the token it had"
}

func (r Registry) unheld(ctx context.Context, id, organization string) error {
	if organization == "" || r.Others == nil {
		return nil
	}
	others, err := r.Others(ctx, id)
	if err != nil {
		return fmt.Errorf("compare the token with the other accounts': %w", err)
	}
	if same := others.SameSubscription(organization, id); same != nil {
		return same
	}
	return nil
}

func (r Registry) write(ctx context.Context, id string, token tokens.Token, checked Checked) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("save the token: %w", err)
	}
	if checked.Unchecked {
		logger.Warn("couldn't check a token with the API", "account", id, "error", checked.Why)
	}
	if err := r.Tokens.Write(id, token, r.now()); err != nil {
		return err
	}
	logger.Info("saved a token", "account", id, "checked", !checked.Unchecked)
	return nil
}

func (r Registry) now() time.Time {
	if r.Now == nil {
		return time.Now()
	}
	return r.Now()
}

func (r Registry) check(ctx context.Context, upstream string, token tokens.Token) (Checked, error) {
	probed, err := r.Prober(upstream).Probe(ctx, token.Reveal())
	if ctxErr := ctx.Err(); ctxErr != nil {
		return Checked{}, fmt.Errorf("check the token with the API: %w", ctxErr)
	}
	if err == nil {
		return Checked{Organization: probed.Organization}, nil
	}
	why := redact.Text(err.Error(), token.Reveal())
	if refused, ok := errors.AsType[refusal](err); ok && refused.Refused() {
		return Checked{}, &RefusedError{Why: why}
	}
	return Checked{Unchecked: true, Why: why}, nil
}

func (in Input) read(name string) (tokens.Token, error) {
	if in.Hidden == nil {
		return given(tokens.ParseFrom(in.Piped))
	}
	_, _ = fmt.Fprintf(in.Prompt, prompt, name)
	typed, err := in.Hidden()
	// The newline that ended the token didn't show either.
	_, _ = fmt.Fprintln(in.Prompt)
	if err != nil && !errors.Is(err, io.EOF) {
		return tokens.Token{}, fmt.Errorf("read the token: %w", err)
	}
	return given(tokens.Parse(string(typed)))
}

func given(token tokens.Token, err error) (tokens.Token, error) {
	switch {
	case errors.Is(err, tokens.ErrMissing):
		return tokens.Token{}, errors.New("no token given")
	case errors.Is(err, tokens.ErrNotAToken):
		return tokens.Token{}, errors.New("what was given is more than a token: give the token alone")
	case err != nil:
		return tokens.Token{}, fmt.Errorf("read the token: %w", err)
	}
	return token, nil
}
