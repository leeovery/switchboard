package setup

import (
	"slices"
	"strings"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/service"
)

// Summary is how setup stands, as the walk through its steps leaves it,
// which the screen's Done page says a line a step, and setup prints as it
// leaves: the step it stands at, why that step failed, where it did, and
// what each step told, nil for a step that told nothing.
type Summary struct {
	// At is the step setup stands at: StepDone once every other is passed
	// through.
	At Step
	// Failure is why the step at At failed, made safe to show: "" where it
	// didn't.
	Failure string
	// Review is the accounts, as the status line last read them.
	Review *Review
	// Primed is the Priming step as it last read it, its day as it last
	// read or set it.
	Primed  *Primed
	Service *Serviced
	Link    *LinkFound
	Skill   *Said
}

// StepLine is a step's line in the summary: its row, labelled with the
// step's name, and its detail; and under it, Add, what the claude link step
// leaves to put in place by hand, to copy: "" for every other. Directory is
// set where Add is the bin directory, to put first on PATH, rather than a
// line for a startup file.
type StepLine struct {
	Said
	Add       string
	Directory bool
}

// Lines are the summary's lines, a step a line, in the steps' order, up to
// the step it stands at. A step passed through says what it told, else ✓
// alone; the step it stands at says why it failed, where it did, else what
// it told, where it told anything; a step not reached has no line.
func (s Summary) Lines() []StepLine {
	var lines []StepLine
	for _, step := range Steps()[:StepDone] {
		l, told := s.told(step)
		switch {
		case step > s.At:
			return lines
		case step == s.At && s.Failure != "" && (!told || l.Mark != Failed):
			l, told = StepLine{Mark: Failed, Detail: s.Failure}, true
		case step < s.At && !told:
			l, told = StepLine{Mark: Done}, true
		}
		if told {
			l.Label = step.Title()
			lines = append(lines, l)
		}
	}
	return lines
}

// told is the step's line, as its outcome words it, but for its label, and
// whether it told anything to word.
func (s Summary) told(step Step) (StepLine, bool) {
	switch step {
	case StepAccounts:
		return lineOf(s.Review, Review.said)
	case StepPriming:
		return lineOf(s.Primed, Primed.said)
	case StepService:
		return lineOf(s.Service, Serviced.said)
	case StepLink:
		if s.Link == nil {
			return StepLine{}, false
		}
		return s.Link.line(), true
	case StepSkill:
		return lineOf(s.Skill, Said.summed)
	}
	return StepLine{}, false
}

// lineOf is the line say words of outcome, where there's one.
func lineOf[O any](outcome *O, say func(O) Said) (StepLine, bool) {
	if outcome == nil {
		return StepLine{}, false
	}
	return StepLine{Said: say(*outcome)}, true
}

// said is the accounts' line: how many there are, and how many have
// working tokens, as counted has it; then the primary, as primariesSaid has
// it. It's a warning where any token isn't working, a pool has no primary,
// or there are no accounts.
func (r Review) said() Said {
	if len(r.Accounts) == 0 {
		return Said{Mark: Warning, Detail: "none"}
	}
	said := Said{Mark: Done, Detail: r.counted() + r.primariesSaid()}
	if r.Unmarked || slices.ContainsFunc(r.Accounts, func(a Reviewed) bool { return !a.Token.Working() }) {
		said.Mark = Warning
	}
	return said
}

// primariesSaid says the primary, and what's reserved on it for the Claude
// apps, where any is, or that none is the primary, of two or more: once
// there's a second pool, each pool's with accounts, in the config's order,
// by its label, the Claude apps' reserve the first pool's primary's alone.
func (r Review) primariesSaid() string {
	if len(r.Pools) < 2 {
		return primarySaid("primary: ", "none is the primary", r.Accounts, true)
	}
	var said strings.Builder
	for _, p := range r.Pools {
		in := slices.DeleteFunc(slices.Clone(r.Accounts), func(a Reviewed) bool { return !config.SamePool(a.Pool, p.ID) })
		if len(in) > 0 {
			label := prose.Clean(prose.LabelOr(p.Label, p.ID))
			said.WriteString(primarySaid(label+"'s primary: ", label+" has no primary", in, config.SamePool(p.ID, r.First)))
		}
	}
	return said.String()
}

