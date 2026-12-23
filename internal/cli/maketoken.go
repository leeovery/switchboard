package cli

import (
	"errors"
	"fmt"
	"io"
	"sync"

	"github.com/spf13/cobra"

	"github.com/leeovery/switchboard/internal/accounts"
	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/interrupts"
	"github.com/leeovery/switchboard/internal/launch"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/setup"
	"github.com/leeovery/switchboard/internal/setuptoken"
)

const (
	makingCompares    = "Checking the other accounts' tokens, to tell their subscriptions from this one's."
	makingStarts      = setup.MakingStarts + ": its sign-in page opens in the browser once it's ready."
	makingOpened      = "Its sign-in page is open in the browser."
	makingWaits       = setup.MakingWaits + ": the token's saved automatically, so there's nothing to copy."
	makingMade        = "claude setup-token created the token: an interrupt now waits until it's checked, and what came of it is said."
	makingChecks      = setup.MakingChecks + ": the API checks it, and it's good for a year from today."
	makingInterrupted = "interrupted: saving the token first, as it lasts a year on the account"
)

var errTokenNotSaved = errors.New("the token isn't saved")

func (a *app) tokenSetup() (*setup.Setup, error) {
	registry, err := a.accountFiles()
	if err != nil {
		return nil, err
	}
	home, _ := a.HomeDir()
	installPaths := claude.InstallPaths(home)
	maker := a.TokenMaker
	if maker == nil {
		maker = setuptoken.Maker{Environ: a.Environ(), InstallPaths: installPaths, Executable: a.Executable}
	}
	return &setup.Setup{
		Accounts:      registry,
		InstallPaths:  installPaths,
		Home:          home,
		TokenMaker:    maker,
		Browser:       a.Browser,
		PrivateWindow: a.PrivateWindow,
		Interrupt:     a.Interrupt,
		Hold:          a.Hold,
	}, nil
}

func (a *app) makeToken(cmd *cobra.Command, id string) error {
	cfg, err := a.loadConfig()
	if err != nil {
		return err
	}
	s, err := a.tokenSetup()
	if err != nil {
		return err
	}
	if err := s.Accounts.Configured(id); err != nil {
		return a.notConfigured(err, id, findTheID)
	}
	said := &makingSaid{out: cmd.OutOrStdout(), errOut: cmd.ErrOrStderr(), Holder: a.Hold}
	if len(cfg.Accounts) > 1 {
		said.lines(makingCompares)
	}
	ctx := cmd.Context()
	organizations, err := s.OtherOrganizations(ctx, id)
	if err != nil {
		return err
	}
	s.Saving = said.interrupted
	said.lines(makingStarts)
	tokened, err := s.MakeToken(ctx, setup.TokenFor{Account: config.NewAccount{ID: id}, Organizations: organizations}, said.step)
	if err != nil {
		said.Let()
		return a.notConfigured(err, id, findTheID)
	}
	if tokened.InterruptHeld {
		said.interrupted()
	}
	ended := said.ended(cmd, id, tokened)
	if !said.Let() && !tokened.InterruptHeld {
		return ended
	}
	said.interrupted()
	cmd.SilenceErrors = true
	return heldBack(ended)
}

func heldBack(err error) error {
	if err != nil {
		return fmt.Errorf("%w: %w", accounts.ErrInterrupted, err)
	}
	return accounts.ErrInterrupted
}

// The interrupts stay held past the save until the end is said, so a token
// printed to copy isn't lost to one. mu guards the writes, as several
// goroutines tell of a making.
type makingSaid struct {
	out, errOut io.Writer
	interrupts.Kept
	mu   sync.Mutex
	told sync.Once
}

func (m *makingSaid) lines(lines ...string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	printLines(m.out, lines)
}

func (m *makingSaid) step(at setup.Making) {
	if at.Step == setup.TokenMade {
		m.Keep(m.interrupted)
	}
	m.lines(stepSaid(at)...)
}

func (m *makingSaid) interrupted() {
	m.told.Do(func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		launch.Notice(m.errOut, makingInterrupted)
	})
}

func (m *makingSaid) ended(cmd *cobra.Command, id string, t setup.Tokened) error {
	switch t.Result {
	case setup.TokenSaved:
		if t.Checked.Unchecked {
			m.mu.Lock()
			launch.Warn(m.errOut, "couldn't check the token with the API", errors.New(t.Checked.Why), "saved it all the same")
			m.mu.Unlock()
		}
		m.lines("saved " + id + "'s token")
		return nil
	case setup.TokenInterrupted:
		return fmt.Errorf("%w: claude setup-token is stopped, and nothing is saved", accounts.ErrInterrupted)
	case setup.TokenCancelled:
		return fmt.Errorf("make the token: %w", cmd.Context().Err())
	}
	again := "switchboard accounts token " + id
	m.lines(t.PrintedFor(again, again+" --paste")...)
	cmd.SilenceErrors = true
	if t.Why == "" {
		return errTokenNotSaved
	}
	return fmt.Errorf("%w: %s", errTokenNotSaved, t.Why)
}

func stepSaid(at setup.Making) []string {
	switch at.Step {
	case setup.AddressReady:
		return addressSaid(at)
	case setup.AwaitingApproval:
		return []string{makingWaits}
	case setup.TokenMade:
		return []string{makingMade}
	case setup.CheckingToken:
		return []string{makingChecks}
	}
	return nil
}

func addressSaid(at setup.Making) []string {
	switch at.Opened {
	case setuptoken.OpenedInBrowser:
		return []string{makingOpened}
	case setuptoken.OpenedPrivately:
		return []string{prose.Clean(at.Opening()), setup.SharedSignIn}
	}
	return []string{prose.Clean(at.Opening()), "  " + prose.Visible(at.Address.Reveal())}
}
