package cli

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/redact"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

// historyDays is how many days history shows unless --since says otherwise:
// today and those before it.
const historyDays = 30

// historyDocument is what history --json prints: the pool it's of, by its id
// and label, none before the router has made the first pool; the date of the prices the days
// are priced at, whether the config's prices stand in place of any of them,
// and History's blocks.
type historyDocument struct {
	Pool             string `json:"pool,omitempty"`
	PoolLabel        string `json:"pool_label,omitempty"`
	PricesAsOf       string `json:"prices_as_of"`
	PricesFromConfig bool   `json:"prices_from_config,omitempty"`
	views.History
}

// windowsDocument is what history --windows --json prints: the pool it's
// of, as historyDocument names it, and Windows' readings.
type windowsDocument struct {
	Pool      string `json:"pool,omitempty"`
	PoolLabel string `json:"pool_label,omitempty"`
	views.Windows
}

func newHistoryCommand(a *app) *cobra.Command {
	var (
		given, pool string
		windows     bool
		form        formFlags
	)
	cmd := &cobra.Command{
		Use:   "history",
		Short: "Show each day of the request ledger, by account and model, with what it was worth",
		Long: `Show each day of the request ledger: the last 30, unless --since says
otherwise, a row for each account and model with its requests, tokens,
sessions and worth, what they'd have cost through the API, at the prices
switchboard carries, or the config's [prices] where it gives them; then of
each account, its sessions, those moved onto it and off it, the limits it
reached, the times its weeks reset, and its windows' highest use: of an
account that served no request that day, only where it reached a limit or one
of its weeks reset. Requests are messages, whether they went upstream or the
router answered them itself: Claude Code's quota checks and its counts of
tokens are never among them. Today's is summarised from its lines, as far as
it has gone. Then, where any of those days has requests, over them, each
account's totals, its plan and its worth against it, as the dashboard's
Accounts sets them side by side; each week's peaks, each account's own week,
from one reset of its week to the next, placed under the calendar week it
began nearest; and its verdicts on how many accounts the use needs, from
replaying each whole week with an account fewer or more: the last seven whole
weeks, though the days go back only 30, or with --since, those the days asked
for hold; and in either, only those after the last week an account since
removed, or moved to another pool, worked in. It reads the ledger's files, so
it needs no router.

--since starts at a day, as 2026-10-01, a time today, as 14:00, or how long
ago, as 3h or 2d, the day it falls on.

--windows prints, in place of the days, each account's windows over those
days: a line each time a window's use, its reset or its status changed, or
the reserve the router held its account to, as the readings history holds it.

It shows one pool's history: its work as each request recorded its pool at
the time, work from before pools the first pool's, and the windows, plans
and weeks of the accounts in it now. A pool's days, year, months and tokens,
and the removed accounts they name, are listed from its first day of work,
and its plans priced from it, as the dashboard's are, never the days before
it worked. ` + readingAPool + `

` + readingAKeptPool + `

On a terminal, history prints its days as text. Anywhere else, as in a pipe or
an agent's shell, it prints as JSON the summaries of the days asked for, as
the ledger holds them, from the first it holds, or a pool's first day of work,
so the last is today's, each model's worth in US dollars added, and what it
leaves unpriced, with each day's worth by family; then, over those days, the
year's grid of requests a day, each month's, each week's peaks and its tokens,
each account's totals, its plan and its worth against it, and the capacity its
verdicts are given from, over the weeks they judge, for an agent or a script
to read; or, with --windows, each account's windows' readings. --json prints
the JSON, and --pretty the text, wherever stdout is.`,
		Args: a.ledgerArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			out := cmd.OutOrStdout()
			asJSON := a.printsJSON(form, out)
			if windows {
				return a.historyWindows(cmd.Context(), out, given, pool, asJSON)
			}
			return a.history(cmd.Context(), out, given, pool, asJSON)
		},
	}
	cmd.Flags().StringVar(&given, "since", "", "start on the day of `WHEN`: "+sinceForms+" (default the last 30 days)")
	cmd.Flags().BoolVar(&windows, "windows", false, "print each account's windows' readings over those days, in place of the days")
	addPoolFlag(cmd, &pool, "show the history of")
	form.add(cmd)
	return cmd
}

// historyAsked is what history reads: the config, the state directory, the
// pool, and the days asked for, from from's to now's.
type historyAsked struct {
	cfg       *config.Config
	stateDir  string
	pool      filedPool
	from, now time.Time
}

// askHistory returns what history reads, the days asked for from the one
// given on, else the last 30, of the pool named, as filedPool has it, of the
// config as its pools stand.
func (a *app) askHistory(ctx context.Context, given, pool string) (historyAsked, error) {
	cfg, dir, err := a.ledgerState()
	if err != nil {
		return historyAsked{}, err
	}
	read, cfg, err := a.filedPool(ctx, cfg, dir, pool)
	if err != nil {
		return historyAsked{}, err
	}
	now := a.Now()
	from, err := sinceOr(given, now, startOfDay(now, historyDays-1))
	if err != nil {
		return historyAsked{}, err
	}
	return historyAsked{cfg: cfg, stateDir: dir, pool: read, from: from, now: now}, nil
}

