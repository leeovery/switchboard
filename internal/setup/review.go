package setup

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/accounts"
	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/identity"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/redact"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/tokens"
)

type TokenState int

const (
	// NoToken is a token file that's missing or empty.
	NoToken TokenState = iota
	TokenUnreadable
	// TokenRead isn't yet checked with the API.
	TokenRead
	TokenWorking
	TokenNotTaken
	TokenUnchecked
	// TokenForeign is a working token of another subscription, so nothing goes out on it.
	TokenForeign
)

type TokenStanding struct {
	State TokenState
	// Year is zero with no token read, or no record of when it was taken.
	Year status.TokenYear
	// Why is "" but for TokenUnreadable and TokenUnchecked, and has nothing token-shaped in it.
	Why string
	// Organization is "" if the API named none, or wasn't asked.
	Organization string
	// sum is the token's hash, never the token.
	sum string
}

func (t TokenStanding) Of(token tokens.Token) TokenStanding {
	t.sum = token.Sum()
	return t
}

func (t TokenStanding) answered() bool {
	return t.State == TokenWorking || t.State == TokenNotTaken || t.State == TokenForeign
}

// Working counts a token not yet checked, or one the API didn't answer for.
func (t TokenStanding) Working() bool {
	return t.State == TokenRead || t.State == TokenWorking || t.State == TokenUnchecked
}

type TokenTold int

const (
	ToldByYear TokenTold = iota
	ToldUndated
	ToldRefused
	ToldInWords
)

const checking = "checking…"

// Told returns no words for a token told by its year.
func (t TokenStanding) Told() (TokenTold, string) {
	switch t.State {
	case TokenWorking:
		if t.Year.Known() {
			return ToldByYear, ""
		}
		return ToldUndated, "working · expiry date unknown"
	case TokenNotTaken:
		return ToldRefused, "rejected: revoked or expired"
	case TokenForeign:
		return ToldRefused, prose.ForeignTokenShort
	case TokenRead:
		return ToldInWords, checking
	case TokenUnchecked:
		return ToldInWords, "unchecked"
	case TokenUnreadable:
		return ToldInWords, "can't read"
	}
	return ToldInWords, "no token"
}

type Reviewed struct {
	ID, Label string
	Plan      string
	// Reserve is a fraction of every window.
	Reserve float64
	Primary bool
	// Pool is "" in a config without pools.
	Pool  string
	Token TokenStanding
}

func (r Reviewed) Name() string {
	return prose.LabelOr(r.Label, r.ID)
}

func (r Reviewed) PlanName() string {
	return PlanName(r.Plan)
}

func PlanName(plan string) string {
	if p, ok := ledger.Pricing.Plan(plan); ok {
		return p.Name
	}
	return ""
}

type Review struct {
	At       time.Time
	Accounts []Reviewed
	Pools    config.Pools
	// First is "" in a config without pools.
	First string
	// Unmarked means some pool of two or more has no primary marked.
	Unmarked bool
}

func (s *Setup) Review() (Review, error) {
	draft, err := config.Edit(s.Accounts.ConfigPath, s.Accounts.HomeDir)
	if err != nil {
		return Review{}, err
	}
	review := Review{At: s.now()}
	cfg := draft.Config()
	if cfg == nil {
		return review, nil
	}
	review.Pools, review.First = cfg.Pools, s.Accounts.FirstPool(cfg)
	for _, a := range cfg.Accounts {
		row, _ := s.reviewed(a, draft.MarksPrimaryOf(a.ID))
		review.Accounts = append(review.Accounts, row)
	}
	slices.SortStableFunc(review.Accounts, func(a, b Reviewed) int {
		return cmp.Compare(review.PoolIndex(a.Pool), review.PoolIndex(b.Pool))
	})
	return review.Resolved(), nil
}

func (r Review) PoolIndex(id string) int {
	return slices.IndexFunc(r.Pools, func(p config.Pool) bool { return config.SamePool(p.ID, id) })
}

// Resolved takes each Primary as the config's mark, and makes a pool's only account primary.
func (r Review) Resolved() Review {
	isMarked := func(a Reviewed) bool { return a.Primary }
	r.Accounts = slices.Clone(r.Accounts)
	r.Unmarked = false
	for _, in := range r.byPool() {
		pool := make([]Reviewed, len(in))
		for i, at := range in {
			pool[i] = r.Accounts[at]
		}
		if len(pool) > 1 && !slices.ContainsFunc(pool, isMarked) {
			r.Unmarked = true
			continue
		}
		r.Accounts[in[config.PrimaryIndex(pool, isMarked)]].Primary = true
	}
	return r
}

