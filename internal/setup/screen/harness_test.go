package screen

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/leeovery/switchboard/internal/accounts"
	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/setup"
	"github.com/leeovery/switchboard/internal/setuptoken"
	switchstatus "github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/theme"
	"github.com/leeovery/switchboard/internal/tokens"
)

// An hour east of UTC.
var start = time.Date(2026, 10, 27, 17, 42, 0, 0, time.FixedZone("UTC+1", 60*60))

var (
	serviceInstalled = setup.Said{Mark: setup.Done, Label: "Installed", Detail: "~/Library/LaunchAgents/io.github.leeovery.switchboard.plist"}
	routerHealthy    = setup.Said{Mark: setup.Done, Label: "Router", Detail: "healthy · 127.0.0.1:4747 · v0.2.10"}
	health           = router.Health{OK: true, Listen: "127.0.0.1:4747", Version: "0.2.10"}
	routerUnstarted  = setup.Said{Mark: setup.Failed, Label: "Router", Detail: "not running, and one couldn't start as the service runs it"}
)

var (
	installed    = setup.Said{Mark: setup.Done, Label: "Installed", Detail: "~/.claude/skills/switchboard/SKILL.md"}
	updated      = setup.Said{Mark: setup.Done, Label: "Updated", Detail: "~/.claude/skills/switchboard/SKILL.md"}
	upToDate     = setup.Said{Mark: setup.Done, Label: "Up to date", Detail: "~/.claude/skills/switchboard/SKILL.md"}
	errNoSkill   = errors.New("create the skill's directory: mkdir ~/.claude: not a directory")
	notWritten   = setup.Said{Mark: setup.Failed, Label: "Not installed", Detail: errNoSkill.Error()}
	errNoService = errors.New("the router couldn't start: the config doesn't parse")
	errNoConfig  = errors.New("read the config: the config doesn't parse")
)

type harness struct {
	t      *testing.T
	model  Model
	clock  *fakeClock
	steps  *fakeSteps
	timers []timer
	waits  []tea.Cmd
}

type timer struct {
	delay time.Duration
	msg   tea.Msg
}

func newHarness(t *testing.T, step dashboard.SetupStep) *harness {
	t.Helper()
	h := &harness{t: t, clock: &fakeClock{now: start}, steps: newFakeSteps()}
	h.model = New(t.Context(), h.config(step))
	t.Cleanup(h.model.jobs.wait)
	h.update(tea.WindowSizeMsg{Width: 160, Height: 37})
	return h
}

func (h *harness) config(step dashboard.SetupStep) Config {
	return Config{Steps: h.steps, Step: step, Now: h.clock.Now, After: h.arm, Await: h.hold, Size: Size{Width: 80, Height: 24}}
}

func (h *harness) arm(d time.Duration, msg tea.Msg) tea.Cmd {
	h.timers = append(h.timers, timer{delay: d, msg: msg})
	return nil
}

func (h *harness) hold(wait tea.Cmd) tea.Cmd {
	h.waits = append(h.waits, wait)
	return nil
}

func (h *harness) hear() {
	h.t.Helper()
	if len(h.waits) == 0 {
		h.t.Fatal("nothing waits on a token's making")
	}
	wait := h.waits[0]
	h.waits = h.waits[1:]
	heard := make(chan []tea.Msg, 1)
	go func() { heard <- h.run(wait) }()
	select {
	case msgs := <-heard:
		h.deliver(msgs...)
	case <-time.After(time.Minute):
		h.t.Fatal("a minute on, the token's making had told nothing more")
	}
}

func (h *harness) hearAll(n int) {
	h.t.Helper()
	for range n {
		h.hear()
	}
}

func (h *harness) start() {
	h.t.Helper()
	h.deliver(h.run(h.model.Init())...)
}

func (h *harness) update(msg tea.Msg) []tea.Msg {
	h.t.Helper()
	next, cmd := h.model.Update(msg)
	h.model = next.(Model)
	return h.run(cmd)
}