// accounts are the accounts configured in the pool asked for now, every
// account in a config with no pools.
func (h historyAsked) accounts() config.Accounts {
	if h.pool.ID == "" {
		return h.cfg.Accounts
	}
	return h.cfg.Accounts.InPool(h.pool.ID)
}

// verdictWeeks is how many weeks history's verdicts are over, given --since's
// value: those its days hold, as zero says, where it's given one, else
// views.VerdictWeeks, as one unusual week can swing the three or four that
// the default days hold.
func verdictWeeks(given string) int {
	if given == "" {
		return views.VerdictWeeks
	}
	return 0
}

// history prints the ledger's days of the pool named from the one given on,
// else the last 30, priced at today's prices, and the blocks over them, the
// verdicts over the weeks verdictWeeks says. It reads the days once, through
// a reader, which reads the readings history ahead once for each run of days
// it summarises, by the time it was asked at, so a run across midnight places
// every day against one today.
func (a *app) history(ctx context.Context, out io.Writer, given, pool string, asJSON bool) error {
	asked, err := a.askHistory(ctx, given, pool)
	if err != nil {
		return err
	}
	prices := pricing(asked.cfg)
	days, began := a.requestDays(asked.pool, asked.stateDir, asked.cfg, asked.now)
	removed, record := removedIn(asked.stateDir, asked.cfg), recordIn(asked.stateDir)
	history := views.NewHistory(views.HistoryInput{
		Ledger: days, From: asked.from, Now: asked.now, Began: began, Prices: prices, Accounts: asked.accounts(), Removed: removed,
		Moved: asked.pool.moved(asked.cfg), WeekStarts: asked.cfg.WeekStarts, WeekWindow: claude.WeekWindow, Family: claude.Provider{}.Family,
		PoolLabel: status.PoolLabels(asked.cfg.Pools, record), VerdictWeeks: verdictWeeks(given),
	})
	if asJSON {
		return writeJSON(out, historyDocument{Pool: asked.pool.ID, PoolLabel: asked.pool.Label, PricesAsOf: prices.AsOf, PricesFromConfig: prices.Overridden, History: history})
	}
	if _, err := io.WriteString(out, asked.pool.heading()); err != nil {
		return err
	}
	return writeHistory(out, history, asked.pool.names(asked.cfg, removed), prices, asked.from, asked.now)
}

// historyWindows prints the windows' readings of each account in the pool
// named now over the days from the one given on, else the last 30.
func (a *app) historyWindows(ctx context.Context, out io.Writer, given, pool string, asJSON bool) error {
	asked, err := a.askHistory(ctx, given, pool)
	if err != nil {
		return err
	}
	names := namesIn(asked.stateDir, asked.cfg)
	windows := asked.pool.windows(asked.stateDir, asked.accounts(), asked.from, asked.now).Named(names)
	if asJSON {
		return writeJSON(out, windowsDocument{Pool: asked.pool.ID, PoolLabel: asked.pool.Label, Windows: windows})
	}
	if _, err := io.WriteString(out, asked.pool.heading()); err != nil {
		return err
	}
	return writeWindows(out, windows, asked.from, asked.now)
}

// writeHistory writes history as its text: a table a day of its days with
// requests or notes, then the blocks over them, then which prices they're
// worth at; but where none of its days has requests, that there were none
// since from, then the tables of those with notes alone, as the blocks and
// prices tell of nothing, each account its days name named as names name
// it. Given a day whose date isn't one, it fails, writing nothing.
func writeHistory(out io.Writer, history views.History, names status.Namer, prices ledger.Table, from, now time.Time) error {
	tables, err := historyTables(views.DayAccountsOf(history.Days, names), now)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(tables, func(t dayTable) bool { return len(t.rows) > 0 }) {
		if _, err := fmt.Fprintf(out, "no requests since %s\n", prose.DayInYear(from)); err != nil {
			return err
		}
		return writeTables(out, tables, now, false)
	}
	at, err := pricedAt(prices)
	if err != nil {
		return err
	}
	if err := writeTables(out, tables, now, true); err != nil {
		return err
	}
	if err := writeBlocks(out, history, prices, now); err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "\nworth is what they'd have cost through the API, %s\n", at)
	return err
}

// writeTables writes the tables, each after a blank line but the first,
// where first says it's first.
func writeTables(out io.Writer, tables []dayTable, now time.Time, first bool) error {
	for i, table := range tables {
		if err := table.write(out, now, first && i == 0); err != nil {
			return err
		}
	}
	return nil
}

// pricedAt says which prices worth is at, as "at its prices as of" the
// table's day, and the config's, where any of them stand in place of the
// table's. It fails for a table whose date isn't one.
func pricedAt(prices ledger.Table) (string, error) {
	asOf, ok := dayfile.Civil(prices.AsOf)
	if !ok {
		return "", fmt.Errorf("the prices are as of %q, which isn't a date", prices.AsOf)
	}
	at := "at its prices as of " + prose.DayMonthYear(asOf)
	if prices.Overridden {
		at += " and the config's"
	}
	return at, nil
}

