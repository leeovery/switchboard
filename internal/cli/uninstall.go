package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/leeovery/switchboard/internal/atomicfile"
	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/redact"
	"github.com/leeovery/switchboard/internal/service"
	"github.com/leeovery/switchboard/internal/sessionhook"
	"github.com/leeovery/switchboard/internal/setup"
	"github.com/leeovery/switchboard/internal/shell"
	"github.com/leeovery/switchboard/internal/skill"
	"github.com/leeovery/switchboard/internal/theme"
)

func newUninstallCommand(a *app) *cobra.Command {
	var all bool
	cmd := &cobra.Command{
		Use:   "uninstall",
		Short: "Take away what setup put on this Mac, before brew uninstall",
		Long: `Take away what setup put on this Mac, a line each: the service, as service
uninstall takes it away; the line setup added to the shell's startup file,
and switchboard's own files for the shells; switchboard's entry in Claude
Code's SessionStart hooks, every other setting and hook left as it is; the
skill; and the claude link. The config, the accounts' token files and the
recorded history stay, so a reinstall carries on where it left off, unless
--all takes them too. The export's folder is never touched, nor switchboard's
binary, which brew uninstall switchboard removes.

Nothing asks first. A piece that fails doesn't stop the rest, and uninstall
fails after the last. Run again, it says each piece isn't there.`,
		Args:        noArgs,
		Annotations: map[string]string{unmadeAnnotation: ""},
		RunE: func(cmd *cobra.Command, _ []string) error {
			return a.uninstall(cmd.Context(), cmd.OutOrStdout(), cmd.ErrOrStderr(), all)
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, "take the config, the accounts' token files and the recorded history too")
	return cmd
}

var errNotAllRemoved = errors.New("some of switchboard couldn't be taken away, as said above: put it right, then run switchboard uninstall again")

const (
	serviceLabel = "Service"
	lineLabel    = "Startup line"
	shellLabel   = "Shell files"
	hookLabel    = "Session hook"
	skillLabel   = "Skill"
	linkLabel    = "claude link"
	dataLabel    = "Data"
	keptLabel    = "Kept"
	configLabel  = "Config"
	stateLabel   = "State"
	exportLabel  = "Export"
)

const (
	tokensStay   = "The accounts' setup tokens stay valid on Anthropic's side until their year is out, their files removed here or not."
	brewLastLine = "Last, brew uninstall switchboard removes switchboard itself."
)

func stoppedHere(all bool) string {
	again := "switchboard uninstall"
	if all {
		again += " --all"
	}
	return "Stopped here, the rest left in place: run " + again + " again to finish."
}

func (a *app) uninstall(ctx context.Context, out, errOut io.Writer, all bool) error {
	u := &uninstalling{out: out, widths: widths(nil, labelRows()...)}
	if err := a.uninstallPieces(ctx, u, errOut); err != nil {
		_, _ = fmt.Fprintln(out)
		_, _ = fmt.Fprintln(out, stoppedHere(all))
		return err
	}
	if all {
		a.uninstallAll(u)
	} else {
		u.done(keptLabel, "the config, the accounts' token files and the history: switchboard uninstall --all removes them too")
	}
	_, _ = fmt.Fprintln(out)
	_, _ = fmt.Fprintln(out, tokensStay)
	_, _ = fmt.Fprintln(out, brewLastLine)
	if u.failed {
		return errNotAllRemoved
	}
	return nil
}

func labelRows() [][]string {
	var rows [][]string
	for _, label := range []string{serviceLabel, lineLabel, shellLabel, hookLabel, skillLabel, linkLabel, dataLabel, keptLabel, configLabel, stateLabel, exportLabel} {
		rows = append(rows, []string{doneMark, label, ""})
	}
	return rows
}

func (a *app) uninstallPieces(ctx context.Context, u *uninstalling, errOut io.Writer) error {
	a.uninstallTheService(ctx, u, errOut)
	if err := a.uninstallTheShell(ctx, u); err != nil {
		return err
	}
	path, removed, err := a.uninstallTheHook()
	u.outcome(hookLabel, "removed from "+path, removed, err)
	path, removed, err = a.uninstallTheSkill()
	u.outcome(skillLabel, "removed "+path, removed, err)
	a.uninstallTheLink(u)
	a.uninstallTheData(u)
	return nil
}

func (a *app) uninstallTheData(u *uninstalling) {
	dir, err := config.DataDir(a.Getenv, a.HomeDir)
	if err != nil {
		u.fail(dataLabel, err)
		return
	}
	removed, err := atomicfile.RemoveIfEmpty(dir)
	switch {
	case err != nil:
		u.fail(dataLabel, err)
	case removed:
		u.done(dataLabel, "removed "+dir)
	case there(dir):
		u.warn(dataLabel, "kept "+dir+": something's still in it")
	}
}

func there(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func (a *app) uninstallTheService(ctx context.Context, u *uninstalling, errOut io.Writer) {
	removal, err := a.removeService(ctx, errOut)
	switch {
	case errors.Is(err, service.ErrUnsupported):
		u.done(serviceLabel, notThere)
	case err != nil:
		u.fail(serviceLabel, err)
	case removal.app != nil:
		did := notThere
		if removal.removed {
			did = "removed " + removal.plist
		}
		u.broke(serviceLabel, did+", but the notifications' app: "+oneLine(removal.app))
	case removal.removed:
		u.done(serviceLabel, "removed "+removal.plist)
	default:
		u.done(serviceLabel, notThere)
	}
}

func (a *app) uninstallTheShell(ctx context.Context, u *uninstalling) error {
	dir, err := config.ShellDir(a.Getenv, a.HomeDir)
	if err != nil {
		u.fail(lineLabel, err)
		u.fail(shellLabel, err)
		return nil
	}
	if err := a.uninstallTheLine(ctx, u, dir); err != nil {
		return err
	}
	removed, err := shell.RemoveFiles(dir)
	u.outcome(shellLabel, "removed from "+dir, anyRemoved(removed), err)
	return nil
}

// Where the login shell can't say where it reads, uninstall says it couldn't
// look, never that the line isn't there.
func (a *app) uninstallTheLine(ctx context.Context, u *uninstalling, dir string) error {
	home, err := a.HomeDir()
	if err != nil {
		u.fail(lineLabel, fmt.Errorf("locate the home directory: %w", err))
		return nil
	}
	login, answer, err := a.whereTheShellReads(ctx)
	if err != nil {
		return err
	}
	lines, err := shell.RemoveLines(home, dir, login, answer.ConfigDir)
	for _, file := range lines.Removed {
		u.done(lineLabel, "removed from "+file)
	}
	for _, file := range lines.Indented {
		u.warn(lineLabel, "left alone: an indented copy in "+file+", which may be all of a block of yours, so it's yours to take out: with switchboard's files gone it does nothing")
	}
	if answer.Why != "" {
		u.warn(lineLabel, fmt.Sprintf("couldn't look where %s reads its startup file, as it couldn't be asked: %s", cmp.Or(string(login), "your login shell"), answer.Why))
	}
	switch {
	case err != nil:
		u.fail(lineLabel, err)
	case len(lines.Removed) == 0 && len(lines.Indented) == 0 && answer.Why == "":
		u.done(lineLabel, notThere)
	}
	return nil
}

// Only zsh and fish are asked: bash's startup files are in the home, and a shell
// switchboard doesn't know has no line of setup's.
func (a *app) whereTheShellReads(ctx context.Context) (shell.Shell, shell.Answer, error) {
	path := a.Getenv("SHELL")
	login, _ := shell.Of(path)
	switch {
	case path == "":
		return login, shell.Answer{Why: "$SHELL isn't set"}, nil
	case !shell.SaysWhere(login):
		return login, shell.Answer{}, nil
	}
	bin, err := config.BinDir(a.Getenv, a.HomeDir)
	if err != nil {
		return login, shell.Answer{Why: oneLine(err)}, nil
	}
	answer, err := setup.Ask(ctx, shell.Login{Environ: a.Environ(), Run: a.LoginShell}, setup.ClaudeLink(bin), a.Interrupt)
	return login, answer, err
}

func anyRemoved(files []shell.File) bool {
	for _, f := range files {
		if f.State == shell.Removed {
			return true
		}
	}
	return false
}

func (a *app) uninstallTheHook() (string, bool, error) {
	path, err := sessionhook.Path(a.Getenv, a.HomeDir)
	if err != nil {
		return "", false, err
	}
	removed, err := sessionhook.Uninstall(path)
	return path, removed, err
}

func (a *app) uninstallTheSkill() (string, bool, error) {
	path, err := skill.Path(a.Getenv, a.HomeDir)
	if err != nil {
		return "", false, err
	}
	removed, err := skill.Uninstall(path)
	return path, removed, err
}

func (a *app) uninstallTheLink(u *uninstalling) {
	bin, err := config.BinDir(a.Getenv, a.HomeDir)
	if err != nil {
		u.fail(linkLabel, err)
		return
	}
	link := setup.ClaudeLink(bin)
	removal, err := setup.RemoveLink(bin)
	switch {
	case err != nil:
		u.fail(linkLabel, err)
	case removal == setup.LinkRemoved:
		u.done(linkLabel, "removed "+link)
	case removal == setup.LinkNotOurs:
		u.warn(linkLabel, "left alone: "+link+" isn't switchboard's link, so it's someone else's")
	default:
		u.done(linkLabel, notThere)
	}
}

// The export's folder is kept wherever it is, so nothing is removed if the
// config can't say where that is.
func (a *app) uninstallAll(u *uninstalling) {
	file, err := a.configFile()
	if err != nil {
		u.fail(configLabel, err)
		return
	}
	export, err := config.ExportFolderOf(file, a.HomeDir)
	if err != nil {
		why := fmt.Errorf("kept, with the state directory, as where the export goes can't be told: %w", err)
		u.fail(configLabel, why)
		u.fail(stateLabel, why)
		return
	}
	kept := false
	if places, err := config.PlacesOf(a.Getenv, a.HomeDir, file); err != nil {
		u.fail(configLabel, err)
	} else {
		kept = u.removeAll(configLabel, places.Dir, export)
		u.removeElsewhere(places)
	}
	if state, err := config.StateDir(a.Getenv, a.HomeDir); err != nil {
		u.fail(stateLabel, err)
	} else {
		kept = u.removeAll(stateLabel, state, export) || kept
	}
	if kept {
		u.done(exportLabel, "kept "+export+": the export's folder, which uninstall never removes")
	}
}

func (u *uninstalling) removeElsewhere(places config.Places) {
	if places.File != "" {
		removal, err := config.RemoveFile(places.File)
		u.removal(configLabel, places.File, removal, err)
	}
	if places.Themes == "" {
		return
	}
	removed, err := theme.NewLibrary(places.Themes).RemoveFiles()
	switch {
	case err != nil:
		u.fail(configLabel, err)
	case removed > 0:
		u.done(configLabel, "removed the theme files from "+places.Themes)
	default:
		u.done(configLabel, "no theme files in "+places.Themes)
	}
}

const notThere = "not there"

const (
	doneMark   = "✓"
	warnMark   = "!"
	failedMark = "✗"
)

type uninstalling struct {
	out    io.Writer
	widths []int
	failed bool
}

func (u *uninstalling) done(label, detail string) {
	u.say(doneMark, label, detail)
}

func (u *uninstalling) warn(label, detail string) {
	u.say(warnMark, label, detail)
}

func (u *uninstalling) fail(label string, err error) {
	u.broke(label, "failed: "+oneLine(err))
}

func (u *uninstalling) broke(label, detail string) {
	u.failed = true
	u.say(failedMark, label, detail)
}

func oneLine(err error) string {
	return strings.ReplaceAll(redact.Text(err.Error()), "\n", "; ")
}

func (u *uninstalling) say(mark, label, detail string) {
	_ = writeRow(u.out, []string{mark, label, detail}, u.widths)
}

func (u *uninstalling) outcome(label, detail string, removed bool, err error) {
	switch {
	case err != nil:
		u.fail(label, err)
	case removed:
		u.done(label, detail)
	default:
		u.done(label, notThere)
	}
}

func (u *uninstalling) removeAll(label, place, keep string) bool {
	removal, err := config.RemoveAll(place, keep)
	u.removal(label, place, removal, err)
	return removal == config.KeptFor
}

func (u *uninstalling) removal(label, place string, removal config.Removal, err error) {
	switch {
	case err != nil:
		u.fail(label, err)
	case removal == config.NotThere:
		u.done(label, notThere+": "+place)
	case removal == config.KeptFor:
		u.done(label, "removed all but the export's folder from "+place)
	case removal == config.Kept:
		u.done(label, "kept "+place+": it's the export's folder")
	default:
		u.done(label, "removed "+place)
	}
}
