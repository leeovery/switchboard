package setup

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/leeovery/switchboard/internal/atomicfile"
	"github.com/leeovery/switchboard/internal/claude"
)

type LinkFound struct {
	Said  []Said
	Shell ShellFound
	// Led is from the home.
	Made       LinkMade
	Led        string
	claudeCode string
}

type LinkMade int

const (
	// LinkNotMade means something else is in the link's place, left alone.
	LinkNotMade LinkMade = iota
	LinkCreated
	LinkInPlace
	LinkRepaired
)

// Link links to switchboard by the path it was run by, so an upgrade moves the link on. It fails
// with accounts.ErrInterrupted if the user interrupts it.
func (s *Setup) Link(ctx context.Context) (LinkFound, error) {
	switchboard, err := s.Binary()
	if err != nil {
		return LinkFound{}, err
	}
	var found LinkFound
	r := &run{Setup: s, switchboard: switchboard, tell: func(said Said) { found.Said = append(found.Said, said) }}
	found.Shell, err = r.linkClaude(ctx)
	found.claudeCode, found.Made, found.Led = r.claudeCode, r.made, r.led
	return found, err
}

func (r *run) linkClaude(ctx context.Context) (ShellFound, error) {
	if err := r.makeLink(); err != nil {
		return ShellFound{}, err
	}
	if r.made == LinkNotMade {
		return ShellFound{Situation: Unreached, Said: yourShell(Warning, "not asked, as the claude link isn't made")}, nil
	}
	var err error
	if r.claudeCode, err = claude.Find(r.Path, r.InstallPaths, func() (string, error) { return r.switchboard, nil }); err != nil {
		return ShellFound{Situation: Unreached, Said: yourShell(Warning,
			fmt.Sprintf("not asked, as there's no Claude Code for claude to start: %v: install it, then run setup again", err))}, nil
	}
	if err := r.shellFiles(); err != nil {
		return ShellFound{}, err
	}
	answer, err := r.ask(ctx)
	if err != nil {
		return ShellFound{}, err
	}
	return r.onPath(answer), nil
}

func (r *run) makeLink() error {
	link := r.claudeLink()
	leads := r.fromHome(link) + " → switchboard"
	info, err := os.Lstat(link)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return r.putLink(link, LinkCreated, Said{Mark: Done, Label: "Link", Detail: leads})
	case err != nil:
		return fmt.Errorf("look at switchboard's claude link: %w", err)
	case info.Mode()&fs.ModeSymlink == 0:
		r.tell(Said{
			Mark:   Warning,
			Label:  "Link",
			Detail: fmt.Sprintf("not made: %s is there already, and isn't a link, so it's left alone: move it aside, then run setup again", r.fromHome(link)),
		})
		return nil
	}
	target, err := os.Readlink(link)
	switch {
	case err != nil:
		return fmt.Errorf("look at switchboard's claude link: %w", err)
	case target == r.switchboard:
		r.made = LinkInPlace
		r.tell(Said{Mark: Done, Label: "Link", Detail: leads})
		return nil
	}
	r.led = r.fromHome(target)
	return r.putLink(link, LinkRepaired, Said{Mark: Done, Label: "Link", Detail: leads + " · repaired: it led to " + r.led})
}

// The link is made beside its place and renamed there, so a claude run meanwhile finds one or
// the other.
func (r *run) putLink(link string, did LinkMade, done Said) error {
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		return fmt.Errorf("make switchboard's bin directory: %w", err)
	}
	made := fmt.Sprintf("%s.%d", link, os.Getpid())
	if err := os.Symlink(r.switchboard, made); err != nil {
		return fmt.Errorf("link claude to switchboard: %w", err)
	}
	if err := os.Rename(made, link); err != nil {
		_ = os.Remove(made)
		return fmt.Errorf("link claude to switchboard: %w", err)
	}
	logger.Info("linked claude to switchboard", "link", link, "switchboard", r.switchboard)
	r.made = did
	r.tell(done)
	return nil
}

type LinkRemoval int

const (
	NoLink LinkRemoval = iota
	LinkRemoved
	LinkNotOurs
)

const switchboardName = "switchboard"

// RemoveLink takes any link to a binary named switchboard as switchboard's own, wherever that
// binary is now.
func RemoveLink(bin string) (LinkRemoval, error) {
	removal, err := removeLink(ClaudeLink(bin))
	if err != nil {
		return removal, err
	}
	if _, err := atomicfile.RemoveIfEmpty(bin); err != nil {
		return removal, fmt.Errorf("remove switchboard's bin directory: %w", err)
	}
	return removal, nil
}

func removeLink(link string) (LinkRemoval, error) {
	info, err := os.Lstat(link)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return NoLink, nil
	case err != nil:
		return NoLink, fmt.Errorf("look at switchboard's claude link: %w", err)
	case info.Mode()&fs.ModeSymlink == 0:
		return LinkNotOurs, nil
	}
	target, err := os.Readlink(link)
	switch {
	case err != nil:
		return NoLink, fmt.Errorf("look at switchboard's claude link: %w", err)
	case filepath.Base(target) != switchboardName:
		return LinkNotOurs, nil
	}
	if err := os.Remove(link); err != nil {
		return NoLink, fmt.Errorf("remove switchboard's claude link: %w", err)
	}
	logger.Info("removed switchboard's claude link", "link", link)
	return LinkRemoved, nil
}
