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

const historyDays = 30

// Pool is left out before the router has made the first pool.
type historyDocument struct {
	Pool             string `json:"pool,omitempty"`
	PoolLabel        string `json:"pool_label,omitempty"`
	PricesAsOf       string `json:"prices_as_of"`
	PricesFromConfig bool   `json:"prices_from_config,omitempty"`
	views.History
}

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

type historyAsked struct {
	cfg       *config.Config
	stateDir  string
	pool      filedPool
	from, now time.Time
}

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

func (h historyAsked) accounts() config.Accounts {
	if h.pool.ID == "" {
		return h.cfg.Accounts
	}
	return h.cfg.Accounts.InPool(h.pool.ID)
}

// Zero is the weeks the days asked for hold. Without --since it's
// views.VerdictWeeks, as one odd week can swing the few the default days hold.
func verdictWeeks(given string) int {
	if given == "" {
		return views.VerdictWeeks
	}
	return 0
}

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

func writeTables(out io.Writer, tables []dayTable, now time.Time, first bool) error {
	for i, table := range tables {
		if err := table.write(out, now, first && i == 0); err != nil {
			return err
		}
	}
	return nil
}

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

func accountName(a views.DayAccount) string {
	if a.Account == "" {
		return views.NoAccount
	}
	return a.Said()
}

func modelName(m views.DayModel) string {
	name := orNone(prose.Clean(m.Model))
	if m.Geo != "" {
		name += " (" + prose.Clean(m.Geo) + ")"
	}
	return name
}

func accountNote(a views.DayAccount, now time.Time) string {
	parts := []string{prose.SessionCount(a.Sessions)}
	for _, part := range []string{moves(a.MovedOn, a.MovedOff), limitsOf(a.Limits, now), weeksResetOf(a.WeeksReset, now), highestOf(a.Highest)} {
		if part != "" {
			parts = append(parts, part)
		}
	}
	return a.Said() + ": " + strings.Join(parts, prose.Separator)
}

func windowInProse(key string) string {
	return status.InProse(status.NameOfKey(key))
}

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

func weeksResetOf(resets []views.WindowAt, now time.Time) string {
	said := make([]string, len(resets))
	for i, r := range resets {
		said[i] = windowInProse(r.Window) + " reset " + prose.TimeOfDay(now, r.At)
	}
	return prose.List(said)
}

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
