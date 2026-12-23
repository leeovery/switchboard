package status

import (
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/prime"
	"github.com/leeovery/switchboard/internal/prose"
)

// Prime is zero if priming is off.
type Prime struct {
	// In local time, such as "08:00-23:00". An end before the start is past
	// midnight.
	Day    string `json:"day"`
	Window string `json:"window"`
	Slots  []Slot `json:"slots"`
}

type Slot struct {
	Account string `json:"account"`
	// A local time of day, such as "03:50".
	At string `json:"at"`
	// Zero unless the router built the document.
	Next time.Time `json:"next,omitzero"`
}

func Priming(s prime.Schedule) Prime {
	p := Prime{Day: s.Day().String(), Window: s.Window()}
	for _, slot := range s.Slots() {
		p.Slots = append(p.Slots, Slot{Account: slot.Account, At: prose.ClockOf(slot.At)})
	}
	return p
}

type Coming struct {
	// "next reset" or "next prime".
	What    string
	Account Account
	At      time.Time
}

func (m Moment) coming() []Coming {
	var coming []Coming
	if a, at, ok := m.nextReset(); ok {
		coming = append(coming, Coming{What: "next reset", Account: a, At: at})
	}
	if a, at, ok := m.doc.nextPrime(); ok {
		coming = append(coming, Coming{What: "next prime", Account: a, At: at})
	}
	return coming
}

func (m Moment) nextReset() (Account, time.Time, bool) {
	var first Account
	var at time.Time
	if m.doc.Prime.Window == "" {
		return first, at, false
	}
	for _, j := range m.judged {
		w, ok := j.window(m.doc.Prime.Window)
		if reset := w.stands.ResetsAt; ok && reset.After(m.Now) && (at.IsZero() || reset.Before(at)) {
			first, at = j.states.account, reset
		}
	}
	return first, at, !at.IsZero()
}

func (d Document) nextPrime() (Account, time.Time, bool) {
	slots := slices.DeleteFunc(slices.Clone(d.Prime.Slots), func(s Slot) bool { return s.Next.IsZero() })
	if len(slots) == 0 {
		return Account{}, time.Time{}, false
	}
	first := slices.MinFunc(slots, func(a, b Slot) int { return a.Next.Compare(b.Next) })
	account, ok := d.Account(first.Account)
	if !ok {
		account = Account{ID: first.Account, Label: first.Account}
	}
	return account, first.Next, true
}

func (d Document) primeOf(id string) time.Time {
	i := slices.IndexFunc(d.Prime.Slots, func(s Slot) bool { return s.Account == id })
	if i < 0 {
		return time.Time{}
	}
	return d.Prime.Slots[i].Next
}

func notStartedNote(next, now time.Time) string {
	if next.IsZero() {
		return notStarted
	}
	return notStarted + " · next prime " + prose.Clock(now, next)
}
