package capture

import (
	"context"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/leeovery/switchboard/internal/accounts"
	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/dashboard/watch"
	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/service"
	"github.com/leeovery/switchboard/internal/setup"
	"github.com/leeovery/switchboard/internal/setup/screen"
	"github.com/leeovery/switchboard/internal/setuptoken"
	"github.com/leeovery/switchboard/internal/shell"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/theme"
	"github.com/leeovery/switchboard/internal/tokens"
)

// A setupScreen is named after its frame. Every step before the one it opens on
// is passed through.
type setupScreen struct {
	name  string
	size  watch.Size
	step  dashboard.SetupStep
	steps func(now time.Time) setupSteps
	// waited is how long before the moment the keys are pressed, as a card
	// counts its wait.
	keys   []tea.KeyPressMsg
	waited time.Duration
	// card is the card the keys leave open, "" for none.
	card, cardKeys string
}

// setup-token-paste-160 has no frame: it's laid out as frame 2.
var setupScreens = []setupScreen{
	{name: "setup-add-first-160", size: wide(37), step: dashboard.SetupAccounts, steps: firstRun, keys: slices.Concat(typingWork(), []tea.KeyPressMsg{tabKey}), card: "ADD AN ACCOUNT", cardKeys: "tab next   enter create token   esc cancel"},
	{name: "setup-token-waiting-160", size: wide(37), step: dashboard.SetupAccounts, steps: makingPersonal(nil), keys: addingPersonal(), waited: 21 * time.Second, card: "NEW TOKEN · PERSONAL", cardKeys: "o reopen window   p paste a token   esc cancel"},
	{name: "setup-token-failed-160", size: wide(37), step: dashboard.SetupAccounts, steps: makingPersonal(&personalNotMade), keys: addingPersonal(), card: "NEW TOKEN · PERSONAL", cardKeys: "enter try again   p paste a token   esc cancel"},
	{name: "setup-token-paste-160", size: wide(37), step: dashboard.SetupAccounts, steps: makingPersonal(&personalNotMade), keys: slices.Concat(addingPersonal(), keysOf("p"), keysOf(strings.Split("test-token-personal", "")...)), card: "PASTE A TOKEN · PERSONAL", cardKeys: "enter save   esc cancel"},
	{name: "setup-review-160", size: wide(37), step: dashboard.SetupAccounts, steps: reviewed, keys: keysOf("j", "j")},
	{name: "setup-edit-160", size: wide(37), step: dashboard.SetupAccounts, steps: reviewed, keys: slices.Concat(keysOf("j", "e"), []tea.KeyPressMsg{tabKey, leftKey, leftKey}), card: "EDIT PERSONAL", cardKeys: "tab next   ←→ select   enter save   esc cancel"},
	{name: "setup-add-160", size: wide(37), step: dashboard.SetupAccounts, steps: pooledReview, keys: addingAcme3(), card: "ADD AN ACCOUNT", cardKeys: "tab next   enter create token   esc cancel"},
	{name: "setup-add-one-pool-160", size: wide(37), step: dashboard.SetupAccounts, steps: onePoolReview, keys: addingSpare(), card: "ADD AN ACCOUNT", cardKeys: "tab next   enter create token   esc cancel"},
	{name: "setup-new-pool-160", size: wide(37), step: dashboard.SetupAccounts, steps: pooledReview, keys: makingClient(), card: "NEW POOL", cardKeys: "tab next   enter create pool   esc back"},
	{name: "setup-edit-pool-160", size: wide(37), step: dashboard.SetupAccounts, steps: pooledReview, keys: slices.Concat(repeated(downKey, 4), keysOf("e"), repeated(tabKey, 2)), card: "EDIT ACME 2", cardKeys: "tab next   ←→ select   enter save   esc cancel"},
	{name: "setup-reserve-160", size: wide(37), step: dashboard.SetupAccounts, steps: addingThree, keys: slices.Concat(addedThree(), repeated(upKey, 2), keysOf("p"), []tea.KeyPressMsg{enterKey}, keysOf("5", "%")), card: "RESERVE · WORK", cardKeys: "enter save   esc no reserve"},
	{name: "setup-priming-160", size: wide(37), step: dashboard.SetupPriming, steps: accountsPassed},
	{name: "setup-service-160", size: wide(37), step: dashboard.SetupService, steps: everyStepPassed},
	{name: "setup-skill-160", size: wide(37), step: dashboard.SetupSkill, steps: everyStepPassed},
	{name: "setup-link-offer-160", size: wide(37), step: dashboard.SetupLink, steps: linkLeft, card: "ADD A LINE TO ~/.zshrc", cardKeys: "enter add it   n I'll add it myself"},
	{name: "setup-link-by-hand-160", size: wide(37), step: dashboard.SetupLink, steps: linkLeft, keys: keysOf("n")},
	{name: "setup-link-done-160", size: wide(37), step: dashboard.SetupLink, steps: linkThrough},
	{name: "setup-done-160", size: wide(37), step: dashboard.SetupPriming, steps: linkLeft, keys: slices.Concat(repeated(enterKey, 2), keysOf("n"), repeated(enterKey, 3))},
	{name: "setup-priming-skipped-160", size: wide(37), step: dashboard.SetupPriming, steps: everyAccountUltra, keys: slices.Concat(repeated(enterKey, 1), keysOf("n"), repeated(enterKey, 3))},
}

