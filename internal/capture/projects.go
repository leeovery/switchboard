package capture

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/score"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

const (
	switchboardProject = "~/Code/switchboard"
	websiteProject     = quietDir
	infraProject       = "~/Code/infra"
	apiProject         = "~/Code/api"
	docsProject        = "~/Code/docs"
	mobileProject      = "~/Code/mobile"
	kitProject         = "~/Code/kit"
	oldSiteProject     = "~/Code/old-site"
)

type projectWeek struct {
	project  string
	requests int
	cents    int64
}

// The design's weeks, summing to Accounts' every account: 5,410 requests and
// $635. The lines tell docs' and mobile's sessions whole, so what they don't
// give of those two goes to the other four.
var projectWeeks = []projectWeek{
	{switchboardProject, 1874, 22140}, {websiteProject, 1102, 13980}, {infraProject, 846, 9810},
	{apiProject, 702, 8730}, {docsProject, 611, 6120}, {mobileProject, 275, 2720},
}

// A projectPlace's project is "" as on a line from before lines named one, and
// its terminal "" for none.
type projectPlace struct {
	dir, project, model, terminal string
}

func placeIn(project, model string) projectPlace {
	return projectPlace{dir: project, project: project, model: model}
}

func worktreeOf(name, model string) projectPlace {
	return projectPlace{dir: switchboardProject + "/.claude/worktrees/" + name, project: switchboardProject, model: model}
}

func (p projectPlace) inTerminal(name string) projectPlace {
	p.terminal = name
	return p
}

func (p projectPlace) beforeProjects() projectPlace {
	p.project = ""
	return p
}

// weekPlaces needs an entry for each of an account's Monday sessions in
// year.days, in that order: those no lines tell of.
var weekPlaces = map[string][]projectPlace{
	"work": {worktreeOf("release", opus55).beforeProjects()},
	"personal": {
		worktreeOf("fix-login", opus55), placeIn(switchboardProject, opus55).inTerminal("settings"), placeIn(websiteProject, sonnet55).inTerminal("landing"),
		placeIn(websiteProject, opus55), placeIn(infraProject, opus5),
	},
	"side": {
		worktreeOf("pools", opus55), worktreeOf("pools", sonnet55), placeIn(switchboardProject, opus55).inTerminal("router-fix"),
		placeIn(websiteProject, sonnet55), placeIn(infraProject, opus55), placeIn(apiProject, opus55),
	},
}

type yearProject struct {
	project  string
	sessions int
}

var yearProjects = []yearProject{
	{switchboardProject, 498}, {websiteProject, 299}, {infraProject, 248}, {apiProject, 215}, {docsProject, 132}, {mobileProject, 66},
}

// kit last ran on Saturday 13 June, as the design's Sunday 14 June has no
// requests, and old-site on Monday 2 March.
const (
	kitSessions     = 152
	kitLast         = 257
	oldSiteSessions = 51
	oldSiteLast     = 154
)

// At drawnPrices' $0.50 a million cache reads.
const readsADollar = 2_000_000

// A projectRun's reads is its worth, as tokens read from the cache.
type projectRun struct {
	session, account string
	place            projectPlace
	d                int
	from, to         time.Time
	requests         int
	reads            int
}

func (r projectRun) lines() []ledger.Line {
	step := r.to.Sub(r.from) / time.Duration(max(r.requests-1, 1))
	lines := make([]ledger.Line, r.requests)
	reads := apportion(r.reads, r.readWeights())
	for i := range lines {
		usage := fmt.Appendf(nil, `{"cache_read_input_tokens":%d}`, reads[i])
		lines[i] = ledger.Line{
			At: r.from.Add(time.Duration(i) * step).UTC(), Request: fmt.Sprintf("%s-%s-%d-%d", r.session[:8], r.account, r.d, i), Kind: ledger.KindMessage,
			Session: r.session, Dir: r.place.dir, Project: r.place.project, Name: r.place.terminal, Model: r.place.model, Account: r.account,
			Status: 200, Attempts: 1, Class: ledger.ClassMain, Agent: claudeCodeAgent, Usage: usage,
		}
	}
	return lines
}