const mostDelivered = 10_000

func (h *harness) deliver(msgs ...tea.Msg) {
	h.t.Helper()
	for delivered := 0; len(msgs) > 0; delivered++ {
		if delivered == mostDelivered {
			h.t.Fatalf("delivered %d messages and the model sends more, the next %T: a loop that never ends", delivered, msgs[0])
		}
		msgs = append(msgs[1:], h.update(msgs[0])...)
	}
}

func (h *harness) run(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	switch msg := cmd().(type) {
	case nil:
		return nil
	case tea.BatchMsg:
		var msgs []tea.Msg
		for _, c := range msg {
			msgs = append(msgs, h.run(c)...)
		}
		return msgs
	default:
		return []tea.Msg{msg}
	}
}

var named = map[string]tea.KeyPressMsg{
	"ctrl+c":    {Code: 'c', Mod: tea.ModCtrl},
	"enter":     {Code: tea.KeyEnter},
	"esc":       {Code: tea.KeyEscape},
	"tab":       {Code: tea.KeyTab},
	"backspace": {Code: tea.KeyBackspace},
	"left":      {Code: tea.KeyLeft},
	"right":     {Code: tea.KeyRight},
	"end":       {Code: tea.KeyEnd},
	"pgdown":    {Code: tea.KeyPgDown},
	"pgup":      {Code: tea.KeyPgUp},
}

func (h *harness) press(key string) []tea.Msg {
	h.t.Helper()
	if k, ok := named[key]; ok {
		return h.update(k)
	}
	return h.update(tea.KeyPressMsg{Code: []rune(key)[0], Text: key})
}

func (h *harness) typeIn(text string) {
	h.t.Helper()
	for _, r := range text {
		h.pressAndDeliver(string(r))
	}
}

func (h *harness) pressAndDeliver(key string) {
	h.t.Helper()
	h.deliver(h.press(key)...)
}

func (h *harness) rows() []string {
	h.t.Helper()
	content := h.model.View().Content
	rows := strings.Split(ansi.Strip(content), "\n")
	for i, row := range rows {
		rows[i] = strings.TrimRight(row, " ")
	}
	return rows
}

func quits(msgs []tea.Msg) bool {
	for _, msg := range msgs {
		if _, ok := msg.(tea.QuitMsg); ok {
			return true
		}
	}
	return false
}

type fakeClock struct {
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	return c.now
}

// fakeSteps fails a call only where its Err field is set. Jobs ask it at once, so its counts
// are kept under mu, and a test sets its answers while no job runs.
type fakeSteps struct {
	mu       sync.Mutex
	standing setup.RouterStanding
	// review marks Primary as the config writes it. Its Unmarked is never read.
	review      setup.Review
	reviewErr   error
	replaced    map[string]int
	checked     map[string]setup.TokenStanding
	checkErr    error
	checks      []string
	day         config.Day
	skipped     bool
	primingErr  error
	set         []string
	setErr      error
	serviced    setup.Serviced
	serviceErr  error
	said        setup.Said
	skillErr    error
	found       setup.LinkFound
	linkErr     error
	again       []setup.LinkFound
	askedOf     []setup.LinkFound
	againErr    error
	lineAdded   setup.LinkFound
	addedOf     []setup.LinkFound
	lineErr     error
	hookSaid    setup.Said
	adds        []setup.Adding
	addErr      error
	pools       []accounts.NewPool
	poolMissing []string
	poolErr     error
	edits       []fakeEdit
	editErr     error
	removes     []string
	removeErr   error
	making      fakeMaking
	asked       chan setup.TokenFor
	reopens     []setup.Making
	reopenErr   error
	// A nil pasteEnds is saved. pasteUntilGone, if set, holds each paste till its context ends.
	pastes         []fakePaste
	pasteEnds      *setup.Tokened
	pasteErr       error
	pasteUntilGone chan<- struct{}
	// A nil answerEnds is saved.
	answers    []fakeAnswer
	answerFor  setup.TokenFor
	answerEnds *setup.Tokened
	standings  int
	reviews    int
	primings   int
	services   int
	skills     int
	links      int
	hooks      int
}

