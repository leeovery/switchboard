package cli

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/leeovery/switchboard/internal/accounts"
	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/identity"
	"github.com/leeovery/switchboard/internal/launch"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/redact"
	"github.com/leeovery/switchboard/internal/setup"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/tokens"
)

const editingTheConfig = `The config is edited as text, keeping its comments and layout, and written
through a link, to where it leads.`

func newAccountsCommand(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "accounts",
		Short: "List the accounts, which is the primary, and whether each has a usable token",
		Long: `List the accounts, in the config's order: each one's id and label, whether it's
the primary, and whether its token file, <state dir>/tokens/<id>, holds a
token switchboard can use, or why not, and what would put it right. Where the
router runs, a token it found is another subscription's shows as wrong token.
Once there's a second pool, each account's pool shows too, by its label, and
the primary is its pool's.

accounts add, edit, token and remove register an account, change its label,
plan, pool, primary or reserve, replace its token, and remove it.`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := a.loadConfig()
			if err != nil {
				return err
			}
			files, err := a.tokens()
			if err != nil {
				return err
			}
			return writeTable(cmd.OutOrStdout(), accountRows(a.standing(cmd.Context(), cfg), files.Read, a.foreignTokens(cmd.Context())))
		},
	}
	cmd.AddCommand(newAccountsAddCommand(a), newAccountsEditCommand(a), newAccountsTokenCommand(a), newAccountsRemoveCommand(a))
	return cmd
}

func newAccountsAddCommand(a *app) *cobra.Command {
	var account config.NewAccount
	var answer accounts.Answer
	var pool string
	cmd := &cobra.Command{
		Use:   "add <label>",
		Short: "Register an account, taking its token",
		Long: `Register an account, shown as the label given, taking its token: add an
[[account]] table for it to the config, making the config if there's none,
and its token file, <state dir>/tokens/<id>. Every account has a label, and
no two configured accounts the same, ignoring case.

At a terminal, it asks for the token, which doesn't show as it's pasted: make
one with claude setup-token, run while signed in to that subscription.
Otherwise it reads the token from stdin. The token is checked with the API
before anything's saved, and nothing is where the API refuses it, or doesn't
answer for it, so its subscription isn't known: try again then.

The organization the API names the token in decides the account's id, which
switchboard makes: a subscription this Mac has never had gets a new id; one
it had, removed since, comes back under its id, so its history carries on;
and one configured already is refused, the other accounts' tokens checked
then to know theirs: give it a new token with accounts token. Where the
organization doesn't settle it, as where the API names none, or the token may
be an account removed before switchboard made ids, it asks whether it's a new
account or one of those, at a terminal; otherwise it says the choices, and
--new or --returning answers.

It goes in the pool --pool names, by its id; without it, the only pool, where
there's one, else the one fenced to no directory; where every pool is fenced,
it asks for --pool. --primary makes it its pool's primary.

` + editingTheConfig,
		Args: func(cmd *cobra.Command, args []string) error {
			switch returning := cmd.Flags().Changed("returning"); {
			case answer.New && returning:
				return errors.New("--new answers that it's a new account, so it takes no --returning")
			case returning && answer.ID == "":
				return errors.New("--returning takes the id of the account this Mac had")
			}
			return oneLabel(cmd, args)
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			account.Label = args[0]
			var err error
			if account.Pool, err = a.accountsPool(pool); err != nil {
				return err
			}
			return a.addAccount(cmd, account, answer)
		},
	}
	cmd.Flags().BoolVar(&account.Primary, "primary", false, "make it its pool's primary, the account its sessions start on; the browser and the Claude apps use the first pool's")
	addPoolFlag(cmd, &pool, "add it to")
	cmd.Flags().BoolVar(&answer.New, "new", false, "where it asks, answer that it's a new account")
	cmd.Flags().StringVar(&answer.ID, "returning", "", "where it asks, answer that it's the account `ID` this Mac had")
	return cmd
}