// primarySaid says the primary of accounts, one pool's, after lead, by its
// label, as Name has it, made safe to show, with what's reserved on it for the
// Claude apps where apps says they're its, and any is; else none, as given.
func primarySaid(lead, none string, accounts []Reviewed, apps bool) string {
	i := slices.IndexFunc(accounts, func(a Reviewed) bool { return a.Primary })
	if i < 0 {
		return " · " + none
	}
	said := " · " + lead + prose.Clean(accounts[i].Name())
	if reserve := accounts[i].Reserve; apps && reserve > 0 {
		said += ", with " + prose.PercentSet(reserve) + " reserved for the Claude apps"
	}
	return said
}

// counted is how many accounts there are, and how many have working tokens,
// as the status line counts them, such as "3, all working"; but where any
// token went unchecked, and none is still to be checked, as the status
// line's count takes an unchecked token for working: every one unchecked,
// "3, all unchecked", or "1, unchecked" of one, as working says it of one;
// else how many of each kind there are, in tokenKinds' order and words, so
// they add up, such as "3: 1 working, 1 unchecked, 1 refused".
func (r Review) counted() string {
	accounts := prose.Grouped(len(r.Accounts))
	switch unchecked := r.countOf(TokenUnchecked); {
	case unchecked == 0 || r.countOf(TokenRead) > 0:
		return accounts + ", " + r.working()
	case unchecked == 1 && len(r.Accounts) == 1:
		return accounts + ", unchecked"
	case unchecked == len(r.Accounts):
		return accounts + ", all unchecked"
	}
	var counts []string
	for _, kind := range tokenKinds {
		if n := r.countOf(kind.state); n > 0 {
			counts = append(counts, prose.Grouped(n)+" "+kind.named)
		}
	}
	return accounts + ": " + strings.Join(counts, ", ")
}

// tokenKinds are the kinds of token the accounts' line counts where any went
// unchecked, in its order, each as it names them: every state a token
// checked, or not, can be left in.
var tokenKinds = []struct {
	state TokenState
	named string
}{
	{TokenWorking, "working"},
	{TokenUnchecked, "unchecked"},
	{TokenNotTaken, "refused"},
	{TokenForeign, "with the " + prose.ForeignTokenShort},
	{TokenUnreadable, "unreadable"},
	{NoToken, "without a token"},
}

// countOf is how many of the accounts' tokens stand as state.
func (r Review) countOf(state TokenState) int {
	n := 0
	for _, a := range r.Accounts {
		if a.Token.State == state {
			n++
		}
	}
	return n
}

// said is priming's line: skipped, and why, whatever day is set; else on,
// over the day, or off.
func (p Primed) said() Said {
	switch {
	case p.Skipped:
		return Said{Mark: Done, Detail: "skipped: every account is on " + PlanName(config.PlanUltra) + ", with no 5-hour window to start"}
	case !(config.Prime{Day: p.Day}).On():
		return Said{Mark: Done, Detail: "off"}
	}
	return Said{Mark: Done, Detail: "on, " + prose.ClockSpan(p.Day.Start, p.Day.End)}
}

// said is the service's line: where the step failed, why, as its first
// failed row says it; else installed, and updated where it was installed
// afresh, then how its router answered, where it saw it, made safe to show,
// and what the step left for the user to do, a row's detail each. It's a
// warning where the router answered unhealthy, or anything's left to do.
func (s Serviced) said() Said {
	if i := slices.IndexFunc(s.Said, func(said Said) bool { return said.Mark == Failed }); i >= 0 {
		return Said{Mark: Failed, Detail: s.Said[i].summed().Detail}
	}
	said, did := Said{Mark: Done}, []string{"installed"}
	var left []string
	for _, row := range s.Said {
		switch {
		case row.Label == updatedLabel:
			did = append(did, "updated")
		case row.Mark == Warning && !news(row.Label):
			said.Mark, left = Warning, append(left, row.Detail)
		}
	}
	parts := []string{prose.List(did)}
	if h := s.Router; h != nil {
		parts = append(parts, "router "+service.Healthy(router.Health{OK: h.OK, Reason: prose.Clean(h.Reason)}))
		if !h.OK {
			said.Mark = Warning
		}
	}
	said.Detail = strings.Join(append(parts, left...), " · ")
	return said
}

// news reports whether a row of the service step's, by its label, tells
// what the step did, never anything left for the user to do.
func news(label string) bool {
	return label == updatedLabel || label == restartingLabel || label == restartedLabel || label == routerLabel
}

