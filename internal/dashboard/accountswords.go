package dashboard

import (
	"slices"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/ledger"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/views"
)

const accountsApart = " · "

// partForms are a figure's forms, fullest first.
type partForms [][]part

func (f partForms) fitting(cells int) []part {
	for _, form := range f {
		if partsWidth(form) <= cells {
			return form
		}
	}
	return f.shortest()
}

func (f partForms) shortest() []part {
	return f[len(f)-1]
}

// noneOf is words, not a figure, so its appearing or going brightens nothing.
func noneOf(word string, k ink) []part {
	return []part{wordsIn(word, boldAs(faintInk, k))}
}

func periodNumbered(parts []part, id, name string) []part {
	numbered := slices.Clone(parts)
	for i := range numbered {
		numbered[i].number = Number{Kind: NumberPeriod, Account: id, Of: name}
	}
	return numbered
}

func shareNamed(v ledger.Version) string {
	return v.Name + " share"
}

// Left at its last reset, the plan and extra usage are no figures of the period,
// so never go through this.
func periodParts(page views.AccountsPage, said []part, k ink) []part {
	if !page.Recorded {
		return noneOf(noFigure.text, k)
	}
	return said
}

func boldAs(given, k ink) ink {
	given.bold = k.bold
	return given
}

func movedParts(t views.AccountTotals, k ink) []part {
	if t.All {
		if t.Moves() == 0 {
			return noneOf(noFigure.text, k)
		}
		return countedParts(t.Moves(), "move", k)
	}
	var moved []part
	for _, way := range []struct {
		n    int
		says string
	}{{t.MovedOn, " in"}, {t.MovedOff, " out"}} {
		if way.n == 0 {
			continue
		}
		if moved != nil {
			moved = append(moved, wordsIn(accountsApart, k))
		}
		moved = append(moved, figureIn(prose.Grouped(way.n), k), wordsIn(way.says, k))
	}
	if moved == nil {
		return noneOf(noFigure.text, k)
	}
	return moved
}

func movedForms(t views.AccountTotals, k ink) partForms {
	full := movedParts(t, k)
	moves := t.Moves()
	if moves == 0 {
		return partForms{full}
	}
	return partForms{full, {figureIn(prose.Grouped(moves), k)}}
}

func limitsParts(t views.AccountTotals, name func(key string) string, k ink) []part {
	if t.LimitCount() == 0 {
		return noneOf("none", k)
	}
	if t.All {
		return limitsCount(t, k)
	}
	var hit []part
	for i, said := range t.LimitsHit(name) {
		if i > 0 {
			hit = append(hit, wordsIn(accountsApart, faintInk))
		}
		hit = append(hit, figureIn(said, errorInk))
	}
	return hit
}

func limitsForms(t views.AccountTotals, name func(key string) string, k ink) partForms {
	if t.All || t.LimitCount() == 0 {
		return partForms{limitsParts(t, name, k)}
	}
	return append(partForms{limitsParts(t, name, k)}, limitsShortForms(t, name, k)...)
}

func limitsShortForms(t views.AccountTotals, name func(key string) string, k ink) partForms {
	short := limitsParts(t, shortWindows(name), k)
	if t.All || t.LimitCount() == 0 {
		return partForms{short}
	}
	return partForms{short, limitsCount(t, k)}
}

func limitsCount(t views.AccountTotals, k ink) []part {
	return []part{figureIn(prose.Grouped(t.LimitCount()), k)}
}

func shortWindows(name func(key string) string) func(key string) string {
	return func(key string) string {
		full := name(key)
		if hours, ok := strings.CutSuffix(full, "-hour"); ok {
			return hours + "h"
		}
		return status.Short(full)
	}
}

func atCapParts(t views.AccountTotals, k ink) []part {
	minutes, known := t.AtCapOrLimit()
	if !known || minutes == 0 {
		return noneOf(noFigure.text, k)
	}
	return []part{figureIn(prose.Span(time.Duration(minutes)*time.Minute), k)}
}

func leftParts(row views.AccountsRow, k ink) []part {
	left := leftShort(row, k)
	if row.RanOutOn != "" && row.WeekLeft != nil {
		left = append(left, wordsIn(" (limit "+row.RanOutOn+")", k))
	}
	return left
}

func leftForms(row views.AccountsRow, k ink) partForms {
	return partForms{leftParts(row, k), leftShort(row, k)}
}

func leftShort(row views.AccountsRow, k ink) []part {
	if row.WeekLeft == nil {
		return noneOf(noFigure.text, k)
	}
	return []part{figureIn(prose.Percent(*row.WeekLeft), k)}
}