type editFlags struct {
	label, plan, reserve, pool string
	primary                    bool
}

func (a *app) editFlagNames() []string {
	names := []string{"--label", "--plan", "--primary", "--reserve"}
	if cfg, err := a.loadConfig(); err == nil && len(cfg.Pools) > 1 {
		names = append(names, "--pool")
	}
	return names
}

func newAccountsEditCommand(a *app) *cobra.Command {
	var flags editFlags
	cmd := &cobra.Command{
		Use:   "edit <id>",
		Short: "Change an account's label, plan, pool, primary or reserve",
		Long: `Change an account's label, its plan, its pool, whether it's its pool's
primary, or its reserve, in its [[account]] table in the config. Give one or
more of --label, --plan, --pool, --primary and --reserve; what isn't given is
left as it is, and when every value given is what the account has already,
nothing is written.

--pool moves the account into the pool with the id given, its pool's primary
there only with --primary; the pool it leaves takes its next account as its
primary, where it was the primary, or has none left, where it was the last.
The sessions the router sent to it in the pool it left move off it on their
next request; those that started on its token as Claude Code's own, as the
primary's, are refused once it has left, and must be resumed.

--plan takes none, to leave the plan unknown. --reserve takes a percentage,
to two decimal places at most, such as 5% or 2.5%, of every window, which the
router leaves unused, or 0 for none.
--primary makes the account its pool's primary in place of the one that is; the
sessions running through the router keep the token they started on as Claude
Code's own until they restart: the former primary's, or, where it has no
usable token, the first account's with one, or a pinned session's pinned
account's. --label takes a label as it shows: without the characters drawn
as nothing, but where one makes an emoji or a flag, or shapes a joining
script, and a variation selector after a symbol, non-ASCII punctuation, a
letter outside Latin, Greek and Cyrillic, or in a keycap; each run of
whitespace within it one space; and the whitespace and direction marks at its
edges trimmed. Every account has a label, and no two configured accounts the
same, ignoring case.

` + editingTheConfig,
		Args: oneAccount,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.idGiven(args[0]); err != nil {
				return err
			}
			return a.editAccount(cmd, args[0], flags)
		},
	}
	plans := prose.ListOr(config.PlanChoices())
	cmd.Flags().StringVar(&flags.label, "label", "", "show the account as `LABEL`")
	cmd.Flags().StringVar(&flags.plan, "plan", "", "the `PLAN` its subscription is on: "+plans)
	cmd.Flags().BoolVar(&flags.primary, "primary", false, "make it its pool's primary, the account its sessions start on; the browser and the Claude apps use the first pool's")
	cmd.Flags().StringVar(&flags.reserve, "reserve", "", "leave `PERCENT` of every window unused, such as 5%, or 0 for none")
	cmd.Flags().StringVar(&flags.pool, "pool", "", "move it into pool `ID`")
	return cmd
}

func (f editFlags) change(given func(name string) bool, named []string) (accounts.Change, error) {
	if given("primary") && !f.primary {
		return accounts.Change{}, errors.New("--primary marks this account the primary, and can't be false: the primary moves by giving --primary to another account")
	}
	change := accounts.Change{Primary: f.primary}
	if given("label") {
		change.Label = &f.label
	}
	if given("plan") {
		plan, err := config.ParsePlan(f.plan)
		if err != nil {
			return accounts.Change{}, err
		}
		change.Plan = &plan
	}
	if given("reserve") {
		reserve, err := config.ParseReserve(f.reserve)
		if err != nil {
			return accounts.Change{}, err
		}
		change.Reserve = &reserve
	}
	if f.pool != "" {
		change.Pool = &f.pool
	}
	if !change.Asks() {
		return accounts.Change{}, errors.New("give one or more of " + prose.ListOr(named))
	}
	return change, nil
}