// fakeMaking reports steps, then fails with err, or ends with ends. With neither it holds till
// its context ends or release closes, and then ends as kept, saved if that's nil.
type fakeMaking struct {
	steps                     []setup.Making
	err                       error
	ends                      *setup.Tokened
	kept                      *setup.Tokened
	reported, release, saving chan struct{}
	ended                     chan bool
}

var (
	privately = setup.Making{Step: setup.AddressReady, Address: signIn, Opened: setuptoken.OpenedPrivately, Browser: "Firefox", For: "Personal", SignedIn: "Work", Private: true}
	approving = setup.Making{Step: setup.AwaitingApproval}
	madeIt    = setup.Making{Step: setup.TokenMade}
	checkIt   = setup.Making{Step: setup.CheckingToken}
	signIn, _ = setuptoken.ParseAddress("https://claude.example/oauth/authorize?state=test-state-personal")
)

var saved = setup.Tokened{Result: setup.TokenSaved}

func (s *fakeSteps) MakeToken(ctx context.Context, f setup.TokenFor, report func(setup.Making)) (setup.Tokened, error) {
	s.mu.Lock()
	making := s.making
	s.mu.Unlock()
	select {
	case s.asked <- f:
	default:
	}
	made := false
	for _, at := range making.steps {
		report(at)
		made = made || at.Step == setup.TokenMade
	}
	if making.reported != nil {
		close(making.reported)
	}
	switch {
	case making.err != nil:
		return setup.Tokened{}, making.err
	case making.ends != nil:
		return s.ended(f, *making.ends), nil
	}
	select {
	case <-ctx.Done():
		if !made {
			return setup.Tokened{Result: setup.TokenCancelled}, nil
		}
	case <-making.release:
	}
	if making.ended != nil {
		making.ended <- ctx.Err() != nil
	}
	if making.saving != nil {
		<-making.saving
	}
	kept := saved
	if making.kept != nil {
		kept = *making.kept
	}
	return s.ended(f, kept), nil
}

// An added account's id is its label in lower case.
func (s *fakeSteps) ended(f setup.TokenFor, tokened setup.Tokened) setup.Tokened {
	if tokened.Result != setup.TokenSaved {
		return tokened
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	year := switchstatus.TokenYearFrom(start)
	token := setup.TokenStanding{State: setup.TokenRead, Year: year}
	s.review.Accounts = slices.Clone(s.review.Accounts)
	id := f.Account.ID
	if f.Add {
		id = strings.ToLower(f.Account.Label)
	}
	if i := slices.IndexFunc(s.review.Accounts, func(a setup.Reviewed) bool { return a.ID == id }); i >= 0 {
		if s.replaced == nil {
			s.replaced = map[string]int{}
		}
		s.replaced[id]++
		s.review.Accounts[i].Token = token
	} else {
		a := f.Account
		if a.Primary {
			for i := range s.review.Accounts {
				s.review.Accounts[i].Primary = false
			}
		}
		s.review.Accounts = append(s.review.Accounts, setup.Reviewed{ID: id, Label: a.Label, Plan: a.Plan, Primary: a.Primary, Token: token})
	}
	s.checked = maps.Clone(s.checked)
	if s.checked == nil {
		s.checked = map[string]setup.TokenStanding{}
	}
	s.checked[id] = setup.TokenStanding{State: setup.TokenWorking, Year: year}
	tokened.ID = id
	return tokened
}

type fakeAnswer struct {
	asked  *setup.Asked
	answer accounts.Answer
}

func (s *fakeSteps) Answer(_ context.Context, asked *setup.Asked, answer accounts.Answer) (setup.Tokened, error) {
	s.mu.Lock()
	s.answers = append(s.answers, fakeAnswer{asked: asked, answer: answer})
	ends, f := saved, s.answerFor
	if s.answerEnds != nil {
		ends = *s.answerEnds
	}
	s.mu.Unlock()
	return s.ended(f, ends), nil
}

func (s *fakeSteps) nextMake(t *testing.T) setup.TokenFor {
	t.Helper()
	select {
	case f := <-s.asked:
		return f
	case <-time.After(time.Minute):
		t.Fatal("a minute on, MakeToken hadn't been asked to make a token")
	}
	return setup.TokenFor{}
}

type fakePaste struct {
	f      setup.TokenFor
	pasted string
}

func (s *fakeSteps) PasteToken(ctx context.Context, f setup.TokenFor, pasted string) (setup.Tokened, error) {
	s.mu.Lock()
	s.pastes = append(s.pastes, fakePaste{f: f, pasted: pasted})
	ends, err, held := saved, s.pasteErr, s.pasteUntilGone
	if s.pasteEnds != nil {
		ends = *s.pasteEnds
	}
	s.mu.Unlock()
	if held != nil {
		select {
		case held <- struct{}{}:
		case <-ctx.Done():
		}
		<-ctx.Done()
	}
	if err != nil {
		return setup.Tokened{}, err
	}
	return s.ended(f, ends), nil
}

func (s *fakeSteps) Reopen(_ context.Context, at setup.Making) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reopens = append(s.reopens, at)
	return s.reopenErr
}

