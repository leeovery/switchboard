package setup

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"

	"github.com/leeovery/switchboard/internal/accounts"
	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/launch"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/redact"
	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/service"
	"github.com/leeovery/switchboard/internal/skill"
)

// Serviced.said reads these labels as never leaving anything for the user to do.
const (
	updatedLabel    = "Updated"
	restartingLabel = "Restarting"
	restartedLabel  = "Restarted"
	routerLabel     = "Router"
)

const installAdvice = "switchboard service install, run from the shell the router should use"

func (s *Setup) Service(ctx context.Context) (Serviced, error) {
	out, err := s.serviced(ctx)
	// ctx ending after the swap only cuts short what follows, so it's no failed row.
	if out.Swap == service.Swapped && ctx.Err() != nil {
		return out, err
	}
	return failedRow(out, err), err
}

func failedRow(out Serviced, err error) Serviced {
	if err == nil || errors.Is(err, accounts.ErrInterrupted) {
		return out
	}
	if !slices.ContainsFunc(out.Said, func(said Said) bool { return said.Mark == Failed }) {
		out.Said = append(out.Said, Said{Mark: Failed, Label: NotSetUp, Detail: redact.Text(err.Error())})
	}
	return out
}

func (s *Setup) serviced(ctx context.Context) (Serviced, error) {
	switchboard, err := s.Binary()
	if err != nil {
		return Serviced{}, err
	}
	draft, err := config.Edit(s.Accounts.ConfigPath, s.Accounts.HomeDir)
	switch {
	case err != nil:
		return Serviced{}, err
	case draft.Config() == nil:
		return Serviced{}, errNoAccount
	}
	var out Serviced
	r := &run{Setup: s, switchboard: switchboard, cfg: draft.Config(), tell: func(said Said) { out.Said = append(out.Said, said) }}
	err = r.service(ctx)
	out.Router, out.Swap = r.health, r.swap
	return out, err
}

func (r *run) service(ctx context.Context) error {
	plist := r.readPlist(ctx)
	switch {
	case errors.Is(plist.unread, fs.ErrNotExist):
		return r.installFirst(ctx)
	case plist.unread != nil:
		return r.reinstallUnread(ctx, plist.unread)
	case plist.placeless != nil:
		return r.placeless(ctx, r.LaunchAgent, plist.placeless)
	}
	svc, installed := plist.svc, plist.options
	opts, given, err := r.configured(svc, installed)
	if err != nil {
		return err
	}
	if _, err := svc.StartsFrom(opts); err != nil {
		return r.placeless(ctx, svc, err)
	}
	st, err := r.status(ctx, svc)
	if err != nil {
		return err
	}
	if left, err := r.leaves(st); left {
		return err
	}
	why, stale, err := r.stale(ctx, svc, opts, given, st)
	if err != nil {
		return err
	}
	var refused error
	if stale || st.Router == nil {
		refused = r.startable(svc, opts)
	}
	switch {
	case stale && refused != nil:
		return r.unstartable(ctx, svc, why, refused)
	case st.Router == nil && refused != nil:
		const refusedStart = "one couldn't start as the service runs it: " + installAdvice + ", installs it once what stops it is put right"
		r.tell(Said{Mark: Failed, Label: routerLabel, Detail: "not running, and " + refusedStart})
		return fmt.Errorf("the router couldn't start: %w", refused)
	}
	// Places are judged only of a router that answers: with none answering, the router started is
	// launchd's, wherever it answers.
	afresh := st.Router == nil
	var shared bool
	if !afresh {
		if shared, err = r.apart(svc, opts); err != nil {
			return err
		}
	}
	switch {
	case stale && why != "":
		updated := Reinstalled(why, kept(opts, given))
		return r.install(ctx, svc, opts, &updated, afresh)
	case stale:
		return r.install(ctx, svc, opts, nil, afresh)
	case afresh:
		return r.restart(ctx, svc, opts)
	}
	r.health = st.Router
	r.tell(r.asItStands(*st.Router, shared, ""))
	return nil
}