func (r Review) byPool() [][]int {
	var pools []string
	var in [][]int
	for i, a := range r.Accounts {
		at := slices.IndexFunc(pools, func(p string) bool { return config.SamePool(p, a.Pool) })
		if at < 0 {
			pools, in, at = append(pools, a.Pool), append(in, nil), len(pools)
		}
		in[at] = append(in[at], i)
	}
	return in
}

func marked(draft *config.Draft, cfg *config.Config) Review {
	var review Review
	for _, a := range cfg.Accounts {
		review.Accounts = append(review.Accounts, Reviewed{ID: a.ID, Pool: a.Pool, Primary: draft.MarksPrimaryOf(a.ID)})
	}
	return review
}

// ReviewOf writes nothing, and is safe to call for several accounts at once.
func (s *Setup) ReviewOf(ctx context.Context, id string) (Reviewed, error) {
	draft, err := config.Edit(s.Accounts.ConfigPath, s.Accounts.HomeDir)
	if err != nil {
		return Reviewed{}, err
	}
	cfg := draft.Config()
	if cfg == nil {
		return Reviewed{}, config.NotConfigured(id)
	}
	i := slices.IndexFunc(cfg.Accounts, func(a config.Account) bool { return a.ID == id })
	if i < 0 {
		return Reviewed{}, config.NotConfigured(id)
	}
	row, token := s.reviewed(cfg.Accounts[i], marked(draft, cfg).Resolved().Accounts[i].Primary)
	if row.Token.State != TokenRead {
		return row, nil
	}
	checked, err := s.Accounts.Check(ctx, token)
	switch {
	case errors.Is(err, accounts.ErrRefused):
		row.Token.State = TokenNotTaken
	case err != nil:
		return Reviewed{}, err
	case checked.Unchecked:
		row.Token.State, row.Token.Why = TokenUnchecked, checked.Why
	case s.foreign(id, checked.Organization):
		row.Token.State, row.Token.Organization = TokenForeign, checked.Organization
	default:
		row.Token.State, row.Token.Organization = TokenWorking, checked.Organization
	}
	return row, nil
}

func (s *Setup) foreign(id, organization string) bool {
	record, err := s.Accounts.Record.Read()
	if err != nil {
		return false
	}
	held, _ := record.Hold(id, organization)
	return held == identity.HeldForeign
}

// Checked folds in an answer asked for after the review was read. Keeping folds in an earlier
// one, as the token may since have been replaced.
func (r Review) Checked(id string, row Reviewed, err error) Review {
	i := slices.IndexFunc(r.Accounts, func(a Reviewed) bool { return a.ID == id })
	if i < 0 || r.Accounts[i].Token.State != TokenRead {
		return r
	}
	token := row.Token
	switch {
	case err != nil:
		token = r.Accounts[i].Token
		token.State, token.Why = TokenUnchecked, redact.Text(err.Error())
	case token.State == TokenRead:
		token.State = TokenUnchecked
	}
	r.Accounts = slices.Clone(r.Accounts)
	r.Accounts[i].Token = token
	return r
}

// Keeping carries over earlier's answers for tokens with the same sum. An unchecked one is
// checked again.
func (r Review) Keeping(earlier Review) Review {
	r.Accounts = slices.Clone(r.Accounts)
	for i, a := range r.Accounts {
		j := slices.IndexFunc(earlier.Accounts, func(e Reviewed) bool { return e.ID == a.ID })
		if a.Token.State != TokenRead || j < 0 {
			continue
		}
		if was := earlier.Accounts[j].Token; was.answered() && was.sum == a.Token.sum {
			kept := &r.Accounts[i].Token
			kept.State, kept.Organization, kept.Why = was.State, was.Organization, was.Why
		}
	}
	return r
}

func (s *Setup) reviewed(a config.Account, primary bool) (Reviewed, tokens.Token) {
	row := Reviewed{ID: a.ID, Label: a.Label, Plan: a.Plan, Reserve: a.Reserve, Primary: primary, Pool: a.Pool}
	token, err := s.Accounts.Tokens.Read(a.ID)
	switch {
	case errors.Is(err, tokens.ErrMissing):
		return row, tokens.Token{}
	case err != nil:
		row.Token = TokenStanding{State: TokenUnreadable, Why: redact.Text(err.Error())}
		return row, tokens.Token{}
	}
	row.Token = TokenStanding{State: TokenRead, Year: s.yearOf(a.ID, token)}.Of(token)
	return row, token
}