func newFakeSteps() *fakeSteps {
	working := setup.TokenStanding{State: setup.TokenWorking}
	return &fakeSteps{
		standing: setup.RouterStanding{State: setup.RouterHealthy},
		review: setup.Review{At: start, Accounts: []setup.Reviewed{
			{ID: "work", Label: "Work", Primary: true, Token: working},
			{ID: "personal", Label: "Personal", Token: working},
			{ID: "side", Label: "Side", Token: working},
		}},
		serviced: setup.Serviced{Said: []setup.Said{serviceInstalled, routerHealthy}, Router: &health},
		found:    linkThrough,
		hookSaid: hookInstalled,
		said:     installed,
		asked:    make(chan setup.TokenFor, 16),
	}
}

func (s *fakeSteps) Standing(context.Context) (setup.RouterStanding, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.standings++
	return s.standing, nil
}

func (s *fakeSteps) Review() (setup.Review, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reviews++
	if s.reviewErr != nil {
		return setup.Review{}, s.reviewErr
	}
	review := s.review.Resolved()
	for i, a := range review.Accounts {
		review.Accounts[i].Token = a.Token.Of(s.tokenOf(a.ID))
	}
	return review, nil
}

func (s *fakeSteps) ReviewOf(_ context.Context, id string) (setup.Reviewed, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.checks = append(s.checks, id)
	review := s.review.Resolved()
	i := slices.IndexFunc(review.Accounts, func(a setup.Reviewed) bool { return a.ID == id })
	if s.checkErr != nil || i < 0 {
		return setup.Reviewed{}, cmp.Or(s.checkErr, config.NotConfigured(id))
	}
	row := review.Accounts[i]
	if token, ok := s.checked[id]; ok {
		row.Token = token
	}
	row.Token = row.Token.Of(s.tokenOf(id))
	return row, nil
}

func (s *fakeSteps) tokenOf(id string) tokens.Token {
	token, _ := tokens.Parse("test-token-" + id + strings.Repeat("-new", s.replaced[id]))
	return token
}

func (s *fakeSteps) replacedOf(id string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.replaced[id]
}

func (s *fakeSteps) replace(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.replaced == nil {
		s.replaced = map[string]int{}
	}
	s.replaced[id]++
}

func (s *fakeSteps) Priming() (setup.Primed, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.primings++
	return setup.Primed{Day: s.day, Skipped: s.skipped}, s.primingErr
}

func (s *fakeSteps) SetDay(day string) (config.Day, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.set = append(s.set, day)
	if s.setErr != nil {
		return config.Day{}, s.setErr
	}
	return config.ParseDay(day)
}

func (s *fakeSteps) Service(context.Context) (setup.Serviced, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.services++
	return s.serviced, s.serviceErr
}