func (r *run) asItStands(h router.Health, shared bool, unrestarted string) Said {
	said := RouterUp(h)
	if unrestarted != "" {
		said.Detail += " · " + unrestarted
	}
	if r.changed && shared {
		said.Detail += " · takes up setup's changes on its own"
	}
	return said
}

// A router starting under launchd, or handing over in the same process, answers within the
// launcher's wait, so a running one that doesn't is asked again.
func (r *run) status(ctx context.Context, svc *service.Service) (service.Status, error) {
	st, err := svc.Status(ctx)
	if err != nil || st.Router != nil || !st.Running || svc.Await(ctx, launch.AskTimeout) == nil {
		return st, err
	}
	return svc.Status(ctx)
}

func (r *run) leaves(st service.Status) (bool, error) {
	switch {
	case st.Router != nil && !launchdAnswers(st):
		return true, r.handRun(st, "", "")
	case st.Elsewhere:
		const untold = "no router answers where the service's plist keeps its state, but one answers where this shell keeps it, so which the service runs can't be told"
		r.tell(Said{Mark: Warning, Label: "Left as it is", Detail: untold + ": " + installAdvice + ", lines them up"})
		return true, nil
	case st.Router == nil && st.Running:
		const unanswered = "it may be starting, or stopping, which can take over half a minute after a bootout, or keeping its state somewhere setup doesn't look"
		const again = "if it doesn't answer soon, as switchboard service status shows, switchboard service install installs it again: give it the --config and --log-level it ran with, if any"
		r.tell(Said{
			Mark:   Failed,
			Label:  routerLabel,
			Detail: fmt.Sprintf("launchd runs it, %s, but it doesn't answer here: %s; setup leaves it as it is: %s", pidOf(st.PID), unanswered, again),
		})
		return true, fmt.Errorf("launchd's router, %s, doesn't answer: if it doesn't soon, run switchboard service install", pidOf(st.PID))
	}
	return false, nil
}

const noService = "no service is installed"

func (r *run) handRun(st service.Status, why, short string) error {
	const answers = "a router run some other way answers"
	detail, failed := answers, "a router run by hand answers"
	if why != "" {
		detail, failed = why+", and "+answers, short+", and a router run by hand answers"
	}
	while, left := ", while "+launchdHas(st), "them as they are"
	if why == noService {
		while, left = "", "it as it is"
	}
	r.tell(Said{
		Mark:   Failed,
		Label:  "Router run by hand",
		Detail: fmt.Sprintf("%s, %s%s: setup leaves %s; stop the router run by hand, then run switchboard service install", detail, pidOf(st.Router.PID), while, left),
	})
	return fmt.Errorf("%s: stop it, then run switchboard service install", failed)
}

func (r *run) placeless(ctx context.Context, svc *service.Service, err error) error {
	unplaced := redact.Text(err.Error())
	why := fmt.Sprintf("where the service's router finds its state or its config can't be worked out from its plist (%s)", unplaced)
	short := "the service's plist: " + unplaced
	const afresh = installAdvice + ", installs it afresh"
	placeless := func(stands string) {
		r.tell(Said{Mark: Failed, Label: "Plist", Detail: why + stands})
	}
	st, err := r.status(ctx, svc)
	switch {
	case err != nil:
		unasked := redact.Text(err.Error())
		placeless(fmt.Sprintf(": %s · launchd couldn't be asked about the service: %s", afresh, unasked))
		return fmt.Errorf("%s: run switchboard service install: %s", short, unasked)
	case st.Router != nil && !launchdAnswers(st):
		return r.handRun(st, why, short)
	case st.Router != nil:
		r.health = st.Router
		placeless(fmt.Sprintf(", though launchd runs its router, %s, which answers: setup leaves it as it is, but the plist can't start a router again, so %s", pidOf(st.PID), afresh))
	case st.Running:
		placeless(fmt.Sprintf(", and no router answers, while %s: %s", launchdHas(st), afresh))
	default:
		placeless(", and no router answers: " + afresh)
	}
	return fmt.Errorf("%s: run switchboard service install", short)
}