func newAccountsTokenCommand(a *app) *cobra.Command {
	var paste bool
	cmd := &cobra.Command{
		Use:   "token <id>",
		Short: "Replace an account's token, making it with claude setup-token",
		Long: `Replace an account's token, in its token file, <state dir>/tokens/<id>.

At a terminal, it makes the token as setup does, saying each step as it goes:
it runs claude setup-token, which opens its sign-in page in the browser, as
it is for the first pool's primary, as the browser is signed in to it, and in
a private window for any other account, where the browser can open one, or
else shows the address to open in one. Once you approve it there, the token
is checked with the API and saved, a year from today. It isn't saved where
the API refuses it, or where its subscription is another account's already,
as the organization the API names it in says: the other accounts' tokens are
checked first, to know theirs. An interrupt before the token's made stops
claude setup-token, saving nothing. Once it's made, as it lasts a year on the
account, it's saved whatever stops the command, saved unchecked where the API
doesn't answer, or shown to copy and paste where it can't be.

--paste asks for the token instead, which doesn't show as it's pasted: make
one with claude setup-token, run while signed in to that subscription. Away
from a terminal, it reads the token from stdin. A token given is checked
with the API before it's saved: one the API refuses isn't, nor one whose
subscription is another account's already, the other accounts' tokens checked
then to know theirs, nor one the API doesn't answer for, as a token cut short
as it was copied looks like a whole one. The account keeps the token it had.`,
		Args: oneAccount,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.idGiven(args[0]); err != nil {
				return err
			}
			if paste || !a.TerminalInput(cmd.InOrStdin()) || !a.Terminal(cmd.OutOrStdout()) {
				return a.replaceToken(cmd, args[0])
			}
			return a.makeToken(cmd, args[0])
		},
	}
	cmd.Flags().BoolVar(&paste, "paste", false, "take a token made with claude setup-token, pasted, in place of making one")
	return cmd
}

func newAccountsRemoveCommand(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "remove <id>",
		Short: "Remove an account, and its token file",
		Long: `Remove an account: its [[account]] table from the config, with the comments
directly above it, and its token file, <state dir>/tokens/<id>. A token file
that's a link goes, but not the file it leads to, which is left as it is. The
only account can't be removed, as a config needs one.

Removing a pool's primary makes the pool's account marked primary = true its
primary, or its first when none is, and says which; removing a pool's last
account says the pool has no accounts now. The sessions running on the
removed account's token, as every session holds its pool's primary's, stay
routed, as the new primary's, for a week from when the router takes the
change up, while the new primary has a usable token.

` + editingTheConfig,
		Args: oneAccount,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.idGiven(args[0]); err != nil {
				return err
			}
			return a.removeAccount(cmd, args[0])
		},
	}
}

func oneAccount(_ *cobra.Command, args []string) error {
	if len(args) != 1 {
		return errors.New("give one account's id")
	}
	return nil
}

func oneLabel(_ *cobra.Command, args []string) error {
	if len(args) != 1 {
		return errors.New("give the account's label alone")
	}
	return nil
}

func (a *app) addAccount(cmd *cobra.Command, account config.NewAccount, given accounts.Answer) error {
	registry, err := a.registry(cmd)
	if err != nil {
		return err
	}
	asked := false
	ask := a.asking(cmd, given)
	added, err := registry.Add(cmd.Context(), account, func(q accounts.Question) (accounts.Answer, error) {
		asked = true
		return ask(q)
	})
	if err != nil {
		return addRefused(err, a.Now())
	}
	if !asked && contrary(given, added) {
		launch.Notice(cmd.ErrOrStderr(), unusedAnswer(given, added))
	}
	in := a.inPoolOf(cmd.Context(), account.Pool)
	said := "added " + prose.Quoted(account.Label) + " as " + added.ID + in
	if added.Returning {
		said += ", an account this Mac had, so its history carries on"
	}
	_, err = io.WriteString(cmd.OutOrStdout(), said+primarySaid(in, account.Primary, added.Primary)+"\n")
	return err
}

