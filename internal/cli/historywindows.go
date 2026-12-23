package cli

import (
	"fmt"
	"io"
	"time"

	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

func writeWindows(out io.Writer, windows views.Windows, from, now time.Time) error {
	if len(windows.Windows) == 0 {
		_, err := fmt.Fprintf(out, "no readings since %s\n", prose.DayInYear(from))
		return err
	}
	for i, w := range windows.Listed() {
		heading := w.Said() + "  " + status.NameOfKey(w.Window)
		if i > 0 {
			heading = "\n" + heading
		}
		if _, err := fmt.Fprintln(out, heading); err != nil {
			return err
		}
		rows := make([][]string, len(w.Readings))
		for j, r := range w.Readings {
			rows[j] = []string{"  " + prose.Reading(now, r.At), prose.Percent(r.Utilization),
				resetsText(r.ResetsAt, now), orNone(prose.Clean(string(r.Status))), prose.Clean(string(r.Source))}
		}
		if err := writeTable(out, rows); err != nil {
			return err
		}
	}
	return nil
}

func resetsText(at, now time.Time) string {
	if at.IsZero() {
		return dash
	}
	return "resets " + prose.Reading(now, at)
}
