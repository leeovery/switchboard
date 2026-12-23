package setup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"

	"github.com/leeovery/switchboard/internal/accounts"
	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/shell"
)

type LoginShell interface {
	Which(ctx context.Context, link string) shell.Answer
}

type Situation int

const (
	// Unreached means setup stopped before asking the shell.
	Unreached Situation = iota
	// Through means a claude typed in a new terminal goes through switchboard.
	Through
	// UnknownShell is a shell setup doesn't ask, or none.
	UnknownShell
	// InFront means an alias in front of the link runs something else.
	InFront
	// CantLook means setup can't look in the startup file for its line.
	CantLook
	// WhichFile means the shell couldn't be asked and no line is where it usually reads.
	WhichFile
	// RivalFile means the file the shell says it reads is missing, but another it may read is there.
	RivalFile
	OfferLine
	// OfferCompletions means claude is found already, but not switchboard's completions.
	OfferCompletions
	// OtherLine means the line reads another switchboard's shell directory.
	OtherLine
	// NotTaking means the line is there but doesn't take effect, or can't be checked.
	NotTaking
	// LineAdded means the line is in and the shell is to be asked again.
	LineAdded
	CantAdd
)

type ShellFound struct {
	Situation Situation
	Said      Said
	// File, Line and Where are set only for a shell setup asks. Where is File from ~.
	File, Line, Where string
	// Rival is from ~, "" if there's no other file.
	Rival string
	// Front is what an alias in front of claude runs and how to fix it, "" if none.
	Front   string
	Unasked bool
	// Dir is switchboard's bin directory, written from $HOME.
	Dir string
	// Last means nothing after switchboard's line in File changes PATH.
	Last   bool
	answer shell.Answer
}

// Line and Dir are "" unless a part puts them in place. Checkable means asking the shell again
// can tell it's put right.
type Remedy struct {
	Parts     []RemedyPart
	Line, Dir string
	Checkable bool
}

type RemedyPart struct {
	Says, Put string
}

func (s ShellFound) Remedy() Remedy {
	switch s.Situation {
	case Unreached, Through, OfferCompletions:
		return Remedy{}
	case UnknownShell:
		return Remedy{Parts: []RemedyPart{{Says: capital(dirFirst), Put: s.Dir}}, Dir: s.Dir}
	case InFront, LineAdded:
		return Remedy{Checkable: true}
	case NotTaking:
		cause, fix := notTakingFix(s.Where, s.Last)
		says := capital(fix)
		if s.Unasked {
			says = shouldItNot(cause, fix)
		}
		return Remedy{Parts: []RemedyPart{{Says: says}, {Says: orElsewhere, Put: s.Dir}}, Dir: s.Dir, Checkable: true}
	case OtherLine:
		return s.byLine(inItsPlace)
	}
	return s.byLine(addYourself)
}

func (s ShellFound) Gains() string {
	if s.Situation == OfferCompletions {
		return "so your shell loads switchboard's completions"
	}
	return "so your shell finds switchboard's claude first"
}

// Final reports whether nothing is left to put right by hand.
func (s ShellFound) Final() bool {
	switch s.Situation {
	case Unreached, Through, OfferCompletions:
		return true
	}
	return false
}

func (s ShellFound) byLine(says string) Remedy {
	return Remedy{
		Parts: []RemedyPart{{Says: says, Put: s.Line}, {Says: orElsewhere, Put: s.Dir}},
		Line:  s.Line, Dir: s.Dir, Checkable: true,
	}
}

func (r Remedy) first() (put string, directory bool) {
	if len(r.Parts) == 0 {
		return "", false
	}
	put = r.Parts[0].Put
	return put, put != "" && put == r.Dir
}

var errNoLine = errors.New("setup offers no line to add")