func (r projectRun) readWeights() []float64 {
	weights := make([]float64, r.requests)
	for i := range weights {
		weights[i] = 0.5 + float64(drawn(fmt.Appendf(nil, "%s/%s/%d/reads", dateOf(r.d), r.session, i)))/math.MaxUint64
	}
	return weights
}

// runOn starts between 09:00 and 15:59, a request each 40 seconds. Tuesday's
// spread on to 23:30, as Detail's frames of Tue 29 Sep chart its hours.
func (y year) runOn(d int, session, account string, place projectPlace, requests, reads int) projectRun {
	at := drawn(fmt.Appendf(nil, "%s/%s/run", dateOf(d), session))
	from, last := dayAt(y.now, d, 9+int(at%7), int(at/7%60), 0), dayAt(y.now, d, 23, 30, 0)
	to := score.Earlier(from.Add(time.Duration(requests)*40*time.Second), last)
	if d == thisWeek+1 {
		to = last
	}
	return projectRun{session: session, account: account, place: place, d: d, from: from, to: to, requests: requests, reads: reads}
}

func (y year) projectRuns(accounts config.Accounts, lines []filed) map[string][]projectRun {
	runs := make(map[string][]projectRun)
	for _, r := range slices.Concat(y.yearRuns(), y.weekRuns(lines)) {
		if slices.ContainsFunc(accounts, func(a config.Account) bool { return a.ID == r.account }) {
			runs[dateOf(r.d)] = append(runs[dateOf(r.d)], r)
		}
	}
	return runs
}

func (y year) yearRuns() []projectRun {
	projects := y.yearPlaced()
	var runs []projectRun
	for d := lastTwelveMonths; d < thisWeek; d++ {
		for _, id := range three {
			use := y.days[id][d]
			if use.requests == 0 {
				continue
			}
			weights := runWeights(d, use.sessions)
			requests := atLeastOne(use.requests, weights)
			reads := apportion(int(math.Round(use.worth*readsADollar)), weights)
			for i, s := range use.sessions {
				runs = append(runs, y.runOn(d, s, id, placeIn(projects[s], versionDrawn(use.versions, s, d)), requests[i], reads[i]))
			}
		}
	}
	return runs
}

func runWeights(d int, sessions []string) []float64 {
	weights := make([]float64, len(sessions))
	for i, s := range sessions {
		weights[i] = 0.5 + float64(drawn(fmt.Appendf(nil, "%s/%s/share", dateOf(d), s)))/math.MaxUint64
	}
	return weights
}

func atLeastOne(n int, weights []float64) []int {
	if n < len(weights) {
		return apportion(n, weights)
	}
	shares := apportion(n-len(weights), weights)
	for i := range shares {
		shares[i]++
	}
	return shares
}

func versionDrawn(versions map[string]float64, session string, d int) string {
	at := float64(drawn(fmt.Appendf(nil, "%s/%s/version", dateOf(d), session))) / math.MaxUint64
	held := ids(versions)
	for _, v := range held {
		if at -= versions[v]; at < 0 {
			return v
		}
	}
	return held[len(held)-1]
}

func (y year) yearPlaced() map[string]string {
	var order []string
	first := make(map[string]int)
	for d := lastTwelveMonths; d < thisWeek; d++ {
		for _, id := range three {
			for _, s := range y.days[id][d].sessions {
				if _, ok := first[s]; !ok {
					first[s] = d
					order = append(order, s)
				}
			}
		}
	}
	lastBy := func(d int) int {
		return slices.IndexFunc(order, func(s string) bool { return first[s] > d }) - 1
	}
	placed := make([]string, len(order))
	spreadTo(placed, oldSiteProject, oldSiteSessions, lastBy(oldSiteLast))
	spreadTo(placed, kitProject, kitSessions, lastBy(kitLast))
	shared(placed, yearProjects)
	projects := make(map[string]string, len(order))
	for i, s := range order {
		projects[s] = placed[i]
	}
	return projects
}