// line is the claude link's line, as stated has it, and under it what the
// situation's remedy puts in place first, to copy, where it puts anything:
// the line, or the bin directory.
func (f LinkFound) line() StepLine {
	l := f.stated()
	l.Add, l.Directory = f.Shell.Remedy().first()
	return l
}

// stated is the claude link's line, as the situation the step left says it,
// each in words of its own, after what the step did to the link: ✓ where a
// new terminal's claude goes through it; else ! and what keeps it from it,
// an alias in front of PATH's claude first, where one runs something else,
// and how to put it right. "it" is the link, as the line's label names it;
// but where the alias leads, or where the link led before its repair,
// standing between the label and the link, the link is named.
func (f LinkFound) stated() StepLine {
	sh := f.Shell
	if f.Made == LinkNotMade {
		l := StepLine{Mark: Warning, Detail: "not made"}
		if len(f.Said) > 0 {
			l.Detail = f.Said[0].Detail
		}
		return l
	}
	it := "it"
	if sh.Front != "" || f.Made == LinkRepaired {
		it = "the claude link"
	}
	first := it + " isn't first on your PATH"
	if sh.Unasked {
		first = "setup couldn't ask your shell whether " + it + " is first on your PATH"
	}
	fronted := func(detail string) string {
		if sh.Front != "" {
			return sh.Front + "; and " + detail
		}
		return detail
	}
	warning := func(detail string) StepLine {
		return StepLine{Mark: Warning, Detail: f.after(", but ", fronted(detail))}
	}
	switch sh.Situation {
	case Through, OfferCompletions:
		return StepLine{Mark: Done, Detail: f.after(" · ", "your shell runs "+it)}
	case LineAdded:
		added := f.after(", and ", "switchboard's line is added to "+sh.Where)
		return StepLine{Mark: Warning, Detail: added + ", but " + fronted("setup hasn't asked your shell again whether a new terminal's claude goes through "+it)}
	case Unreached:
		return warning("there's no Claude Code for " + it + " to start: install Claude Code, then run setup again")
	case OfferLine:
		return warning(first + ". Add this line to " + sh.Where + ":")
	case CantAdd:
		return warning(first + ", and setup couldn't add its line to " + sh.Where + ". Add this line to it yourself:")
	case WhichFile:
		return warning(first + ". Add this line to your shell's startup file, usually " + sh.Where + ":")
	case RivalFile:
		return warning(first + ". Add this line to the end of whichever of " + sh.Where + " and " + sh.Rival + " a new terminal reads:")
	case CantLook:
		return warning(first + ", and setup can't look in " + sh.Where + " for its line. Add this line to the end of it, if it isn't there:")
	case OtherLine:
		return warning("switchboard's line in " + sh.Where + " reads another switchboard's file. " + inItsPlace)
	case NotTaking:
		return warning(f.notTaking())
	case InFront:
		return StepLine{Mark: Warning, Detail: f.after(", but ", sh.Front)}
	}
	return warning("setup can't check " + it + " for your shell. Put this directory first on your PATH:")
}

// notTaking says what keeps switchboard's line, there in its startup file,
// from taking effect, and how to put it right; or that setup couldn't ask
// the shell whether it does.
func (f LinkFound) notTaking() string {
	sh := f.Shell
	switch {
	case sh.Unasked:
		return "setup couldn't ask your shell whether switchboard's line in " + sh.Where + " takes effect"
	case sh.Last:
		return "something read after " + sh.Where + " changes PATH. Put switchboard's line after it, wherever that's read"
	}
	return "something after switchboard's line in " + sh.Where + " changes PATH. Move the line to the end of " + sh.Where + ", or what changes PATH after it to before it"
}

// did is what the step did to the claude link, as its line says it: created,
// or repaired, and where it led; "" for a link found in place.
func (f LinkFound) did() string {
	switch f.Made {
	case LinkCreated:
		return "created"
	case LinkRepaired:
		return "repaired: it led to " + f.Led
	}
	return ""
}

// after is detail after what the step did to the claude link, joined by
// sep: detail alone where it did nothing to it.
func (f LinkFound) after(sep, detail string) string {
	if did := f.did(); did != "" {
		return did + sep + detail
	}
	return detail
}

// summed is a row as a step's line has it, the skill's or the failed row of
// another step: its label, as the detail, lowered; then for one that failed,
// why.
func (s Said) summed() Said {
	detail := lowered(s.Label)
	if s.Mark == Failed {
		detail += ": " + s.Detail
	}
	return Said{Mark: s.Mark, Detail: detail}
}
