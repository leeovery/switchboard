package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/dashboard"
	"github.com/leeovery/switchboard/internal/dashboard/watch"
	"github.com/leeovery/switchboard/internal/notify"
	"github.com/leeovery/switchboard/internal/redact"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/swipe"
)

const (
	// defaultInterval is how often the dashboard probes every account, while
	// it probes for itself, unless told otherwise.
	defaultInterval = 30 * time.Minute
	// minInterval is the shortest interval the dashboard takes: a full read
	// can probe every account, once for each model family.
	minInterval = 5 * time.Minute
)

// The dashboard command's name, and its flags', but --pool's.
const (
	dashboardName = "dashboard"
	noNotifyFlag  = "no-notify"
	noCalmFlag    = "no-calm"
	probeFlag     = "probe"
)

// dashboardOptions are the dashboard command's flags, and its interval.
type dashboardOptions struct {
	noNotify bool
	noCalm   bool
	probe    bool
	pool     string
	interval time.Duration
}

func newDashboardCommand(a *app) *cobra.Command {
	var opts dashboardOptions
	cmd := &cobra.Command{
		Use:   dashboardName + " [interval] [--no-notify] [--no-calm] [--probe] [--pool ID]",
		Short: "Show a pool's accounts' usage as a dashboard, full screen",
		Long:  dashboardLong,
		Args:  opts.parseArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return a.dashboard(cmd.Context(), cmd.OutOrStdout(), opts)
		},
	}
	shown := cmd.HelpFunc()
	cmd.SetHelpFunc(func(c *cobra.Command, args []string) {
		c.Long = strings.Replace(dashboardLong, keysPlace, dashboardKeys(), 1)
		shown(c, args)
	})
	cmd.Flags().BoolVar(&opts.noNotify, noNotifyFlag, false, "post no desktop notifications without the router")
	cmd.Flags().BoolVar(&opts.noCalm, noCalmFlag, false, "keep motion drawn however long the dashboard is left untouched")
	cmd.Flags().BoolVar(&opts.probe, probeFlag, false, "probe every account, even while the router runs")
	addPoolFlag(cmd, &opts.pool, "show the")
	return cmd
}

// keysPlace is where the dashboard's long help lists its keys, as
// dashboardKeys says them: worked out as the help is asked for, as every
// command builds the dashboard's, the launch of claude among them.
const keysPlace = "{{keys}}"

const dashboardLong = `Show a pool's accounts' usage as a dashboard, full screen until q: the
router's, while it answers, with its sessions and pin, else read by probing
each account, as --probe does whether the router runs or not. It needs a
terminal, and refuses without one.

It shows one pool: the one --pool names by its id, as switchboard pool lists
them, else the only pool, else the one fenced to no directory. The directory
it's run in never chooses. A pool the config doesn't configure is refused,
naming those it does. Where every pool is fenced and none is named, it opens
on none, listing no accounts, its status line saying it can't read usage as
every pool is fenced, naming them, and P turns to the first.

Accounts and Trends list the pool's accounts alone. Where there's more than
one pool, the title row names the one shown, and P turns to the next, on
every tab, in the config's order, the pools read afresh, so one added or
removed since shows: the view starts afresh, nothing of the pool before
carried over, keeping the tab and the period the dial shows. With one pool, P
reads them afresh all the same, turning to a second added since, else
saying there's one. A change to the pools or the accounts in the config
starts the view afresh on the pool shown, as P does, the config file read
again only where a read finds it, or the accounts routed, changed; a pool
shown that's removed turns to the first. Opened on a config without pools,
or where it can't tell them, it turns to the pool the commands act on once
the config names pools, none where every pool is fenced. A pool with no
accounts the router routes says so on every tab, with how to add one, or
where the config gives it some the router hasn't taken up, as a pool added
since it started, that switchboard service restart takes them up. Every tab
tells of the pool's work alone: the Log's requests and its find, Projects
and a project's page, Sessions, its List and a session's page, Trends, and
the worth and tokens on Accounts, work recorded before pools the first
pool's, the periods beginning no earlier than the pool's first work.

It reads the router's usage every few seconds, which the router keeps
current itself, reading every account nothing has read in the last 5
minutes; R has it read them at once. Should the router stop answering, its
last document stays on screen until it answers again, or the next full read,
or R, probes the accounts instead. Left open across an upgrade, it waits for
the router to move over to the new version, then restarts itself onto it,
keeping what it showed; with no router running, it stays as it is.

The interval is how often it probes every account when it probes for itself,
without the router or with --probe: 30m unless given, and 5m at the least.
Give it as a duration, such as 15m or 1h, or as a number of minutes. It
probes sooner for a window that resets or an account that couldn't be read,
and reads the router again once it's back.

Keys: tab and shift-tab move between its tabs, and ctrl-c quits wherever it
is. The rest are each page's, as its ? help lists them:

` + keysPlace + `

The Overview's sections and b, and Trends' sections, are kept for the next
dashboard to open with, as is the view each tab shows, its period or columns,
but a week stepped back to. esc closes the routing card, help or the theme
picker. A click on a tab shows it; on a key of the key line, does what the key
does, but p and q; on a view's name shows it, and on -, +, < or > by a period
does what its key does; and on the Overview and Trends, on a section's heading
hides it.

While the router runs, it posts the desktop notifications, --probe or not;
without it, the dashboard posts its own of an account with room again and a
window passing the warning, as the config's [notifications] asks, unless
--no-notify, each led by the pool's label where there's more than one.

Left 10 minutes without a key, a paste, the mouse or a resize, it's calm:
it stops drawing motion, the bars easing and requests travelling, while the
numbers and the clock still redraw each second. Any input ends it. --no-calm
keeps it out of calm, for a dashboard kept up on a screen.

The dashboard is drawn in the theme chosen in the picker, or the pair of
tokyo-night-day for a light terminal and nord for a dark one, which the
terminal is asked. Themes of your own are <slug>.theme files in
$SWITCHBOARD_THEMES_DIR, else $XDG_CONFIG_HOME/switchboard/themes, else
~/.config/switchboard/themes. NO_COLOR draws it without colour.`

