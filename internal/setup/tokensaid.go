package setup

import (
	"slices"
	"strings"

	"github.com/leeovery/switchboard/internal/accounts"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/setuptoken"
)

const (
	MakingStarts     = "Starting claude setup-token"
	MakingStartsSays = "Setup opens its sign-in page in the browser once it's ready."
	MakingWaits      = "Waiting for you to approve it in the browser"
	MakingSaves      = "Setup saves the token automatically. There's nothing to copy."
	MakingStops      = "Stopping claude setup-token"
	MakingStopsSays  = "Nothing is saved, unless it had already created the token."
	MakingChecks     = "Checking the token and saving it"
	MakingChecksSays = "claude setup-token created it. Setup checks it with the API, then saves it, a year from today."
	MakingKept       = "It's saved however you leave setup now, as it lasts a year on the account."
)

// Opening is "" where there's nothing more to say.
func (m Making) Opening() string {
	switch {
	case m.Step != AddressReady || m.Opened == setuptoken.OpenedInBrowser:
		return ""
	case !m.Private:
		return "Setup couldn't open your browser. Open this address in it, signed in to " + m.For + ", then approve:"
	case m.Opened == setuptoken.OpenedPrivately:
		return m.signedInThen("so setup opened ", "Setup opened ") + privateWindow(m.Browser) + ". Sign in to " + m.For + " there, then approve."
	}
	return m.signedInThen("and setup couldn't open ", "Setup couldn't open ") + privateWindow(m.Browser) + ". Open this address in one, sign in to " + m.For + " there, then approve:"
}

func (m Making) signedInThen(then, alone string) string {
	if m.SignedIn == "" {
		return alone
	}
	return "Your browser is signed in to " + m.SignedIn + ", " + then
}

const SharedSignIn = "Close any other private window first: they all share one sign-in."

func privateWindow(browser string) string {
	if browser == "" {
		return "a private window"
	}
	return "a private " + browser + " window"
}

type Unsaved struct {
	Mark     Mark
	Headline string
	Says     string
	Shown    []string
	Then     string
	Again    bool
}

const shownLast = 4

type thens struct {
	tryAgain, signedIn, installed string
	paste, pasteOnceRight         string
}

var (
	onTheCard = thens{
		tryAgain:       "Try again, or paste a token you made with claude setup-token.",
		signedIn:       "Try again, signed in to the other subscription, or paste a token you made with claude setup-token.",
		installed:      "Install Claude Code, then try again, or paste a token you made with claude setup-token.",
		paste:          "Then press p to paste it.",
		pasteOnceRight: "It lasts a year on the account, so copy it, then press p to paste it once that's put right.",
	}
	onceGone = thens{
		tryAgain:       "Run switchboard setup again to try again, or to paste a token you made with claude setup-token.",
		signedIn:       "Run switchboard setup again to try again, signed in to the other subscription, or to paste a token you made with claude setup-token.",
		installed:      "Install Claude Code, then run switchboard setup again to try again, or to paste a token you made with claude setup-token.",
		paste:          "Then run switchboard setup again, and press p on its token card to paste it.",
		pasteOnceRight: "It lasts a year on the account, so copy it, then once that's put right, run switchboard setup again, and press p on its token card to paste it.",
	}
)

// Unsaved is the zero value for an end with nothing to tell.
func (t Tokened) Unsaved() Unsaved {
	return t.unsaved(onTheCard)
}

// Printed is Unsaved in lines, for after setup's screen has gone. They can hold the token.
func (t Tokened) Printed() []string {
	return t.printed(onceGone)
}

// PrintedFor is Printed for a command: again and paste are the commands it suggests.
func (t Tokened) PrintedFor(again, paste string) []string {
	return t.printed(thens{
		tryAgain:       "Run " + again + " to try again, or " + paste + " to paste a token you made with claude setup-token.",
		signedIn:       "Run " + again + " to try again, signed in to the other subscription, or " + paste + " to paste a token you made with claude setup-token.",
		installed:      "Install Claude Code, then run " + again + " to try again, or " + paste + " to paste a token you made with claude setup-token.",
		paste:          "Then run " + paste + ", and paste it.",
		pasteOnceRight: "It lasts a year on the account, so copy it, then once that's put right, run " + paste + ", and paste it.",
	})
}

