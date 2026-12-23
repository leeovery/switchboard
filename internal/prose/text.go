package prose

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
)

// Separator is wider than the dot within an account's title, so the title reads as one part.
const Separator = "  ·  "

// Said followed by what holds the move up: a Move constant, MoveWaitsAPI or MoveFailed.
const HistoryMoving = "the history waits on its move onto the accounts' new ids"

const HistoryMovingPools = "the history waits on its move to pools"

const (
	MoveRunning           = "the router is making it"
	MoveWaitsRestart      = "the router makes the rest once it restarts onto the new ids its config holds"
	MoveWaitsRouter       = "no router answers to make it: start it with switchboard service install (or switchboard serve)"
	MoveWaitsUntold       = "the router didn't say how it stands in time, as when it's busy or restarting"
	MoveWaitsUpgrade      = "the router running is of a version from before the ids, and makes it once it restarts on this one"
	MoveWaitsPools        = "the router makes the rest once it takes up the first pool, which its config now holds"
	MoveWaitsPoolsUpgrade = "the router running is of a version from before pools, and makes it once it restarts on this one"
)

// An "" account means every account's token.
func MoveWaitsAPI(account, why string) string {
	if account == "" {
		return "the API hasn't named the organizations of the accounts' tokens, which make their ids, so the router asks again a while later"
	}
	return "the API hasn't named the organization of " + Clean(account) + "'s token, which makes its id, so the router asks again a while later: " + Clean(why)
}

func MoveFailed(why string) string {
	return "the router couldn't make it, and tries again in a minute: " + Clean(why)
}

// ForeignTokenShort fits the 11 cells Runway's label column keeps at its narrowest, as the column
// never widens for it.
const (
	ForeignToken          = "its " + foreignToken
	ForeignTokenAfterName = "'s " + foreignToken
	ForeignTokenShort     = "wrong token"
)

const foreignToken = "token is another subscription's"

func Tokenless(foreign bool) string {
	if foreign {
		return ForeignTokenShort
	}
	return "no token"
}

const (
	SubscriptionLapsed      = "subscription lapsed"
	SubscriptionLapsedShort = "lapsed"
	TokenRefused            = "token refused"
	TokenRefusedShort       = "refused"
)

const AddAsOwn = "or add that subscription as an account of its own"

func AccountsToken(id string) string {
	return "switchboard accounts token " + Clean(id)
}

func ForeignTokenFix(id string) string {
	return ForeignToken + ": give it its own with " + AccountsToken(id) + ", " + AddAsOwn
}

func Pool(label string) string {
	return "pool " + Clean(label)
}

// Version adds a v to a release's number, leaving a build's "dev" as it is.
func Version(version string) string {
	if version == "" || version[0] < '0' || version[0] > '9' {
		return version
	}
	return "v" + version
}

// AccountNamed is "Acme 1 (k3f9)", or the id alone if the label is empty or just the id.
func AccountNamed(label, id string) string {
	id = Clean(id)
	label = Clean(LabelOr(label, id))
	if strings.EqualFold(label, id) {
		return id
	}
	return label + " (" + id + ")"
}

// LabelOr falls back to id for a label that cleans to nothing, such as one of direction marks.
func LabelOr(label, id string) string {
	if Clean(label) == "" {
		return id
	}
	return label
}

// Clean makes text safe on one terminal line, dropping what's unseen and does nothing that shows.
// A direction mark stays only inside right-to-left text: at an edge it could reorder what's shown
// after it.
func Clean(text string) string {
	if cleanASCII(text) {
		return text
	}
	return tidy(text)
}

func tidy(text string) string {
	if !hides(text) {
		return oneLine(text)
	}
	replace := dropped
	if strings.ContainsFunc(text, rightToLeft) {
		replace = keptIfAMark
	}
	text = MapUnseen(strings.Map(unprepended, text), replace)
	return strings.TrimFunc(oneLine(text), spaceOrMark)
}

// The fast path, as nearly all that's shown is ASCII.
func cleanASCII(text string) bool {
	for i := range len(text) {
		switch c := text[i]; {
		case c >= utf8.RuneSelf || c < ' ' || c == '\x7f':
			return false
		case c == ' ' && (i == 0 || i == len(text)-1 || text[i-1] == ' '):
			return false
		}
	}
	return true
}

