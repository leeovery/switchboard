package views

import (
	"cmp"
	"slices"
)

type Year struct {
	Cuts []int     `json:"cuts"`
	Days []YearDay `json:"days"`
}

type YearDay struct {
	Day      string `json:"day"`
	Requests int    `json:"requests"`
	Level    int    `json:"level"`
}

func yearOf(days []Day) Year {
	year := Year{Days: make([]YearDay, len(days))}
	var active []int
	for i, d := range days {
		n := d.requests()
		year.Days[i] = YearDay{Day: d.Day, Requests: n}
		if n > 0 {
			active = append(active, n)
		}
	}
	year.Cuts = quarterCuts(active)
	for i := range year.Days {
		year.Days[i].Level = shade(year.Days[i].Requests, year.Cuts)
	}
	return year
}

// Of n values in order, the cuts are those at n*q//4 for q of 1 to 3.
func quarterCuts[V cmp.Ordered](active []V) []V {
	if len(active) == 0 {
		return []V{}
	}
	sorted := slices.Sorted(slices.Values(active))
	cuts := make([]V, 3)
	for q := range cuts {
		cuts[q] = sorted[len(sorted)*(q+1)/4]
	}
	return cuts
}

// 0 for nothing, else 1 plus the cuts reached.
func shade[V cmp.Ordered](value V, cuts []V) int {
	var none V
	if value <= none {
		return 0
	}
	level := 1
	for _, cut := range cuts {
		if value >= cut {
			level++
		}
	}
	return level
}