type setupShown struct {
	step           dashboard.SetupStep
	steps          setupSteps
	waited         time.Duration
	card, cardKeys string
}

func typingWork() []tea.KeyPressMsg {
	return slices.Concat(keysOf("W", "o", "r", "k"), []tea.KeyPressMsg{tabKey, leftKey})
}

func addingAcme3() []tea.KeyPressMsg {
	return slices.Concat(
		repeated(downKey, 5), []tea.KeyPressMsg{enterKey},
		keysOf(strings.Split("Acme 3", "")...), []tea.KeyPressMsg{tabKey, leftKey},
		[]tea.KeyPressMsg{tabKey, rightKey},
	)
}

func addingSpare() []tea.KeyPressMsg {
	return slices.Concat(
		repeated(downKey, 3), []tea.KeyPressMsg{enterKey},
		keysOf(strings.Split("Spare", "")...), []tea.KeyPressMsg{tabKey}, repeated(leftKey, 2),
		[]tea.KeyPressMsg{tabKey},
	)
}

func makingClient() []tea.KeyPressMsg {
	return slices.Concat(
		repeated(downKey, 5), []tea.KeyPressMsg{enterKey},
		keysOf(strings.Split("Client 1", "")...), []tea.KeyPressMsg{tabKey, leftKey},
		[]tea.KeyPressMsg{tabKey}, repeated(rightKey, 2), []tea.KeyPressMsg{enterKey},
		keysOf(strings.Split("Client", "")...), []tea.KeyPressMsg{tabKey},
		keysOf(strings.Split("~/Code/client", "")...),
	)
}

func addingPersonal() []tea.KeyPressMsg {
	return slices.Concat(
		typingWork(), []tea.KeyPressMsg{enterKey},
		[]tea.KeyPressMsg{downKey, enterKey},
		keysOf(strings.Split("Personal", "")...), []tea.KeyPressMsg{tabKey}, repeated(leftKey, 2), []tea.KeyPressMsg{enterKey},
	)
}

func addedThree() []tea.KeyPressMsg {
	adding := func(label string, lefts int) []tea.KeyPressMsg {
		return slices.Concat(
			[]tea.KeyPressMsg{downKey, enterKey},
			keysOf(strings.Split(label, "")...),
			[]tea.KeyPressMsg{tabKey}, repeated(leftKey, lefts), []tea.KeyPressMsg{enterKey},
		)
	}
	return slices.Concat(typingWork(), []tea.KeyPressMsg{enterKey}, adding("Personal", 2), adding("Side", 3))
}

func (s setupScreen) called() string {
	return s.name
}

