package main

import (
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/prose"
)

type report struct {
	From       time.Time `json:"from"`
	To         time.Time `json:"to"`
	ScoredFrom time.Time `json:"scored_from,omitzero"`
	TwoDaysIn  time.Time `json:"two_days_in"`
	AllRead    time.Time `json:"all_read,omitzero"`
	Unread     []string  `json:"unread,omitempty"`
	Scored     bool      `json:"scored"`
	Accounts   []string  `json:"accounts"`
	Forecast   sheet     `json:"forecast"`
	Baseline   sheet     `json:"baseline"`
}

type sheet struct {
	ByUse []row `json:"by_use"`
	All   row   `json:"all"`
}

// Early and Late count forecasts off by more than missBy. OffHours and
// MovedHours are means, either way.
type row struct {
	UsedFrom   float64 `json:"used_from"`
	UsedTo     float64 `json:"used_to"`
	Forecasts  int     `json:"forecasts"`
	OffHours   float64 `json:"off_hours"`
	Early      int     `json:"early"`
	Late       int     `json:"late"`
	Pairs      int     `json:"pairs"`
	MovedHours float64 `json:"moved_hours"`
}

func reportOf(configured config.Accounts, pl played, o outcomes) report {
	from, scores := pl.scoredFrom()
	return report{
		From: pl.from, To: pl.to, ScoredFrom: from, TwoDaysIn: pl.twoDaysIn, AllRead: pl.allRead, Unread: pl.unread,
		Scored: scores && !from.After(pl.to), Accounts: configured.IDs(),
		Forecast: sheetOf(scoresOf(pl.forecasts, o)), Baseline: sheetOf(scoresOf(pl.baseline, o)),
	}
}

func sheetOf(s scores) sheet {
	sh := sheet{ByUse: make([]row, len(s.byUse)), All: rowOf(s.all, 0, 1)}
	for i, t := range s.byUse {
		to := 1.0
		if i+1 < len(usedFrom) {
			to = usedFrom[i+1]
		}
		sh.ByUse[i] = rowOf(t, usedFrom[i], to)
	}
	return sh
}

func rowOf(t tally, from, to float64) row {
	return row{
		UsedFrom: from, UsedTo: to, Forecasts: t.forecasts, OffHours: meanHours(t.off, t.forecasts), Early: t.early, Late: t.late,
		Pairs: t.pairs, MovedHours: meanHours(t.moved, t.pairs),
	}
}

func meanHours(total time.Duration, n int) float64 {
	if n == 0 {
		return 0
	}
	return total.Hours() / float64(n)
}

func writeJSON(w io.Writer, r report) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	if err := enc.Encode(r); err != nil {
		return fmt.Errorf("write the scores: %w", err)
	}
	return nil
}

const hourLayout = "2006-01-02 15:04 MST"

const legend = `off is how far a forecast's end was from its week's, either way, on average:
its run-out, or its reset where it was forecast short, from when the week ran
out, or its reset where it didn't; early and late, how often it was more than
12 hours before or after; pairs, how many pairs of a forecast and the hour
before's of its week were compared, moved or not; moved, how far the later of
a pair moved from the earlier, either way, on average.
`

func writeTable(w io.Writer, r report) error {
	var b strings.Builder
	fmt.Fprintf(&b, "forecasts of each week at each hour, %s to %s, of %s\n",
		hourOf(r.From), hourOf(r.To), strings.Join(r.Accounts, ", "))
	if r.Scored {
		fmt.Fprintf(&b, "scored from %s, %s\n\n", hourOf(r.ScoredFrom), startsAt(r))
		writeSheets(&b, r)
	} else {
		writeUnscored(&b, r)
	}
	if _, err := io.WriteString(w, b.String()); err != nil {
		return fmt.Errorf("write the scores: %w", err)
	}
	return nil
}

func writeUnscored(b *strings.Builder, r report) {
	b.WriteString("nothing could be scored: ")
	starts := cmp.Or(r.ScoredFrom, r.TwoDaysIn)
	switch {
	case len(r.Unread) == len(r.Accounts):
		b.WriteString("the history reads no configured account's week\n")
	case r.To.Before(starts):
		fmt.Fprintf(b, "the history ends before %s, %s, where scoring starts\n", hourOf(starts), startsAt(r))
		if len(r.Unread) > 0 {
			b.WriteString("and " + unreadOf(r))
		}
	default:
		b.WriteString(unreadOf(r))
	}
}

func unreadOf(r report) string {
	names := strings.Join(r.Unread, ", ")
	return fmt.Sprintf("the history never reads the week of %s, which the router knew, so the playback can't stand in for it; a config without %s plays the rest\n", names, names)
}

func startsAt(r report) string {
	if r.AllRead.After(r.TwoDaysIn) {
		return "once every account's week had been read"
	}
	return "two days in"
}

func hourOf(at time.Time) string {
	return at.UTC().Format(hourLayout)
}

func writeSheets(b *strings.Builder, r report) {
	fmt.Fprintf(b, "%-20s %9s %7s %6s %6s %6s %7s\n", "", "forecasts", "off", "early", "late", "pairs", "moved")
	for _, part := range []struct {
		name  string
		sheet sheet
	}{{"the router's forecast", r.Forecast}, {"pace since start", r.Baseline}} {
		b.WriteString(part.name + "\n")
		for _, row := range part.sheet.ByUse {
			writeRow(b, fmt.Sprintf("%d–%d%% used", prose.WholePercent(row.UsedFrom), prose.WholePercent(row.UsedTo)), row)
		}
		writeRow(b, "all", part.sheet.All)
	}
	b.WriteString("\n" + legend)
}

func writeRow(b *strings.Builder, label string, r row) {
	off, early, late, moved := "–", "–", "–", "–"
	if r.Forecasts > 0 {
		off, early, late = hours(r.OffHours), share(r.Early, r.Forecasts), share(r.Late, r.Forecasts)
	}
	if r.Pairs > 0 {
		moved = hours(r.MovedHours)
	}
	fmt.Fprintf(b, "  %-18s %9d %7s %6s %6s %6d %7s\n", label, r.Forecasts, off, early, late, r.Pairs, moved)
}

func hours(h float64) string {
	return fmt.Sprintf("%.1fh", h)
}

func share(n, all int) string {
	return prose.Percent(float64(n) / float64(all))
}
