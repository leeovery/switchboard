package dashboard

import (
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/status"
	"github.com/leeovery/switchboard/internal/theme"
)

type usageWords struct {
	full, short line
	// narrower is forms narrower than short, the narrowest last.
	narrower []line
	// leads is what the figure the words lead with is, 0 if they lead with none.
	leads NumberKind
}

const fullWords = 70

const (
	// Not the widest full form, which fullWidest works out: a wider one goes short.
	fullCells  = 22
	shortCells = 14
)

func (b usageBlock) widestWords() int {
	if b.wordCells() == fullCells {
		return fullWidest()
	}
	return shortCells
}

// Each kind at its widest times and allowance. A reading over a week old is said
// by its date and is wider: it goes short, which still says the date.
var fullWidest = sync.OnceValue(func() int {
	now := time.Date(2026, time.September, 28, 12, 0, 0, 0, time.UTC)
	widest := 0
	for kind := status.WindowTokenless; kind <= status.WindowOpen; kind++ {
		for _, at := range []time.Time{now.Add(21 * time.Hour), now.AddDate(0, 0, 2).Add(9 * time.Hour), now.AddDate(0, 0, -6)} {
			w := status.WindowNow{Kind: kind, At: at, TokenForeign: true, Allowance: quota.Allowance{Share: 1, Per: quota.PerDay}}
			widest = max(widest, wordsOf(w, now).full.width())
		}
	}
	return widest
})

func alike(words string, k ink) usageWords {
	l := line{{words, k}}
	return usageWords{full: l, short: l}
}

// An allowance's short reset keeps its weekday alone, even a week on: the cells
// can't hold a date beside the rate, and a rate isn't read as ending today.
func wordsOf(w status.WindowNow, now time.Time) usageWords {
	switch {
	case w.Kind == status.WindowTokenless:
		return alike(prose.Tokenless(w.TokenForeign), errorInk)
	case w.Kind == status.WindowUnread:
		return usageWords{full: line{{"not read yet", dimInk}}, short: line{{"not read", dimInk}}}
	case w.Kind == status.WindowNone:
		return lacked(status.InProse(w.Name))
	case w.Kind == status.WindowStale:
		return staleWords(w.Stale, w.At, now)
	case w.Unused:
		return unused(status.Headed(w.Name))
	case w.Kind == status.WindowLimited:
		return heldBack("limit", "limit", w.At, now, errorInk)
	case w.Kind == status.WindowCapped:
		return heldBack("at cap", "cap", w.At, now, warningInk)
	case w.Kind == status.WindowRunsOut:
		return usageWords{full: line{{"out ~" + prose.RunOut(now, w.At), warningInk}}, short: line{{"out ~" + prose.BriefDated(now, w.At), warningInk}}}
	case w.Kind == status.WindowNotStarted:
		return alike("not started", mutedInk)
	default:
		return allowed(w.Allowance, w.At, now)
	}
}

func lacked(window string) usageWords {
	return usageWords{full: line{{"no " + window + " limit", dimInk}}, short: line{{"no limit", dimInk}}}
}

func unused(model string) usageWords {
	return usageWords{full: line{{"no " + model + " use", dimInk}}, short: line{{"no use", dimInk}}}
}

func staleWords(cause status.StaleCause, at, now time.Time) usageWords {
	if full, short := cause.Said(); full != "" {
		return usageWords{full: line{{full, errorInk}}, short: line{{short, errorInk}}}
	}
	full, short := prose.NotReadSince(now, at)
	return usageWords{full: line{{full, dimInk}}, short: line{{short, dimInk}}}
}

func heldBack(what, word string, back time.Time, now time.Time, k ink) usageWords {
	if back.IsZero() {
		return alike(what, k)
	}
	day := prose.BriefDated(now, back)
	return usageWords{
		full:     line{{what + " · " + status.Back(now, back), k}},
		short:    line{{word + " · back " + day, k}},
		narrower: []line{{{word + " · " + day, k}}, {{"back " + day, k}}},
	}
}

func allowed(a quota.Allowance, reset time.Time, now time.Time) usageWords {
	if a == (quota.Allowance{}) {
		return usageWords{}
	}
	rate := span{prose.Percent(a.Share) + perWords[a.Per], mutedInk}
	return usageWords{
		full:  line{rate, {" till ", dimInk}, {prose.Dated(now, reset), mutedInk}},
		short: line{rate, {" · ", dimInk}, {prose.Brief(now, reset), mutedInk}},
		leads: NumberAllowance,
	}
}

var perWords = map[string]string{quota.PerHour: "/h", quota.PerDay: "/day"}

func poolWords(room float64, accounts int, pinned bool) usageWords {
	l := line{
		{prose.Tenths(room), strongInk},
		{" of " + strconv.Itoa(accounts) + " left", mutedInk},
	}
	if pinned {
		l = append(l, pinnedSaid)
	}
	return usageWords{full: l, short: l, leads: NumberRoom}
}

var pinnedSaid = span{" · pinned", mutedInk}

func (w usageWords) faint() usageWords {
	w.full, w.short = inFaint(w.full), inFaint(w.short)
	narrower := make([]line, len(w.narrower))
	for i, l := range w.narrower {
		narrower[i] = inFaint(l)
	}
	w.narrower = narrower
	return w
}

func inFaint(l line) line {
	faint := make(line, len(l))
	for i, s := range l {
		faint[i] = span{s.text, faintInk}
	}
	return faint
}

func (w usageWords) pick(width, room int) line {
	if width < fullWords {
		return w.shortIn(room)
	}
	return w.fitted(room)
}

func (w usageWords) fitted(room int) line {
	if w.full.width() <= room {
		return w.full
	}
	return w.shortIn(room)
}

func (w usageWords) shortIn(room int) line {
	forms := slices.Concat([]line{w.short}, w.narrower)
	for _, form := range forms[:len(forms)-1] {
		if form.width() <= room {
			return form
		}
	}
	return forms[len(forms)-1].fitWhole(room)
}

func (b usageBar) percentage() line {
	if b.empty {
		return line{noFigure}
	}
	return line{{prose.Percent(b.used), figureInk(b.used, b.out, b.stale)}}
}

func figureInk(used float64, out, stale bool) ink {
	switch {
	case out:
		return ink{token: theme.TextFaint, bold: true}
	case stale:
		return dimInk
	}
	return useInk(used)
}

// Judged on the whole percentage prose.Percent shows, so colour and figure agree.
func usedInk(used float64, below ink) ink {
	switch shown := prose.WholePercent(used); {
	case shown >= 90:
		below.token = theme.VizRamp4
	case shown >= 70:
		below.token = theme.VizRamp2
	}
	return below
}

const percentCells = 4