// AddLine adds the line once: one added meanwhile is found. A line it can't add is reported in
// the result, not the error. It fails, changing nothing, if found offers none.
func (s *Setup) AddLine(found LinkFound) (LinkFound, error) {
	at := &found.Shell
	if at.Situation != OfferLine && at.Situation != OfferCompletions {
		return found, errNoLine
	}
	where := s.fromHome(at.File)
	sh, _ := shell.Of(s.Getenv("SHELL"))
	there, err := shell.FindLine(sh, at.File, s.Home)
	switch {
	case err != nil:
	case there.Sources == "":
		err = shell.AddLine(at.File, at.Line)
	case filepath.Clean(there.Sources) == shell.InitFile(s.Shells.Dir, sh):
		at.Situation, at.Last = LineAdded, there.Last
		at.Said = yourShell(Done, "switchboard's line is in "+where+" already")
		return found, nil
	default:
		found.Shell = (&run{Setup: s, claudeCode: found.claudeCode}).onPath(at.answer)
		return found, nil
	}
	if err != nil {
		cant := fmt.Sprintf("setup can't add its line to %s: %v", where, err)
		if at.Situation == OfferCompletions {
			at.Said = yourShell(Warning, cant+", so switchboard's completions don't load")
			return found, nil
		}
		at.Situation, at.Said = CantAdd, yourShell(Warning, cant)
		return found, nil
	}
	logger.Info("added switchboard's line to the shell's startup file", "path", at.File)
	at.Situation, at.Last = LineAdded, true
	at.Said = yourShell(Done, "switchboard's line added to the end of "+where)
	return found, nil
}

// AskAgain fails with accounts.ErrInterrupted if the user interrupts it.
func (s *Setup) AskAgain(ctx context.Context, found LinkFound) (LinkFound, error) {
	return (&run{Setup: s, claudeCode: found.claudeCode}).askAgain(ctx, found)
}

func (r *run) shellFiles() error {
	files, err := r.Shells.Write()
	if err != nil {
		return err
	}
	for _, f := range files {
		switch f.State {
		case shell.Created:
			logger.Info("wrote switchboard's file for a shell", "path", f.Path)
		case shell.Updated:
			logger.Info("brought switchboard's file for a shell up to date", "path", f.Path)
		}
	}
	return nil
}

func (r *run) onPath(answer shell.Answer) ShellFound {
	return r.answered(r.sorted(answer), answer)
}

func (r *run) answered(at ShellFound, answer shell.Answer) ShellFound {
	at.answer, at.Unasked, at.Dir = answer, answer.Kind == shell.Unasked, r.binDir()
	at.Front = r.inFront(answer.Front, r.fromHome(answer.Front.Path))
	return at
}

func (r *run) sorted(answer shell.Answer) ShellFound {
	sh, known := shell.Of(r.Getenv("SHELL"))
	switch {
	case answer.Through():
		return r.through(answer, sh, known)
	case !known:
		return ShellFound{
			Situation: UnknownShell,
			Said:      yourShell(Warning, r.stands(answer)+" · setup can't check it for this shell: put switchboard's bin directory first on PATH by hand"),
		}
	case answer.Kind == shell.Link:
		return ShellFound{Situation: InFront, Said: yourShell(Warning, r.stands(answer))}
	}
	return r.startupLine(sh, answer)
}

type startup struct {
	file, where, initFile, line string
	found                       shell.Found
	err                         error
	rival                       string
}

func (r *run) startupOf(sh shell.Shell, answer shell.Answer) startup {
	s := startup{initFile: shell.InitFile(r.Shells.Dir, sh), file: shell.StartupFile(sh, r.Home, answer.ConfigDir)}
	s.line, s.where = shell.Line(sh, s.initFile, r.Home), r.fromHome(s.file)
	s.found, s.err = shell.FindLine(sh, s.file, r.Home)
	if rival := shell.RivalStartupFile(sh, r.Home, s.file); rival != "" {
		s.rival = r.fromHome(rival)
	}
	return s
}

func (s startup) offerable(answer shell.Answer) bool {
	return s.err == nil && s.found.Sources == "" && answer.Kind != shell.Unasked && s.rival == ""
}

