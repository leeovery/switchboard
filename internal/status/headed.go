package status

import "slices"

const stillComeHere = "new sessions still come here"

// Headed is for the head of Detail: ROUTING's words without when room returns,
// and with where new sessions go, if anywhere.
func (a AccountNow) Headed() Routing {
	r := a.Routing
	switch r.Kind {
	case RoutingLimited, RoutingCapped:
		return r.headed(onlyIf(a.Elsewhere, goElsewhere))
	case RoutingCappedPinned, RoutingModelLimited, RoutingModelCapped, RoutingLapsed, RoutingRefused, RoutingModelRefused:
		return r.headed(r.unbacked())
	case RoutingPressed:
		return r.headed(onlyIf(a.Next, stillComeHere))
	case RoutingOpen, RoutingNext:
		return r.headed(onlyIf(a.Next, comeHere))
	}
	return r
}

// Unpinned is for a line that already marks the pin.
func (r Routing) Unpinned() Routing {
	saysPin := func(s string) bool { return s == stillPinned || s == pinnedShort }
	r.Clauses = slices.DeleteFunc(slices.Clone(r.Clauses), saysPin)
	if len(r.Short) > 0 {
		r.Short = append([]string{r.Short[0]}, slices.DeleteFunc(slices.Clone(r.Short[1:]), saysPin)...)
	}
	return r
}

func (r Routing) headed(clauses []string) Routing {
	return Routing{Kind: r.Kind, Says: r.Says, Clauses: clauses, Short: []string{r.Says}}
}

func (r Routing) unbacked() []string {
	if !r.backed() {
		return slices.Clone(r.Clauses)
	}
	return slices.Clone(r.Clauses[1:])
}

// If Back is set, the first clause is the one that says it.
func (r Routing) backed() bool {
	return !r.Back.IsZero() && len(r.Clauses) > 0
}

// An idle account's prime doesn't count as a time: the account takes requests
// now, and the prime only says when its window starts.
func (r Routing) Timed() bool {
	return r.backed() || (r.Kind == RoutingPressed && len(r.Clauses) > 0)
}