func primarySaid(in string, own, primary bool) string {
	switch {
	case !own && !primary:
		return ""
	case own, in == "":
		return ", the primary"
	}
	return ", the primary there, as the first in it"
}

func (a *app) accountsPool(named string) (string, error) {
	cfg, err := a.loadConfig()
	if err != nil {
		logger.Debug("can't load the config, so the pool named goes as it's given", "error", err)
		return named, nil
	}
	if len(cfg.Pools) == 0 {
		return named, nil
	}
	p, err := askedPool(cfg.Pools, named)
	return p.ID, poolFlagNeeded(err)
}

func (a *app) inPoolOf(ctx context.Context, id string) string {
	if id == "" {
		return ""
	}
	pools := a.poolsStanding(ctx)
	return inPoolNamed(pools, poolLabel(pools, id), id)
}

func contrary(given accounts.Answer, added accounts.Added) bool {
	switch {
	case given.New:
		return added.Returning
	case given.ID != "":
		return !added.Returning || !strings.EqualFold(given.ID, added.ID)
	}
	return false
}

func unusedAnswer(given accounts.Answer, added accounts.Added) string {
	flag := "--new"
	if !given.New {
		flag = "--returning " + given.ID
	}
	settled := "a new account"
	if added.Returning {
		settled = added.ID + ", an account this Mac had"
	}
	return redact.Text(flag) + " went unused: the token's organization says it's " + settled
}

func addRefused(err error, now time.Time) error {
	if configured, ok := errors.AsType[*accounts.ConfiguredError](err); ok {
		return fmt.Errorf("%w: give it a new token with switchboard accounts token %s", err, configured.ID)
	}
	if notAChoice, ok := errors.AsType[*accounts.NotAChoiceError](err); ok {
		return fmt.Errorf("%w: answer with one of\n%s", err, choicesSaid(notAChoice.Question, now))
	}
	return labelRemedy(err)
}

func (a *app) asking(cmd *cobra.Command, given accounts.Answer) accounts.Ask {
	return func(q accounts.Question) (accounts.Answer, error) {
		switch {
		case given != (accounts.Answer{}):
			return given, nil
		case a.TerminalInput(cmd.InOrStdin()):
			return askWhich(cmd.InOrStdin(), cmd.ErrOrStderr(), q, a.Now())
		}
		return accounts.Answer{}, fmt.Errorf("%w: answer with one of\n%s", &accounts.QuestionError{Question: q}, choicesSaid(q, a.Now()))
	}
}

func choicesSaid(q accounts.Question, now time.Time) string {
	rows := [][]string{{"--new", "a new account"}}
	for _, c := range q.Choices {
		rows = append(rows, []string{"--returning " + c.ID, choiceSaid(c, now)})
	}
	var table strings.Builder
	_ = writeTable(&table, rows)
	var lines []string
	for line := range strings.Lines(table.String()) {
		lines = append(lines, "  "+strings.TrimSuffix(line, "\n"))
	}
	return strings.Join(lines, "\n")
}

func choiceSaid(c identity.Entry, now time.Time) string {
	said := prose.Quoted(cmp.Or(c.Label, c.ID))
	if !c.Removed.IsZero() {
		said += ", last seen " + prose.DayMonthYear(c.Removed.In(now.Location()))
	}
	return said
}

