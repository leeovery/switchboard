package cli

import (
	"fmt"
	"io"
	"iter"
	"time"

	"github.com/leeovery/switchboard/internal/prose"
)

type dayTable struct {
	day    time.Time
	rows   [][]string
	notes  []string
	widths []int
}

func (d dayTable) write(out io.Writer, now time.Time, first bool) error {
	if err := d.writeHeading(out, now, first); err != nil {
		return err
	}
	return d.writeRows(out)
}

func (d dayTable) writeHeading(out io.Writer, now time.Time, first bool) error {
	heading := prose.DayInYear(d.day)
	// now is judged in the day's time zone, not the other way round.
	if prose.SameDay(d.day, d.day, now) {
		heading += ", so far"
	}
	if !first {
		heading = "\n" + heading
	}
	_, err := fmt.Fprintln(out, heading)
	return err
}

func dayOf(now, t time.Time) time.Time {
	return t.In(now.Location())
}

func (d dayTable) writeRows(out io.Writer) error {
	rows := d.indented()
	cols := widths(d.widths, rows...)
	for _, row := range rows {
		if err := writeRow(out, row, cols); err != nil {
			return err
		}
	}
	for _, note := range d.notes {
		if _, err := fmt.Fprintf(out, "  %s\n", note); err != nil {
			return err
		}
	}
	return nil
}

func (d dayTable) indented() [][]string {
	rows := make([][]string, len(d.rows))
	for i, row := range d.rows {
		rows[i] = indented(row)
	}
	return rows
}

const indent = "  "

func indented(row []string) []string {
	return append([]string{indent + row[0]}, row[1:]...)
}

func writeDays[T any](out io.Writer, items iter.Seq[T], at func(T) time.Time, row func(T) []string, what string, from, now time.Time, cols []int) (dayTable, error) {
	day, first := dayTable{widths: cols}, true
	for item := range items {
		t := at(item)
		if len(day.rows) > 0 && !prose.SameDay(now, day.day, t) {
			if err := day.write(out, now, first); err != nil {
				return dayTable{}, err
			}
			day.rows, first = nil, false
		}
		if len(day.rows) == 0 {
			day.day = dayOf(now, t)
		}
		day.rows = append(day.rows, row(item))
	}
	if len(day.rows) == 0 {
		_, err := fmt.Fprintf(out, "no %s since %s %s\n", what, prose.DayInYear(dayOf(now, from)), prose.TimeOfDay(now, from))
		return dayTable{}, err
	}
	return day, day.write(out, now, first)
}
