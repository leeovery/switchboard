package status

import (
	"cmp"
	"math"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/score"
)

const (
	idShort = 8
	IDShown = 4
)

// Reasons are stored for years and read back, so they're never reworded, only
// added to. docs/reference/reasons.md must list every one, and a test holds it
// to that.
const (
	ReasonNew    = "new"
	ReasonPinned = "pinned"
	// One of the pool's pin's accounts, chosen afresh.
	ReasonPoolPin = "pinned (pool)"
	// From a router from before pools: still read, no longer given.
	ReasonGlobalPin  = "pinned (global)"
	ReasonMovedByPin = "moved by pin"
	// The account and why follow, as in "moved: work hit its limit".
	ReasonMovedOff = "moved: "
	// The account and why follow, as in "pin yields: side has no room".
	ReasonPinYields = "pin yields: "
	// Kept while its cache there is warm.
	ReasonSticky = "sticky"
	// Kept with its cache gone cold, as its model's thinking is bound to the
	// account.
	ReasonBound     = "bound"
	ReasonRescored  = "rescored after "
	ReasonCompacted = "compacted: "
	// After every account a request went out on refused it.
	ReasonBack = "back where it was before its request"
	// A request without a session id.
	ReasonUnsessioned = "unsessioned"
	ReasonNoRoom      = "no account has room"
	// The client's own token, kept as the router had no account it could send
	// on. No longer given.
	ReasonClient = "client"
	// The token's account has left the request's pool. The request is refused,
	// and its session told to exit and resume.
	ReasonTokenLeftPool = "token has left its pool"
)

const rescoredIdle = " idle"

func Rescored(idle time.Duration) string {
	return ReasonRescored + idled(idle) + rescoredIdle
}

const (
	compactedResets = " would reset with "
	compactedLeft   = " of its week left"
)

// Rounded down, so it never says more is left than would be. The tolerance is
// for floating point, which makes 0.57 just under 57%.
func Compacted(to string, left float64) string {
	percent := int(math.Floor((left + score.Tolerance) * 100))
	return ReasonCompacted + to + compactedResets + strconv.Itoa(percent) + "%" + compactedLeft
}

// This form is stored in reasons and read back, so it's kept apart from every
// form a span is shown in. Changing it would split new reasons from those
// already filed.
func idled(d time.Duration) string {
	hours, minutes := int(d/time.Hour), int(d%time.Hour/time.Minute)
	switch {
	case d <= 0:
		return "now"
	case hours >= 24:
		return idledIn(hours/24, "d", hours%24, "h")
	case hours >= 1:
		return idledIn(hours, "h", minutes, "m")
	}
	return strconv.Itoa(minutes) + "m"
}

func idledIn(count int, unit string, rest int, restUnit string) string {
	said := strconv.Itoa(count) + unit
	if rest == 0 {
		return said
	}
	return said + " " + strconv.Itoa(rest) + restUnit
}

// Never reworded, as reasons aren't. A ledger line's tried gives some of these
// too.
const (
	WhyReserve = "is at its reserve"
	// Names no cause. An older router gave only this.
	WhyReadRefused       = "had its read refused"
	WhySubscriptionEnded = WhyReadRefused + ", its subscription ended"
	WhyReadTokenRefused  = WhyReadRefused + ", its token refused"
	WhyLimit             = "hit its limit"
	WhyRefused           = "was refused"
	// Also an account that left the config with only one pool, as WhyLeftPool
	// would name a pool nothing else names.
	WhyNoRoom = "has no room"
	// It refused the request's token, having taken up a new one.
	WhyNewToken  = "has a new token"
	WhyTokenless = "has no usable token"
	WhyLeftPool  = "left the pool"
)

func WhyHeldBy(cause StaleCause) string {
	switch cause {
	case StaleLapsed:
		return WhySubscriptionEnded
	case StaleRefused:
		return WhyReadTokenRefused
	}
	return WhyReadRefused
}

func heldBy(why string) StaleCause {
	for _, cause := range []StaleCause{StaleLapsed, StaleRefused} {
		if WhyHeldBy(cause) == why {
			return cause
		}
	}
	return 0
}

const (
	// Waiting for the answer's first byte.
	Asking    = "asking"
	Answering = "answering"
)

