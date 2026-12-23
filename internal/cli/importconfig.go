package cli

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/export"
	"github.com/leeovery/switchboard/internal/identity"
	"github.com/leeovery/switchboard/internal/idmove"
	"github.com/leeovery/switchboard/internal/prose"
)

var errOwnHistory = errors.New("this Mac has no config, but its state directory holds a history of its own, an accounts record or a day of it, which another Mac's config would leave in pools it doesn't have, so none is laid down: run switchboard setup to make a config, then import again")

func (a *app) restore(out, errOut io.Writer, state, dir string) error {
	path, err := a.configFile()
	if err != nil {
		return err
	}
	if err := a.configAt(path); err != nil {
		return err
	}
	from, err := a.restoreFrom(errOut, state, dir)
	if err != nil {
		return err
	}
	cfg, err := config.Parse(path, from.config, a.HomeDir)
	if err != nil {
		return err
	}
	record := identity.NewFile(state)
	err = record.Change(func(r *identity.Record, commit func() error) error {
		if err := seeding(record.Path(), r, from, cfg, state); err != nil {
			return err
		}
		// Committed first, so no config is left without its record: Change puts the
		// record back if this fails.
		if err := commit(); err != nil {
			return err
		}
		return a.layDown(path, from.config)
	})
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(out, "laid down the config of %s at %s: %s\n", filepath.Base(from.folder), path, configured(cfg)); err != nil {
		return err
	}
	if err := a.sayUnfenced(errOut, cfg.Pools); err != nil {
		return err
	}
	if err := a.sayExportAway(errOut, cfg.Export); err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "next, run %s to give each account its token and start the router, then %s again to bring in the history, once the router has started and finished its first upgrade steps, which takes moments\n",
		a.command("setup"), a.command("import", dir))
	return err
}

type restoring struct {
	folder string
	own    bool
	config []byte
}

func seeding(path string, r *identity.Record, from restoring, cfg *config.Config, state string) error {
	_, err := os.Lstat(path)
	recorded := err == nil
	switch {
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("look for an accounts record at %s: %w", path, err)
	case from.own && recorded:
		return nil
	case !from.own:
		if err := ownHistory(r, recorded, state); err != nil {
			return err
		}
	}
	here := idmove.Here{Install: sync.OnceValues(func() (string, error) { return export.InstallID(state) }), Accounts: cfg.Accounts, Pools: cfg.Pools}
	if err := idmove.SeedFolder(from.folder, r, here); err != nil {
		return fmt.Errorf("this Mac has no config, and the accounts of %s can't be recorded, so none is laid down: %w", from.folder, err)
	}
	return nil
}

// A record holding only what a restore seeds, and no day, was left by a restore
// cut short before it laid the config down.
func ownHistory(r *identity.Record, recorded bool, state string) error {
	if recorded && !r.Seeded() {
		return errOwnHistory
	}
	held, err := idmove.HoldsHistory(state)
	switch {
	case err != nil:
		return fmt.Errorf("look for a history in %s: %w", state, err)
	case held:
		return errOwnHistory
	}
	return nil
}

func (a *app) layDown(path string, data []byte) error {
	err := config.LayDown(path, data)
	if errors.Is(err, fs.ErrExist) {
		return cmp.Or(a.configAt(path), err)
	}
	return err
}

func (a *app) restoreFrom(errOut io.Writer, state, dir string) (restoring, error) {
	folders, passed, err := foldersFound(state, dir)
	if sayErr := sayPassed(errOut, passed); sayErr != nil {
		return restoring{}, sayErr
	}
	// A folder passed over may be the Mac's to restore, or one a sync has yet to
	// carry.
	switch {
	case err != nil:
		return restoring{}, fmt.Errorf("this Mac has no config, and none is laid down: %w", err)
	case len(passed) > 0:
		return restoring{}, fmt.Errorf("this Mac has no config, and none is laid down while a folder in %s is passed over: import again once each reads, or import from the folder of the Mac whose config to lay down alone", dir)
	}
	from := restoring{folder: folders[0]}
	switch own, isOwn, err := ownFolder(state, folders); {
	case err != nil:
		return restoring{}, err
	case isOwn:
		from.folder, from.own = own, true
	case len(folders) > 1:
		return restoring{}, a.severalMacs(dir, folders)
	}
	data, err := idmove.ConfigCopy(from.folder)
	switch {
	case err != nil:
		return restoring{}, fmt.Errorf("this Mac has no config, and the one in %s can't be read: %w", from.folder, err)
	case data == nil:
		return restoring{}, a.noCopy(from)
	}
	if from.config, err = config.Copy(export.ConfigFile(from.folder), data, a.HomeDir); err != nil {
		return restoring{}, fmt.Errorf("this Mac has no config, and the one in %s can't be laid down: %w", from.folder, err)
	}
	return from, nil
}