func (r *run) installFirst(ctx context.Context) error {
	if left, err := r.unusable(ctx, nil); left {
		return err
	}
	svc, opts, err := r.LaunchAgent.Planned(ctx, r.Install)
	if err != nil {
		return err
	}
	if err := r.startable(svc, opts); err != nil {
		return fmt.Errorf("the router couldn't start: %w", err)
	}
	return r.install(ctx, svc, opts, nil, false)
}

// A plist launchd can't read, or none, can't start the router at login, so the step isn't done
// while a router runs: only service install writes the plist afresh.
func (r *run) unusable(ctx context.Context, unread error) (bool, error) {
	st, err := r.status(ctx, r.LaunchAgent)
	switch {
	case err != nil:
		return true, err
	// With a loaded plist it can't read, setup can't keep the options the plist holds.
	case st.Router == nil && !st.Running && (!st.Loaded || unread == nil):
		return false, nil
	}
	short := "the service's plist is gone"
	detail := short
	switch {
	case unread != nil:
		short = "the service's plist can't be read back"
		detail = fmt.Sprintf("the service's plist can't be read back (%s)", redact.Text(unread.Error()))
	case !st.Loaded:
		short, detail = noService, noService
	}
	unusable := func(stands string) {
		r.tell(Said{Mark: Failed, Label: "Plist", Detail: detail + stands + ": setup leaves it as it is, and switchboard service install writes the plist afresh"})
	}
	switch {
	case launchdAnswers(st):
		r.health = st.Router
		unusable(fmt.Sprintf(", though launchd runs its router, %s, which answers", pidOf(st.PID)))
		return true, fmt.Errorf("%s: run switchboard service install", short)
	case st.Router != nil:
		return true, r.handRun(st, detail, short)
	}
	unusable(", and no router answers, while " + launchdHas(st))
	return true, fmt.Errorf("%s, and no router answers: run switchboard service install", short)
}

// launchctl print may not say whether a router runs, and either side may not give a pid.
func launchdAnswers(st service.Status) bool {
	return st.Router != nil && (st.Running || st.StateUnread) && (st.Router.PID == 0 || st.PID == 0 || st.Router.PID == st.PID)
}

func launchdHas(st service.Status) string {
	switch {
	case st.Running:
		return fmt.Sprintf("launchd runs a router, %s, which doesn't answer where setup looks", pidOf(st.PID))
	case st.Loaded:
		return "launchd has the service loaded, but runs no router"
	}
	return "launchd hasn't loaded the service"
}

func pidOf(pid int) string {
	if pid == 0 {
		return "its pid unknown"
	}
	return fmt.Sprintf("pid %d", pid)
}

func (r *run) reinstallUnread(ctx context.Context, unread error) error {
	if left, err := r.unusable(ctx, unread); left {
		return err
	}
	why := fmt.Sprintf("its plist couldn't be read back (%s)", redact.Text(unread.Error()))
	svc, opts, err := r.LaunchAgent.Planned(ctx, r.Install)
	if err != nil {
		return err
	}
	if err := r.startable(svc, opts); err != nil {
		return r.unstartable(ctx, svc, why, err)
	}
	updated := Reinstalled(why, "")
	return r.install(ctx, svc, opts, &updated, false)
}

func (r *run) unstartable(ctx context.Context, svc *service.Service, why string, err error) error {
	why = cmp.Or(why, "launchd hasn't loaded it")
	h := svc.Answering(ctx)
	if h == nil {
		const none = ", but the router couldn't start installed afresh, and none is running: " + installAdvice + ", installs it once what stops it is put right"
		r.tell(Said{Mark: Failed, Label: routerLabel, Detail: why + none})
		return fmt.Errorf("the router couldn't start: %w", err)
	}
	r.health = h
	const left = ", but the router couldn't start installed afresh, so the service is left as it is, its router running: " + installAdvice + ", installs it afresh once what stops it is put right"
	r.tell(Said{Mark: Warning, Label: "Left as it is", Detail: why + left + " · it couldn't start as: " + redact.Text(err.Error())})
	return nil
}