// parseArgs reads the interval, if one is given.
func (o *dashboardOptions) parseArgs(_ *cobra.Command, args []string) error {
	switch len(args) {
	case 0:
		o.interval = defaultInterval
		return nil
	case 1:
		var err error
		o.interval, err = parseInterval(args[0])
		return err
	default:
		return fmt.Errorf("dashboard takes one interval, not %d", len(args))
	}
}

// parseInterval reads the dashboard's interval: a duration such as 15m or
// 1h, or a bare number of minutes.
func parseInterval(s string) (time.Duration, error) {
	interval, err := time.ParseDuration(s)
	if err != nil {
		interval, err = time.ParseDuration(s + "m")
	}
	switch {
	case err != nil:
		return 0, fmt.Errorf("invalid interval %q: give a duration, such as 15m or 1h, or a number of minutes", redact.Text(s))
	case interval < minInterval:
		return 0, fmt.Errorf("interval %s is too short: the shortest is %dm", s, minInterval/time.Minute)
	}
	return interval, nil
}

// dashboard keeps the dashboard on screen, reading usage as each read falls
// due, until the user quits: once the history's moved onto the accounts'
// ids, where it waits on that, as awaitMove does. It shows the pool opts
// names, else the one the verbs act on, as shownPools has it, P turning to
// the next; refusing a pool the config doesn't configure. It restarts itself
// onto an upgrade of this binary, as found before anything else, as
// dashboardUpgrade has it; restarted so, it opens on what the dashboard
// before showed, as takeShown takes it, in place of the preferences, and on
// the pool it showed, where the config still has it.
func (a *app) dashboard(ctx context.Context, out io.Writer, opts dashboardOptions) error {
	before, restarted := a.takeShown()
	upgrade := a.dashboardUpgrade(opts)
	if dir, err := config.StateDir(a.Getenv, a.HomeDir); err == nil {
		if err := a.awaitMove(ctx, out, dir); err != nil {
			return err
		}
	}
	stamp := a.configStamp()
	cfg, err := a.loadConfig()
	if err != nil {
		return err
	}
	notifier := a.Notifier
	if opts.noNotify {
		notifier = notify.Off{}
	}
	t := a.themes()
	kept := t.kept()
	if restarted {
		kept = before.Prefs
	}
	// Without a home directory, a session's directory shows whole.
	home, _ := a.HomeDir()
	graphs, keepGraphs := dashboard.GraphsKept(kept)
	wc := watch.Config{
		ProbeOnly:     opts.probe,
		NeverCalm:     opts.noCalm,
		Notifier:      notifier,
		Notifications: cfg.Notifications,
		Now:           a.Now,
		Interval:      opts.interval,
		Policy:        claude.Policy(),
		WindowName:    status.NameOfKey,
		WeekStarts:    cfg.WeekStarts,
		WeekWindow:    claude.WeekWindow,
		Family:        claude.Provider{}.Family,
		Size:          a.environSize(),
		View:          dashboard.ViewKept(kept.Tab),
		Sections:      dashboard.SectionsNamed(kept.Sections),
		By:            keptBy(kept.By, cfg.Usage.By),
		Period:        dashboard.LengthKept(kept).Now(),
		AccountsShown: dashboard.AccountsKept(kept.Accounts),
		SessionsShown: dashboard.SessionsKept(kept.Sessions),
		RunwayShown:   dashboard.RunwayKept(kept.Runway),
		Graphs:        graphs,
		KeepGraphs:    keepGraphs,
		Log:           dashboard.LogKept(kept.Log),
		LedgerKeep:    cfg.Ledger.Keep,
		Prices:        pricing(cfg),
		Home:          home,
		NerdFont:      cfg.Dashboard.NerdFont,
		Projects:      a.projects(),
		Scrolling:     swipe.Read(ctx, a.Scrolling),
		Opened:        kept,
		Upgrade:       upgrade,
	}
	pools := a.dashboardPools(ctx, &wc, cfg, opts.probe, stamp)
	shown, err := pools.opened(ctx, cfg, opts.pool, before.Pool)
	if err != nil {
		return err
	}
	wc.Pool, wc.Accounts, wc.Moved, wc.Source, wc.Events, wc.PoolNamed, wc.Turn = shown.Pool, shown.Accounts, shown.Moved, shown.Source, shown.Events, shown.PoolNamed, pools.turn
	wc.ConfigStamp, wc.Stamp, wc.Placed, wc.LedgerGrounds, wc.PoolRead = a.configStamp, shown.Stamp, shown.Placed, shown.Grounds, shown.Read
	if t.prefs != nil {
		wc.Prefs = t.prefs
	}
	if !a.noColour() {
		wc.Choice = kept.Choice
		wc.Pair = t.library.Pair(wc.Choice)
		wc.Themes = t
	}
	err = a.Watch(ctx, wc, out, a.Environ())
	if errors.Is(err, watch.ErrNotTerminal) {
		return errors.New("dashboard needs a terminal, and stdout isn't one")
	}
	return err
}

// keptBy is how the Overview groups its windows: as the preferences keep it,
// where they name window or account, else as the config's [usage] by has it.
func keptBy(kept string, configured config.Layout) dashboard.By {
	layout, _ := config.ParseLayout(kept)
	given := layoutFlag(layout)
	return given.or(configured)
}