func askWhich(in io.Reader, prompt io.Writer, q accounts.Question, now time.Time) (accounts.Answer, error) {
	launch.Notice(prompt, (&accounts.QuestionError{Question: q}).Error())
	_, _ = fmt.Fprintln(prompt, "  1. a new account")
	for i, c := range q.Choices {
		_, _ = fmt.Fprintf(prompt, "  %d. %s\n", i+2, choiceSaid(c, now))
	}
	lines := bufio.NewScanner(in)
	for {
		_, _ = fmt.Fprintf(prompt, "Which is it (1-%d)? ", len(q.Choices)+1)
		if !lines.Scan() {
			return accounts.Answer{}, fmt.Errorf("read the answer: %w", cmp.Or(lines.Err(), io.ErrUnexpectedEOF))
		}
		n, err := strconv.Atoi(strings.TrimSpace(lines.Text()))
		switch {
		case err != nil || n < 1 || n > len(q.Choices)+1:
			continue
		case n == 1:
			return accounts.Answer{New: true}, nil
		}
		return accounts.Answer{ID: q.Choices[n-2].ID}, nil
	}
}

func (a *app) replaceToken(cmd *cobra.Command, id string) error {
	cfg, err := a.loadConfig()
	if err != nil {
		return err
	}
	registry, err := a.registry(cmd)
	if err != nil {
		return err
	}
	err = registry.SetToken(cmd.Context(), cfg, id)
	if other, ok := errors.AsType[*accounts.OtherSubscriptionError](err); ok {
		if other.OtherConfigured {
			return fmt.Errorf("%w: give it %s with %s", err, other.OtherID, a.command("accounts token", other.OtherID))
		}
		return fmt.Errorf("%w, with switchboard accounts add <label>", err)
	}
	if err != nil {
		return a.notConfigured(err, id, findTheID)
	}
	_, err = io.WriteString(cmd.OutOrStdout(), "saved "+id+"'s token\n")
	return err
}

func (a *app) notConfigured(err error, id, otherwise string) error {
	if !errors.Is(err, config.ErrNotConfigured) {
		return err
	}
	if cfg, loadErr := a.loadConfig(); loadErr == nil {
		if other, ok := cfg.Accounts.InAnotherCase(id); ok {
			return fmt.Errorf("%w: %s is; give an id in its own case", err, other.ID)
		}
	}
	if otherwise == "" {
		return err
	}
	return fmt.Errorf("%w: %s", err, otherwise)
}

const findTheID = "switchboard accounts lists each account's id"

func labelRemedy(err error) error {
	if errors.Is(err, config.ErrBlankLabel) {
		return fmt.Errorf("%w: give one that shows", err)
	}
	return err
}

func (a *app) editAccount(cmd *cobra.Command, id string, flags editFlags) error {
	registry, err := a.registry(cmd)
	if err != nil {
		return err
	}
	change, err := a.editChange(cmd, flags)
	if err != nil {
		if unknown := registry.Configured(id); unknown != nil {
			return a.notConfigured(unknown, id, findTheID)
		}
		return err
	}
	edited, err := registry.Edit(id, change)
	if err != nil {
		return a.notConfigured(labelRemedy(err), id, findTheID)
	}
	said := editedSays(edited) + a.leftSays(edited, registry.Tokens.Read)
	if edited.FormerPrimary != "" {
		said += a.runningSessions(edited, registry.Tokens.Read)
		warnNoToken(cmd.ErrOrStderr(), id, registry.Tokens.Read)
	}
	_, err = io.WriteString(cmd.OutOrStdout(), said+"\n")
	return err
}

func (a *app) editChange(cmd *cobra.Command, flags editFlags) (accounts.Change, error) {
	change, err := flags.change(cmd.Flags().Changed, a.editFlagNames())
	if err != nil || change.Pool == nil {
		return change, err
	}
	pool, err := a.accountsPool(*change.Pool)
	change.Pool = &pool
	return change, err
}