func (t Tokened) printed(then thens) []string {
	u := t.unsaved(then).Clean()
	lines := make([]string, 0, len(u.Shown)+3)
	for _, line := range slices.Concat([]string{u.Headline, u.Says}, indented(u.Shown), []string{u.Then}) {
		if strings.TrimSpace(line) != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

func indented(lines []string) []string {
	out := make([]string, len(lines))
	for i, line := range lines {
		out[i] = "  " + line
	}
	return out
}

// Shown keeps its spacing, as the token in it is to be copied.
func (u Unsaved) Clean() Unsaved {
	u.Headline, u.Says, u.Then = prose.Clean(u.Headline), prose.Clean(u.Says), prose.Clean(u.Then)
	u.Shown = slices.Clone(u.Shown)
	for i, line := range u.Shown {
		u.Shown[i] = prose.Visible(line)
	}
	return u
}

func (t Tokened) unsaved(then thens) Unsaved {
	failed := Unsaved{Mark: Failed, Then: then.tryAgain, Again: true}
	switch t.Result {
	case TokenNotMade:
		failed.Headline, failed.Says = "The token wasn't created", "claude setup-token stopped with an error. What it showed:"
		failed.Shown = trimmed(t.Shown[max(len(t.Shown)-shownLast, 0):])
	case TokenRefused:
		failed.Headline, failed.Says = "The token was refused", "The API refused the token, so it isn't saved."
	case TokenSameAccount:
		failed.Headline = "The token is for " + t.SameAs + "'s subscription"
		failed.Says = sameSubscription(t.SameAs) + "."
		failed.Then = then.signedIn
	case TokenOtherSubscription:
		failed.Headline, failed.Says, failed.Then = "The token is for another subscription", otherSubscription(t.SameAs)+".", then.signedIn
	case TokenAsked:
		return askedUnsaved(t, then)
	case NoClaudeCode:
		failed.Headline, failed.Says, failed.Then = "There's no Claude Code to create the token with", t.Why, then.installed
	case TokenUnread:
		return Unsaved{
			Mark: Warning, Headline: "The token was created, but setup couldn't read it",
			Says:  "It lasts a year on the account, so copy it from what claude setup-token showed:",
			Shown: trimmed(t.Shown), Then: then.paste,
		}
	case TokenNotSaved:
		kept := Unsaved{Mark: Warning, Headline: "The token was created, but setup couldn't save it", Says: t.Why, Shown: t.Shown, Then: then.pasteOnceRight}
		if len(t.Shown) == 0 {
			kept.Then, kept.Again = then.tryAgain, true
		}
		return kept
	default:
		return Unsaved{}
	}
	return failed
}

func askedUnsaved(t Tokened, then thens) Unsaved {
	u := Unsaved{Mark: Warning, Headline: "The token was created, but setup wasn't told which account it's for", Shown: t.Shown, Then: then.paste}
	u.Says = "It lasts a year on the account, so copy it:"
	if len(t.Shown) == 0 {
		u.Says, u.Then, u.Again = "It isn't saved.", then.tryAgain, true
	}
	return u
}

func otherSubscription(name string) string {
	of := "It isn't this account's subscription"
	if name != "" {
		of = "It's " + name + "'s subscription, not this account's"
	}
	return of + ", so the token isn't saved: add it as an account of its own"
}

func sameSubscription(id string) string {
	return accounts.HasThatSubscription(id) + ", so the token isn't saved"
}

// Refusal is "" for an end that isn't a refusal of the paste.
func (t Tokened) Refusal() string {
	switch t.Result {
	case TokenNotGiven, TokenRefused, TokenUnanswered:
		return t.Why
	case TokenSameAccount:
		return sameSubscription(t.SameAs)
	case TokenOtherSubscription:
		return otherSubscription(t.SameAs)
	}
	return ""
}

// setup-token sets its text in from its screen's edge.
func trimmed(lines []string) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = strings.TrimSpace(l)
	}
	return out
}
