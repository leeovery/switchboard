package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"

	"github.com/spf13/cobra"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/export"
	"github.com/leeovery/switchboard/internal/identity"
	"github.com/leeovery/switchboard/internal/idmove"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/router"
)

func newImportCommand(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "import <dir>",
		Short: "Bring in the history of each Mac's folder in <dir>, through the router",
		Long: `Bring in the history of each Mac's folder in <dir>, as export writes them,
or of the one folder <dir> is: the request ledger's lines, the days'
summaries, the readings history and the router's events. This Mac's own
folder is taken like any other, a folder without an export.json is passed
over, and so is one whose export.json doesn't read, saying so, and one a
newer switchboard exported is refused.

A day this Mac doesn't hold is copied in, and to a day it holds, the lines it
doesn't hold are added, so an import repeated adds nothing. A day's summary
is copied in where the Mac holds no line of the day, and no summary of it,
or one that counts no line where the folder's counts some. A day's lines
past keeping, as [ledger] keep and [history] keep say, are left out, and its
summary taken in as that says.

A folder's accounts record joins this Mac's: an account this Mac knows,
matched by its id or its organization, is taken in under this Mac's id, and
one it doesn't know is added, named by its label. A folder exported before
switchboard made ids holds no record: this Mac's own is taken in under the
ids its accounts have now, and another Mac's is passed over, saying so, until
it's exported again from that Mac once it runs this version. A folder whose
record hasn't synced yet is passed over too, to import again once it has, and
one whose record doesn't read.

Each pool of a folder's Mac is taken in as the pool here holding every
account the configs of the folders' Macs, copied into their folders, put in
it, alike from every folder. One whose accounts are in several pools here,
or in none, is kept apart, saying so, and read with --pool and its id.

It copies the folders into the state directory, then has the router take
them in, waiting however long that takes, so it needs the router running:
start it with switchboard service install (or switchboard serve). An import
run while another is running is refused.

On a Mac with no config and no router it lays down the config a folder holds
instead, and says what to run next: setup, to give each account its token,
then import again. A Mac that lost its config alone takes its own folder's;
a new one, taking over from another, takes the one Mac's folder in <dir>,
recording its accounts, and only where this Mac has no history of its own.
Where <dir> holds several Macs' folders, import from the one to take. None
is laid down where anything is at the config's path, or a folder in <dir>
is passed over.`,
		Args: oneFolder("import from", "reads"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.importHistory(cmd.Context(), cmd.OutOrStdout(), cmd.ErrOrStderr(), args[0])
		},
	}
}

var (
	errImportUnanswered   = errors.New("the router closed before it answered, so the import may have stopped partway: what it took in stays, and importing again takes in the rest")
	errRouterBeforeImport = errors.New("the router running is older than this switchboard: restart it with switchboard service restart (or, run by hand, stop it and run switchboard serve again), then import again")
)

func (a *app) importHistory(ctx context.Context, out, errOut io.Writer, dir string) error {
	dir, err := a.absolute(dir)
	if err != nil {
		return err
	}
	state, err := config.StateDir(a.Getenv, a.HomeDir)
	if err != nil {
		return err
	}
	if err := historyMoved(state); err != nil {
		return err
	}
	unlock, err := export.LockImport(state)
	if err != nil {
		return err
	}
	defer unlock()
	imported, err := importThrough(ctx, router.NewClient(router.SocketPath(state)), errOut, state, dir)
	if errors.Is(err, errNoRouterToAsk) {
		return a.restore(out, errOut, state, dir)
	}
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintln(out, importedSaid(imported)); err != nil {
		return err
	}
	for _, p := range imported.Apart {
		if _, err := fmt.Fprintln(errOut, "switchboard: "+apartSaid(p)); err != nil {
			return err
		}
	}
	return nil
}

// errNoRouterToAsk is its own value, so only a router missing before anything
// is staged leads to a restore.
var errNoRouterToAsk = fmt.Errorf("%w", errRouterDown)