func (r *run) startupLine(sh shell.Shell, answer shell.Answer) ShellFound {
	s := r.startupOf(sh, answer)
	stands := r.stands(answer)
	at := ShellFound{File: s.file, Line: s.line, Where: s.where}
	switch {
	case s.err != nil:
		at.Situation = CantLook
		at.Said = yourShell(Warning, fmt.Sprintf("%s · setup can't look for its line in %s: %v", stands, s.where, s.err))
	case s.offerable(answer):
		at.Situation = OfferLine
		at.Said = yourShell(Warning, stands)
	case s.found.Sources == "" && answer.Kind == shell.Unasked:
		at.Situation = WhichFile
		at.Said = yourShell(Warning, stands+" · setup can't tell which startup file it reads, so it adds no line")
	case s.found.Sources == "":
		at.Situation, at.Rival = RivalFile, s.rival
		at.Said = yourShell(Warning,
			fmt.Sprintf("%s · it says it reads %s, which isn't there, but %s is: setup can't tell which a new terminal reads, so it adds no line", stands, s.where, s.rival))
	case filepath.Clean(s.found.Sources) != s.initFile:
		at.Situation = OtherLine
		at.Said = yourShell(Warning,
			fmt.Sprintf("%s · switchboard's line in %s reads %s, not this switchboard's file for %s, %s", stands, s.where, r.fromHome(s.found.Sources), sh, r.fromHome(s.initFile)))
	default:
		return r.notTakingEffect(s.file, s.line, s.found.Last, answer)
	}
	return at
}

const (
	addYourself = "Add this line to your shell's startup file yourself, after anything else there that changes PATH:"
	inItsPlace  = "Put this line in its place:"
	orElsewhere = "Or, where you keep your PATH another way, put this directory first on it:"
	dirFirst    = "put this directory first on PATH, wherever your shell sets it:"
)

func (r *run) notTakingEffect(file, line string, last bool, answer shell.Answer) ShellFound {
	where := r.fromHome(file)
	at := ShellFound{Situation: NotTaking, File: file, Line: line, Where: where, Last: last}
	if answer.Kind == shell.Unasked {
		at.Said = yourShell(Warning, fmt.Sprintf("switchboard's line is in %s, but setup can't ask it whether it takes effect: %s", where, answer.Why))
		return at
	}
	cause, _ := notTakingFix(where, last)
	at.Said = yourShell(Warning, fmt.Sprintf("%s · switchboard's line is in %s, but %s", r.stands(answer), where, cause))
	return at
}

func notTakingFix(where string, last bool) (cause, fix string) {
	if last {
		return fmt.Sprintf("something read after %s changes PATH", where), "put switchboard's line after what changes PATH, wherever that's read."
	}
	return "something after the line changes PATH", fmt.Sprintf("move switchboard's line to the end of %s, or what changes PATH after it to before it.", where)
}

func shouldItNot(cause, fix string) string {
	return fmt.Sprintf("Should it not, %s: %s", cause, fix)
}

func (r *run) binDir() string {
	return r.fromHomeVariable(r.Bin)
}

func (r *run) askAgain(ctx context.Context, found LinkFound) (LinkFound, error) {
	was := found.Shell
	if was.Situation == Unreached {
		return found, nil
	}
	answer, err := r.ask(ctx)
	if err != nil {
		return found, err
	}
	switch {
	// A line just added that isn't found is NotTaking, never offered again.
	case was.Situation == LineAdded && !answer.Through() && answer.Kind != shell.Link:
		found.Shell = r.answered(r.notTakingEffect(was.File, was.Line, was.Last, answer), answer)
	default:
		found.Shell = r.onPath(answer)
	}
	return found, nil
}

func (r *run) ask(ctx context.Context) (shell.Answer, error) {
	return Ask(ctx, r.Login, r.claudeLink(), r.Interrupt)
}

// Ask fails with accounts.ErrInterrupted at an interrupt, which the shell, in a session of its
// own, never sees.
func Ask(ctx context.Context, login LoginShell, link string, interrupt func(context.Context) (context.Context, context.CancelFunc)) (shell.Answer, error) {
	asking, stop := interruptible(ctx, interrupt)
	defer stop()
	answer := login.Which(asking, link)
	if asking.Err() != nil && ctx.Err() == nil {
		return answer, accounts.ErrInterrupted
	}
	return answer, nil
}

func (s *Setup) interruptible(ctx context.Context) (context.Context, context.CancelFunc) {
	return interruptible(ctx, s.Interrupt)
}