type Session struct {
	ID string `json:"session"`
	// The pin given while it ran, else the one run --account gave it.
	Pin string `json:"pin,omitempty"`
	// One a model, the one used last first.
	Assignments []Assignment `json:"assignments"`
	// Zero if the router is listing sessions.
	Account Account `json:"account,omitzero"`
}

// Each session must have an assignment.
func SeenLastFirst(a, b Session) int {
	return cmp.Or(b.Assignments[0].LastSeen.Compare(a.Assignments[0].LastSeen), cmp.Compare(a.ID, b.ID))
}

type Assignment struct {
	Model   string `json:"model"`
	Family  string `json:"family,omitempty"`
	Account string `json:"account"`
	// Where the next request would go without the session's own pin. "" if the
	// router can't say.
	Auto string `json:"auto,omitempty"`
	// Each is "" if no request has named one.
	Dir     string `json:"dir,omitempty"`
	Project string `json:"project,omitempty"`
	// "" if the last request to name a directory, project or name gave none.
	SessionName string `json:"name,omitempty"`
	// "" if no request is in flight. Answering wins over Asking.
	InFlight string `json:"in_flight,omitempty"`
	// By the session's own pin.
	Pinned bool `json:"pinned"`
	// The account the session's own pin names had no room, so it went
	// elsewhere, and stays while its cache is warm or its thinking is bound
	// there.
	Yielded bool `json:"yielded,omitempty"`
	// Zero for a pin given at launch.
	PinnedAt   time.Time `json:"pinned_at,omitzero"`
	Reason     string    `json:"reason"`
	AssignedAt time.Time `json:"assigned_at"`
	LastSeen   time.Time `json:"last_seen"`
}

func ShortID(id string) string {
	return prose.Truncate(id, idShort)
}

func ShownID(id string) string {
	return prose.Truncate(prose.Clean(id), IDShown)
}

func DirName(dir string, cells int) string {
	if dir = prose.Clean(dir); dir == "" {
		return ""
	}
	return prose.Cut(path.Base(dir), cells)
}

func DirPath(dir, home string, cells int) string {
	dir, home = prose.Clean(dir), strings.TrimSuffix(prose.Clean(home), "/")
	if rest, ok := strings.CutPrefix(dir, home); home != "" && ok && (rest == "" || rest[0] == '/') {
		dir = "~" + rest
	}
	return prose.CutFront(dir, cells)
}

// Such as "0b5c6f2e  opus and haiku on work  ·  pinned to work  ·  seen 2m ago".
func (s Session) Line(now time.Time, n Namer) string {
	parts := []string{ShortID(prose.Clean(s.ID)) + "  " + s.where(n)}
	if s.Pin != "" {
		parts = append(parts, "pinned to "+n.Named(s.Pin).Said())
	}
	if len(s.Assignments) > 0 {
		parts = append(parts, "seen "+ago(now, s.Assignments[0].LastSeen))
	}
	return strings.Join(parts, prose.Separator)
}

func (s Session) where(n Namer) string {
	byAccount := s.ByAccount()
	on := make([]string, len(byAccount))
	for i, models := range byAccount {
		on[i] = prose.List(models.Names) + " on " + n.Named(models.Account).Said()
	}
	return strings.Join(on, ", ")
}

type Models struct {
	Account string
	Names   []string
}

func (s Session) AccountID() string {
	return s.Account.ID
}

func (s Session) ByAccount() []Models {
	var grouped []Models
	for _, a := range s.Assignments {
		i := slices.IndexFunc(grouped, func(m Models) bool { return m.Account == a.Account })
		if i < 0 {
			grouped = append(grouped, Models{Account: a.Account})
			i = len(grouped) - 1
		}
		if name := a.Name(); !slices.Contains(grouped[i].Names, name) {
			grouped[i].Names = append(grouped[i].Names, name)
		}
	}
	return grouped
}

func (a Assignment) Name() string {
	return cmp.Or(prose.Clean(a.Family), prose.Clean(a.Model), "unknown model")
}

func ago(now, t time.Time) string {
	if now.Sub(t) < time.Minute {
		return "just now"
	}
	return prose.Countdown(t, now) + " ago"
}
