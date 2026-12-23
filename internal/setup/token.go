package setup

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"

	"github.com/leeovery/switchboard/internal/accounts"
	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/interrupts"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/redact"
	"github.com/leeovery/switchboard/internal/setuptoken"
	"github.com/leeovery/switchboard/internal/tokens"
)

// TokenMaker makes an account's setup token. Make calls s.Report for every step before it
// returns.
type TokenMaker interface {
	Make(ctx context.Context, s setuptoken.Signing) (tokens.Token, error)
}

var (
	errNoTokenMaker    = errors.New("make a token: setup has no TokenMaker")
	errNoBrowser       = errors.New("make a token: setup has no Browser to open the sign-in address in")
	errNoPrivateWindow = errors.New("make a token: setup has no PrivateWindow to open the sign-in address in")
	errNeverOpened     = errors.New("reopen the sign-in address: it never opened, so it's there to show")
)

type TokenFor struct {
	// Where Add is set, Account has no ID: the token's organization decides it.
	Account config.NewAccount
	Add     bool
	// NewPool is written only once the token's saved.
	NewPool       *accounts.NewPool
	Organizations Organizations
}

func (f TokenFor) adding() accounts.Adding {
	return accounts.Adding{Account: f.Account, NewPool: f.NewPool}
}

type Organizations = accounts.Organizations

func (r Review) Organizations() Organizations {
	o := Organizations{}
	for _, a := range r.Accounts {
		if a.Token.Organization != "" {
			o[a.ID] = a.Token.Organization
		}
	}
	return o
}