func (r *run) startable(svc *service.Service, opts service.InstallOptions) error {
	start, err := svc.StartsFrom(opts)
	if err != nil {
		return err
	}
	return r.Startable(start)
}

func (r *run) configured(svc *service.Service, installed service.InstallOptions) (service.InstallOptions, bool, error) {
	if r.Install.Config == "" {
		return installed, false, nil
	}
	given, err := filepath.Abs(r.Install.Config)
	if err != nil {
		return service.InstallOptions{}, false, fmt.Errorf("find the config file: %w", err)
	}
	// One the router serves that can't be worked out, as under a HOME its plist sets empty, is
	// another than the one given.
	if served, err := svc.ConfigFile(installed); err == nil && service.SameFile(given, served) {
		return installed, false, nil
	}
	opts := installed
	opts.Config = given
	return opts, true, nil
}

func (r *run) places() (service.Places, error) {
	file, err := filepath.Abs(r.Accounts.ConfigPath)
	if err != nil {
		return service.Places{}, fmt.Errorf("find the config file: %w", err)
	}
	return service.Places{Tokens: r.Accounts.Tokens.Dir(), ConfigFile: file, ClaudeDir: skill.ConfigDirOf(r.SkillFile)}, nil
}

func (r *run) apart(svc *service.Service, opts service.InstallOptions) (bool, error) {
	routers, err := svc.Places(opts)
	if err != nil {
		return false, err
	}
	setups, err := r.places()
	if err != nil {
		return false, err
	}
	if routers.ClaudeDir == "" {
		const skillless = "the router finds no Claude Code config directory, as its plist sets HOME empty, so it won't keep the skill up to date: " + installAdvice + ", lines that up"
		r.tell(Said{Mark: Warning, Label: "Skill", Detail: skillless})
	}
	apart := routers.Apart(setups)
	if len(apart) > 0 {
		detail := fmt.Sprintf("the router uses another %s than setup: %s, lines them up", prose.List(apart), installAdvice)
		if slices.Contains(apart, "config file") {
			detail += " · for the config file, switchboard setup --config, naming the router's, does too"
		}
		r.tell(Said{Mark: Warning, Label: "Elsewhere", Detail: detail})
	}
	return routers.Shared(setups), nil
}

// A router copy that differs from this switchboard isn't stale: it does from an upgrade until
// the router copies it in, and while the upgrade is held.
func (r *run) stale(ctx context.Context, svc *service.Service, opts service.InstallOptions, given bool, st service.Status) (string, bool, error) {
	if opts.Executable != r.switchboard {
		return fmt.Sprintf("it ran %s, not this switchboard, %s", opts.Executable, r.switchboard), true, nil
	}
	if given {
		return "setup is given another config file than the one the router served", true, nil
	}
	drift, err := svc.Drift(ctx, opts)
	switch {
	case err != nil:
		return "", false, err
	case len(drift) > 0:
		return PlistHad(drift), true, nil
	case st.MissingCopy != "":
		return "the router's copy of switchboard it runs, " + r.fromHome(st.MissingCopy) + ", was missing", true, nil
	case st.LoadedDirect != "":
		return "launchd started " + r.fromHome(st.LoadedDirect) + " itself, as it loaded the service before the router's copy", true, nil
	}
	return "", !st.Loaded, nil
}

func PlistHad(drift []string) string {
	return "its plist had " + prose.List(drift)
}

// PlistHad words the differences Drift found between the plist and the one written now.
func ServiceInstalled(at string) Said {
	return Said{Mark: Done, Label: "Installed", Detail: at}
}

// ServiceInstalled's at is the plist's path, from the home.
func Reinstalled(why, kept string) Said {
	detail := "reinstalled: " + why
	if kept != "" {
		detail += " · kept its " + kept
	}
	return Said{Mark: Warning, Label: updatedLabel, Detail: detail}
}

