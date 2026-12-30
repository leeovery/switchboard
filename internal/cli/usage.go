package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/term"
	"github.com/spf13/cobra"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/dashboard/watch"
	"github.com/leeovery/switchboard/internal/status"
)

const (
	defaultWidth  = 80
	defaultHeight = 24
)

type usageOptions struct {
	probe   bool
	refresh bool
	by      layoutFlag
	windows windowFlags
	form    formFlags
	pool    string
}

func newUsageCommand(a *app) *cobra.Command {
	var opts usageOptions
	cmd := &cobra.Command{
		Use:   "usage [--5h] [--week] [--<model>] [--by window|account] [--pool <id>] [--probe] [-r] [--json | --pretty]",
		Short: "Print every account's windows as they stand",
		Long: `Print every account's windows as they stand, once, into the scrollback, with
the time they were read, to hold against one printed earlier: the router's,
while it answers, else read by probing each account, as --probe does whether
the router runs or not.

--by lays the windows out by window, the accounts compared a window at a
time, or by account, each account's windows together, over the config's
[usage] by; by window where neither says. --5h, --week, and a flag for each
model's own window, named for its model, as --fable is for Fable's week,
print the windows given alone, in the order of care: the week, the
5-hour, then each model's own. Each model's own window prints only where
some account has used it, as the 5-hour prints only where some account has
one. A window the printout wouldn't print fails, naming those it would.

On a terminal, usage prints the windows. Anywhere else, as in a pipe or an
agent's shell, it prints the status document as JSON in their place, as
status --json prints it, read as its flags say: --by and the window flags
shape the windows printed alone. --json prints the JSON, and --pretty the
windows, wherever stdout is: off a terminal, without colour, as wide as
$COLUMNS says, else 80 columns.

With --refresh, the router first reads every account it may, as the
dashboard's R has it do: each it hasn't read in the last minute, and each that
can take no request anyway, however lately it read it, as while a limit holds
back its every request, or a window every model shares reads spent. It passes
over one whose 5-hour window has lapsed, which a probe would start, unless it
can take no request anyway, and one it probed in the last minute. It waits for
those reads, ten seconds at most, then prints them, so once a limit is reset
by hand, the router sees it. Without the router, or with --probe, every
account is probed anyway, so --refresh changes nothing.

It prints one pool's accounts. ` + readingAPool + ` Where there's more
than one pool, the printout names the one printed first.

The windows are printed on the terminal's own background, in the theme picked
in the dashboard for a dark terminal or for a light one, which the terminal is
asked: tokyo-night and tokyo-night-day until one is picked. A theme fixed in
the dashboard prints them on either, but one made for the other kind of
terminal gives way to the theme picked for this one. NO_COLOR, or a terminal
that shows no colour, prints them without colour. Off a terminal, as --pretty
prints them, they have none either, unless CLICOLOR_FORCE asks for it.`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			out := cmd.OutOrStdout()
			if a.printsJSON(opts.form, out) {
				return a.printDocument(cmd.Context(), out, opts)
			}
			return a.printUsage(cmd.Context(), out, opts)
		},
	}
	opts.windows = addWindowFlags(cmd)
	cmd.Flags().Var(&opts.by, "by", "lay the windows out by window or by account, over the config's [usage] by")
	cmd.Flags().BoolVar(&opts.probe, "probe", false, "probe every account, even while the router runs")
	cmd.Flags().BoolVarP(&opts.refresh, "refresh", "r", false, "have the router read every account it may first, as the dashboard's R does")
	addPoolFlag(cmd, &opts.pool, "print")
	opts.form.add(cmd)
	return cmd
}