func interruptible(ctx context.Context, interrupt func(context.Context) (context.Context, context.CancelFunc)) (context.Context, context.CancelFunc) {
	if interrupt != nil {
		return interrupt(ctx)
	}
	return signal.NotifyContext(ctx, os.Interrupt)
}

func yourShell(mark Mark, detail string) Said {
	return Said{Mark: mark, Label: "Your shell", Detail: detail}
}

func (r *run) through(answer shell.Answer, sh shell.Shell, known bool) ShellFound {
	detail := "runs switchboard's claude: asked just now, as a new terminal starts it"
	if front := r.linkedFront(answer.Front); front != "" {
		detail += " · " + front
	}
	at := ShellFound{Situation: Through, Said: yourShell(Done, detail)}
	if !known || answer.Kind != shell.Link || answer.Completions != shell.CompletionsMissing {
		return at
	}
	if s := r.startupOf(sh, answer); s.offerable(answer) {
		at.Situation, at.File, at.Line, at.Where = OfferCompletions, s.file, s.line, s.where
		at.Said.Detail += " · switchboard's completions aren't loaded: its line isn't in " + s.where
	}
	return at
}

func (r *run) linkedFront(front shell.Front) string {
	switch {
	case front.Text == "":
		return ""
	case front.Runs == shell.ByName:
		return fmt.Sprintf("%s's claude is %s, which runs claude by name, so goes through switchboard too", r.shellName(), front.Text)
	case front.Runs == shell.TheLink:
		return fmt.Sprintf("%s's claude is %s, which runs switchboard's claude link by its path", r.shellName(), front.Text)
	}
	return fmt.Sprintf("%s's claude is %s, which setup doesn't read: it goes through switchboard where it runs claude by name", r.shellName(), front.Text)
}

func (r *run) stands(answer shell.Answer) string {
	if answer.Kind == shell.Unasked {
		return "setup can't ask it which claude it runs: " + answer.Why
	}
	whose := "another claude"
	if r.claudeCode != "" && filepath.Clean(answer.Claude) == filepath.Clean(r.claudeCode) {
		whose = "Claude Code's own claude"
	}
	finds := fmt.Sprintf("runs %s, %s, so its sessions aren't routed", whose, r.fromHome(answer.Claude))
	if answer.Kind == shell.None {
		finds = "finds no claude, so claude doesn't go through switchboard"
	}
	front := r.inFront(answer.Front, r.fromHome(answer.Front.Path))
	switch {
	case answer.Kind == shell.Link:
		return front
	case front != "":
		return finds + " · " + front
	}
	return finds
}

func (r *run) inFront(front shell.Front, path string) string {
	const fix = "removing the alias, or pointing it at claude, puts it right"
	switch front.Runs {
	case shell.APath:
		return fmt.Sprintf("%s's claude is %s, which runs %s, not switchboard's claude: %s", r.shellName(), front.Text, path, fix)
	case shell.Else:
		return fmt.Sprintf("%s's claude is %s, which runs something other than switchboard's claude: %s", r.shellName(), front.Text, fix)
	case shell.SetsPath:
		return fmt.Sprintf("%s's claude is %s, which sets PATH for claude, so setup can't tell which claude it runs: taking that PATH setting out of the alias puts it right", r.shellName(), front.Text)
	}
	return ""
}

func (r *run) shellName() string {
	if path := r.Getenv("SHELL"); path != "" {
		return filepath.Base(path)
	}
	return "your login shell"
}

func (r *run) claudeLink() string {
	return ClaudeLink(r.Bin)
}

func ClaudeLink(bin string) string {
	return filepath.Join(bin, claude.Command)
}

func (s *Setup) fromHome(path string) string {
	return s.relative(path, "~/")
}

// A shell reads no ~ between double quotes, but it does read $HOME.
func (s *Setup) fromHomeVariable(path string) string {
	return s.relative(path, "$HOME/")
}

func (s *Setup) relative(path, home string) string {
	rel, err := filepath.Rel(s.Home, path)
	if s.Home == "" || err != nil || !filepath.IsLocal(rel) {
		return path
	}
	return home + filepath.ToSlash(rel)
}
