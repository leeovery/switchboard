package setup

import (
	"slices"
	"strings"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/service"
)

// Summary is how setup stands. A nil outcome is a step that told nothing.
type Summary struct {
	At Step
	// Failure is "" if the step at At didn't fail, and is safe to show.
	Failure string
	Review  *Review
	Primed  *Primed
	Service *Serviced
	Link    *LinkFound
	Skill   *Said
}

// Add is "" if there's nothing to copy. Directory means Add is the bin directory, not a line.
type StepLine struct {
	Said
	Add       string
	Directory bool
}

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

func lineOf[O any](outcome *O, say func(O) Said) (StepLine, bool) {
	if outcome == nil {
		return StepLine{}, false
	}
	return StepLine{Said: say(*outcome)}, true
}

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

func (r Review) primariesSaid() string {
	if len(r.Pools) < 2 {
		return primarySaid("primary: ", "none is the primary", r.Accounts, true)
	}
	var said strings.Builder
	// Only the first pool's primary has a reserve for the Claude apps.
	for _, p := range r.Pools {
		in := slices.DeleteFunc(slices.Clone(r.Accounts), func(a Reviewed) bool { return !config.SamePool(a.Pool, p.ID) })
		if len(in) > 0 {
			label := prose.Clean(prose.LabelOr(p.Label, p.ID))
			said.WriteString(primarySaid(label+"'s primary: ", label+" has no primary", in, config.SamePool(p.ID, r.First)))
		}
	}
	return said.String()
}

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

// working takes an unchecked token for working, so any unchecked are spelled out here.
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

// tokenKinds must hold every TokenState, or the counts don't add up.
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

func (r Review) countOf(state TokenState) int {
	n := 0
	for _, a := range r.Accounts {
		if a.Token.State == state {
			n++
		}
	}
	return n
}

func (p Primed) said() Said {
	switch {
	case p.Skipped:
		return Said{Mark: Done, Detail: "skipped: every account is on " + PlanName(config.PlanUltra) + ", with no 5-hour window to start"}
	case !(config.Prime{Day: p.Day}).On():
		return Said{Mark: Done, Detail: "off"}
	}
	return Said{Mark: Done, Detail: "on, " + prose.ClockSpan(p.Day.Start, p.Day.End)}
}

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

func news(label string) bool {
	return label == updatedLabel || label == restartingLabel || label == restartedLabel || label == routerLabel
}

func (f LinkFound) line() StepLine {
	l := f.stated()
	l.Add, l.Directory = f.Shell.Remedy().first()
	return l
}

// stated calls the link "it", and names it if other text stands between it and the line's label.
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

func (f LinkFound) did() string {
	switch f.Made {
	case LinkCreated:
		return "created"
	case LinkRepaired:
		return "repaired: it led to " + f.Led
	}
	return ""
}

func (f LinkFound) after(sep, detail string) string {
	if did := f.did(); did != "" {
		return did + sep + detail
	}
	return detail
}

func (s Said) summed() Said {
	detail := lowered(s.Label)
	if s.Mark == Failed {
		detail += ": " + s.Detail
	}
	return Said{Mark: s.Mark, Detail: detail}
}