func (s *Setup) yearOf(id string, token tokens.Token) status.TokenYear {
	taken, err := s.Accounts.Tokens.Taken(id, token)
	switch {
	case errors.Is(err, tokens.ErrUnrecorded):
	case err != nil:
		logger.Debug("not going by the record of when the token was taken", "account", id, "error", err)
	default:
		return status.TokenYearFrom(taken)
	}
	return status.TokenYear{}
}

func (s *Setup) now() time.Time {
	if s.Accounts.Now == nil {
		return time.Now()
	}
	return s.Accounts.Now()
}

type Need int

const (
	NeedPrimary Need = iota
	NeedToken
	NeedNewToken
	NeedPlan
)

type Note struct {
	Need             Need
	Account, Label   string
	Says, Press, Key string
}

// Accounts go by their most pressing need, then the config's order.
func (r Review) Notes() []Note {
	notes := r.unmarkedNotes()
	var each [][]Note
	for _, a := range r.Accounts {
		if its := r.notesOf(a); len(its) > 0 {
			each = append(each, its)
		}
	}
	slices.SortStableFunc(each, func(a, b []Note) int { return cmp.Compare(a[0].Need, b[0].Need) })
	return append(notes, slices.Concat(each...)...)
}

func (r Review) unmarkedNotes() []Note {
	if !r.Unmarked {
		return nil
	}
	if len(r.Pools) < 2 {
		return []Note{{
			Need:  NeedPrimary,
			Says:  "No account is the primary, the one the browser and the Claude apps are signed in to.",
			Press: "Choose it, and press p to make it the primary.",
			Key:   "p",
		}}
	}
	var notes []Note
	for _, in := range r.byPool() {
		if slices.ContainsFunc(in, func(at int) bool { return r.Accounts[at].Primary }) {
			continue
		}
		pool := r.Accounts[in[0]].Pool
		label := pool
		if at := r.PoolIndex(pool); at >= 0 {
			label = r.Pools[at].Label
		}
		says := "has no primary marked, so its sessions start on its first account."
		if config.SamePool(pool, r.First) {
			says = "has no primary marked, so its sessions start on its first account, and the Claude apps sign in to it."
		}
		notes = append(notes, Note{
			Need:  NeedPrimary,
			Label: label,
			Says:  says,
			Press: "Choose one of its accounts, and press p to make it the primary.",
			Key:   "p",
		})
	}
	return notes
}

func (r Review) notesOf(a Reviewed) []Note {
	approving := "create a new one, approving it in the browser signed in to " + a.Label + "."
	newToken := Note{Need: NeedToken, Account: a.ID, Label: a.Label, Press: "Press t to " + approving, Key: "t"}
	var notes []Note
	switch year := a.Token.Year; {
	case a.Token.State == TokenUnreadable:
		// No full stop: the why ends in advice, often a command to copy.
		newToken.Says, newToken.Press = "has a token setup can't read: "+a.Token.Why, "Put that right, or press t to "+approving
		notes = append(notes, newToken)
	case a.Token.State == TokenForeign:
		newToken.Says = "has another subscription's token, so no requests are routed to it."
		notes = append(notes, newToken)
	case !a.Token.Working():
		newToken.Says = "has no working token, so no requests are routed to it."
		notes = append(notes, newToken)
	case year.EndsWithin(r.At, status.TokenWarning):
		newToken.Need, newToken.Says = NeedNewToken, "has a token that "+yearEnding(year, r.At)+"."
		notes = append(notes, newToken)
	}
	if a.Plan == "" {
		notes = append(notes, Note{Need: NeedPlan, Account: a.ID, Label: a.Label, Says: "has no plan set, so its usage can't be valued.", Press: "Press e to set one.", Key: "e"})
	}
	return notes
}

func yearEnding(year status.TokenYear, now time.Time) string {
	ending := year.Ending(now)
	ends := ending.Expires()
	if left, counted := ending.Left(); counted {
		ends += ": " + left
	}
	return ends
}

func (r Review) part() Part {
	return Part{Standing: PartTold, Words: prose.Counted(len(r.Accounts), "account") + ", " + r.working()}
}

func (r Review) working() string {
	if slices.ContainsFunc(r.Accounts, func(a Reviewed) bool { return a.Token.State == TokenRead }) {
		return checking
	}
	working := 0
	for _, a := range r.Accounts {
		if a.Token.Working() {
			working++
		}
	}
	switch {
	case working == 0:
		return "none working"
	case working < len(r.Accounts):
		return prose.Grouped(working) + " working"
	case working == 1:
		return "working"
	}
	return "all working"
}