// kept is "" for no flags.
func kept(opts service.InstallOptions, given bool) string {
	var flags []string
	if opts.Config != "" && !given {
		flags = append(flags, "--config")
	}
	if opts.LogLevel != "" {
		flags = append(flags, "--log-level")
	}
	return prose.List(flags)
}

// kept names the flags, never their values.
func (r *run) install(ctx context.Context, svc *service.Service, opts service.InstallOptions, updated *Said, placesAfter bool) error {
	opts.Executable = r.switchboard
	installed, err := r.swapIn(ctx, svc, &opts)
	if installed.Swap == service.Swapped {
		r.tell(ServiceInstalled(r.fromHome(svc.Plist())))
	}
	if updated != nil {
		r.tell(*updated)
	}
	if err != nil {
		return err
	}
	for _, warning := range installed.Warnings {
		r.tell(Said{Mark: Warning, Label: "Warning", Detail: warning})
	}
	return r.up(ctx, svc, opts, installed.Router, placesAfter, "")
}

func (r *run) swapIn(ctx context.Context, svc *service.Service, opts *service.InstallOptions) (service.Installed, error) {
	routers, err := svc.Places(*opts)
	if err != nil {
		return service.Installed{}, err
	}
	setups, err := r.places()
	if err != nil {
		return service.Installed{}, err
	}
	if routers.SharesConfig(setups) {
		opts.Accounts = r.cfg.Accounts
	}
	installed, err := svc.Install(ctx, *opts)
	r.swap = installed.Swap
	return installed, err
}

// A router that refuses the restart for an export under way is up, and said to be.
func (r *run) restart(ctx context.Context, svc *service.Service, opts service.InstallOptions) error {
	h, err := svc.Restart(ctx, func(how service.Restarting) {
		finishing := fmt.Sprintf("finishing its requests in flight, then %s", how)
		r.tell(Said{Mark: Warning, Label: restartingLabel, Detail: finishing})
	})
	if under, ok := errors.AsType[router.ExportUnderWay](err); ok {
		return r.up(ctx, svc, opts, svc.Await(ctx, launch.AskTimeout), true, "not restarted, as an export into "+r.fromHome(under.Dir)+" is under way")
	}
	if err != nil {
		return err
	}
	r.tell(Said{Mark: Warning, Label: restartedLabel, Detail: "the router didn't answer"})
	return r.up(ctx, svc, opts, h, true, "")
}

func (r *run) placesOfStarted(ctx context.Context, svc *service.Service, opts service.InstallOptions) (shared bool, err error) {
	running, elsewhere := svc.Found(ctx)
	if elsewhere {
		const started = "launchd started the router where this shell keeps its state, not where the service's plist does: " + installAdvice + ", lines them up"
		r.tell(Said{Mark: Warning, Label: "Elsewhere", Detail: started})
	}
	return r.apart(running, opts)
}

func (r *run) up(ctx context.Context, svc *service.Service, opts service.InstallOptions, h *router.Health, placesAfter bool, unrestarted string) error {
	if err := svc.Answered(h); err != nil {
		return err
	}
	var shared bool
	if placesAfter {
		var err error
		if shared, err = r.placesOfStarted(ctx, svc, opts); err != nil {
			return err
		}
	}
	r.health = h
	said := RouterUp(*h)
	if unrestarted != "" {
		said = r.asItStands(*h, shared, unrestarted)
	}
	r.tell(said)
	return nil
}

func RouterUp(h router.Health) Said {
	said := Said{Mark: Done, Label: routerLabel, Detail: routerDetail(h)}
	if !h.OK {
		said.Mark = Warning
	}
	return said
}

func routerDetail(h router.Health) string {
	parts := []string{service.Healthy(h)}
	for _, part := range []string{h.Listen, prose.Version(h.Version)} {
		if part != "" {
			parts = append(parts, part)
		}
	}
	return strings.Join(parts, " · ")
}
