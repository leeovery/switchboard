package cli

import (
	"cmp"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

func writeBlocks(out io.Writer, history views.History, prices ledger.Table, now time.Time) error {
	if err := writeTotals(out, history.Totals, history.Plans, prices); err != nil {
		return err
	}
	if err := writeWeeks(out, history.Weeks); err != nil {
		return err
	}
	return writeCapacity(out, history.Capacity, now)
}

type figure struct {
	label string
	of    func(t views.AccountTotals, p views.PlanCost) string
}

func writeTotals(out io.Writer, totals views.Totals, plans []views.PlanCost, prices ledger.Table) error {
	figures := []figure{
		{label: "requests", of: func(t views.AccountTotals, _ views.PlanCost) string { return prose.Grouped(t.Requests) }},
		{label: "sessions served", of: func(t views.AccountTotals, _ views.PlanCost) string { return prose.Grouped(t.Sessions) }},
		{label: "sessions moved", of: func(t views.AccountTotals, _ views.PlanCost) string { return movedText(t) }},
		{label: "limits hit", of: func(t views.AccountTotals, _ views.PlanCost) string { return limitsText(t) }},
		{label: "at cap or limit", of: func(t views.AccountTotals, _ views.PlanCost) string { return minutesText(t) }},
		{label: "left at its last reset", of: func(t views.AccountTotals, _ views.PlanCost) string { return leftText(t.LeftAtReset) }},
		{label: "plan", of: func(_ views.AccountTotals, p views.PlanCost) string { return planText(p, prices) }},
		{label: "worth", of: func(t views.AccountTotals, _ views.PlanCost) string { return worthText(t.Worth) }},
		{label: "against its price", of: func(_ views.AccountTotals, p views.PlanCost) string { return againstText(p.Against) }},
		{label: "busiest day", of: func(t views.AccountTotals, _ views.PlanCost) string { return orNone(views.DateNamed(t.BusiestDay)) }},
		{label: "longest run", of: func(t views.AccountTotals, _ views.PlanCost) string { return orNone(views.DaysInARow(t.LongestRun)) }},
	}
	if len(totals.Accounts) == 0 {
		return nil
	}
	head := []string{"Over these days"}
	for _, t := range totals.Accounts {
		head = append(head, entryName(t.AccountName, t.All))
	}
	rows := [][]string{head}
	for _, f := range figures {
		row := []string{"  " + f.label}
		for _, t := range totals.Accounts {
			row = append(row, f.of(t, planOf(plans, t.Account, t.All)))
		}
		rows = append(rows, row)
	}
	rows = append(rows, byModelRows(totals, prices)...)
	if _, err := fmt.Fprintln(out); err != nil {
		return err
	}
	return writeTable(out, rows)
}

func entryName(name status.AccountName, all bool) string {
	if all {
		return "all accounts"
	}
	return name.Said()
}

func planOf(plans []views.PlanCost, account string, all bool) views.PlanCost {
	i := slices.IndexFunc(plans, func(p views.PlanCost) bool { return p.All == all && p.Account == account })
	if i < 0 {
		return views.PlanCost{}
	}
	return plans[i]
}

func byModelRows(totals views.Totals, prices ledger.Table) [][]string {
	i := slices.IndexFunc(totals.Accounts, func(t views.AccountTotals) bool { return t.All })
	if i < 0 || len(totals.Accounts[i].ByModel) == 0 {
		return nil
	}
	all := totals.Accounts[i].ByModel
	// The heading's empty cells keep the versions' shares in the columns above
	// them.
	rows := [][]string{append([]string{"  by model"}, make([]string, len(totals.Accounts))...)}
	for _, m := range all {
		row := []string{"    " + prose.Clean(prices.VersionName(m.Model))}
		for _, t := range totals.Accounts {
			row = append(row, shareText(t.ByModel, m.Model))
		}
		rows = append(rows, row)
	}
	return rows
}

func shareText(shares []views.ModelShare, model string) string {
	i := slices.IndexFunc(shares, func(s views.ModelShare) bool { return s.Model == model })
	if i < 0 {
		return dash
	}
	if said, ok := views.ShareSaid(shares[i].Share); ok {
		return said
	}
	return dash
}

const (
	none  = "none"
	apart = " · "
)

func movedText(t views.AccountTotals) string {
	if t.All {
		return prose.CountedOr(t.Moves(), "move", none)
	}
	var moved []string
	if t.MovedOn > 0 {
		moved = append(moved, prose.Grouped(t.MovedOn)+" in")
	}
	if t.MovedOff > 0 {
		moved = append(moved, prose.Grouped(t.MovedOff)+" out")
	}
	return cmp.Or(strings.Join(moved, apart), none)
}

func limitsText(t views.AccountTotals) string {
	switch n := t.LimitCount(); {
	case n == 0:
		return none
	case t.All:
		return prose.Grouped(n)
	}
	return strings.Join(t.LimitsHit(status.NameOfKey), apart)
}

func minutesText(t views.AccountTotals) string {
	minutes, known := t.AtCapOrLimit()
	if !known {
		return dash
	}
	spent := none
	if minutes > 0 {
		spent = prose.Duration(time.Duration(minutes) * time.Minute)
	}
	if len(t.Partial) > 0 {
		spent += ", part not read"
	}
	return spent
}

func leftText(left map[string]float64) string {
	if len(left) == 0 {
		return dash
	}
	keys := slices.SortedFunc(maps.Keys(left), status.CompareWindows(claude.Policy()))
	shares := make([]string, len(keys))
	for i, key := range keys {
		shares[i] = windowInProse(key) + " " + prose.Percent(left[key])
	}
	return strings.Join(shares, apart)
}

func planText(p views.PlanCost, prices ledger.Table) string {
	monthly := p.Monthly()
	switch {
	case monthly == "":
		return dash
	case !p.All:
		plan, _ := prices.Plan(p.Plan)
		return prose.Clean(plan.Name) + apart + monthly
	}
	return monthly + apart + p.Plans.Words().String()
}

func worthText(w views.Worth) string {
	if w.Amount == nil && len(w.Unpriced) == 0 {
		return dash
	}
	return w.Cents()
}

func againstText(a views.Against) string {
	if a.Ratio == nil || a.Cost == nil {
		return dash
	}
	said := prose.Ratio(*a.Ratio) + " its " + a.Cost.GroupedDollars()
	if known := a.Plans.Said(); known != "" {
		said += apart + known
	}
	return said
}

func writeWeeks(out io.Writer, weeks []views.Week) error {
	if len(weeks) == 0 {
		return nil
	}
	head := []string{"Weeks at their peaks"}
	for _, w := range weeks {
		head = append(head, dayFirst(w.Week))
	}
	rows := [][]string{head}
	for _, entry := range weeks[0].Accounts {
		for _, key := range peakKeys(weeks, entry) {
			label := "  " + entryName(entry.AccountName, entry.All)
			if key != claude.WeekWindow {
				label = "    " + status.NameOfKey(key)
			}
			row := []string{label}
			for _, w := range weeks {
				row = append(row, peakText(entryOf(w, entry), key))
			}
			rows = append(rows, row)
		}
	}
	if _, err := fmt.Fprintln(out); err != nil {
		return err
	}
	return writeTable(out, rows)
}

func entryOf(week views.Week, entry views.AccountWeek) views.AccountWeek {
	i := slices.IndexFunc(week.Accounts, func(a views.AccountWeek) bool { return a.All == entry.All && a.Account == entry.Account })
	if i < 0 {
		return views.AccountWeek{}
	}
	return week.Accounts[i]
}

func peakKeys(weeks []views.Week, entry views.AccountWeek) []string {
	keys := map[string]bool{claude.WeekWindow: true}
	for _, w := range weeks {
		for key := range entryOf(w, entry).Peaks {
			keys[key] = true
		}
	}
	return slices.SortedFunc(maps.Keys(keys), status.CompareWindows(claude.Policy()))
}

func peakText(entry views.AccountWeek, key string) string {
	peak, ok := entry.Peaks[key]
	if !ok {
		return dash
	}
	return views.Peak(peak, slices.Contains(entry.Open, key))
}

func dayFirst(date string) string {
	day, ok := dayfile.Civil(date)
	if !ok {
		return prose.Clean(date)
	}
	return prose.DayMonth(day)
}

func writeCapacity(out io.Writer, c views.Capacity, now time.Time) error {
	if c.Weeks == 0 {
		_, err := fmt.Fprintln(out, "\nWeeks: "+views.NotEnoughWeeks)
		return err
	}
	accounts := 0
	for _, v := range c.Accounts {
		if !v.All {
			accounts++
		}
	}
	lines := []string{"", "Weeks: " + views.Headline(accounts, c.Verdict).String(), "  " + replayText(c)}
	for _, v := range c.Accounts {
		lines = append(lines, "  "+verdictText(v))
	}
	if c.DropName.Label != "" {
		lines = append(lines, "  "+views.ToDrop(c.DropName.Said()))
	}
	lines = append(lines, "  "+c.Estimate(now))
	_, err := fmt.Fprintln(out, strings.Join(lines, "\n"))
	return err
}

func replayText(c views.Capacity) string {
	replays := []string{views.ReplayAsNow + views.ShortOfWeeks(c.Short, c.Weeks).String()}
	if c.WithOneFewer != nil {
		replays = append(replays, views.ReplayOneFewer+views.ShortOn(*c.WithOneFewer).String())
	}
	if c.WithTwoFewer != nil {
		replays = append(replays, views.ReplayTwoFewer+views.ShortOn(*c.WithTwoFewer).String())
	} else {
		replays = append(replays, views.ReplayOneMore+views.ShortOn(c.WithOneMore).String())
	}
	return strings.Join(replays, prose.Separator)
}

func verdictText(v views.AccountVerdict) string {
	name := entryName(v.AccountName, v.All) + ": "
	if v.Verdict == "" || v.LeftAtReset == nil {
		return name + "no week known"
	}
	parts := []string{v.Verdict}
	if !v.All {
		parts = append(parts, views.LimitHit(v.Limits, v.Weeks).String())
	}
	parts = append(parts, views.LeftOnAverage(*v.LeftAtReset).String())
	if v.WithoutIt != nil {
		parts = append(parts, views.WithoutTheRest+views.ShortOn(*v.WithoutIt).String())
	}
	return name + strings.Join(parts, prose.Separator)
}