// The moment of setup's frames, which their clock shows and their tokens' years
// count from.
func setupMoment() time.Time {
	return time.Date(2026, time.October, 27, 17, 42, 0, 0, time.Local)
}

func (s setupScreen) made(func() accountWorlds) Fixture {
	now := setupMoment()
	return Fixture{Name: s.name, Size: s.size, now: now, theme: framesTheme(), keys: s.keys, setup: &setupShown{step: s.step, steps: s.steps(now), waited: s.waited, card: s.card, cardKeys: s.cardKeys}}
}

// settleSetup runs setup's screen to the fixture's moment. Its timers never
// fire.
func (f Fixture) settleSetup(size watch.Size) screen.Model {
	steps := f.setup.steps
	steps.saved = &setupSaved{}
	untold := steps.told()
	clock := &clock{now: ago(f.now, f.setup.waited)}
	cfg := screen.Config{
		Steps: steps,
		Step:  f.setup.step,
		Now:   clock.read,
		After: held,
		Await: func(wait tea.Cmd) tea.Cmd {
			if untold == 0 {
				return nil
			}
			untold--
			return wait
		},
		Size: screen.Size{Width: size.Width, Height: size.Height},
	}
	if !f.colourless {
		cfg.Pair = &theme.Pair{Light: f.theme, Dark: f.theme}
	}
	m := screen.New(context.Background(), cfg)
	m = deliver(m, run(m.Init())...)
	if !f.colourless {
		m = deliver(m, tea.BackgroundColorMsg{Color: terminalBackground})
	}
	for _, key := range f.keys {
		m = deliver(m, tea.Msg(key))
	}
	clock.now = f.now
	return m
}

// setupSteps fakes setup's steps: they answer at once, and read, run and write
// nothing. makings are keyed by the name a token's cards give the account.
type setupSteps struct {
	standing setup.RouterStanding
	review   setup.Review
	checked  map[string]setup.TokenStanding
	day      config.Day
	service  setup.Serviced
	skill    setup.Said
	link     setup.LinkFound
	hook     setup.Said
	makings  map[string]setupMaking
	saved    *setupSaved
}

// A setupMaking with no ends holds after its steps, as setup-token waits on the
// approval.
type setupMaking struct {
	steps []setup.Making
	ends  *setup.Tokened
}

// told is how many messages the makings send: settleSetup hears that many, then
// holds its listening.
func (s setupSteps) told() int {
	n := 0
	for _, making := range s.makings {
		n += len(making.steps)
		if making.ends != nil {
			n++
		}
	}
	return n
}

// setupSaved's primary is "" where no account has been marked since.
type setupSaved struct {
	mu       sync.Mutex
	accounts []setup.Reviewed
	primary  string
}

func (s *setupSaved) add(f setup.TokenFor, id string, at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := f.Account
	s.accounts = append(s.accounts, setup.Reviewed{ID: id, Label: a.Label, Plan: a.Plan, Pool: a.Pool, Token: read(status.TokenYearFrom(at))})
	if a.Primary {
		s.primary = id
	}
}

func (s *setupSaved) mark(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.primary = id
}