func spreadTo(placed []string, project string, n, last int) {
	var free []int
	for i := range placed[:last+1] {
		if placed[i] == "" {
			free = append(free, i)
		}
	}
	for k := range n {
		placed[free[int(math.Round(float64(k*(len(free)-1))/float64(n-1)))]] = project
	}
}

func shared(placed []string, projects []yearProject) {
	total := 0
	for _, p := range projects {
		total += p.sessions
	}
	given := make([]int, len(projects))
	filled := 0
	for i := range placed {
		if placed[i] != "" {
			continue
		}
		filled++
		behind := func(j int) float64 { return float64(projects[j].sessions*filled)/float64(total) - float64(given[j]) }
		j := slices.MaxFunc(indexes(len(projects)), func(a, b int) int { return cmp.Compare(behind(a), behind(b)) })
		placed[i] = projects[j].project
		given[j]++
	}
}

// weekRuns gives Monday and yesterday the requests the lines leave of each day,
// shared as the projects' weeks are left. Tuesday takes what remains of each.
func (y year) weekRuns(lines []filed) []projectRun {
	runners := y.weekRunners()
	left, ofLines := weekLeft(lines, y.now, runners)
	var of []int
	for p := range runners {
		if len(runners[p]) > 0 {
			of = append(of, p)
		}
	}
	var runs []projectRun
	for _, d := range []int{today - 1, thisWeek} {
		requests := apportion(y.dayRequests(d)-ofLines[d].requests, weightsOf(of, func(p int) float64 { return float64(left[p].requests) }))
		reads := apportion(y.dayReads(d)-ofLines[d].reads, weightsOf(of, func(p int) float64 { return float64(left[p].reads) }))
		for i, p := range of {
			runs = append(runs, y.runsOf(runners[p], d, requests[i], reads[i])...)
			left[p] = projectUse{requests: left[p].requests - requests[i], reads: left[p].reads - reads[i]}
		}
	}
	for _, p := range of {
		runs = append(runs, y.runsOf(runners[p], thisWeek+1, left[p].requests, left[p].reads)...)
	}
	return runs
}

type weekRunner struct {
	id, account string
	place       projectPlace
}

func (y year) weekRunners() [][]weekRunner {
	runners := make([][]weekRunner, len(projectWeeks))
	for _, id := range three {
		for i, s := range y.days[id][thisWeek].sessions {
			p := projectWeekOf(weekPlaces[id][i].project, weekPlaces[id][i].dir)
			runners[p] = append(runners[p], weekRunner{id: s, account: id, place: weekPlaces[id][i]})
		}
	}
	return runners
}

func projectWeekOf(project, dir string) int {
	p := slices.IndexFunc(projectWeeks, func(w projectWeek) bool { return w.project == status.ProjectOf(project, dir) })
	if p < 0 {
		panic(fmt.Sprintf("capture: no week of the project of %q in %q", project, dir))
	}
	return p
}

func (y year) runsOf(runners []weekRunner, d, requests, reads int) []projectRun {
	ids := make([]string, len(runners))
	for i, r := range runners {
		ids[i] = r.id
	}
	weights := runWeights(d, ids)
	counts, worths := atLeastOne(requests, weights), apportion(reads, weights)
	runs := make([]projectRun, len(runners))
	for i, r := range runners {
		runs[i] = y.runOn(d, r.id, r.account, r.place, counts[i], worths[i])
	}
	return runs
}

type projectUse struct {
	requests, reads int
}