func ownFolder(state string, folders []string) (string, bool, error) {
	id, err := export.ReadInstallID(state)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "", false, nil
	case err != nil:
		return "", false, err
	}
	for _, folder := range folders {
		if m, err := export.ReadManifest(folder); err == nil && m.Install == id {
			return folder, true, nil
		}
	}
	return "", false, nil
}

func (a *app) severalMacs(dir string, folders []string) error {
	names := make([]string, len(folders))
	for i, folder := range folders {
		names[i] = filepath.Base(folder)
	}
	return fmt.Errorf("this Mac has no config, and %s holds the folders of several Macs, %s, so none is laid down: import from the folder of the Mac whose config to lay down, such as %s",
		dir, prose.List(names), a.command("import", folders[0]))
}

func (a *app) noCopy(from restoring) error {
	again := "if that Mac still runs, upgrade switchboard there, export again, and import that; else "
	if from.own {
		again = ""
	}
	return fmt.Errorf("this Mac has no config, and %s holds none to lay down, as a switchboard from before exports copied the config exported it: %srun %s to make a config, then import again, its history then kept in pools of its own",
		from.folder, again, a.command("setup"))
}

func (a *app) configAt(path string) error {
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return fmt.Errorf("look for a config at %s: %w", path, err)
	}
	// A config that loads is one a router runs on, so what's missing is the router.
	_, loadErr := config.Load(path, a.HomeDir)
	if loadErr == nil {
		return errRouterDown
	}
	return fmt.Errorf("import lays a config down only where there's none, and %s is %s: put it right, or move it aside, then import again", path, whatsAt(path, info, loadErr))
}

func whatsAt(path string, info fs.FileInfo, loadErr error) string {
	switch {
	case info.Mode()&fs.ModeSymlink != 0:
		target, _ := os.Readlink(path)
		if _, err := os.Stat(path); err != nil {
			return "a link to " + target + ", which isn't there"
		}
		return "a link to " + target + ", a config that doesn't load: " + loadErr.Error()
	case info.IsDir():
		return "a folder"
	}
	return "a config that doesn't load: " + loadErr.Error()
}

func configured(cfg *config.Config) string {
	said := prose.Counted(len(cfg.Accounts), "account")
	if len(cfg.Pools) > 0 {
		said += " in " + prose.Counted(len(cfg.Pools), "pool")
	}
	return said
}

func (a *app) sayUnfenced(errOut io.Writer, pools config.Pools) error {
	for _, p := range pools {
		for _, dir := range p.Missing(a.Root) {
			if _, err := fmt.Fprintf(errOut, "switchboard: %s isn't a directory, so no session starts in it yet: if it's on this Mac by another name, fence the pool %s anew with %s\n",
				prose.Clean(dir), prose.Quoted(p.Label), a.command("pool edit", p.ID, "--dirs")); err != nil {
				return err
			}
		}
	}
	return nil
}

func (a *app) sayExportAway(errOut io.Writer, exp config.Export) error {
	if !exp.On() {
		return nil
	}
	if folder, err := exp.Folder(a.HomeDir); err == nil && export.Reachable(folder) {
		return nil
	}
	_, err := fmt.Fprintf(errOut, "switchboard: %s isn't on this Mac, so the router exports nothing until that folder, or the folder it goes in, is there\n", exp.Dir)
	return err
}

func (a *app) command(sub string, args ...string) string {
	words := []string{"switchboard", sub}
	if a.configPath != "" {
		words = append(words, "--config", shellWord(a.configPath))
	}
	for _, arg := range args {
		words = append(words, shellWord(arg))
	}
	return strings.Join(words, " ")
}

func shellWord(s string) string {
	if s != "" && strings.Trim(s, plainInShell) == "" {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

const plainInShell = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_./:@%+=,"