func (a *app) printUsage(ctx context.Context, out io.Writer, opts usageOptions) error {
	cfg, doc, err := a.collect(ctx, opts.probe, readOnce(opts.refresh), opts.pool)
	if err != nil {
		return err
	}
	m := doc.At(a.Now(), claude.Policy())
	windows, err := opts.windows.keys(m)
	if err != nil {
		return err
	}
	// The printout is drawn in full colour; the writer brings it down to what the
	// terminal shows, which is none when it isn't one.
	colors := colorprofile.NewWriter(out, a.Environ())
	t := a.themes()
	width := a.terminalWidth(out)
	rows := dashboard.Printout{
		Width:   width,
		Look:    a.printLook(out, colors.Profile, t, t.kept().Choice),
		By:      opts.by.or(cfg.Usage.By),
		Windows: windows,
		Name:    status.NameOfKey,
	}.Draw(m)
	logger.Debug("drew the printout", "width", width, "colors", colors.Profile.String())
	if named := poolNamed(a.poolsStanding(ctx), m.PoolLabel, m.PoolID); named != "" {
		rows = append([]string{named, ""}, rows...)
	}
	_, err = io.WriteString(colors, "\n"+strings.Join(rows, "\n")+"\n")
	return err
}

func (a *app) printDocument(ctx context.Context, out io.Writer, opts usageOptions) error {
	_, doc, err := a.collect(ctx, opts.probe, readOnce(opts.refresh), opts.pool)
	if err != nil {
		return err
	}
	return writeJSON(out, a.toPrint(doc))
}

type layoutFlag config.Layout

func (l *layoutFlag) String() string {
	return string(*l)
}

func (l *layoutFlag) Set(given string) error {
	layout, ok := config.ParseLayout(given)
	if !ok {
		return errors.New("must be window or account")
	}
	*l = layoutFlag(layout)
	return nil
}

func (l *layoutFlag) Type() string {
	return "window|account"
}

func (l *layoutFlag) or(configured config.Layout) dashboard.By {
	if *l != "" {
		configured = config.Layout(*l)
	}
	if configured == config.ByAccount {
		return dashboard.ByAccount
	}
	return dashboard.ByWindow
}

type windowFlag struct {
	name, key string
	// what names the window in a sentence, as "the Fable week".
	what  string
	given bool
}

type windowFlags []*windowFlag

func addWindowFlags(cmd *cobra.Command) windowFlags {
	flags := windowFlags{
		{name: "5h", key: claude.FiveHourWindow, what: "the " + status.NameOfKey(claude.FiveHourWindow) + " window"},
		{name: "week", key: claude.WeekWindow, what: "the week"},
	}
	for _, w := range claude.ModelWindows() {
		flags = append(flags, &windowFlag{name: strings.ToLower(w.Name), key: w.Key, what: "the " + status.NameOfKey(w.Key)})
	}
	order := status.CompareWindows(claude.Policy())
	slices.SortStableFunc(flags, func(a, b *windowFlag) int { return order(a.key, b.key) })
	for _, f := range flags {
		cmd.Flags().BoolVar(&f.given, f.name, false, "print "+f.what+" alone, or with the others given")
	}
	return flags
}

func (ws windowFlags) keys(m status.Moment) ([]string, error) {
	listed := m.Listed()
	var keys []string
	for _, f := range ws {
		switch {
		case !f.given:
		case !slices.Contains(listed, f.key):
			return nil, ws.unlisted(f, listed, slices.Contains(m.Reported(), f.key))
		default:
			keys = append(keys, f.key)
		}
	}
	return keys, nil
}

func (ws windowFlags) unlisted(f *windowFlag, listed []string, reported bool) error {
	var there []string
	for _, w := range ws {
		if slices.Contains(listed, w.key) {
			there = append(there, "--"+w.name)
		}
	}
	give := strings.Join(there, " or ")
	if reported {
		return fmt.Errorf("no account has used %s: give %s", f.what, give)
	}
	return fmt.Errorf("no account has %s to show: give %s", f.what, give)
}

func IsTerminal(out io.Writer) bool {
	f, ok := out.(term.File)
	return ok && term.IsTerminal(f.Fd())
}

func (a *app) terminalWidth(out io.Writer) int {
	if f, ok := out.(term.File); ok && term.IsTerminal(f.Fd()) {
		if width, _, err := term.GetSize(f.Fd()); err == nil && width > 0 {
			return width
		}
	}
	return a.environSize().Width
}

func (a *app) environSize() watch.Size {
	return watch.Size{Width: a.positiveEnv("COLUMNS", defaultWidth), Height: a.positiveEnv("LINES", defaultHeight)}
}

func (a *app) positiveEnv(key string, fallback int) int {
	if n, err := strconv.Atoi(a.Getenv(key)); err == nil && n > 0 {
		return n
	}
	return fallback
}