// over allows a nil s, as outside a settle.
func (s *setupSaved) over(given []setup.Reviewed) []setup.Reviewed {
	if s == nil {
		return slices.Clone(given)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	accounts := slices.Concat(given, s.accounts)
	if s.primary != "" {
		for i := range accounts {
			accounts[i].Primary = accounts[i].ID == s.primary
		}
	}
	return accounts
}

func makingPersonal(ends *setup.Tokened) func(time.Time) setupSteps {
	return func(now time.Time) setupSteps {
		steps := firstRun(now)
		steps.makings = map[string]setupMaking{
			"Work": {
				steps: []setup.Making{
					{Step: setup.AddressReady, Opened: setuptoken.OpenedInBrowser, For: "Work"},
					{Step: setup.AwaitingApproval}, {Step: setup.TokenMade}, {Step: setup.CheckingToken},
				},
				ends: &setup.Tokened{Result: setup.TokenSaved},
			},
			"Personal": {
				steps: []setup.Making{
					{Step: setup.AddressReady, Opened: setuptoken.OpenedPrivately, Browser: "Firefox", For: "Personal", SignedIn: "Work", Private: true},
					{Step: setup.AwaitingApproval},
				},
				ends: ends,
			},
		}
		return steps
	}
}

func addingThree(now time.Time) setupSteps {
	steps := firstRun(now)
	steps.makings = map[string]setupMaking{}
	for _, label := range []string{"Work", "Personal", "Side"} {
		steps.makings[label] = setupMaking{
			steps: []setup.Making{
				{Step: setup.AddressReady, Opened: setuptoken.OpenedInBrowser, For: label},
				{Step: setup.AwaitingApproval}, {Step: setup.TokenMade}, {Step: setup.CheckingToken},
			},
			ends: &setup.Tokened{Result: setup.TokenSaved},
		}
	}
	return steps
}

// Shown's leading spaces are how setup-token sets its text in from the edge.
var personalNotMade = setup.Tokened{
	Result: setup.TokenNotMade,
	Why:    "setup-token showed an error",
	Shown:  []string{" OAuth error: Request failed with status code 400", " Press Enter to retry."},
}

func read(year status.TokenYear) setup.TokenStanding {
	return setup.TokenStanding{State: setup.TokenRead, Year: year}
}

func firstRun(now time.Time) setupSteps {
	return setupSteps{standing: setup.RouterStanding{State: setup.RouterDown}, review: setup.Review{At: now}}
}

func reviewed(now time.Time) setupSteps {
	until := now.AddDate(0, 0, 21)
	year := status.TokenYear{Taken: until.AddDate(-1, 0, 0), GoodUntil: until}
	return setupSteps{
		standing: setup.RouterStanding{State: setup.RouterHealthy},
		review: setup.Review{At: now, Accounts: []setup.Reviewed{
			{ID: "work", Label: "Work", Plan: config.PlanUltra, Reserve: 0.05, Primary: true, Token: read(status.TokenYear{})},
			{ID: "personal", Label: "Personal", Token: read(year)},
			{ID: "side", Label: "Side", Plan: config.PlanPro, Token: read(status.TokenYear{})},
		}},
		checked: map[string]setup.TokenStanding{
			"work":     {State: setup.TokenWorking},
			"personal": {State: setup.TokenWorking, Year: year},
			"side":     {State: setup.TokenNotTaken},
		},
	}
}

func pooledReview(now time.Time) setupSteps {
	steps := reviewed(now)
	const home = "/home/user"
	steps.review.Pools = config.Pools{
		{ID: "b2n8", Label: "Default"},
		{ID: "q7mt", Label: "Acme", Dirs: []string{home + "/Code/acme"}, WrittenDirs: []string{"~/Code/acme"}},
	}
	steps.review.First = "b2n8"
	accounts := slices.Clone(steps.review.Accounts)
	for i := range accounts {
		accounts[i].Pool = "b2n8"
	}
	steps.review.Accounts = append(accounts,
		setup.Reviewed{ID: "acme1", Label: "Acme 1", Plan: config.PlanUltra, Primary: true, Pool: "q7mt", Token: read(status.TokenYear{})},
		setup.Reviewed{ID: "acme2", Label: "Acme 2", Plan: config.PlanUltra, Pool: "q7mt", Token: read(status.TokenYear{})},
	)
	steps.checked = maps.Clone(steps.checked)
	steps.checked["acme1"] = setup.TokenStanding{State: setup.TokenWorking}
	steps.checked["acme2"] = setup.TokenStanding{State: setup.TokenWorking}
	return steps
}

func onePoolReview(now time.Time) setupSteps {
	steps := reviewed(now)
	steps.review.Pools, steps.review.First = config.Pools{{ID: "b2n8", Label: "Default"}}, "b2n8"
	accounts := slices.Clone(steps.review.Accounts)
	for i := range accounts {
		accounts[i].Pool = "b2n8"
	}
	steps.review.Accounts = accounts
	return steps
}

func accountsPassed(now time.Time) setupSteps {
	working := setup.TokenStanding{State: setup.TokenWorking}
	return setupSteps{
		standing: setup.RouterStanding{State: setup.RouterDown},
		review: setup.Review{At: now, Accounts: []setup.Reviewed{
			{ID: "work", Label: "Work", Primary: true, Reserve: 0.05, Token: read(status.TokenYear{})},
			{ID: "personal", Label: "Personal", Token: read(status.TokenYear{})},
			{ID: "side", Label: "Side", Token: read(status.TokenYear{})},
		}},
		checked: map[string]setup.TokenStanding{"work": working, "personal": working, "side": working},
		day:     config.Day{Start: 8 * time.Hour, End: 23 * time.Hour},
	}
}

func everyStepPassed(now time.Time) setupSteps {
	steps := accountsPassed(now)
	steps.standing = setup.RouterStanding{State: setup.RouterHealthy}
	health := router.Health{OK: true, Listen: "127.0.0.1:4747", Version: "0.2.10"}
	steps.service = setup.Serviced{
		Said: []setup.Said{
			setup.ServiceInstalled(plistFromHome()),
			setup.Reinstalled(setup.PlistHad([]string{"no ProcessType"}), "--log-level"),
			setup.RouterUp(health),
		},
		Router: &health,
	}
	steps.skill = setup.Said{Mark: setup.Done, Label: "Installed", Detail: "~/.claude/skills/switchboard/SKILL.md"}
	return steps
}

func plistFromHome() string {
	svc, err := service.New(service.Config{GOOS: "darwin", Home: "~"})
	if err != nil {
		panic(err)
	}
	return svc.Plist()
}

func linkLeft(now time.Time) setupSteps {
	steps := everyStepPassed(now)
	steps.skill = setup.Said{Mark: setup.Done, Label: "Up to date", Detail: "~/.claude/skills/switchboard/SKILL.md"}
	const home = "/home/user"
	steps.link = setup.LinkFound{
		Made: setup.LinkCreated,
		Said: []setup.Said{linkMade},
		Shell: setup.ShellFound{
			Situation: setup.OfferLine,
			Said:      setup.Said{Mark: setup.Warning, Label: "Your shell", Detail: "runs Claude Code's own claude, ~/.local/bin/claude, so its sessions aren't routed"},
			File:      home + "/.zshrc",
			Where:     "~/.zshrc",
			Line:      shell.Line(shell.Zsh, shell.InitFile(home+"/.local/share/switchboard/shell", shell.Zsh), home),
			Dir:       "$HOME/.local/share/switchboard/bin",
		},
	}
	steps.hook = hookInstalled
	return steps
}

func everyAccountUltra(now time.Time) setupSteps {
	steps := linkLeft(now)
	steps.review.Accounts = slices.Clone(steps.review.Accounts)
	for i := range steps.review.Accounts {
		steps.review.Accounts[i].Plan = config.PlanUltra
	}
	return steps
}

var linkMade = setup.Said{Mark: setup.Done, Label: "Link", Detail: "~/.local/share/switchboard/bin/claude → switchboard"}

func linkThrough(now time.Time) setupSteps {
	steps := everyStepPassed(now)
	steps.link = setup.LinkFound{
		Made: setup.LinkCreated,
		Said: []setup.Said{linkMade},
		Shell: setup.ShellFound{
			Situation: setup.Through,
			Said:      setup.Said{Mark: setup.Done, Label: "Your shell", Detail: "runs switchboard's claude: asked just now, as a new terminal starts it"},
		},
	}
	steps.hook = hookInstalled
	return steps
}

var hookInstalled = setup.Said{Mark: setup.Done, Label: "Hooks", Detail: "Claude Code says when a session doesn't start through switchboard, and how the pool's pace stands · ~/.claude/settings.json"}

func (s setupSteps) Standing(context.Context) (setup.RouterStanding, error) {
	return s.standing, nil
}

func (s setupSteps) Review() (setup.Review, error) {
	review := s.review
	review.Accounts = s.saved.over(review.Accounts)
	review = review.Resolved()
	for i, a := range review.Accounts {
		review.Accounts[i].Token = a.Token.Of(testToken(a.ID))
	}
	return review, nil
}

// An account checked leaves out has the zero standing, so a fixture that omits
// one shows it.
func (s setupSteps) ReviewOf(_ context.Context, id string) (setup.Reviewed, error) {
	review, _ := s.Review()
	i := slices.IndexFunc(review.Accounts, func(a setup.Reviewed) bool { return a.ID == id })
	if i < 0 {
		return setup.Reviewed{}, config.NotConfigured(id)
	}
	row := review.Accounts[i]
	checked := s.checked[id]
	if i >= len(s.review.Accounts) {
		checked = setup.TokenStanding{State: setup.TokenWorking, Year: row.Token.Year}
	}
	row.Token = checked.Of(testToken(id))
	return row, nil
}

// A placeholder, never shown.
func testToken(id string) tokens.Token {
	token, _ := tokens.Parse("test-token-" + id)
	return token
}

func (s setupSteps) Priming() (setup.Primed, error) {
	review, err := s.Review()
	if err != nil {
		return setup.Primed{}, err
	}
	return setup.Primed{Day: s.day, Skipped: review.SkipsPriming()}, nil
}

func (s setupSteps) SetDay(day string) (config.Day, error) {
	return config.ParseDay(day)
}

func (s setupSteps) Service(context.Context) (setup.Serviced, error) {
	return s.service, nil
}

func (s setupSteps) Skill() (setup.Said, error) {
	return s.skill, nil
}

func (s setupSteps) Link(context.Context) (setup.LinkFound, error) {
	return s.link, nil
}

func (s setupSteps) AskAgain(context.Context, setup.LinkFound) (setup.LinkFound, error) {
	return s.link, nil
}

func (s setupSteps) AddLine(found setup.LinkFound) (setup.LinkFound, error) {
	return found, nil
}

func (s setupSteps) Hooks() setup.Said {
	return s.hook
}

func (s setupSteps) CheckAdding(adding setup.Adding) (accounts.Adding, error) {
	plan, err := config.ParsePlan(adding.Plan)
	account := config.NewAccount{Label: adding.Label, Plan: plan, Pool: adding.Pool}
	return accounts.Adding{Account: account, NewPool: adding.NewPool}, err
}

func (s setupSteps) CheckPool(pool accounts.NewPool) (setup.CheckedPool, error) {
	return setup.CheckedPool{Dirs: pool.Dirs}, nil
}

// With no end the making returns cancelled, but settleSetup's listening is held
// by then, so it's never heard and nothing is left running.
func (s setupSteps) MakeToken(_ context.Context, f setup.TokenFor, report func(setup.Making)) (setup.Tokened, error) {
	making := s.makings[f.Name()]
	for _, at := range making.steps {
		report(at)
	}
	if making.ends == nil {
		return setup.Tokened{Result: setup.TokenCancelled}, nil
	}
	ended := *making.ends
	if ended.Result == setup.TokenSaved && f.Add {
		ended.ID = strings.ToLower(f.Account.Label)
		s.saved.add(f, ended.ID, s.review.At)
	}
	return ended, nil
}

func (s setupSteps) Answer(context.Context, *setup.Asked, accounts.Answer) (setup.Tokened, error) {
	return setup.Tokened{Result: setup.TokenCancelled}, nil
}

func (s setupSteps) PasteToken(context.Context, setup.TokenFor, string) (setup.Tokened, error) {
	return setup.Tokened{Result: setup.TokenCancelled}, nil
}

func (s setupSteps) Reopen(context.Context, setup.Making) error {
	return nil
}

func (s setupSteps) EditAccount(id string, edit setup.Edit) (accounts.Edited, error) {
	if edit.Primary && s.saved != nil {
		s.saved.mark(id)
	}
	return accounts.Edited{}, nil
}

func (s setupSteps) RemoveAccount(string) (accounts.Removed, error) {
	return accounts.Removed{}, nil
}