func planParts(row views.AccountsRow, k ink) []part {
	said := planNamed(row, k)
	switch {
	case row.Plan.Price == nil:
		return said
	case !row.Plan.All:
		return append(said, wordsIn(accountsApart, dimInk), figureIn(row.Plan.Monthly(), dimInk))
	}
	return append(append(said, wordsIn(accountsApart, dimInk)), saidParts(row.Plan.Plans.Words(), dimInk)...)
}

func planForms(row views.AccountsRow, k ink) partForms {
	forms := partForms{planParts(row, k)}
	if compact := row.Plan.Plans.SaidCompact(); row.Plan.All && row.Plan.Price != nil && compact != "" {
		forms = append(forms, append(planPriced(row, k), wordsIn(accountsApart, dimInk), figureIn(compact, dimInk)))
	}
	return append(forms, planPriced(row, k))
}

func planNamed(row views.AccountsRow, k ink) []part {
	if row.Plan.All || row.Plan.Price == nil {
		return planPriced(row, k)
	}
	return []part{wordsIn(prose.Clean(row.PlanName), k)}
}

func planPriced(row views.AccountsRow, k ink) []part {
	monthly := row.Plan.Monthly()
	if monthly == "" {
		return noneOf(noFigure.text, k)
	}
	return []part{figureIn(monthly, k)}
}

func extraForms(a status.AccountNow, k ink) partForms {
	all := status.ExtraOfAll([]status.AccountNow{a})
	return partForms{extraSaid(all, " · billed past its limit", "off", k), extraShort(all, k)}
}

func extraOfAllForms(all status.AllExtra, k ink) partForms {
	return partForms{extraSaid(all, " on all", "off on all", k), extraShort(all, k)}
}

func extraShort(all status.AllExtra, k ink) []part {
	return extraSaid(all, "", "off", k)
}

func extraSaid(all status.AllExtra, every, off string, k ink) []part {
	switch all.State {
	case status.ExtraNotRead:
		return noneOf(noFigure.text, k)
	case status.ExtraOff:
		return []part{wordsIn(off, boldAs(mutedInk, k))}
	}
	on := boldAs(warningInk, k)
	if all.On == all.Of {
		return []part{wordsIn("on"+every, on)}
	}
	return []part{wordsIn("on for ", on), figureIn(prose.Grouped(all.On), on), wordsIn(" of ", on), figureIn(prose.Grouped(all.Of), on)}
}

func worthParts(row views.AccountsRow, k ink) []part {
	return []part{worthPart(row.Totals.Worth, k)}
}

// Where some plans aren't known the ratio is over the others alone, so every form
// says how many.
func againstForms(page views.AccountsPage, row views.AccountsRow) partForms {
	a := row.Plan.Against
	priced := againstPriced(a, page.Period.Length().Unit())
	known := knownForms(a.Plans)
	if !pricedAgainst(a) || known == nil {
		return partForms{priced, againstCompact(row)}
	}
	var forms partForms
	for _, said := range known {
		forms = append(forms, append(slices.Clone(priced), wordsIn(said, dimInk)))
	}
	return append(forms, againstCompact(row))
}

func againstShort(row views.AccountsRow) []part {
	return []part{figurePart(againstSaid(row.Plan.Ratio), Number{})}
}

func againstCompact(row views.AccountsRow) []part {
	said := againstShort(row)
	if compact := row.Plan.Plans.SaidCompact(); row.Plan.Ratio != nil && compact != "" {
		said = append(said, wordsIn(accountsApart+compact, dimInk))
	}
	return said
}

func detailFacts(page *views.AccountsPage, v views.AccountVerdict, now time.Time) partForms {
	if v.Weeks == 0 {
		return partForms{{wordsIn(views.NotEnoughWeeks, dimInk)}}
	}
	fullHit, shortHit := page.LimitHitOver(v.Limits, v.Weeks, now)
	full, short := saidParts(fullHit, mutedInk), saidParts(shortHit, mutedInk)
	if v.LeftAtReset == nil {
		return partForms{full, short}
	}
	apart := span{accountsApart, mutedInk}
	return partForms{
		joinedParts(apart, full, saidParts(views.LeftOnAverage(*v.LeftAtReset), mutedInk)),
		joinedParts(apart, short, saidParts(views.LeftAtAReset(*v.LeftAtReset), mutedInk)),
		short,
	}
}

func shareParts(share *float64, k ink) []part {
	if said, ok := views.ShareSaid(share); ok {
		return []part{figureIn(said, k)}
	}
	return noneOf(noFigure.text, k)
}