// A running session keeps the token launch chose as Claude Code's own until it
// restarts. What the router said of each account as it started can't be had, so
// heldBack hedges for it.
func (a *app) runningSessions(e accounts.Edited, readToken func(id string) (tokens.Token, error)) string {
	before := e.Before
	if len(before.Pools) > 0 {
		inPool := *before
		inPool.Accounts = before.Accounts.InPool(e.Now.Pool)
		before = &inPool
	}
	own, ok := launch.Route{Config: before, Token: readToken, Pause: a.Pause}.OwnAccount()
	if !ok {
		return ""
	}
	const (
		running  = "sessions running through the router"
		outside  = ", so what they send outside the conversation, such as artifacts and uploads, still goes out "
		heldBack = "; where the router held back the account a session was to start on, or didn't route that account yet, " +
			"the session started on another account's token, unless every account was so"
	)
	if own.ID == e.FormerPrimary {
		return "\n" + running + " keep " + own.ID + "'s token as Claude Code's own until they restart" + outside + "on " + own.ID + heldBack
	}
	pinned := otherWithAToken(before.Accounts, own.ID, readToken)
	switch {
	case own.ID == e.Now.ID && !pinned:
		return ""
	case own.ID == e.Now.ID:
		return "\n" + e.FormerPrimary + " has no usable token, so " + running + " pinned to another account " +
			"started on their pinned account's token as Claude Code's own, and keep it until they restart" + outside + "there" + heldBack
	}
	var orPinned string
	if pinned {
		orPinned = ", or, pinned, on their pinned account's token"
	}
	return "\n" + e.FormerPrimary + " has no usable token, so " + running + " started on " + own.ID +
		"'s, the first account with one" + orPinned + ", as Claude Code's own, and keep it until they restart" + outside + "there" + heldBack
}

func otherWithAToken(among config.Accounts, id string, readToken func(id string) (tokens.Token, error)) bool {
	return slices.ContainsFunc(among, func(a config.Account) bool {
		if a.ID == id {
			return false
		}
		_, err := readToken(a.ID)
		return err == nil
	})
}

func warnNoToken(w io.Writer, primary string, readToken func(id string) (tokens.Token, error)) {
	if _, err := readToken(primary); err != nil {
		launch.Warn(w, primary+", the primary now, has no usable token", err,
			"new sessions take another account's as Claude Code's own until it has one: switchboard accounts token "+primary)
	}
}

func editedSays(e accounts.Edited) string {
	if !e.Changed() {
		return e.Now.ID + " has every value given already, so nothing changed"
	}
	var changed []string
	if e.Was.Label != e.Now.Label {
		changed = append(changed, labelChanged(e))
	}
	moved := !config.SamePool(e.Was.Pool, e.Now.Pool)
	if moved {
		changed = append(changed, nowAndWas("pool", poolLabel(e.Before.Pools, e.Now.Pool), poolLabel(e.Before.Pools, e.Was.Pool)))
	}
	if e.KeptPrimary != "" {
		changed = append(changed, "marked "+e.KeptPrimary+" the primary there, which it stays")
	}
	switch {
	case e.Was.Plan != e.Now.Plan:
		changed = append(changed, nowAndWas("plan", planSaid(e.Now.Plan), planSaid(e.Was.Plan)))
	case e.Unaliased != "":
		changed = append(changed, nowAndWas("plan", planSaid(e.Now.Plan), "written "+e.Unaliased))
	}
	switch {
	case e.FormerPrimary != "":
		changed = append(changed, "the primary in place of "+e.FormerPrimary)
	case e.Marked && moved:
		changed = append(changed, "marked the primary there, as the first in it")
	case e.Now.Primary && moved:
		changed = append(changed, "the primary there too, as the first in it")
	case e.Marked:
		changed = append(changed, "marked the primary, which it was as the first with none marked")
	}
	if e.Was.Reserve != e.Now.Reserve {
		changed = append(changed, nowAndWas("reserve", reserveSaid(e.Now.Reserve), reserveSaid(e.Was.Reserve)))
	}
	return "edited " + e.Now.ID + ": " + strings.Join(changed, ", ")
}