// historyTables are the tables of days, as historyTable makes each.
func historyTables(days []views.DayAccounts, now time.Time) ([]dayTable, error) {
	tables := make([]dayTable, len(days))
	for i, day := range days {
		table, err := historyTable(day, now)
		if err != nil {
			return nil, err
		}
		tables[i] = table
	}
	return tables, nil
}

// historyTable is the day's table: each account's rows, as modelRows makes
// them, and a note of each account's noted, as accountNote says. It fails
// for a day whose date isn't one, which the ledger's reader never gives.
func historyTable(day views.DayAccounts, now time.Time) (dayTable, error) {
	start, _, ok := dayfile.Day(day.Date)
	if !ok {
		return dayTable{}, fmt.Errorf("a summary in the ledger is of %q, which isn't a date", redact.Text(day.Date))
	}
	table := dayTable{day: start}
	for _, a := range day.Accounts {
		table.rows = append(table.rows, modelRows(a)...)
		if a.Noted() {
			table.notes = append(table.notes, accountNote(a, now))
		}
	}
	return table, nil
}

// modelRows are the rows of an account's day: one for each of its models
// with requests, the account named on the first.
func modelRows(a views.DayAccount) [][]string {
	rows := make([][]string, len(a.Models))
	for i, m := range a.Models {
		account := ""
		if i == 0 {
			account = accountName(a)
		}
		rows[i] = []string{account, modelName(m), prose.Counted(m.Requests, "request"), prose.Tokens(m.Tokens) + " tokens",
			prose.SessionCount(m.Sessions), worthText(m.Worth)}
	}
	return rows
}

// accountName names the account of a day as its Said says it: views.NoAccount
// for the requests none answered.
func accountName(a views.DayAccount) string {
	if a.Account == "" {
		return views.NoAccount
	}
	return a.Said()
}

// modelName names the model a model's day is of, and the inference geo its
// requests asked for, where they asked, as "claude-opus-5-5 (us)", cleaned: a
// dash for the requests whose bodies couldn't be read.
func modelName(m views.DayModel) string {
	name := orNone(prose.Clean(m.Model))
	if m.Geo != "" {
		name += " (" + prose.Clean(m.Geo) + ")"
	}
	return name
}

// accountNote says, of an account's day, its sessions, those moved onto it and
// off it, the limits it reached, the resets of its weeks, and each window's
// highest use, each window named as windowInProse names it, times in now's
// time zone, as "work: 6 sessions  ·  2 moved on, 1 off  ·  limits: 5-hour at
// 14:37  ·  week reset 10:00  ·  highest: week 41%, 5-hour 100%".
func accountNote(a views.DayAccount, now time.Time) string {
	parts := []string{prose.SessionCount(a.Sessions)}
	for _, part := range []string{moves(a.MovedOn, a.MovedOff), limitsOf(a.Limits, now), weeksResetOf(a.WeeksReset, now), highestOf(a.Highest)} {
		if part != "" {
			parts = append(parts, part)
		}
	}
	return a.Said() + ": " + strings.Join(parts, prose.Separator)
}

// windowInProse names the window with the given key as a sentence of the
// verbs' text does, as status names it, in prose: "5-hour", "week" or "Fable
// week". A heading names it as status.NameOfKey does, as "Week".
func windowInProse(key string) string {
	return status.InProse(status.NameOfKey(key))
}

// limitsOf says the limits an account reached, as "limits: 5-hour at 14:37",
// times in now's time zone: "" for none.
func limitsOf(reached []views.WindowAt, now time.Time) string {
	if len(reached) == 0 {
		return ""
	}
	limits := make([]string, len(reached))
	for i, l := range reached {
		limits[i] = windowInProse(l.Window) + " at " + prose.TimeOfDay(now, l.At)
	}
	return "limits: " + prose.List(limits)
}

// weeksResetOf says when an account's weeks reset, as "week reset 10:00",
// times in now's time zone: "" for none.
func weeksResetOf(resets []views.WindowAt, now time.Time) string {
	said := make([]string, len(resets))
	for i, r := range resets {
		said[i] = windowInProse(r.Window) + " reset " + prose.TimeOfDay(now, r.At)
	}
	return prose.List(said)
}

// highestOf says each of an account's windows' highest use, as "highest:
// week 41%, 5-hour 100%": "" for none.
func highestOf(uses []views.WindowUse) string {
	if len(uses) == 0 {
		return ""
	}
	highest := make([]string, len(uses))
	for i, u := range uses {
		highest[i] = windowInProse(u.Window) + " " + prose.Percent(u.Use)
	}
	return "highest: " + strings.Join(highest, ", ")
}

// moves says how many sessions were moved onto an account and off it, as "2
// moved on, 1 off", "2 moved on" or "1 moved off": "" for none.
func moves(on, off int) string {
	switch {
	case on > 0 && off > 0:
		return prose.Grouped(on) + " moved on, " + prose.Grouped(off) + " off"
	case on > 0:
		return prose.Grouped(on) + " moved on"
	case off > 0:
		return prose.Grouped(off) + " moved off"
	}
	return ""
}