// The router is asked before anything is staged, so a running import's staged
// folders aren't touched.
func importThrough(ctx context.Context, client *router.Client, errOut io.Writer, state, dir string) (router.Imported, error) {
	switch running, err := client.ImportRunning(ctx); {
	case errors.Is(err, router.ErrNotRunning):
		return router.Imported{}, errNoRouterToAsk
	case err != nil:
		return router.Imported{}, fromImport(err)
	case running:
		return router.Imported{}, export.ErrImportRunning
	}
	folders, err := foldersIn(errOut, state, dir)
	if err != nil {
		return router.Imported{}, err
	}
	if err := export.Stage(router.ImportDir(state), folders); err != nil {
		return router.Imported{}, err
	}
	imported, err := client.Import(ctx)
	if errors.Is(err, router.ErrUnanswered) {
		return router.Imported{}, errImportUnanswered
	}
	if err != nil {
		return router.Imported{}, fromImport(err)
	}
	return imported, nil
}

func fromImport(err error) error {
	if errors.Is(err, router.ErrNoImport) {
		return errRouterBeforeImport
	}
	return fromRouter(err)
}

func foldersIn(errOut io.Writer, state, dir string) ([]string, error) {
	folders, passed, err := foldersFound(state, dir)
	if sayErr := sayPassed(errOut, passed); sayErr != nil {
		return nil, sayErr
	}
	switch {
	case err != nil:
		return nil, err
	case len(folders) == 0:
		return nil, fmt.Errorf("there's nothing to import in %s: each Mac's folder in it was passed over", dir)
	}
	return folders, nil
}

// foldersFound gives the folders passed over even when it fails.
func foldersFound(state, dir string) (folders, passed []string, err error) {
	found, err := export.Folders(dir, func(folder string, why error) { passed = append(passed, folder+": "+why.Error()) })
	here := idmove.Here{Install: sync.OnceValues(func() (string, error) { return export.InstallID(state) })}
	for _, folder := range found {
		switch refused := idmove.Refusal(folder, here); {
		case idmove.Refused(refused):
			passed = append(passed, folder+": "+refused.Error())
		case refused != nil:
			err = cmp.Or(err, refused)
		default:
			folders = append(folders, folder)
		}
	}
	return folders, passed, err
}

func sayPassed(errOut io.Writer, passed []string) error {
	for _, said := range passed {
		if _, err := fmt.Fprintln(errOut, "switchboard: passed over "+said); err != nil {
			return err
		}
	}
	return nil
}

func apartSaid(p router.ApartPool) string {
	pool := "the pool " + prose.Quoted(p.Label) + " (" + p.Pool + ") of " + export.FolderName(p.Install)
	if p.Why == identity.ApartBefore {
		return pool + " goes to the pool here holding its accounts now, but the days an import took in before, if any, stay under " + p.Pool + ": read them with --pool " + p.Pool
	}
	because := map[string]string{
		identity.ApartSplit:       ", as its accounts are in more than one pool here",
		identity.ApartNoneHere:    ", as none of its accounts is configured here",
		identity.ApartNoConfig:    ", as its folder holds no copy of that Mac's config to match its accounts by",
		identity.ApartEmpty:       ", as that Mac's config puts no account in it",
		identity.ApartNoPoolsHere: ", as this Mac's config has no pools",
	}[p.Why]
	return "kept " + pool + " apart" + because + ": read it with --pool " + p.Pool
}

func importedSaid(imported router.Imported) string {
	return "imported " + prose.Counted(imported.Folders, "folder") + ": " + daysImported(imported)
}

func daysImported(imported router.Imported) string {
	days := imported.Days
	if days.Added == 0 && days.Merged == 0 && imported.Summaries > 0 {
		return summariesImported(imported)
	}
	var said []string
	for _, took := range []struct {
		days int
		how  string
	}{{days.Added, "added"}, {days.Merged, "merged"}, {days.PastKeep, "past keeping left out"}} {
		switch {
		case took.days == 0:
		case len(said) == 0:
			said = append(said, prose.Counted(took.days, "day")+" "+took.how)
		default:
			said = append(said, prose.Grouped(took.days)+" "+took.how)
		}
	}
	if len(said) == 0 {
		return "nothing new"
	}
	if imported.Summaries > 0 {
		said = append(said, daysOf(imported.Summaries, "summary", "summaries"))
	}
	return strings.Join(said, ", ")
}

func summariesImported(imported router.Imported) string {
	said := daysOf(imported.Summaries, "summary", "summaries")
	if imported.Days.PastKeep > 0 {
		said += ", " + daysOf(imported.Days.PastKeep, "lines", "lines") + " past keeping left out"
	}
	return said
}

func daysOf(n int, one, many string) string {
	if n == 1 {
		return "1 day's " + one
	}
	return prose.Grouped(n) + " days' " + many
}