// An account's pool is configured, so no accounts record is needed.
func poolLabel(pools config.Pools, id string) string {
	return prose.Clean(status.PoolLabels(pools, func() identity.Record { return identity.Record{} })(id))
}

func nowAndWas(name, now, was string) string {
	return name + " " + now + " (was " + was + ")"
}

func labelChanged(e accounts.Edited) string {
	now, was := labelSaid(e.Now.Label, e.NowLabelled), labelSaid(e.Was.Label, e.WasLabelled)
	if now != was && !e.NowLabelled {
		now += ", shown by its id"
	}
	return labelEdited(now, was)
}

func labelEdited(now, was string) string {
	if now == was {
		return "label " + now + " (was written untidily)"
	}
	return nowAndWas("label", now, was)
}

func labelSaid(label string, written bool) string {
	if !written {
		return "none"
	}
	return prose.Quoted(label)
}

func planSaid(plan string) string {
	return cmp.Or(plan, config.PlanNone)
}

func reserveSaid(reserve float64) string {
	if reserve == 0 {
		return "none"
	}
	return prose.PercentSet(reserve)
}

func (a *app) removeAccount(cmd *cobra.Command, id string) error {
	registry, err := a.registry(cmd)
	if err != nil {
		return err
	}
	removed, err := registry.Remove(id)
	if err != nil {
		return a.notConfigured(err, id, "")
	}
	said := "removed " + id
	switch {
	case removed.LinkedToGone:
		said += ", and its token file, a link, with the name it led to, " + removed.LinkedTo + ": the file's kept under its other name"
	case removed.LinkedTo != "":
		said += ", and its token file, a link: the file it led to, " + removed.LinkedTo + ", is left as it is"
	case removed.File:
		said += ", and its token file"
	}
	if removed.Primary != "" {
		said += "\n" + primaryNow(removed.Primary, id, registry.Tokens.Read)
	}
	said += emptiedSays(removed.Left)
	_, err = io.WriteString(cmd.OutOrStdout(), said+"\n")
	return err
}

func emptiedSays(left accounts.Left) string {
	if left.Emptied.ID == "" {
		return ""
	}
	return "\n" + prose.Pool(prose.LabelOr(left.Emptied.Label, left.Emptied.ID)) + " has no accounts now: its sessions aren't routed until one is added to it " +
		"(switchboard accounts add <label> --pool " + prose.Clean(left.Emptied.ID) + ")"
}

func (a *app) leftSays(e accounts.Edited, readToken func(id string) (tokens.Token, error)) string {
	if e.Left.Primary == "" {
		return emptiedSays(e.Left)
	}
	pool := prose.Pool(poolLabel(e.Before.Pools, e.Was.Pool))
	said := "\n" + e.Left.Primary + " is " + pool + "'s primary now"
	if _, err := readToken(e.Now.ID); err != nil {
		return said
	}
	said += "; the sessions running on " + e.Now.ID + "'s token as Claude Code's own are refused now it has left the pool"
	own, ok := launch.Route{Config: leftConfig(e), Token: readToken, Pause: a.Pause}.OwnAccount()
	switch {
	case !ok:
		return said + ", and no account left there has a usable token to resume them on (switchboard accounts token " + e.Left.Primary + ")"
	case own.ID == e.Left.Primary:
		return said + ": resume them, and they start on " + own.ID + "'s" + unlessPassedOver(own.ID)
	}
	return said + ": resume them, and they start on " + own.ID + "'s, the first account there with a usable token, as " +
		e.Left.Primary + " has none" + unlessPassedOver(own.ID)
}

func unlessPassedOver(id string) string {
	return ", or another account's there if the router holds " + id + " back or doesn't route " + id + " yet, unless every account there is so"
}

func leftConfig(e accounts.Edited) *config.Config {
	var left config.Accounts
	for _, acct := range e.Before.Accounts.InPool(e.Was.Pool) {
		if acct.ID != e.Now.ID {
			acct.Primary = acct.ID == e.Left.Primary
			left = append(left, acct)
		}
	}
	return &config.Config{Accounts: left}
}

