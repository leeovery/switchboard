package views

import (
	"slices"

	"github.com/leeovery/switchboard/internal/ledger"
)

// Amount is nil where nothing was priced. Unpriced names what it leaves out, never taken as free.
// Past what Picodollars hold, Amount is nil and Unpriced has ledger.TooLarge.
type Worth struct {
	Amount   *ledger.Picodollars `json:"worth,omitempty"`
	Unpriced []string            `json:"unpriced,omitempty"`
}

type pricing struct {
	prices ledger.Table
	date   string
}

// Each request priced on its own and summed.
func (p pricing) worth(sp ledger.Spent) Worth {
	var w Worth
	w.addSummed(p.prices.SummedSpent(sp, p.date))
	return w
}

func (w *Worth) addSummed(worth ledger.Worth, priced bool) {
	if priced {
		w.addAmount(worth.Cost)
	}
	w.unprice(worth.Unpriced...)
}

func (w *Worth) addModel(m ledger.PricedModel) {
	if m.Worth != nil {
		w.addAmount(*m.Worth)
	}
	w.unprice(m.Unpriced...)
}

func (w *Worth) add(other Worth) {
	if other.Amount != nil {
		w.addAmount(*other.Amount)
	}
	w.unprice(other.Unpriced...)
}

// Amount is replaced, never written through the pointer, which a copy of w may share.
func (w *Worth) addAmount(amount ledger.Picodollars) {
	if w.Amount != nil {
		sum, fits := w.Amount.Plus(amount)
		if !fits {
			w.unprice(ledger.TooLarge)
			return
		}
		amount = sum
	}
	if !w.tooLarge() {
		w.Amount = &amount
	}
}

// A sum too large reads as unpriced, never wrapped round. Unpriced is clipped before an insert, as
// a copy of w may share its array.
func (w *Worth) unprice(names ...string) {
	for _, name := range names {
		if i, found := slices.BinarySearch(w.Unpriced, name); !found {
			w.Unpriced = slices.Insert(slices.Clip(w.Unpriced), i, name)
		}
	}
	if w.tooLarge() {
		w.Amount = nil
	}
}

func (w Worth) tooLarge() bool {
	_, found := slices.BinarySearch(w.Unpriced, ledger.TooLarge)
	return found
}

const (
	PartUnpriced = "+"
	unpriced     = "unpriced"
)

const underACent = "<$0.01"

func (w Worth) Cents() string {
	return w.centsAt(w.amount().ToTheCent())
}

func (w Worth) GroupedCents() string {
	return w.saidAt(w.amount().ToTheCent(), ledger.Picodollars.GroupedCents)
}

func (w Worth) centsAt(rounded ledger.Picodollars) string {
	return w.saidAt(rounded, ledger.Picodollars.Cents)
}

func (w Worth) saidAt(rounded ledger.Picodollars, shown func(ledger.Picodollars) string) string {
	if w.Amount == nil && len(w.Unpriced) > 0 {
		return unpriced
	}
	said := shown(rounded)
	if w.amount() > 0 && rounded == 0 {
		said = underACent
	}
	if len(w.Unpriced) > 0 {
		said += PartUnpriced
	}
	return said
}

func (w Worth) centsWithin(rounded, most ledger.Picodollars) string {
	if rounded > most {
		return most.Cents() + PartUnpriced
	}
	return w.centsAt(rounded)
}

// Each part is its running sum's cents less the sum before's, so the parts add up to the whole to
// the cent. A part may be a cent off what it would be alone.
func toTheCent(amounts []ledger.Picodollars) []ledger.Picodollars {
	rounded := make([]ledger.Picodollars, len(amounts))
	var sum, before ledger.Picodollars
	for i, a := range amounts {
		var fits bool
		if sum, fits = sum.Plus(a); !fits {
			for j, a := range amounts {
				rounded[j] = a.ToTheCent()
			}
			return rounded
		}
		through := sum.ToTheCent()
		rounded[i], before = through-before, through
	}
	return rounded
}

// "" where the context wasn't written again.
func rewriteSaid(rewrote bool, cost *ledger.Picodollars) string {
	switch {
	case cost != nil:
		return Worth{Amount: cost}.Cents()
	case rewrote:
		return unpriced
	}
	return ""
}

func (w Worth) Dollars() string {
	switch {
	case w.Amount == nil && len(w.Unpriced) > 0:
		return unpriced
	case w.Amount == nil:
		return ""
	case len(w.Unpriced) > 0:
		return w.Amount.GroupedDollars() + PartUnpriced
	}
	return w.Amount.GroupedDollars()
}

func (w Worth) Rounded() string {
	if w.amount().ToTheCent() < 100*ledger.Dollar {
		return w.Cents()
	}
	return w.Dollars()
}

func (w Worth) amount() ledger.Picodollars {
	if w.Amount == nil {
		return 0
	}
	return *w.Amount
}

// nil where none of part is priced, or whole is worth nothing.
func shareOf(part Worth, whole ledger.Picodollars) *float64 {
	if part.Amount == nil || whole <= 0 {
		return nil
	}
	share := float64(*part.Amount) / float64(whole)
	return &share
}