func (s *Setup) OtherOrganizations(ctx context.Context, id string) (Organizations, error) {
	review, err := s.Review()
	if err != nil {
		return nil, err
	}
	var others []string
	for _, a := range review.Accounts {
		if a.ID != id && a.Token.State == TokenRead {
			others = append(others, a.ID)
		}
	}
	rows, errs := make([]Reviewed, len(others)), make([]error, len(others))
	var wg sync.WaitGroup
	for i, other := range others {
		wg.Go(func() { rows[i], errs[i] = s.ReviewOf(ctx, other) })
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	for i, other := range others {
		if errs[i] != nil {
			logger.Warn("couldn't check an account's token, so its organization isn't known", "account", other, "error", errs[i])
		}
		review = review.Checked(other, rows[i], errs[i])
	}
	return review.Organizations(), nil
}

type MakingStep int

const (
	AddressReady MakingStep = iota + 1
	AwaitingApproval
	TokenMade
	CheckingToken
)

var makingSteps = map[setuptoken.Step]MakingStep{
	setuptoken.StepAddress: AddressReady,
	setuptoken.StepWaiting: AwaitingApproval,
	setuptoken.StepMade:    TokenMade,
}

type Making struct {
	Step MakingStep
	// Address prints and logs as a placeholder.
	Address setuptoken.Address
	Opened  setuptoken.Opened
	// Browser is the default browser's name, if known: the one whose private window opened, or the
	// one setup can't open a private window in.
	Browser string
	Why     string
	// SignedIn is "" where Address is to open in the browser as it is, or the first pool has no
	// account.
	For, SignedIn string
	// Private is set whether or not a private window opened.
	Private bool
}

func making(e setuptoken.Event) Making {
	m := Making{Step: makingSteps[e.Step], Address: e.Address, Opened: e.Opened, Browser: e.Browser}
	if e.Unopened != nil {
		m.Why = e.Unopened.Error()
	}
	if none, ok := errors.AsType[*setuptoken.NoPrivateWindowError](e.Unopened); ok {
		m.Browser = none.Browser
	}
	return m
}

type TokenResult int

// The ways making or pasting a token ends. Only TokenSaved saves anything.
const (
	TokenSaved TokenResult = iota + 1
	TokenRefused
	// TokenSameAccount is the token being another account's subscription.
	TokenSameAccount
	// TokenOtherSubscription is a replacement token for another subscription than the account's.
	TokenOtherSubscription
	// TokenAsked means the organization doesn't settle which account to add: see Tokened.Asked.
	TokenAsked
	TokenNotMade
	// TokenUnread is a token made but not shown whole.
	TokenUnread
	TokenNotSaved
	NoClaudeCode
	TokenNotGiven
	// TokenUnanswered is a pasted token the API didn't answer for: one is saved only once checked.
	TokenUnanswered
	TokenCancelled
	TokenInterrupted
)

type Tokened struct {
	Result  TokenResult
	Checked accounts.Checked
	// Why has nothing of the token or its sign-in address in it.
	Why string
	// SameAs is the account's ID when replacing a token, and its label when adding one. At
	// TokenOtherSubscription it's a label, "" if none.
	SameAs string
	ID     string
	Asked  *Asked
	// Shown is for the person alone, never a log: it can hold the token.
	Shown []string
	// InterruptHeld means an interrupt came during the save, for the caller to act on once done.
	InterruptHeld bool
}

// MakeToken calls report, if set, in order, setup-token's steps on their own goroutine, so it
// must not wait on MakeToken. Once setup-token says it made the token, neither ctx nor an
// interrupt stops the save.
func (s *Setup) MakeToken(ctx context.Context, f TokenFor, report func(Making)) (tokened Tokened, err error) {
	if s.TokenMaker == nil {
		return Tokened{}, errNoTokenMaker
	}
	cfg, err := s.takes(f)
	if err != nil {
		return Tokened{}, err
	}
	signedIn, isSignedIn := s.signedIn(cfg)
	asItIs := opensAsItIs(cfg, f, signedIn, isSignedIn)
	opener, err := s.opener(asItIs)
	if err != nil {
		return Tokened{}, err
	}
	forName, signedInName := named(cfg, f, signedIn, asItIs)
	tell := func(m Making) {
		if m.Step == AddressReady {
			m.For, m.SignedIn, m.Private = forName, signedInName, !asItIs
		}
		if report != nil {
			report(m)
		}
	}
	kept := &madeHold{Holder: s.Hold, saving: s.Saving}
	defer func() { tokened.InterruptHeld = kept.Let() }()
	a := s.make(ctx, opener, tell, kept)
	if a.err != nil {
		return notMade(ctx, f, a)
	}
	kept.begin()
	tell(Making{Step: CheckingToken})
	// The prober bounds its own wait on the API, and no answer leaves the token saved unchecked.
	saved, err := s.save(context.WithoutCancel(ctx), f, a.token, false)
	if err != nil {
		return notSaved(f, err, a.token), nil
	}
	return saved, nil
}

func notSaved(f TokenFor, err error, token tokens.Token) Tokened {
	why := redact.Text(err.Error(), token.Reveal())
	logger.Warn("claude setup-token made a token switchboard couldn't save", f.Logged("error", why)...)
	return Tokened{Result: TokenNotSaved, Why: why, Shown: []string{token.Reveal()}}
}

type attempt struct {
	token             tokens.Token
	err               error
	made, interrupted bool
}

// A token made lasts a year on the account, so once setup-token says it made one, neither ctx
// nor an interrupt cuts short the read.
func (s *Setup) make(ctx context.Context, opener setuptoken.Opener, tell func(Making), kept *madeHold) attempt {
	asked, stop := s.interruptible(ctx)
	defer stop()
	reading, cancel := context.WithCancel(context.WithoutCancel(asked))
	defer cancel()
	var made atomic.Bool
	defer context.AfterFunc(asked, func() {
		if !made.Load() {
			cancel()
		}
	})()
	token, err := s.TokenMaker.Make(reading, setuptoken.Signing{
		Opener: opener,
		Report: func(e setuptoken.Event) {
			if e.Step == setuptoken.StepMade {
				made.Store(true)
				kept.begin()
			}
			tell(making(e))
		},
	})
	return attempt{token: token, err: err, made: made.Load(), interrupted: asked.Err() != nil && ctx.Err() == nil}
}

type madeHold struct {
	interrupts.Kept
	saving func()
}

func (k *madeHold) begin() {
	k.Keep(k.told)
}

func (k *madeHold) told() {
	if k.saving != nil {
		go k.saving()
	}
}

type screened interface {
	error
	Screen() string
}

var _ screened = (*setuptoken.ScreenError)(nil)

// A token made but unread is given back however it ended.
func notMade(ctx context.Context, f TokenFor, a attempt) (Tokened, error) {
	screen, isScreen := errors.AsType[screened](a.err)
	_, noClaude := errors.AsType[*claude.NotFoundError](a.err)
	switch {
	case isScreen && a.made:
		logger.Warn("claude setup-token made a token switchboard couldn't read", f.Logged("error", a.err)...)
		return Tokened{Result: TokenUnread, Why: a.err.Error(), Shown: shownLines(screen.Screen())}, nil
	case a.made:
		logger.Warn("claude setup-token made a token switchboard couldn't read", f.Logged("error", a.err)...)
		return Tokened{Result: TokenNotSaved, Why: redact.Text(a.err.Error())}, nil
	case ctx.Err() != nil:
		return Tokened{Result: TokenCancelled}, nil
	case a.interrupted:
		return Tokened{Result: TokenInterrupted}, nil
	case isScreen:
		logger.Warn("claude setup-token made no token", f.Logged("error", a.err)...)
		return Tokened{Result: TokenNotMade, Why: a.err.Error(), Shown: shownLines(screen.Screen())}, nil
	case noClaude:
		return Tokened{Result: NoClaudeCode, Why: a.err.Error()}, nil
	}
	return Tokened{}, a.err
}

// PasteToken dates the token's year from today, as nothing says when it was made.
func (s *Setup) PasteToken(ctx context.Context, f TokenFor, pasted string) (Tokened, error) {
	if _, err := s.takes(f); err != nil {
		return Tokened{}, err
	}
	token, err := pastedToken(pasted)
	if err != nil {
		return Tokened{Result: TokenNotGiven, Why: err.Error()}, nil
	}
	return s.save(ctx, f, token, true)
}

// A save done as ctx ends is a save.
func (s *Setup) save(ctx context.Context, f TokenFor, token tokens.Token, pasted bool) (Tokened, error) {
	checked, err := s.Accounts.Check(ctx, token)
	switch {
	case errors.Is(err, accounts.ErrRefused) && pasted:
		return Tokened{Result: TokenRefused, Why: pastedRefused(err)}, nil
	case errors.Is(err, accounts.ErrRefused):
		return Tokened{Result: TokenRefused, Why: err.Error()}, nil
	case cancelledBy(ctx, err):
		return Tokened{Result: TokenCancelled}, nil
	case err != nil:
		return Tokened{}, err
	}
	id := f.Account.ID
	if pasted && checked.Answered() != nil {
		logger.Info("the API didn't answer for a token pasted, so it isn't saved", f.Logged("error", checked.Why)...)
		return Tokened{Result: TokenUnanswered, Why: pastedUnanswered(checked.Why)}, nil
	}
	if f.Add {
		return s.add(ctx, &Asked{f: f, token: token, checked: checked, pasted: pasted}, accounts.Answer{})
	}
	if same := f.Organizations.SameSubscription(checked.Organization, id); same != nil {
		return Tokened{Result: TokenSameAccount, SameAs: same.Other}, nil
	}
	err = s.Accounts.SetTokenChecked(ctx, id, token, checked)
	switch other, ok := errors.AsType[*accounts.OtherSubscriptionError](err); {
	case ok && other.OtherConfigured:
		return Tokened{Result: TokenSameAccount, SameAs: other.OtherID}, nil
	case ok:
		return Tokened{Result: TokenOtherSubscription, SameAs: other.OtherLabel}, nil
	}
	return s.saved(ctx, err, Tokened{Result: TokenSaved, Checked: checked, ID: id})
}

type Asked struct {
	Question accounts.Question
	f        TokenFor
	token    tokens.Token
	checked  accounts.Checked
	pasted   bool
}

// Answer ignores ctx ending, as a save begun is a save. It may ask again, if the accounts
// record has changed.
func (s *Setup) Answer(ctx context.Context, asked *Asked, answer accounts.Answer) (Tokened, error) {
	ctx = context.WithoutCancel(ctx)
	if asked.pasted {
		return s.add(ctx, asked, answer)
	}
	tokened, err := s.adding(ctx, asked, answer)
	if err != nil {
		return notSaved(asked.f, err, asked.token), nil
	}
	return tokened, nil
}

func (s *Setup) add(ctx context.Context, a *Asked, answer accounts.Answer) (Tokened, error) {
	tokened, err := s.adding(ctx, a, answer)
	if configured, ok := errors.AsType[*accounts.ConfiguredError](err); ok {
		return Tokened{Result: TokenSameAccount, SameAs: configured.Label}, nil
	}
	return tokened, err
}

func (s *Setup) adding(ctx context.Context, a *Asked, answer accounts.Answer) (Tokened, error) {
	added, err := s.Accounts.AddChecked(ctx, a.f.adding(), a.token, a.checked, a.f.Organizations, answer)
	if question, ok := errors.AsType[*accounts.QuestionError](err); ok {
		return a.asking(question.Question), nil
	}
	if notAChoice, ok := errors.AsType[*accounts.NotAChoiceError](err); ok {
		return a.asking(notAChoice.Question), nil
	}
	return s.saved(ctx, err, Tokened{Result: TokenSaved, Checked: a.checked, ID: added.ID})
}

func (a *Asked) asking(question accounts.Question) Tokened {
	asked := *a
	asked.Question = question
	t := Tokened{Result: TokenAsked, Asked: &asked}
	if !a.pasted {
		t.Shown = []string{a.token.Reveal()}
	}
	return t
}

func (s *Setup) saved(ctx context.Context, err error, saved Tokened) (Tokened, error) {
	switch {
	case cancelledBy(ctx, err):
		return Tokened{Result: TokenCancelled}, nil
	case err != nil:
		return Tokened{}, err
	}
	s.wrote()
	return saved, nil
}

func cancelledBy(ctx context.Context, err error) bool {
	return ctx.Err() != nil && errors.Is(err, ctx.Err())
}

func (s *Setup) takes(f TokenFor) (*config.Config, error) {
	draft, err := config.Edit(s.Accounts.ConfigPath, s.Accounts.HomeDir)
	if err != nil {
		return nil, err
	}
	cfg, id := draft.Config(), f.Account.ID
	switch {
	case f.Add:
		_, err := s.Accounts.CheckNew(f.adding())
		return cfg, err
	case cfg == nil || !slices.Contains(cfg.Accounts.IDs(), id):
		return nil, config.NotConfigured(id)
	}
	return cfg, nil
}

func (s *Setup) signedIn(cfg *config.Config) (config.Account, bool) {
	if cfg == nil {
		return config.Account{}, false
	}
	return s.Accounts.SignedIn(cfg)
}

// opensAsItIs is the opener rule: the sign-in address opens in the browser as it is only for the
// account the browser is signed in to, or the first account added.
func opensAsItIs(cfg *config.Config, f TokenFor, signedIn config.Account, isSignedIn bool) bool {
	if f.Add {
		return cfg == nil
	}
	return isSignedIn && signedIn.ID == f.Account.ID
}

func named(cfg *config.Config, f TokenFor, signedIn config.Account, asItIs bool) (forName, signedInName string) {
	forName = prose.LabelOr(f.Account.Label, f.Account.ID)
	if cfg == nil {
		return forName, ""
	}
	if i := slices.IndexFunc(cfg.Accounts, func(a config.Account) bool { return a.ID == f.Account.ID }); i >= 0 {
		forName = prose.LabelOr(cfg.Accounts[i].Label, f.Account.ID)
	}
	if !asItIs {
		signedInName = prose.LabelOr(signedIn.Label, signedIn.ID)
	}
	return forName, signedInName
}

func (s *Setup) opener(asItIs bool) (setuptoken.Opener, error) {
	switch {
	case asItIs && s.Browser == nil:
		return nil, errNoBrowser
	case asItIs:
		return s.Browser, nil
	case s.PrivateWindow == nil:
		return nil, errNoPrivateWindow
	}
	return s.PrivateWindow, nil
}

func (s *Setup) Reopen(ctx context.Context, at Making) error {
	if at.Opened == setuptoken.NotOpened {
		return errNeverOpened
	}
	opener, err := s.opener(at.Opened == setuptoken.OpenedInBrowser)
	if err != nil {
		return err
	}
	_, err = opener.Open(ctx, at.Address)
	return err
}

func shownLines(screen string) []string {
	var shown []string
	for line := range strings.Lines(screen) {
		if line = strings.TrimRightFunc(line, unicode.IsSpace); line != "" {
			shown = append(shown, line)
		}
	}
	return shown
}