func (s *fakeSteps) Link(context.Context) (setup.LinkFound, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.links++
	return s.found, s.linkErr
}

func (s *fakeSteps) AskAgain(_ context.Context, found setup.LinkFound) (setup.LinkFound, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.askedOf = append(s.askedOf, found)
	if s.againErr != nil {
		return found, s.againErr
	}
	if len(s.again) == 0 {
		return found, nil
	}
	again := s.again[0]
	s.again = s.again[1:]
	return again, nil
}

func (s *fakeSteps) AddLine(found setup.LinkFound) (setup.LinkFound, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.addedOf = append(s.addedOf, found)
	return s.lineAdded, s.lineErr
}

func (s *fakeSteps) SessionHook() setup.Said {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hooks++
	return s.hookSaid
}

func (s *fakeSteps) Skill() (setup.Said, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.skills++
	return s.said, s.skillErr
}

func (s *fakeSteps) CheckAdding(adding setup.Adding) (accounts.Adding, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.adds = append(s.adds, adding)
	switch {
	case s.addErr != nil:
		return accounts.Adding{}, s.addErr
	case adding.Plan == "":
		return accounts.Adding{}, &setup.Refused{Field: setup.PlanField, Why: setup.PlanUnchosen}
	}
	plan, err := config.ParsePlan(adding.Plan)
	return accounts.Adding{Account: config.NewAccount{Label: adding.Label, Plan: plan, Pool: adding.Pool}, NewPool: adding.NewPool}, err
}

const fakeHome = "/home/user/"

func (s *fakeSteps) CheckPool(pool accounts.NewPool) (setup.CheckedPool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pools = append(s.pools, pool)
	if s.poolErr != nil {
		return setup.CheckedPool{}, s.poolErr
	}
	written := make([]string, len(pool.Dirs))
	for i, dir := range pool.Dirs {
		written[i] = dir
		if rest, ok := strings.CutPrefix(dir, fakeHome); ok {
			written[i] = "~/" + rest
		}
	}
	return setup.CheckedPool{Dirs: written, Missing: s.poolMissing}, nil
}

type fakeEdit struct {
	id   string
	edit setup.Edit
}

func (s *fakeSteps) EditAccount(id string, edit setup.Edit) (accounts.Edited, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.edits = append(s.edits, fakeEdit{id: id, edit: edit})
	if s.editErr != nil {
		return accounts.Edited{}, s.editErr
	}
	s.review.Accounts = slices.Clone(s.review.Accounts)
	for i := range s.review.Accounts {
		a := &s.review.Accounts[i]
		if a.ID != id {
			a.Primary = a.Primary && !edit.Primary
			continue
		}
		if edit.Label != nil {
			a.Label = *edit.Label
		}
		if edit.Plan != nil {
			a.Plan, _ = config.ParsePlan(*edit.Plan)
		}
		if edit.Reserve != nil {
			a.Reserve, _ = config.ParseReserve(strings.ReplaceAll(*edit.Reserve, "none", "0"))
		}
		if edit.Pool != nil {
			a.Pool = *edit.Pool
		}
		a.Primary = a.Primary || edit.Primary
	}
	return accounts.Edited{}, nil
}

func (s *fakeSteps) RemoveAccount(id string) (accounts.Removed, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.removes = append(s.removes, id)
	if s.removeErr != nil {
		return accounts.Removed{}, s.removeErr
	}
	i := slices.IndexFunc(s.review.Accounts, func(a setup.Reviewed) bool { return a.ID == id })
	s.review.Accounts = slices.Delete(slices.Clone(s.review.Accounts), i, i+1)
	return accounts.Removed{}, nil
}

func nord(t *testing.T) *theme.Pair {
	t.Helper()
	for _, b := range theme.Builtins() {
		if b.Slug == "nord" {
			return &theme.Pair{Light: b, Dark: b}
		}
	}
	t.Fatal("no built-in theme nord")
	return nil
}