// A project with no runner hands what's left of its week to the others, so the
// week still sums to Accounts'.
func weekLeft(lines []filed, now time.Time, runners [][]weekRunner) ([]projectUse, map[int]projectUse) {
	left := make([]projectUse, len(projectWeeks))
	for p, w := range projectWeeks {
		left[p] = projectUse{requests: w.requests, reads: int(w.cents) * readsADollar / 100}
	}
	ofLines := make(map[int]projectUse)
	for _, f := range lines {
		d := dayOf(f.At.In(now.Location()))
		if d < thisWeek || f.At.After(now) || !f.Counted() || f.Session == "" {
			continue
		}
		p := projectWeekOf(f.Project, f.Dir)
		worth, _ := drawnPrices.SummedSpend(f.Model, f.Shape.InferenceGeo, ledger.SpendOf(&f.Line), f.date)
		reads := int(worth.Cost) / (1_000_000_000_000 / readsADollar)
		left[p] = projectUse{requests: left[p].requests - 1, reads: left[p].reads - reads}
		ofLines[d] = projectUse{requests: ofLines[d].requests + 1, reads: ofLines[d].reads + reads}
	}
	var unrun projectUse
	var run []int
	for p := range left {
		if len(runners[p]) == 0 {
			unrun = projectUse{requests: unrun.requests + left[p].requests, reads: unrun.reads + left[p].reads}
			left[p] = projectUse{}
		} else {
			run = append(run, p)
		}
	}
	requests := apportion(unrun.requests, weightsOf(run, func(p int) float64 { return float64(left[p].requests) }))
	reads := apportion(unrun.reads, weightsOf(run, func(p int) float64 { return float64(left[p].reads) }))
	for i, p := range run {
		left[p] = projectUse{requests: left[p].requests + requests[i], reads: left[p].reads + reads[i]}
	}
	return left, ofLines
}

func (y year) dayRequests(d int) int {
	n := 0
	for _, id := range three {
		n += y.days[id][d].requests
	}
	return n
}

func (y year) dayReads(d int) int {
	worth := 0.0
	for _, id := range three {
		worth += y.days[id][d].worth
	}
	return int(math.Round(worth * readsADollar))
}

func (r *records) runsOn(dates []string, now time.Time) []filed {
	var lines []filed
	for _, date := range dates {
		for _, f := range r.runLines(date) {
			if !f.At.After(now) {
				lines = append(lines, f)
			}
		}
	}
	return lines
}

func (r *records) runLines(date string) []filed {
	runs := r.runs[date]
	if len(runs) == 0 {
		return nil
	}
	r.made.mu.Lock()
	defer r.made.mu.Unlock()
	if lines, ok := r.made.lines[date]; ok {
		return lines
	}
	var day []ledger.Line
	for _, run := range runs {
		day = append(day, run.lines()...)
	}
	slices.SortStableFunc(day, func(a, b ledger.Line) int { return a.At.Compare(b.At) })
	first := len(r.lines) + runs[0].d*maxRunLinesADay
	lines := make([]filed, len(day))
	for i, l := range day {
		lines[i] = filed{Line: l, date: date, place: first + i}
	}
	if r.made.lines == nil {
		r.made.lines = make(map[string][]filed)
	}
	r.made.lines[date] = lines
	return lines
}

// More than any day's runs make, so each day's places follow the day before's.
const maxRunLinesADay = 1_000_000

func (r *records) firstRun() []string {
	if len(r.runs) == 0 {
		return nil
	}
	return []string{slices.Min(slices.Collect(maps.Keys(r.runs)))}
}

func datesOfRuns(runs map[string][]projectRun) map[string][]string {
	dates := make(map[string][]string)
	for date, day := range runs {
		for _, run := range day {
			if !slices.Contains(dates[run.session], date) {
				dates[run.session] = append(dates[run.session], date)
			}
		}
	}
	for _, d := range dates {
		slices.Sort(d)
	}
	return dates
}

func (r *records) side(date string, lines func() []ledger.Held) (json.RawMessage, bool) {
	if len(r.runs[date]) == 0 {
		return nil, false
	}
	r.made.mu.Lock()
	side, ok := r.made.sides[date]
	r.made.mu.Unlock()
	if ok {
		return side, true
	}
	build := views.Digests{}.Day()
	for _, h := range lines() {
		build.Take(h.Line)
	}
	built, err := build.Built()
	if err != nil {
		panic(fmt.Sprintf("capture: the side of %s: %v", date, err))
	}
	r.made.mu.Lock()
	defer r.made.mu.Unlock()
	if r.made.sides == nil {
		r.made.sides = make(map[string]json.RawMessage)
	}
	r.made.sides[date] = built.Side
	return built.Side, true
}