func primaryNow(primary, removed string, readToken func(id string) (tokens.Token, error)) string {
	if _, err := readToken(primary); err != nil {
		return primary + " is the primary now, but has no usable token: the sessions running on " + removed +
			"'s token aren't routed until it has one (switchboard accounts token " + primary + ")"
	}
	return primary + " is the primary now; the sessions running on " + removed + "'s token stay routed, as " +
		primary + "'s, for a week from when the router takes this up"
}

func (a *app) registry(cmd *cobra.Command) (accounts.Registry, error) {
	registry, err := a.accountFiles()
	if err != nil {
		return accounts.Registry{}, err
	}
	registry.Input = a.tokenInput(cmd.InOrStdin(), cmd.ErrOrStderr())
	registry.Others = (&setup.Setup{Accounts: registry}).OtherOrganizations
	return registry, nil
}

func (a *app) accountFiles() (accounts.Registry, error) {
	path, err := a.configFile()
	if err != nil {
		return accounts.Registry{}, err
	}
	files, err := a.tokens()
	if err != nil {
		return accounts.Registry{}, err
	}
	dir, err := config.StateDir(a.Getenv, a.HomeDir)
	if err != nil {
		return accounts.Registry{}, err
	}
	return accounts.Registry{ConfigPath: path, HomeDir: a.HomeDir, Tokens: files, Record: identity.NewFile(dir), Prober: a.prober, Now: a.Now}, nil
}

func (a *app) prober(upstream string) accounts.Prober {
	return &claude.Prober{Upstream: upstream, Version: a.ClaudeVersion()}
}

func (a *app) tokenInput(stdin io.Reader, stderr io.Writer) accounts.Input {
	if hidden, ok := a.Hidden(stdin); ok {
		return accounts.Input{Hidden: hidden, Prompt: stderr}
	}
	return accounts.Input{Piped: stdin}
}

func (a *app) foreignTokens(ctx context.Context) func(id string) bool {
	source := a.routerSource()
	source.patience = launch.Patience{Answer: cmp.Or(a.Patience.Answer, launch.AskTimeout)}
	docs, err := source.everyPool(ctx)
	if err != nil {
		logger.Debug("can't read the router's documents; telling each token by its file alone", "error", err)
		return func(string) bool { return false }
	}
	moments := make([]status.Moment, len(docs))
	for i, doc := range docs {
		moments[i] = doc.At(a.Now(), claude.Policy())
	}
	return func(id string) bool {
		return slices.ContainsFunc(moments, func(m status.Moment) bool {
			acct, ok := m.Account(id)
			return ok && acct.TokenForeign
		})
	}
}

func accountRows(cfg *config.Config, readToken func(id string) (tokens.Token, error), foreign func(id string) bool) [][]string {
	pooled := status.NamesThePool(len(cfg.Pools))
	head := []string{"ID", "LABEL", "PRIMARY", "TOKEN"}
	if pooled {
		head = slices.Insert(head, 2, "POOL")
	}
	rows := [][]string{head}
	for _, acct := range cfg.Accounts {
		row := []string{acct.ID, prose.Clean(prose.LabelOr(acct.Label, acct.ID)), primary(acct), tokenState(acct.ID, readToken, foreign)}
		if pooled {
			row = slices.Insert(row, 2, poolLabel(cfg.Pools, acct.Pool))
		}
		rows = append(rows, row)
	}
	return rows
}

func primary(acct config.Account) string {
	if acct.Primary {
		return "yes"
	}
	return ""
}

func tokenState(id string, readToken func(id string) (tokens.Token, error), foreign func(id string) bool) string {
	if foreign(id) {
		return prose.ForeignTokenShort
	}
	if _, err := readToken(id); err != nil {
		return err.Error()
	}
	return "usable"
}