func hides(text string) bool {
	for i := 0; i < len(text); {
		if text[i] < utf8.RuneSelf {
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(text[i:])
		if Unseen(r) || Prepends(r) {
			return true
		}
		i += size
	}
	return false
}

func unprepended(r rune) rune {
	if Prepends(r) {
		return -1
	}
	return r
}

func keptIfAMark(r rune) string {
	if DirectionMark(r) {
		return string(r)
	}
	return ""
}

func dropped(rune) string {
	return ""
}

func spaceOrMark(r rune) bool {
	return unicode.IsSpace(r) || DirectionMark(r)
}

// The blocks whose bidirectional class defaults to R or AL.
var rightToLeftBlocks = &unicode.RangeTable{
	R16: []unicode.Range16{{Lo: 0x0590, Hi: 0x08ff, Stride: 1}, {Lo: 0xfb1d, Hi: 0xfdff, Stride: 1}, {Lo: 0xfe70, Hi: 0xfeff, Stride: 1}},
	R32: []unicode.Range32{{Lo: 0x10800, Hi: 0x10fff, Stride: 1}, {Lo: 0x1e800, Hi: 0x1efff, Stride: 1}},
}

func rightToLeft(r rune) bool {
	return unicode.IsLetter(r) && unicode.Is(rightToLeftBlocks, r)
}

func oneLine(text string) string {
	return strings.Join(strings.Fields(Visible(text)), " ")
}

// Visible keeps spacing, unseen characters and bidirectional controls, so text to copy, such as a
// token, copies as it was given.
func Visible(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, text)
}

// Quoted shows the user's text in quotes, escaping quote marks, backslashes and what Clean would
// drop, so nothing reorders or hides the closing quote.
func Quoted(text string) string {
	return `"` + MapUnseen(quoteEscaper.Replace(oneLine(text)), escaped) + `"`
}

var quoteEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`)

const (
	And = " and "
	Or  = " or "
)

func Joiner(i, n int, last string) string {
	switch i {
	case 0:
		return ""
	case n - 1:
		return last
	}
	return ", "
}

func List(items []string) string {
	return listed(items, And)
}

func ListOr(items []string) string {
	return listed(items, Or)
}

func listed(items []string, last string) string {
	var b strings.Builder
	for i, item := range items {
		b.WriteString(Joiner(i, len(items), last))
		b.WriteString(item)
	}
	return b.String()
}

// ListOf is "limit", "5-hour limit" or "5-hour and week limits": noun's plural must take an s.
func ListOf(names []string, noun string) string {
	switch len(names) {
	case 0:
		return noun
	case 1:
		return names[0] + " " + noun
	}
	return List(names) + " " + noun + "s"
}

func Truncate(s string, n int) string {
	if runes := []rune(s); len(runes) > n {
		return string(runes[:n])
	}
	return s
}

func TruncateBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

const Ellipsis = "…"

func Cut(text string, cells int) string {
	if ansi.StringWidth(text) <= cells {
		return text
	}
	return CutShort(text, cells)
}

// CutShort adds the ellipsis even if text fits, for where what follows it won't.
func CutShort(text string, cells int) string {
	if cells < 1 {
		return ""
	}
	return strings.TrimRight(ansi.Truncate(text, cells-ansi.StringWidth(Ellipsis), ""), " ") + Ellipsis
}

func CutFront(text string, cells int) string {
	switch width := ansi.StringWidth(text); {
	case width <= cells:
		return text
	case cells < 1:
		return ""
	default:
		return Ellipsis + ansi.TruncateLeft(text, width-(cells-ansi.StringWidth(Ellipsis)), "")
	}
}

// TruncateBytesFront gives "" if not even the ellipsis fits.
func TruncateBytesFront(s string, n int) string {
	switch {
	case len(s) <= n:
		return s
	case n < len(Ellipsis):
		return ""
	}
	start := len(s) - (n - len(Ellipsis))
	for start < len(s) && !utf8.RuneStart(s[start]) {
		start++
	}
	return Ellipsis + s[start:]
}
